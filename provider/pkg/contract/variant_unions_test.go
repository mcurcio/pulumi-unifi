package contract

import (
	"strings"
	"testing"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

// publicPinned is the schema the contract emits.
func publicPinned(t *testing.T) pschema.PackageSpec {
	t.Helper()
	return loadGoldenSchema(t)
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
	sc := pkg.Resources["unifi-native:wifi:StandardBroadcast"].InputProperties["securityConfiguration"].TypeSpec
	if got := unionMembers(sc); len(got) != 7 || sc.Discriminator == nil || sc.Discriminator.PropertyName != "type" {
		t.Fatalf("StandardBroadcast.securityConfiguration = %+v, want a union of the 7 security variants on type", sc)
	}
	if got := sc.Discriminator.Mapping["WPA2_PERSONAL"]; got != "#/types/unifi-native:wifi:Wpa2PersonalSecurityConfiguration" {
		t.Errorf("WPA2_PERSONAL maps to %q", got)
	}
	wpa2 := pkg.Types["unifi-native:wifi:Wpa2PersonalSecurityConfiguration"]
	if p := wpa2.Properties["passphrase"]; !p.Secret {
		t.Errorf("the WPA2 personal passphrase is not secret: %+v", p)
	}
	data := pkg.Types["unifi-native:dns:RecordPage"].Properties[ItemsField].TypeSpec
	if data.Items == nil || len(data.Items.OneOf) != 7 {
		t.Errorf("dns:listRecords items are not a union of the 7 record variants: %+v", data)
	}
	// One variant schema for many values: an enum without the values that
	// have variants of their own.
	def := pkg.Types["unifi-native:firewall:PolicyIpv4NamedProtocolDefault"].Properties["name"]
	enum := pkg.Types[strings.TrimPrefix(def.Ref, "#/types/")]
	vals := map[string]bool{}
	for _, e := range enum.Enum {
		vals[e.Value.(string)] = true
	}
	if len(vals) < 40 || vals["ICMP"] || !vals["TCP"] {
		t.Errorf("the IPv4 named-protocol default variant admits %d names (ICMP %v, TCP %v); want the ~48 without ICMP", len(vals), vals["ICMP"], vals["TCP"])
	}
	n := 0
	eachTypeSpec(&pkg, func(ts *pschema.TypeSpec) {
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

// eachTypeSpec calls fn on every type spec of pkg's properties (resources,
// functions, types), each walked into its items, map values and union
// members.
func eachTypeSpec(pkg *pschema.PackageSpec, fn func(*pschema.TypeSpec)) {
	props := func(ps map[string]pschema.PropertySpec) {
		for _, k := range sortedKeys(ps) {
			p := ps[k]
			fn(&p.TypeSpec)
		}
	}
	for _, r := range pkg.Resources {
		props(r.Properties)
		props(r.InputProperties)
	}
	for _, f := range pkg.Functions {
		if f.Inputs != nil {
			props(f.Inputs.Properties)
		}
		if f.Outputs != nil {
			props(f.Outputs.Properties)
		}
	}
	for _, ct := range pkg.Types {
		props(ct.Properties)
	}
}

// walkTypeSpec calls fn on ts and on every type spec nested in it.
func walkTypeSpec(ts *pschema.TypeSpec, fn func(*pschema.TypeSpec)) {
	if ts == nil {
		return
	}
	fn(ts)
	walkTypeSpec(ts.Items, fn)
	walkTypeSpec(ts.AdditionalProperties, fn)
	for i := range ts.OneOf {
		walkTypeSpec(&ts.OneOf[i], fn)
	}
}
