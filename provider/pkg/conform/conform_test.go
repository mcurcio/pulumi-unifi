package conform

import (
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/contract"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
)

// The synthetic pinned spec: one discriminated collection (variant A and
// B, read in pages), one excluded action, one unbound endpoint.
const spec = `{
  "openapi": "3.1.0",
  "info": {"title": "t", "version": "1"},
  "paths": {
    "/c": {
      "get": {"responses": {"200": {"description": "ok",
               "content": {"application/json": {"schema": {"$ref": "#/components/schemas/Page"}}}}}},
      "post": {"requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Body"}}}},
               "responses": {"200": {"description": "ok"}}}
    },
    "/c/{id}": {
      "parameters": [{"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}],
      "get": {"responses": {"200": {"description": "ok"}}},
      "put": {"requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Body"}}}},
              "responses": {"200": {"description": "ok"}}},
      "delete": {"parameters": [{"name": "force", "in": "query", "schema": {"type": "boolean", "default": false}}],
                 "responses": {"200": {"description": "ok"}}}
    },
    "/c/{id}/actions": {
      "parameters": [{"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}],
      "post": {"responses": {"200": {"description": "ok"}}}
    },
    "/new": {"get": {"responses": {"200": {"description": "ok"}}}}
  },
  "components": {"schemas": {
    "Page": {"type": "object", "properties": {"totalCount": {"type": "integer"},
      "data": {"type": "array", "items": {"$ref": "#/components/schemas/Body"}}}},
    "Body": {"type": "object",
      "discriminator": {"propertyName": "type", "mapping": {"A": "#/components/schemas/BodyA", "B": "#/components/schemas/BodyB"}},
      "properties": {"type": {"type": "string"}, "enabled": {"type": "boolean"}},
      "required": ["type", "enabled"]},
    "BodyA": {"allOf": [{"$ref": "#/components/schemas/Body"}, {"type": "object",
      "properties": {"domain": {"type": "string"}, "mode": {"type": "string", "enum": ["X", "Y"]}, "extra": {"type": "integer"},
        "tags": {"type": "array", "items": {"type": "string"}, "uniqueItems": true}},
      "required": ["domain"]}]},
    "BodyB": {"allOf": [{"$ref": "#/components/schemas/Body"}, {"type": "object", "properties": {"text": {"type": "string"}}}]}
  }}
}`

func inputs(t *testing.T) Inputs {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
	if err != nil {
		t.Fatal(err)
	}
	m := &kind.Model{Source: kind.Source{NetworkVersion: "1", UOSVersion: "2"}, Kinds: []*kind.Kind{{Name: "things", API: "v2", Collection: "things", ItemPath: "things/{id}", IDField: "_id",
		Fields: map[string]*kind.Field{
			"_id":  {Type: "string"},
			"name": {Type: "string", Required: true},
			"mode": {Type: "enum", Enum: []string{"a", "b"}},
			"note": {Type: "string"},
		}}}}
	return Inputs{Spec: doc, Model: m, Excluded: []string{"/c/{id}/actions"}}
}

func add(t *testing.T, fs *contract.Fields, name string, f *contract.Field) {
	t.Helper()
	if err := fs.Add(name, f); err != nil {
		t.Fatal(err)
	}
}

// pkg is a clean package: dns:ARecord (framework, variant A) and dns:Thing
// (engine, v2).
func pkg(t *testing.T) *contract.Package {
	t.Helper()
	m := &contract.Module{Module: "dns", Resources: map[string]*contract.Resource{}, Functions: map[string]*contract.Function{},
		Types: map[string]*contract.Type{"Mode": {Enum: "string", Values: []contract.EnumValue{{Value: "X"}}}}}
	a := &contract.Resource{Getter: "getARecord"}
	add(t, &a.Fields, "domain", &contract.Field{Type: "string", Required: true})
	add(t, &a.Fields, "enabled", &contract.Field{Type: "boolean", Required: true})
	add(t, &a.Fields, "mode", &contract.Field{Type: "Mode"})
	add(t, &a.Fields, "extra", &contract.Field{Type: "integer"})
	add(t, &a.Fields, "type", &contract.Field{Type: "string", Const: "A", Default: "A"})
	m.Resources["ARecord"] = a
	th := &contract.Resource{Getter: "getThing"}
	add(t, &th.Fields, "name", &contract.Field{Type: "string", Required: true})
	add(t, &th.Fields, "mode", &contract.Field{Type: "string"})
	m.Resources["Thing"] = th
	b := &contract.BindingModule{Module: "dns",
		Resources: map[string]*contract.KindBinding{
			"ARecord": {API: "official", Collection: "/c", ItemPath: "/c/{id}",
				Verbs:   []string{contract.VerbCreate, contract.VerbRead, contract.VerbUpdate, contract.VerbDelete},
				Variant: &contract.Variant{Field: "type", Value: "A"}},
			"Thing": {API: "v2", Kind: "things", Collection: "things", ItemPath: "things/{id}", IDField: "_id",
				Fields: map[string]*contract.BindField{
					"name": {Type: "string"},
					"mode": {Type: "enum", Enum: []string{"a"}},
					"note": {Type: "string", Hidden: true},
				}},
		},
		Functions: map[string]*contract.FunctionBinding{
			"getARecord": {Path: "/c/{id}"},
			"listItems":  {Path: "/c"},
		},
	}
	return &contract.Package{Provider: &contract.Provider{Name: "unifi-native", Versions: contract.Versions{Network: "1", UOS: "2"}}, Modules: map[string]*contract.Module{"dns": m},
		Bindings: map[string]*contract.BindingModule{"dns": b}}
}

func hasProposal(r *Report, class, sub string) bool {
	for _, p := range r.Proposals {
		if p.Class == class && strings.Contains(p.Token+" "+p.Detail, sub) {
			return true
		}
	}
	return false
}

// TestConformClean: a package that matches its inputs has no failure, and
// the report proposes what the inputs offer beyond it.
func TestConformClean(t *testing.T) {
	r := Run(pkg(t), inputs(t))
	if len(r.Failures) > 0 {
		t.Fatalf("failures on a clean package: %q", r.Failures)
	}
	for _, c := range []struct{ class, sub string }{
		{ClassEndpoint, "GET /new"},
		{ClassVariant, "type=B"},
		{ClassEnumValue, "value Y"},
		{ClassEnumValue, "value b"},
	} {
		if !hasProposal(r, c.class, c.sub) {
			t.Errorf("no %s proposal naming %q in %+v", c.class, c.sub, r.Proposals)
		}
	}
	if hasProposal(r, ClassEndpoint, "actions") || hasProposal(r, ClassVerb, "actions") {
		t.Error("an excluded path is proposed")
	}
	if err := r.Err(); err != nil {
		t.Error(err)
	}
	if md := string(r.Markdown()); !strings.Contains(md, "## New endpoints (1)") {
		t.Errorf("the report does not count the new endpoint:\n%s", md)
	}
}

// TestConformCatches mutates the clean package once per conformance rule
// and expects a failure naming it (C4: every one blocks the build).
func TestConformCatches(t *testing.T) {
	for _, c := range []struct {
		name, want string
		mutate     func(p *contract.Package)
	}{
		{"list of no page", "dns:listItems: a list reads a collection's pages, but GET /new answers no page", func(p *contract.Package) {
			p.Bindings["dns"].Functions["listItems"].Path = "/new"
		}},
		{"missing path", "the spec has no path /gone", func(p *contract.Package) {
			p.Bindings["dns"].Functions["getARecord"].Path = "/gone"
		}},
		{"missing verb", "does not serve PATCH /c/{id}", func(p *contract.Package) {
			kb := p.Bindings["dns"].Resources["ARecord"]
			kb.Verbs = append(kb.Verbs, contract.VerbPatch)
		}},
		{"missing variant", "the variant type=Z is not in the body's mapping", func(p *contract.Package) {
			p.Bindings["dns"].Resources["ARecord"].Variant.Value = "Z"
		}},
		{"missing field", `the wire body has no field "ttl"`, func(p *contract.Package) {
			add(t, &p.Modules["dns"].Resources["ARecord"].Fields, "ttl", &contract.Field{Type: "integer"})
		}},
		{"renamed field resolves through the name map", `the wire body has no field "domainName"`, func(p *contract.Package) {
			p.Bindings["dns"].PropertyNames = map[string]*contract.PropertyName{"domain": {Wire: "domainName"}}
		}},
		{"incompatible type", "ARecord.domain: integer, the wire is string", func(p *contract.Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").Type = "integer"
		}},
		{"required not covered", `the wire requires "domain"`, func(p *contract.Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").Required = false
		}},
		{"enum value the wire lacks", "enum Mode value Z is not a wire value", func(p *contract.Package) {
			ty := p.Modules["dns"].Types["Mode"]
			ty.Values = append(ty.Values, contract.EnumValue{Value: "Z"})
		}},
		{"another Network version", "versions.network 9 is not the pinned spec's version 1", func(p *contract.Package) {
			p.Provider.Versions.Network = "9"
		}},
		{"another UniFi OS version", "are not the pinned model's", func(p *contract.Package) {
			p.Provider.Versions.UOS = "9"
		}},
		{"model kind missing", `the model has no v2 kind "gone"`, func(p *contract.Package) {
			p.Bindings["dns"].Resources["Thing"].Kind = "gone"
		}},
		{"model path differs", "the item path is things/{thingId}", func(p *contract.Package) {
			p.Bindings["dns"].Resources["Thing"].ItemPath = "things/{thingId}"
		}},
		{"model field missing", `the model has no field "colour"`, func(p *contract.Package) {
			p.Bindings["dns"].Resources["Thing"].Fields["colour"] = &contract.BindField{Type: "string"}
		}},
		{"model type differs", "the wire type is int, the model's is string", func(p *contract.Package) {
			p.Bindings["dns"].Resources["Thing"].Fields["name"].Type = "int"
		}},
		{"model enum value gone", "enum value c is not the model's", func(p *contract.Package) {
			bf := p.Bindings["dns"].Resources["Thing"].Fields["mode"]
			bf.Enum = append(bf.Enum, "c")
		}},
		{"model required not covered", "the model requires it", func(p *contract.Package) {
			p.Modules["dns"].Resources["Thing"].Fields.Get("name").Required = false
		}},
		{"model required not bound", `the model requires "name"`, func(p *contract.Package) {
			delete(p.Bindings["dns"].Resources["Thing"].Fields, "name")
		}},
		{"engine-served wire set not declared a set", `ARecord.tags: the wire list "tags" is uniqueItems, which the contract does not declare a set`, func(p *contract.Package) {
			add(t, &p.Modules["dns"].Resources["ARecord"].Fields, "tags", &contract.Field{Type: "list", Items: &contract.Field{Type: "string"}})
		}},
		{"delete query names no parameter", `the delete query parameter "cascade" is not a parameter of the wire's delete`, func(p *contract.Package) {
			kb := p.Bindings["dns"].Resources["ARecord"]
			kb.DeleteQuery = map[string]string{"force": "false", "cascade": "true"}
		}},
		{"written elsewhere, listed in no page", "GET /new answers no page of rows to find the object in", func(p *contract.Package) {
			kb := p.Bindings["dns"].Resources["ARecord"]
			kb.Collection, kb.Verbs = "/new", []string{contract.VerbRead}
			kb.Write = &contract.WriteBinding{KindBinding: *p.Bindings["dns"].Resources["Thing"], Key: map[string]string{"domain": "name"}}
		}},
		{"delete query value", "the delete query force=maybe is not a value the wire's parameter admits", func(p *contract.Package) {
			kb := p.Bindings["dns"].Resources["ARecord"]
			kb.DeleteQuery = map[string]string{"force": "maybe"}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := pkg(t)
			c.mutate(p)
			r := Run(p, inputs(t))
			for _, f := range r.Failures {
				if strings.Contains(f, c.want) {
					return
				}
			}
			t.Errorf("no failure containing %q in %q", c.want, r.Failures)
		})
	}
}

// TestConformDeleteQuery: an engine-served official collection's DELETE
// carries the wire's query parameters the binding names; one with a default
// it leaves out (the framework sent it) is proposed.
func TestConformDeleteQuery(t *testing.T) {
	p := pkg(t)
	kb := p.Bindings["dns"].Resources["ARecord"]
	r := Run(p, inputs(t))
	if len(r.Failures) > 0 {
		t.Fatalf("failures: %q", r.Failures)
	}
	if !hasProposal(r, ClassField, `query parameter "force" (default false)`) {
		t.Errorf("the left-out force is not proposed: %+v", r.Proposals)
	}
	kb.DeleteQuery = map[string]string{"force": "false"}
	if r := Run(p, inputs(t)); len(r.Failures) > 0 || hasProposal(r, ClassField, "query parameter") {
		t.Errorf("a named force: failures %q, proposals %+v", r.Failures, r.Proposals)
	}
}

// TestPagedReads: a collection read is a GET answering a page of rows; an
// item read, a read with no page and an excluded path are not.
func TestPagedReads(t *testing.T) {
	in := inputs(t)
	if got := PagedReads(in.Spec, in.Excluded); len(got) != 1 || got[0] != "/c" {
		t.Errorf("paged reads: %q", got)
	}
	if got := PagedReads(in.Spec, []string{"/c"}); len(got) != 0 {
		t.Errorf("an excluded paged read: %q", got)
	}
}

// TestConformNeedsBothInputs: no run without the pinned inputs.
func TestConformNeedsBothInputs(t *testing.T) {
	in := inputs(t)
	in.Model = nil
	if r := Run(pkg(t), in); r.Err() == nil {
		t.Error("a run without the model passed")
	}
	in = inputs(t)
	in.Spec = nil
	if r := Run(pkg(t), in); r.Err() == nil {
		t.Error("a run without the spec passed")
	}
}
