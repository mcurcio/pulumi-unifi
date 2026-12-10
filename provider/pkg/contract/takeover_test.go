package contract

// The take-over-only lifecycle in the contract and its compile
// (docs/design/device-take-over.md §5), on a synthetic "Gadget": read
// through an official collection, written through a classic one.

import (
	"strings"
	"testing"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
)

// gadgetPackage is mini with a take-over-only Gadget read through an
// official collection (verbs [read]) and written through a classic one.
func gadgetPackage(t *testing.T) *Package {
	t.Helper()
	p := mini(t)
	m := &Module{Module: "device", Resources: map[string]*Resource{}, Functions: map[string]*Function{}, Types: map[string]*Type{}}
	r := &Resource{Description: "A gadget the site has adopted.", SiteScoped: true, Create: engine.CreateTakeOverOnly,
		Delete: engine.DeleteRelease, NaturalKey: []string{"macAddress"}, Getter: "getGadget"}
	for _, f := range []struct {
		n string
		f *Field
	}{
		{"macAddress", &Field{Type: "string", Required: true, ReplaceOnChange: true}},
		{"name", &Field{Type: "string", Required: true}},
		{"state", &Field{Type: "string", Required: true, OutputOnly: true}},
	} {
		if err := r.Fields.Add(f.n, f.f); err != nil {
			t.Fatal(err)
		}
	}
	m.Resources["Gadget"] = r
	p.Modules["device"] = m
	p.Bindings["device"] = &BindingModule{Module: "device", Resources: map[string]*KindBinding{"Gadget": {
		API: "official", Collection: "/s/{siteId}/gadgets", ItemPath: "/s/{siteId}/gadgets/{gadgetId}", Verbs: []string{VerbRead},
		Write: &WriteBinding{KindBinding: KindBinding{API: "classic", Kind: "Gadget", Collection: "rest/gadget", ListPath: "stat/gadget",
			ItemPath: "rest/gadget/{id}", ListGet: true, IDField: "_id", Envelope: "meta-data", VersionPolicy: engine.VersionExact,
			Fields: map[string]*BindField{"name": {Type: "string", ModelPattern: true}}},
			Key: map[string]string{"macAddress": "mac"}},
	}}}
	return p
}

func gadgetModel() *kind.Model {
	return &kind.Model{Kinds: []*kind.Kind{{Name: "Gadget", API: "classic", Collection: "rest/gadget", ItemPath: "rest/gadget/{id}",
		Fields: map[string]*kind.Field{"name": {Type: kind.TypeString, Pattern: ".{0,128}"}}}}}
}

// AC11. A resource with create: takeOverOnly and delete: release whose
// official binding has verbs [read] and a write: compiles to an engine.Kind
// with Create CreateTakeOverOnly, Delete DeleteRelease, Replace false, the
// official read paths, the contract's fields (macAddress and name inputs,
// every other field output-only), and a Writer of the write binding's api,
// paths, idField, envelope and versionPolicy, whose NaturalKey is the
// write's key in the resource's naturalKey order and whose Fields are the
// write's fields only (name -> name). The kind's VersionPolicy is the
// writer's (exact). Probe P6: compile the read-only official binding
// without its Writer -> this test fails.
func TestCompileTakeOverOnlyKind(t *testing.T) {
	s, err := gadgetPackage(t).Surface(gadgetModel())
	if err != nil {
		t.Fatal(err)
	}
	k := s.Find("unifi-native:device:Gadget")
	if k == nil {
		t.Fatalf("no Gadget kind in %v", s.Tokens())
	}
	if !k.TakesOverOnly() || !k.Releases() || k.Replace || k.API != engine.APIOfficial || k.VersionPolicy != engine.VersionExact {
		t.Errorf("kind: create %q delete %q replace %v api %q version %q", k.Create, k.Delete, k.Replace, k.API, k.VersionPolicy)
	}
	if k.Collection != "/s/{siteId}/gadgets" || k.ItemPath != "/s/{siteId}/gadgets/{gadgetId}" || !k.ItemGet || !k.ListGet || k.IDField != "id" {
		t.Errorf("read paths: %+v", k)
	}
	if len(k.NaturalKey) != 1 || k.NaturalKey[0] != "macAddress" {
		t.Errorf("natural key %v", k.NaturalKey)
	}
	for w, want := range map[string]bool{"macAddress": false, "name": false, "state": true} {
		if f := k.Fields[w]; f == nil || f.OutputOnly != want {
			t.Errorf("field %s: %+v; want outputOnly %v", w, f, want)
		}
	}
	w := k.Writer
	if w == nil {
		t.Fatal("no writer")
	}
	if w.API != engine.APIClassic || w.Kind != "Gadget" || w.Collection != "rest/gadget" || w.ListPath != "stat/gadget" ||
		w.ItemPath != "rest/gadget/{id}" || !w.ListGet || w.IDField != "_id" || w.Envelope != "meta-data" ||
		w.VersionPolicy != engine.VersionExact || w.Token != "" || w.Getter != "" {
		t.Errorf("writer: %+v", w)
	}
	if len(w.NaturalKey) != 1 || w.NaturalKey[0] != "mac" {
		t.Errorf("writer natural key %v, want [mac]", w.NaturalKey)
	}
	if len(w.Fields) != 1 || w.Fields["name"] == nil || w.Fields["name"].Property != "name" || w.Fields["name"].Pattern != ".{0,128}" {
		t.Errorf("writer fields %+v; want name alone, with the model's pattern", w.Fields)
	}
	raw, err := MarshalSurface(s)
	if err != nil {
		t.Fatal(err)
	}
	back, err := engine.ParseSurface(raw)
	if err != nil {
		t.Fatalf("the compiled surface does not parse: %v", err)
	}
	if bk := back.Find("unifi-native:device:Gadget"); bk == nil || bk.Writer == nil || bk.Writer.Fields["name"].Wire != "name" {
		t.Errorf("the surface round-trip lost the writer: %+v", bk)
	}
}

// AC12. The compile refuses, each with its own message: takeOverOnly with
// no naturalKey; a write: on a binding whose verbs include a write (create,
// update, patch or delete); verbs [read] with no write:; a write: whose key
// lacks a naturalKey property; a write: field that is not a contract input
// of the resource; a write: nested in a write:; delete: release without
// takeOverOnly on a collection (a kind the provider makes is deleted).
func TestCompileTakeOverOnlyRefusals(t *testing.T) {
	for _, c := range []struct {
		name, want string
		mutate     func(r *Resource, kb *KindBinding)
	}{
		{"no natural key", "needs a naturalKey", func(r *Resource, _ *KindBinding) { r.NaturalKey = nil }},
		{"write with write verbs", "a write: on a binding whose verbs write", func(_ *Resource, kb *KindBinding) {
			kb.Verbs = []string{VerbRead, VerbUpdate}
		}},
		{"read only without write", "verbs [read] with no write:", func(_ *Resource, kb *KindBinding) { kb.Write = nil }},
		{"key misses a natural key", "key has no wire path for the naturalKey property macAddress", func(_ *Resource, kb *KindBinding) {
			kb.Write.Key = map[string]string{"serial": "serial"}
		}},
		{"write field not an input", "write: field state is not an input", func(_ *Resource, kb *KindBinding) {
			kb.Write.Fields["state"] = &BindField{Type: "string"}
		}},
		{"nested write", "write: holds a write:", func(_ *Resource, kb *KindBinding) {
			kb.Write.Write = &WriteBinding{KindBinding: KindBinding{API: "v2"}, Key: map[string]string{"macAddress": "mac"}}
		}},
		{"release of a kind the provider makes", "delete: release without create: takeOverOnly", func(r *Resource, kb *KindBinding) {
			r.Create, kb.Write = "", nil
			kb.Verbs = []string{VerbCreate, VerbRead, VerbUpdate, VerbDelete}
		}},
		{"unknown create", `create "adopt"`, func(r *Resource, _ *KindBinding) { r.Create = "adopt" }},
		{"unknown delete", `delete "keep"`, func(r *Resource, _ *KindBinding) { r.Delete = "keep" }},
		{"write without takeOverOnly", "a write: needs create: takeOverOnly", func(r *Resource, _ *KindBinding) {
			r.Create, r.Delete = "", ""
		}},
		{"takeOverOnly without write", "create: takeOverOnly on a kind with no write:", func(_ *Resource, kb *KindBinding) {
			kb.Write = nil
			kb.Verbs = []string{VerbCreate, VerbRead, VerbUpdate, VerbDelete}
		}},
		{"key names no natural key", "write: key names serial, which is not a naturalKey property", func(_ *Resource, kb *KindBinding) {
			kb.Write.Key["serial"] = "serial"
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := gadgetPackage(t)
			c.mutate(p.Modules["device"].Resources["Gadget"], p.Bindings["device"].Resources["Gadget"])
			_, err := p.Surface(nil)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("compile: %v; want %q", err, c.want)
			}
		})
	}
	// A model kind takes none of it.
	p := mini(t)
	p.Bindings["dns"].Resources["ARecord"] = &KindBinding{API: "v2", Kind: "things", Collection: "things", ItemPath: "things/{id}", IDField: "_id"}
	p.Modules["dns"].Resources["ARecord"].Delete = engine.DeleteRelease
	if _, err := p.Surface(nil); err == nil || !strings.Contains(err.Error(), "are for an official collection whose verbs are only read") {
		t.Errorf("a model kind with delete: release: %v", err)
	}
}

// AC13. contract.Delta classifies adding create: takeOverOnly or delete:
// release to an existing resource as breaking, and a new resource that has
// them as additive.
func TestDeltaTakeOverLifecycle(t *testing.T) {
	for _, mutate := range []func(r *Resource){
		func(r *Resource) { r.Create = engine.CreateTakeOverOnly },
		func(r *Resource) { r.Delete = engine.DeleteRelease },
	} {
		base, head := deltaMini(t), deltaMini(t)
		mutate(head.Modules["dns"].Resources["ARecord"])
		if findChange(Delta(base, head), Breaking, "unifi-native:dns:ARecord", "lifecycle changed") == nil {
			t.Errorf("an existing resource's lifecycle changed: %v; want breaking", Delta(base, head))
		}
	}
	base, head := mini(t), gadgetPackage(t)
	cs := Delta(base, head)
	if findChange(cs, Additive, "unifi-native:device:Gadget", "new resource") == nil {
		t.Errorf("a new take-over-only resource: %v; want additive", cs)
	}
	for _, c := range cs {
		if c.Class == Breaking {
			t.Errorf("a new take-over-only resource made a breaking change: %v", c)
		}
	}
}
