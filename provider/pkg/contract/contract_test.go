package contract

// Gates of the contract (docs/design/contract-first.md §7.1, §8 step 2),
// model-free: they load, validate and lint contract/ and bindings/, run the
// leak and naming lints over the schema the contract emits, and compile
// metadata.json. The contract is the generator's only input for the public
// API (provider/pkg/unified), so there is no second author to compare with.

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/gen"
)

// borrowedDocs is the number of descriptions the contract still borrows
// from the pinned spec (bindings docs:). It only shrinks: write a location's
// description in our own words in the contract, drop its docs: entry and
// lower this number.
const borrowedDocs = 353

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ContractDir, ProviderFile)); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("contract/provider.yaml not found walking up from the working directory")
		}
		dir = parent
	}
}

func load(t *testing.T) *Package {
	t.Helper()
	p, err := Load(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// specDocs resolves the borrowed descriptions from the pinned spec; nil (no
// borrowed text) when the spec is not fetched.
func specDocs(t *testing.T, p *Package) (Docs, []byte) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "openapi", gen.SpecFileName()))
	if err != nil {
		t.Logf("NOT RUN with the borrowed descriptions (no pinned spec: make fetch): %v", err)
		return nil, nil
	}
	d, err := p.ResolveDocs(b)
	if err != nil {
		t.Fatal(err)
	}
	return d, b
}

// loadGoldenSchema is the schema the contract emits, with the borrowed
// descriptions when the pinned spec is fetched: the surface the plugin
// serves (the lint's mutation tests start from it).
func loadGoldenSchema(t *testing.T) pschema.PackageSpec {
	t.Helper()
	p := load(t)
	docs, _ := specDocs(t, p)
	pkg, err := p.Schema(docs)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

// TestContractLoads: both formats validate, every name resolves, every kind
// and function has a binding, and C2 holds.
func TestContractLoads(t *testing.T) {
	p := load(t)
	if len(p.Modules) != 12 {
		t.Errorf("%d contract modules, want the 12 domain modules", len(p.Modules))
	}
	for _, e := range p.LintSeparation() {
		t.Error("C2: " + e)
	}
	if n := p.BorrowedDocs(); n != borrowedDocs {
		if n > borrowedDocs {
			t.Errorf("%d descriptions borrowed from the pinned spec, more than %d: write them in our own words", n, borrowedDocs)
		} else {
			t.Errorf("%d descriptions borrowed from the pinned spec: lower borrowedDocs from %d (the count only shrinks)", n, borrowedDocs)
		}
	}
}

// TestContractNoLeak is the leak and naming lint (public-surface.md §9.1)
// over the schema the contract emits: the whole surface, without the model.
func TestContractNoLeak(t *testing.T) {
	p := load(t)
	docs, _ := specDocs(t, p)
	pkg, err := p.Schema(docs)
	if err != nil {
		t.Fatal(err)
	}
	allow, err := os.ReadFile("testdata/leak-allowlist.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range LeakAllowlistErrors(pkg, allow, true) {
		t.Error(e)
	}
}

func firstDiff(got, want []byte) string {
	gl, wl := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
	for i := 0; i < len(gl) || i < len(wl); i++ {
		var g, w string
		if i < len(gl) {
			g = gl[i]
		}
		if i < len(wl) {
			w = wl[i]
		}
		if g != w {
			return "line " + strconv.Itoa(i+1) + ":\n  got:  " + g + "\n  want: " + w
		}
	}
	return "(lengths differ)"
}

// TestContractEmitsUnionMapping: a union's discriminator mapping is the
// members' own constants (no wire value in the field that holds it).
func TestContractEmitsUnionMapping(t *testing.T) {
	p := load(t)
	pkg, err := p.Schema(nil)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	var walk func(ts pschema.TypeSpec)
	walk = func(ts pschema.TypeSpec) {
		if ts.Discriminator != nil {
			n++
			if len(ts.Discriminator.Mapping) < len(ts.OneOf) {
				t.Errorf("a union of %d members maps %d values", len(ts.OneOf), len(ts.Discriminator.Mapping))
			}
		}
		if ts.Items != nil {
			walk(*ts.Items)
		}
	}
	for _, ty := range pkg.Types {
		for _, pr := range ty.Properties {
			walk(pr.TypeSpec)
		}
	}
	if n == 0 {
		t.Error("no union in the emitted schema")
	}
}

// TestContractFormatRejects: the formats reject an unknown key and a wire
// fact a contract file has no key for.
func TestContractFormatRejects(t *testing.T) {
	root := repoRoot(t)
	csch, err := compileSchema(filepath.Join(root, ContractDir, ContractSchemaFile))
	if err != nil {
		t.Fatal(err)
	}
	bsch, err := compileSchema(filepath.Join(root, BindingsDir, BindingsSchemaFile))
	if err != nil {
		t.Fatal(err)
	}
	good := "module: dns\nresources:\n  ARecord:\n    fields:\n      domain: {type: string}\n"
	if err := decode("good", []byte(good), csch, "#/$defs/module", &Module{}); err != nil {
		t.Fatalf("a valid module: %v", err)
	}
	for _, bad := range []string{
		"module: dns\nresources:\n  ARecord:\n    path: /v1/x\n    fields: {}\n",
		"module: dns\nresources:\n  ARecord:\n    fields:\n      domain: {type: string, wire: fqdn}\n",
		"module: wan\n",
	} {
		if err := decode("bad", []byte(bad), csch, "#/$defs/module", &Module{}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if err := decode("bad", []byte("module: dns\nresources:\n  ARecord: {runtime: framework, api: official, description: x}\n"), bsch, "#", &BindingModule{}); err == nil {
		t.Error("a binding accepted a description (a public fact)")
	}
}

// TestContractDocsResolve: every borrowed description still resolves in the
// pinned spec (a spec bump that moves one fails here, by location).
func TestContractDocsResolve(t *testing.T) {
	p := load(t)
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "openapi", "unifi-network-"+p.Provider.Versions.Network+".json"))
	if err != nil {
		t.Skipf("NOT RUN (no pinned spec: make fetch): %v", err)
	}
	if _, err := p.ResolveDocs(b); err != nil {
		t.Fatal(err)
	}
}

// TestContractCompilesMetadata: metadata.json, the framework's input, is
// compiled from the bindings alone and is byte-identical to the committed
// file (model-free; the framework serves it until step 5).
func TestContractCompilesMetadata(t *testing.T) {
	p := load(t)
	m, err := p.Metadata()
	if err != nil {
		t.Fatal(err)
	}
	got, err := MarshalMetadata(m)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(repoRoot(t), "provider/cmd/pulumi-resource-unifi/metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("compile(bindings) is not the committed metadata.json\n%s", firstDiff(got, want))
	}
}

// TestContractFunctionDescriptionsNameTheirDomain: a function's description
// names its module's domain (ModuleWords) unless its name already does, so
// "Reads one rule." cannot be read as any of the rule kinds (the lint's
// domain rule holds it for every function; these are the examples).
func TestContractFunctionDescriptionsNameTheirDomain(t *testing.T) {
	pkg, err := load(t).Schema(nil)
	if err != nil {
		t.Fatal(err)
	}
	for tok, want := range map[string]string{
		"unifi:qos:getRule":               "Reads one QoS rule.",
		"unifi:dns:listRecords":           "Lists the DNS records.",
		"unifi:acl:getIpv4Rule":           "Reads one ACL IPv4 rule.",
		"unifi:wifi:listBroadcasts":       "Lists the Wi-Fi broadcasts.",
		"unifi:firewall:getZone":          "Reads one firewall zone.",
		"unifi:client:getVpnClient":       "Reads one VPN client.",
		"unifi:device:listDevices":        "Lists the devices.",
		"unifi:network:getSwitchNetwork":  "Reads one switch network.",
		"unifi:index:listSites":           "Lists the sites.",
		"unifi:system:listRadiusProfiles": "Lists the RADIUS profiles.",
		"unifi:index:getApplicationInfo":  "Reads the application info.",
	} {
		if got := pkg.Functions[tok].Description; got != want {
			t.Errorf("%s: %q, want %q", tok, got, want)
		}
	}
}
