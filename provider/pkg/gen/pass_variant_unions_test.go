package gen

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

// publicPinned is the public spec stage of the pinned spec, decoded.
func publicPinned(t *testing.T) pschema.PackageSpec {
	t.Helper()
	b, err := os.ReadFile(findSpec(t))
	if err != nil {
		t.Fatal(err)
	}
	js, _, _ := runPublic(t, b)
	var pkg pschema.PackageSpec
	if err := json.Unmarshal(js, &pkg); err != nil {
		t.Fatal(err)
	}
	return pkg
}

func unionMembers(ts pschema.TypeSpec) []string {
	var out []string
	for _, m := range ts.OneOf {
		out = append(out, strings.TrimPrefix(m.Ref, "#/types/"))
	}
	return out
}

// TestVariantUnionsOnThePinnedSpec: the uses of a family that are not a whole
// resource body are unions of its variants (contract-first.md §5.2), each
// member fixed to its own discriminator values and requiring it, no two
// members admitting one value.
func TestVariantUnionsOnThePinnedSpec(t *testing.T) {
	pkg := publicPinned(t)
	sc := pkg.Resources["unifi:wifi:StandardBroadcast"].InputProperties["securityConfiguration"].TypeSpec
	if got := unionMembers(sc); len(got) != 7 || sc.Discriminator == nil || sc.Discriminator.PropertyName != "type" {
		t.Fatalf("StandardBroadcast.securityConfiguration = %+v, want a union of the 7 security variants on type", sc)
	}
	if got := sc.Discriminator.Mapping["WPA2_PERSONAL"]; got != "#/types/unifi:wifi:WifiWpa2PersonalSecurityConfigurationDetail" {
		t.Errorf("WPA2_PERSONAL maps to %q", got)
	}
	wpa2 := pkg.Types["unifi:wifi:WifiWpa2PersonalSecurityConfigurationDetail"]
	if p := wpa2.Properties["passphrase"]; !p.Secret {
		t.Errorf("the WPA2 personal passphrase is not secret: %+v", p)
	}
	data := pkg.Types["unifi:dns:DnsPolicyPage"].Properties["data"].TypeSpec
	if data.Items == nil || len(data.Items.OneOf) != 7 {
		t.Errorf("dns:listPolicies items are not a union of the 7 record variants: %+v", data)
	}
	// One variant schema for many values: an enum without the values that
	// have variants of their own.
	def := pkg.Types["unifi:firewall:FirewallPolicyIpv4NamedProtocolDefault"].Properties["name"]
	enum := pkg.Types[strings.TrimPrefix(def.Ref, "#/types/")]
	vals := map[string]bool{}
	for _, e := range enum.Enum {
		vals[e.Value.(string)] = true
	}
	if len(vals) < 40 || vals["ICMP"] || !vals["TCP"] {
		t.Errorf("the IPv4 named-protocol default variant admits %d names (ICMP %v, TCP %v); want the ~48 without ICMP", len(vals), vals["ICMP"], vals["TCP"])
	}
	n := 0
	state := &GenState{Pkg: &pkg}
	forEachTypeSpec(state, func(ts *pschema.TypeSpec) {
		walkTypeSpec(ts, func(u *pschema.TypeSpec) {
			if len(u.OneOf) == 0 {
				return
			}
			n++
			if u.Discriminator == nil {
				t.Errorf("a union without a discriminator: %v", unionMembers(*u))
				return
			}
			owner := map[string]string{}
			for v, ref := range u.Discriminator.Mapping {
				tok := strings.TrimPrefix(ref, "#/types/")
				member, ok := pkg.Types[tok]
				if !ok {
					t.Errorf("mapping %s → %s: no such type", v, tok)
					continue
				}
				p, ok := member.Properties[u.Discriminator.PropertyName]
				if !ok || !contains(member.Required, u.Discriminator.PropertyName) {
					t.Errorf("%s does not require its discriminator %s", tok, u.Discriminator.PropertyName)
				}
				if p.Const == nil && p.Ref == "" {
					t.Errorf("%s.%s is neither a const nor an enum", tok, u.Discriminator.PropertyName)
				}
				if o, dup := owner[v]; dup && o != tok {
					t.Errorf("%s and %s both take %s", o, tok, v)
				}
				owner[v] = tok
			}
		})
	})
	if n < 100 {
		t.Errorf("%d unions; the pinned spec's families give well over 100 uses", n)
	}
}

// TestSharedGetterSplitByVariant: the matching list's read, a get-one whose
// operationId says "list", is split by variant like every family root read,
// and each getter returns its variant's type.
func TestSharedGetterSplitByVariant(t *testing.T) {
	pkg := publicPinned(t)
	if _, ok := pkg.Functions["unifi:firewall:getMatchingList"]; ok {
		t.Error("firewall:getMatchingList is still a shared getter")
	}
	for fn, typ := range map[string]string{
		"unifi:firewall:getIpv4MatchingList": "unifi:firewall:Ipv4TrafficMatchingList",
		"unifi:firewall:getIpv6MatchingList": "unifi:firewall:Ipv6TrafficMatchingList",
		"unifi:firewall:getPortMatchingList": "unifi:firewall:PortTrafficMatchingList",
	} {
		f, ok := pkg.Functions[fn]
		if !ok || f.ReturnType == nil || f.ReturnType.TypeSpec == nil || f.ReturnType.TypeSpec.Ref != "#/types/"+typ {
			t.Errorf("%s: %+v, want it to return %s", fn, f.ReturnType, typ)
		}
	}
}

// TestYieldCollidingBases: a family base whose type name equals a variant's
// ("IP address selector" / "IP Address selector") takes the family suffix;
// any other collision is an error.
func TestYieldCollidingBases(t *testing.T) {
	base := map[string]any{"discriminator": map[string]any{"mapping": map[string]any{"IP_ADDRESS": "#/components/schemas/IP_Address_selector"}}}
	schemas := map[string]any{"IP_address_selector": base, "IP_Address_selector": map[string]any{}}
	refs := map[string]string{}
	used := map[string]string{"IP_address_selector": "IP address selector", "IP_Address_selector": "IP Address selector"}
	if err := yieldCollidingBases(schemas, used, refs); err != nil {
		t.Fatal(err)
	}
	if _, ok := schemas["IP_address_selector"+familySuffix]; !ok || refs[schemaRefPrefix+"IP address selector"] != schemaRefPrefix+"IP_address_selector"+familySuffix {
		t.Errorf("schemas %v refs %v: want the base renamed", sortedKeys(schemas), refs)
	}
	if err := yieldCollidingBases(map[string]any{"A_b": map[string]any{}, "A_B": map[string]any{}}, map[string]string{}, map[string]string{}); err == nil {
		t.Error("a collision of two plain schemas passed")
	}
}
