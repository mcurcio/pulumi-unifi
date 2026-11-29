package contract

import (
	"strings"
	"testing"
)

// mini is a one-module package: dns:ARecord with a getter, framework-bound.
func mini(t *testing.T) *Package {
	t.Helper()
	m := &Module{Module: "dns", Resources: map[string]*Resource{}, Functions: map[string]*Function{}, Types: map[string]*Type{}}
	r := &Resource{Description: "An A record.", SiteScoped: true, Getter: "getARecord"}
	for _, f := range []struct {
		n string
		f *Field
	}{
		{"domain", &Field{Type: "string", Required: true}},
		{"type", &Field{Type: "string", Const: "A_RECORD", Default: "A_RECORD", ReplaceOnChange: true}},
	} {
		if err := r.Fields.Add(f.n, f.f); err != nil {
			t.Fatal(err)
		}
	}
	m.Resources["ARecord"] = r
	m.Types["ARecordResult"] = &Type{}
	if err := m.Types["ARecordResult"].Fields.Add("domain", &Field{Type: "string"}); err != nil {
		t.Fatal(err)
	}
	m.Functions["getARecord"] = &Function{Description: "Reads one A record.", Returns: "ARecordResult"}
	b := &BindingModule{Module: "dns",
		Resources: map[string]*KindBinding{"ARecord": {Runtime: RuntimeFramework, API: "official", Collection: "/c", ItemPath: "/c/{id}",
			Verbs: []string{VerbCreate, VerbRead}, Variant: &Variant{Field: "type", Value: "A_RECORD"}}},
		Functions: map[string]*FunctionBinding{"getARecord": {Runtime: RuntimeFramework, API: "official", Path: "/c/{id}"}},
	}
	return &Package{Provider: &Provider{Name: "unifi"}, Modules: map[string]*Module{"dns": m}, Bindings: map[string]*BindingModule{"dns": b}}
}

func wantErr(t *testing.T, errs []string, sub string) {
	t.Helper()
	for _, e := range errs {
		if strings.Contains(e, sub) {
			return
		}
	}
	t.Errorf("no error containing %q in %q", sub, errs)
}

func TestContractMiniIsClean(t *testing.T) {
	p := mini(t)
	if errs := append(p.Check(), p.LintSeparation()...); len(errs) > 0 {
		t.Fatal(errs)
	}
}

// TestContractSeparationLintCatches mutates a clean contract once per C2
// rule and expects the lint to name it.
func TestContractSeparationLintCatches(t *testing.T) {
	for _, c := range []struct {
		name, want string
		mutate     func(p *Package)
	}{
		{"path in a description", "names a wire fact", func(p *Package) {
			p.Modules["dns"].Resources["ARecord"].Description = "Stored at /v1/sites/{siteId}/dns."
		}},
		{"backend word", "names a wire fact", func(p *Package) {
			p.Modules["dns"].Types["ARecordResult"].Fields.Get("domain").Description = "As the official API says."
		}},
		{"wire field name", "not a public name", func(p *Package) {
			_ = p.Modules["dns"].Resources["ARecord"].Fields.Add("ttl_seconds", &Field{Type: "integer"})
		}},
		{"field named as the wire", "named as the wire names it", func(p *Package) {
			p.Bindings["dns"].Resources["ARecord"].Fields = map[string]*BindField{"domain": {Wire: "fqdn", Type: "string"}}
			_ = p.Modules["dns"].Resources["ARecord"].Fields.Add("fqdn", &Field{Type: "string"})
		}},
		{"function verb", "neither get<X> nor list<X>", func(p *Package) {
			p.Modules["dns"].Functions["fetchARecord"] = &Function{Returns: "ARecordResult"}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := mini(t)
			c.mutate(p)
			wantErr(t, p.LintSeparation(), c.want)
		})
	}
}

// TestContractCheckCatches: binding hygiene and name resolution.
func TestContractCheckCatches(t *testing.T) {
	for _, c := range []struct {
		name, want string
		mutate     func(p *Package)
	}{
		{"unbound resource", "no binding", func(p *Package) { delete(p.Bindings["dns"].Resources, "ARecord") }},
		{"binding of nothing", "not in the contract", func(p *Package) {
			p.Bindings["dns"].Functions["getGone"] = &FunctionBinding{Runtime: RuntimeFramework, Path: "/x"}
		}},
		{"variant not the constant", "not the contract's constant", func(p *Package) {
			p.Bindings["dns"].Resources["ARecord"].Variant.Value = "AAAA_RECORD"
		}},
		{"dangling type", "does not resolve", func(p *Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").Type = "Gone"
		}},
		{"docs over our own text", "has its own description", func(p *Package) {
			p.Bindings["dns"].Docs = map[string]string{"resources.ARecord": "/info/description"}
		}},
		{"docs of nothing", "names no contract location", func(p *Package) {
			p.Bindings["dns"].Docs = map[string]string{"resources.Gone": "/info/description"}
		}},
		{"engine function of no engine kind", "the getter of an engine kind", func(p *Package) {
			fb := p.Bindings["dns"].Functions["getARecord"]
			fb.Runtime, fb.Path = RuntimeEngine, ""
		}},
		{"engine getter with a path", "the getter of an engine kind", func(p *Package) {
			kb := p.Bindings["dns"].Resources["ARecord"]
			kb.Runtime, kb.Verbs = RuntimeEngine, nil
			p.Bindings["dns"].Functions["getARecord"].Runtime = RuntimeEngine
		}},
		{"official collection getter without its path", "reads its item path", func(p *Package) {
			p.Bindings["dns"].Resources["ARecord"].Runtime = RuntimeEngine
			fb := p.Bindings["dns"].Functions["getARecord"]
			fb.Runtime, fb.Path = RuntimeEngine, ""
		}},
		{"official collection with fields", "is an official collection", func(p *Package) {
			kb := p.Bindings["dns"].Resources["ARecord"]
			kb.Runtime, kb.Fields = RuntimeEngine, map[string]*BindField{"domain": {Type: "string"}}
		}},
		{"set on a scalar", "only a list is an order-free set", func(p *Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").Set = true
		}},
		{"engine read without its api", "names its api", func(p *Package) {
			fb := p.Bindings["dns"].Functions["getARecord"]
			fb.Runtime, fb.API = RuntimeEngine, ""
		}},
		{"engine field not public", "is not a contract field", func(p *Package) {
			kb := p.Bindings["dns"].Resources["ARecord"]
			kb.Runtime, kb.Fields = RuntimeEngine, map[string]*BindField{"ttl": {Type: "int"}}
		}},
		{"renamed property of nothing", "is not a field of the module", func(p *Package) {
			p.Bindings["dns"].PropertyNames = map[string]*PropertyName{"gone": {Wire: "gone_x"}}
		}},
		{"wire name bound twice", "is also bound in", func(p *Package) {
			p.Bindings["dns"].PropertyNames = map[string]*PropertyName{"domain": {Wire: "fqdn"}}
			p.Modules["net"] = &Module{Module: "net"}
			p.Bindings["net"] = &BindingModule{Module: "net", PropertyNames: map[string]*PropertyName{"host": {Wire: "fqdn"}}}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := mini(t)
			c.mutate(p)
			wantErr(t, p.Check(), c.want)
		})
	}
}
