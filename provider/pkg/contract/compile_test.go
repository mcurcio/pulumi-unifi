package contract

import (
	"strings"
	"testing"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
)

// TestSurfaceCompilesFunctions (contract-first.md §5.1): an engine-bound read
// compiles into the surface with its path, its site scope, a getter's
// variant and natural key, and a result shape typed by the contract (wire
// names through the name map, secrets, unions by discriminator).
func TestSurfaceCompilesFunctions(t *testing.T) {
	p := mini(t)
	m, b := p.Modules["dns"], p.Bindings["dns"]
	m.Resources["ARecord"].Fields.Get("domain").Required = true
	_ = m.Resources["ARecord"].Fields.Add("name", &Field{Type: "string", Required: true})
	res := m.Types["ARecordResult"]
	_ = res.Fields.Add("type", &Field{Type: "string", Const: "A_RECORD"})
	_ = res.Fields.Add("ttlSeconds", &Field{Type: "integer"})
	_ = res.Fields.Add("key", &Field{Type: "string", Secret: true})
	m.Functions["getARecord"].SiteScoped = true
	b.Functions["getARecord"] = &FunctionBinding{API: "official", Path: "/s/{siteId}/c/{policyId}"}
	b.PropertyNames = map[string]*PropertyName{"ttlSeconds": {Wire: "ttl"}}
	m.Types["MxRecordResult"] = &Type{}
	_ = m.Types["MxRecordResult"].Fields.Add("type", &Field{Type: "string", Const: "MX_RECORD"})
	m.Types["RecordPage"] = &Type{}
	_ = m.Types["RecordPage"].Fields.Add("items", &Field{Type: "list", Required: true, Items: &Field{OneOf: []string{"ARecordResult", "MxRecordResult"}, Discriminator: "type"}})
	m.Functions["listRecords"] = &Function{Description: "Lists the records.", SiteScoped: true, Returns: "RecordPage"}
	b.Functions["listRecords"] = &FunctionBinding{API: "official", Path: "/s/{siteId}/c"}

	s, err := p.Surface(nil)
	if err != nil {
		t.Fatal(err)
	}
	get, list := s.FindFunction("unifi-native:dns:getARecord"), s.FindFunction("unifi-native:dns:listRecords")
	if get == nil || list == nil || len(s.Functions) != 2 {
		t.Fatalf("functions: %+v", s.Functions)
	}
	if get.List || !get.SiteScoped || get.Path != "/s/{siteId}/c/{policyId}" || get.Variant == nil || get.Variant.Value != "A_RECORD" {
		t.Errorf("getter: %+v", get)
	}
	if len(get.NaturalKey) != 1 || get.NaturalKey[0] != "name" || get.ListPath != "/c" {
		t.Errorf("getter key: %v %q", get.NaturalKey, get.ListPath)
	}
	if f := get.Result.Fields["ttl"]; f == nil || f.Property != "ttlSeconds" || f.Type != "int" {
		t.Errorf("a renamed field: %+v", get.Result.Fields)
	}
	if f := get.Result.Fields["key"]; f == nil || !f.Secret {
		t.Errorf("a secret field: %+v", f)
	}
	items := list.Result.Fields["items"].Items
	if !list.List || items.Type != engine.TypeUnion || items.Discriminator != "type" || len(items.Variants) != 2 ||
		items.Variants["MX_RECORD"].Fields["type"] == nil {
		t.Errorf("list: %+v %+v", list, items)
	}
	raw, err := MarshalSurface(s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ParseSurface(raw); err != nil {
		t.Errorf("the compiled surface parses: %v", err)
	}
	if len(list.Result.Fields) != 1 || list.Items() == nil || list.Items().Wire != "items" {
		t.Errorf("a list's result is its items alone: %+v", list.Result.Fields)
	}
	// A list returns its items: a page envelope, or items under another
	// name, does not compile.
	_ = m.Types["RecordPage"].Fields.Add("totalCount", &Field{Type: "integer", Required: true})
	if _, err := p.Surface(nil); err == nil || !strings.Contains(err.Error(), "a list returns its items") {
		t.Errorf("a page envelope compiled: %v", err)
	}
}

// TestModelPatterns: a binding field marked modelPattern takes its value
// check from the model at generate (no pattern is committed), a model that
// states none stops the compile, and no model leaves the field unchecked.
func TestModelPatterns(t *testing.T) {
	p := load(t)
	kb := p.Bindings["qos"].Resources["BandwidthProfile"]
	if kb == nil || !kb.Fields["name"].ModelPattern {
		t.Fatal("qos:BandwidthProfile.name is not marked modelPattern")
	}
	wire := map[string]string{}
	for prop, bf := range kb.Fields {
		if bf.ModelPattern {
			wire[wireOf(bf, prop)] = "p-" + prop
		}
	}
	fields := map[string]*kind.Field{}
	for w, pat := range wire {
		fields[w] = &kind.Field{Type: "string", Pattern: pat}
	}
	m := &kind.Model{Kinds: []*kind.Kind{{API: kb.API, Name: kb.Kind, Fields: fields}}}
	// Every other modelPattern field (a writer's, device:Device's) has one.
	for _, mn := range sortedKeys(p.Bindings) {
		for _, rn := range sortedKeys(p.Bindings[mn].Resources) {
			ob := p.Bindings[mn].Resources[rn]
			if ob.Write != nil {
				ob = &ob.Write.KindBinding
			}
			if ob == kb {
				continue
			}
			mk := &kind.Kind{API: ob.API, Name: ob.Kind, Fields: map[string]*kind.Field{}}
			for prop, bf := range ob.Fields {
				if bf.ModelPattern {
					mk.Fields[wireOf(bf, prop)] = &kind.Field{Type: "string", Pattern: "other"}
				}
			}
			m.Kinds = append(m.Kinds, mk)
		}
	}
	s, err := p.Surface(m)
	if err != nil {
		t.Fatal(err)
	}
	k := s.Find("unifi-native:qos:BandwidthProfile")
	for w, pat := range wire {
		if got := k.Fields[w].Pattern; got != pat {
			t.Errorf("%s: pattern %q, want the model's %q", w, got, pat)
		}
	}
	if s, err = p.Surface(nil); err != nil || s.Find("unifi-native:qos:BandwidthProfile").Fields["name"].Pattern != "" {
		t.Errorf("no model: %v", err)
	}
	fields["name"] = &kind.Field{Type: "string"}
	if _, err := p.Surface(m); err == nil || !strings.Contains(err.Error(), "no pattern") {
		t.Errorf("a model with no pattern for a modelPattern field: %v", err)
	}
}
