package gen

import (
	"os"
	"strings"
	"testing"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

// TestLeakLintCatchesMutations is the lint's own mutation test
// (docs/design/public-surface.md §9.1, I2): each mutation plants one backend
// leak in the clean spec-stage golden, and the lint must report it under a
// rule the allowlist may not hold. A rule that stops catching its class of
// leak fails here, not silently in a shipped schema.
func TestLeakLintCatchesMutations(t *testing.T) {
	allow, err := os.ReadFile("testdata/leak-allowlist.txt")
	if err != nil {
		t.Fatal(err)
	}
	const res = "unifi:dns:ARecord"
	descr := func(d string) func(*pschema.PackageSpec) {
		return func(p *pschema.PackageSpec) {
			r := p.Resources[res]
			r.Description = d
			p.Resources[res] = r
		}
	}
	prop := func(name string) func(*pschema.PackageSpec) {
		return func(p *pschema.PackageSpec) {
			r := p.Resources[res]
			r.Properties[name] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "string"}}
			p.Resources[res] = r
		}
	}
	cases := map[string]func(*pschema.PackageSpec){
		"v2 request line":       descr("A QoS rule (POST /v2/api/site/default/qos-rules)."),
		"v2 word":               descr("A QoS rule served by the v2 API of the Network app."),
		"classic path":          descr("Stored at /api/s/default/rest/usergroup."),
		"integration path":      descr("See /integration for details."),
		"unquoted request line": descr("Answers GET /sites/{siteId}/dns/policies."),
		"request path field":    descr("The error names its requestPath."),
		"classic word":          descr("A classic setting."),
		"snake property":        prop("qos_rate_max_down"),
		"underscore id":         prop("_id"),
		"attr property":         prop("attrHiddenId"),
		"backend word property": prop("integrationId"),
		"removed config key": func(p *pschema.PackageSpec) {
			p.Config.Variables["networkBaseUrl"] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "string"}}
		},
		"removed provider input": func(p *pschema.PackageSpec) {
			p.Provider.InputProperties["networkBaseUrl"] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "string"}}
		},
		"stage token": func(p *pschema.PackageSpec) {
			p.Resources["unifi:sites/v1:DnsARecord"] = p.Resources[res]
		},
		"dto type": func(p *pschema.PackageSpec) {
			p.Types["unifi:qos:QosRuleDto"] = pschema.ComplexTypeSpec{ObjectTypeSpec: pschema.ObjectTypeSpec{Type: "object"}}
		},
	}
	if errs := LeakAllowlistErrors(loadGoldenSchema(t), allow, false); len(errs) != 0 {
		t.Fatalf("the baseline is not clean: %s", strings.Join(errs, "; "))
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			pkg := loadGoldenSchema(t)
			mutate(&pkg)
			errs := LeakAllowlistErrors(pkg, allow, false)
			if len(errs) == 0 {
				t.Fatalf("the lint passes a schema with a %s", name)
			}
			for _, e := range errs {
				if !strings.HasPrefix(e, "leak: ") {
					t.Errorf("not reported as a leak: %s", e)
				}
			}
		})
	}
}
