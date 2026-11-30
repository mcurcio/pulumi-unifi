package gen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"gopkg.in/yaml.v3"
)

// findSpec walks up from the test's working directory to locate the pinned
// OpenAPI spec at the repo root, so the test is independent of where `go test`
// is invoked from. The spec filename derives from the single-source pin
// (gen.SpecFileName), so it can never disagree with fetch.sh/the Makefile.
//
// The spec is a build artifact (fetched by `make fetch`, not committed). When it
// is absent the behavior is environment-dependent: in CI (CI env var set) a
// missing spec is a hard t.Fatalf so a broken fetch can't pass as a green skip;
// locally it is a t.Skipf with the fetch instruction so a bare `go test` is
// graceful (`make test` fetches first).
func findSpec(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	rel := filepath.Join("openapi", SpecFileName())
	for {
		candidate := filepath.Join(dir, rel)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			msg := "pinned spec %s not found; run `make fetch` (it is a build artifact, not committed)"
			if os.Getenv("CI") != "" {
				t.Fatalf(msg, rel)
			}
			t.Skipf(msg, rel)
		}
		dir = parent
	}
}

// pinnedDoc is the pinned spec as conformance reads it.
func pinnedDoc(t *testing.T) *openapi3.T {
	t.Helper()
	b, err := os.ReadFile(findSpec(t))
	if err != nil {
		t.Fatalf("read spec: %v", err)
	}
	doc, err := ConformanceSpec(b)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestRewriteServerURL(t *testing.T) {
	doc := &openapi3.T{Servers: openapi3.Servers{&openapi3.Server{URL: "/integration"}}}
	if err := rewriteServerURL(doc); err != nil {
		t.Fatal(err)
	}
	if got, want := doc.Servers[0].URL, "https://"+placeholderHost+integrationBasePath; got != want {
		t.Errorf("server URL = %q, want %q", got, want)
	}
	// The base path moved upstream: loud, not a mock that 404s everything.
	if err := rewriteServerURL(&openapi3.T{Servers: openapi3.Servers{&openapi3.Server{URL: "/v2/integration"}}}); err == nil {
		t.Error("expected an error for an unexpected server URL")
	}
}

// TestMockSpec: the mock's doc is the pinned spec, loadable, with the
// controller's base path as its server, and every path of the spec.
func TestMockSpec(t *testing.T) {
	b, err := os.ReadFile(findSpec(t))
	if err != nil {
		t.Fatal(err)
	}
	out, err := MockSpec(b)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Servers []struct{ URL string } `yaml:"servers"`
		Paths   map[string]any         `yaml:"paths"`
	}
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Servers) != 1 || !strings.HasSuffix(doc.Servers[0].URL, integrationBasePath) {
		t.Errorf("servers %v", doc.Servers)
	}
	if n := pinnedDoc(t).Paths.Len(); len(doc.Paths) != n || n == 0 {
		t.Errorf("%d paths, the spec has %d", len(doc.Paths), n)
	}
	again, _ := MockSpec(b)
	if string(again) != string(out) {
		t.Error("two runs differ")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(findSpec(t)), "..", "test", "mock", "docker-compose.yml")); err != nil {
		t.Errorf("the mock that serves the doc: %v", err)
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

func TestPascalName(t *testing.T) {
	for in, want := range map[string]string{
		"IP address selector": "IPAddressSelector", "IP_Address_selector": "IPAddressSelector",
		"WIFI_BROADCAST": "WifiBroadcast", "a-b.c d": "ABCD", "Integration_x2": "IntegrationX2", " lead": "Lead",
	} {
		if got := pascalName(in); got != want {
			t.Errorf("pascalName(%q) = %q, want %q", in, got, want)
		}
	}
}
