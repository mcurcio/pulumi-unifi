package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/provider"
)

// TestResourceWireTranscripts (docs/design/contract-first.md §8 step 4): every
// official collection the engine serves (engine.Kind.Replace) goes through
// one lifecycle on the framework as it served the kind before the step (the
// reference: metadata.json with the kind's CRUD entry given back) and on the
// plugin's stack (dispatch → engine), each against its own fake console
// (fakectl.Objects), and the two send the same requests (method, path,
// query and body, in order) and answer the same:
//
//	create; refresh; a change made in the UI to every optional input the
//	program does not manage, then an update of a managed input (the PUT
//	keeps the UI's values); a refresh; import by id and (a kind with one)
//	by natural key; the diffs of no change, a change, an input added at its
//	live value, a dropped input, every list reordered; delete; a refresh
//	and a delete of the object now gone.
//
// One difference is the engine's own rule, the same for every kind with a
// variant: Delete reads the object first and checks its variant (an object
// whose discriminator changed outside Pulumi is never deleted through another
// variant's token), so the engine's delete is the framework's preceded by the
// item's GET (without the DELETE's query), and a delete of a gone object is
// that GET alone (404: gone, no DELETE).
//
// The framework crashes refreshing some live values: it reads a nested union's
// discriminator from the outer object (FilterReadOnlyProperties), so a
// broadcast whose mDNS proxy or multicast filter is set (discriminators mode
// and action, which the broadcast does not have) panics its Read. Each
// optional input the UI may set is first tried alone on the framework; one it
// crashes on is left out of the compared lifecycles and checked on the engine
// alone: the engine runs the lifecycle with the UI setting every optional
// input, its update keeps each crashing input's UI value, and no refresh
// adopts it (unmanaged). A firewall policy's own required unions (action,
// ipProtocolScope) crash every framework refresh: its transcripts compare
// create alone, and the engine's whole lifecycle is checked alone.
//
// A firewall policy's update is the spec's PUT on both: the framework as it
// served the kind preferred its PATCH, whose body takes loggingEnabled only
// (so every other change was a replace); the reference here is its PUT
// path, as the engine's.
func TestResourceWireTranscripts(t *testing.T) {
	schema, doc, meta, surf := artifact(t, "schema.json"), artifact(t, "openapi_generated.yml"),
		artifact(t, "metadata.json"), artifact(t, "surface.json")
	s, err := engine.ParseSurface(surf)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []*engine.Kind
	for _, k := range s.Kinds {
		if k.Replace {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 0 {
		t.Skip("no official collection is engine-served")
	}
	var md map[string]any
	if err := json.Unmarshal(meta, &md); err != nil {
		t.Fatal(err)
	}
	crud := md["crudMap"].(map[string]any)
	for _, fn := range s.Functions {
		crud[fn.Token] = map[string]any{"r": fn.Path}
	}
	for _, k := range kinds {
		if crud[k.Token] != nil {
			t.Errorf("%s is in the framework's CRUD map and in the surface", k.Token)
		}
		crud[k.Token] = map[string]any{"c": k.Collection, "r": k.ItemPath, "p": k.ItemPath, "d": k.ItemPath}
	}
	refMeta, err := json.Marshal(md)
	if err != nil {
		t.Fatal(err)
	}
	frozen := map[string]any{}
	for _, k := range kinds {
		t.Run(k.Token, func(t *testing.T) {
			framework := func(cfg *pulumirpc.ConfigureRequest) pulumirpc.ResourceProviderServer {
				p, err := provider.New("unifi", "0.0.0-test", schema, doc, refMeta)
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
			plugin := func(cfg *pulumirpc.ConfigureRequest) pulumirpc.ResourceProviderServer {
				p, err := provider.New("unifi", "0.0.0-test", schema, doc, meta)
				if err != nil {
					t.Fatal(err)
				}
				d, err := NewDispatcher(p, "unifi", schema, surf)
				if err != nil {
					t.Fatal(err)
				}
				return d
			}
			none, all := func(string) bool { return false }, func(string) bool { return true }
			// The framework may crash on the kind's own inputs (a firewall
			// policy's action and ipProtocolScope): then the steps it
			// completed are compared and the engine's lifecycle is checked
			// alone. Otherwise each optional input the UI may set is tried
			// alone, and one the framework crashes on is checked alone.
			_, baseCrash := tryLifecycle(t, k, framework, none)
			alone := map[string]bool{}
			compared := none
			if baseCrash == nil {
				for _, w := range uiFields(k, sampleInputs(k)) {
					if _, crashed := tryLifecycle(t, k, framework, only(w)); crashed != nil {
						t.Logf("the framework crashes refreshing %s: %v", w, crashed)
						alone[w] = true
					}
				}
				compared = func(w string) bool { return !alone[w] }
			} else {
				for _, w := range uiFields(k, sampleInputs(k)) {
					alone[w] = true
				}
			}
			fw, fwCrash := tryLifecycle(t, k, framework, compared)
			en := runLifecycle(t, k, plugin, compared)
			if fwCrash != nil {
				if len(fw) >= len(en) {
					t.Fatalf("the framework crashed after the engine's last step: %v", fwCrash)
				}
				t.Logf("the framework crashes at its %s step (%v): the engine's lifecycle from there is checked alone", en[len(fw)].name, fwCrash)
			}
			entry := map[string]any{"compared": goldenSteps(en)}
			if len(alone) > 0 || fwCrash != nil {
				enAll := runLifecycle(t, k, plugin, all)
				engineAlone(t, k, enAll, alone)
				entry["alone"] = keysOf(alone)
				entry["engineAlone"] = goldenSteps(enAll)
			}
			frozen[k.Token] = entry
			for i, st := range fw {
				if i >= len(en) {
					t.Fatalf("the engine stopped after %d steps", len(en))
				}
				want := st.wire
				t.Logf("%s: %q -> %v", st.name, st.wire, st.result)
				if strings.HasPrefix(st.name, "delete") && len(want) > 0 && k.Variant != nil {
					get := "GET " + strings.Fields(strings.TrimPrefix(want[0], "DELETE "))[0]
					if st.name == "delete gone" {
						want = []string{get}
					} else {
						want = append([]string{get}, want...)
					}
				}
				if !reflect.DeepEqual(en[i].wire, want) {
					t.Errorf("%s: wire transcript\n engine    %q\n framework %q", st.name, en[i].wire, want)
				}
				if !reflect.DeepEqual(en[i].result, st.result) {
					t.Errorf("%s: engine answers %v\n framework answers %v", st.name, en[i].result, st.result)
				}
			}
		})
	}
	checkGolden(t, "resources.json", frozen)
}

// goldenSteps is a lifecycle as the frozen transcript holds it.
func goldenSteps(steps []step) []any {
	out := []any{}
	for _, st := range steps {
		out = append(out, map[string]any{"step": st.name, "wire": st.wire, "result": st.result})
	}
	return out
}

type step struct {
	name   string
	wire   []string
	result any
}

// uiFields are the optional inputs the UI may set: every one the program's
// inputs do not hold. Sorted.
func uiFields(k *engine.Kind, inputs resource.PropertyMap) []string {
	var out []string
	for _, w := range sortedFieldKeys(k) {
		f := k.Fields[w]
		if !f.Required && f.Const == "" && !f.ReadOnly && !f.OutputOnly && inputs[resource.PropertyKey(f.Property)].IsNull() {
			out = append(out, w)
		}
	}
	return out
}

func only(w string) func(string) bool { return func(o string) bool { return o == w } }

// tryLifecycle is runLifecycle that recovers a panic of the server under
// test (the framework's), returning it with the steps completed before it.
func tryLifecycle(t *testing.T, k *engine.Kind, mk func(*pulumirpc.ConfigureRequest) pulumirpc.ResourceProviderServer,
	ui func(string) bool) (steps []step, crashed any) {
	t.Helper()
	defer func() { crashed = recover() }()
	lifecycle(t, k, mk, ui, &steps)
	return steps, nil
}

// engineAlone checks the engine's lifecycle on the inputs the framework
// crashes on: its update's PUT keeps each one at the UI's value, and no
// refresh adopts one.
func engineAlone(t *testing.T, k *engine.Kind, steps []step, crashes map[string]bool) {
	t.Helper()
	for _, st := range steps {
		switch st.name {
		case "update":
			if len(st.wire) != 2 || !strings.HasPrefix(st.wire[1], "PUT ") {
				t.Fatalf("engine alone: the update is %q, not a GET and a PUT", st.wire)
			}
			parts := strings.SplitN(st.wire[1], " ", 3)
			var body map[string]any
			if len(parts) < 3 || json.Unmarshal([]byte(parts[2]), &body) != nil {
				t.Fatalf("engine alone: the update's PUT %q has no body", st.wire[1])
			}
			for _, w := range keysOf(crashes) {
				if want := sampleWire(k.Fields[w], 7, "ui"); !reflect.DeepEqual(engine.Normalize(body[w]), engine.Normalize(want)) {
					t.Errorf("engine alone: the update's PUT has %s = %v, not the UI's %v", w, body[w], want)
				}
			}
		case "refresh after update":
			ins := st.result.([]any)[1].(map[string]any)
			for _, w := range keysOf(crashes) {
				if p := k.Fields[w].Property; ins[p] != nil {
					t.Errorf("engine alone: the refresh adopted the unmanaged %s", p)
				}
			}
		}
	}
}

// runLifecycle runs the lifecycle on the server mk builds, against a fresh
// fake, and records each step's requests and answer. The UI sets the
// optional inputs ui selects.
func runLifecycle(t *testing.T, k *engine.Kind, mk func(*pulumirpc.ConfigureRequest) pulumirpc.ResourceProviderServer,
	uiSet func(string) bool) []step {
	t.Helper()
	var steps []step
	lifecycle(t, k, mk, uiSet, &steps)
	return steps
}

// lifecycle is runLifecycle's body, recording into steps as it goes.
func lifecycle(t *testing.T, k *engine.Kind, mk func(*pulumirpc.ConfigureRequest) pulumirpc.ResourceProviderServer,
	uiSet func(string) bool, steps *[]step) {
	t.Helper()
	srv := fakectl.NewObjects("transcript-key")
	defer srv.Close()
	coll := strings.ReplaceAll(k.Collection, "{siteId}", transcriptSite)
	srv.AddCollection(coll)
	ctx := context.Background()
	cfg := &pulumirpc.ConfigureRequest{SendsOldInputs: true, SendsOldInputsToDelete: true,
		Variables: map[string]string{"unifi:config:apiKey": "transcript-key", "unifi:config:apiHost": srv.Host(),
			"unifi:config:siteId": transcriptSite, "unifi:config:allowInsecure": "true"}}
	rp := mk(cfg)
	if _, err := rp.Configure(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	srv.Requests()
	urn := "urn:pulumi:t::p::" + k.Token + "::res"
	record := func(name string, result any) {
		var lines []string
		for _, r := range srv.Requests() {
			q, _ := url.ParseQuery(r.Query)
			b := ""
			if r.Body != nil {
				raw, _ := json.Marshal(r.Body)
				b = string(raw)
			}
			line := r.Method + " " + r.Path
			for _, part := range []string{q.Encode(), b} {
				if part != "" {
					line += " " + part
				}
			}
			lines = append(lines, line)
		}
		*steps = append(*steps, step{name: name, wire: lines, result: result})
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	inputs := sampleInputs(k)
	in := pstruct(t, inputs)
	ck, err := rp.Check(ctx, &pulumirpc.CheckRequest{Urn: urn, News: in})
	must(err)
	record("check", failures(ck))
	cr, err := rp.Create(ctx, &pulumirpc.CreateRequest{Urn: urn, Properties: in})
	must(err)
	id := cr.GetId()
	record("create", id)

	rd, err := rp.Read(ctx, &pulumirpc.ReadRequest{Id: id, Urn: urn, Inputs: in, Properties: cr.GetProperties()})
	must(err)
	record("refresh", []any{rd.GetId(), mappable(t, rd.GetInputs())})

	// The UI sets every optional input the program does not manage.
	ui := map[string]any{}
	for _, w := range uiFields(k, inputs) {
		if uiSet(w) {
			ui[w] = sampleWire(k.Fields[w], 7, "ui")
		}
	}
	srv.Set(coll, id, ui)
	record("ui change", nil)

	news := changed(k, inputs)
	up, err := rp.Update(ctx, &pulumirpc.UpdateRequest{Id: id, Urn: urn, Olds: rd.GetProperties(), OldInputs: rd.GetInputs(),
		News: pstruct(t, news)})
	must(err)
	record("update", declared(t, k, up.GetProperties()))

	rd2, err := rp.Read(ctx, &pulumirpc.ReadRequest{Id: id, Urn: urn, Inputs: pstruct(t, news), Properties: up.GetProperties()})
	must(err)
	record("refresh after update", []any{rd2.GetId(), mappable(t, rd2.GetInputs())})

	im, err := rp.Read(ctx, &pulumirpc.ReadRequest{Id: id, Urn: urn})
	must(err)
	record("import by id", []any{im.GetId(), mappable(t, im.GetInputs())})
	if len(k.NaturalKey) == 1 {
		key := fmt.Sprint(engine.Normalize(news[resource.PropertyKey(k.Fields[k.NaturalKey[0]].Property)].Mappable()))
		imk, err := rp.Read(ctx, &pulumirpc.ReadRequest{Id: key, Urn: urn})
		must(err)
		record("import by key", []any{imk.GetId(), mappable(t, imk.GetInputs())})
	}

	diff := func(name string, olds, news resource.PropertyMap) {
		t.Helper()
		resp, err := rp.Diff(ctx, &pulumirpc.DiffRequest{Id: id, Urn: urn, Olds: rd2.GetProperties(),
			OldInputs: pstruct(t, olds), News: pstruct(t, news)})
		must(err)
		// nil and empty are one answer on the wire.
		keys := append([]string(nil), resp.GetDiffs()...)
		record(name, []any{resp.GetChanges().String(), keys, append([]string(nil), resp.GetReplaces()...)})
	}
	diff("diff none", news, news)
	diff("diff change", inputs, news)
	withUI := resource.PropertyMap{}
	for key, v := range news {
		withUI[key] = v
	}
	for _, w := range sortedFieldKeys(k) {
		if v, ok := ui[w]; ok {
			withUI[resource.PropertyKey(k.Fields[w].Property)] = engine.FromWire(k, map[string]any{w: v}, nil)[resource.PropertyKey(k.Fields[w].Property)]
		}
	}
	diff("diff add at live value", news, withUI)
	diff("diff dropped", withUI, news)
	// The console answers a list in an order of its own: a set's is no
	// change, any other list's is.
	reordered := resource.PropertyMap{}
	for key, v := range news {
		if v.IsArray() && len(v.ArrayValue()) > 1 {
			a := append([]resource.PropertyValue(nil), v.ArrayValue()...)
			for i, j := 0, len(a)-1; i < j; i, j = i+1, j-1 {
				a[i], a[j] = a[j], a[i]
			}
			v = resource.NewArrayProperty(a)
		}
		reordered[key] = v
	}
	diff("diff reordered", reordered, news)

	_, err = rp.Delete(ctx, &pulumirpc.DeleteRequest{Id: id, Urn: urn, Properties: up.GetProperties(), OldInputs: pstruct(t, news)})
	must(err)
	record("delete", nil)
	gone, err := rp.Read(ctx, &pulumirpc.ReadRequest{Id: id, Urn: urn, Inputs: pstruct(t, news), Properties: up.GetProperties()})
	must(err)
	record("refresh gone", gone.GetId())
	_, err = rp.Delete(ctx, &pulumirpc.DeleteRequest{Id: id, Urn: urn, Properties: up.GetProperties(), OldInputs: pstruct(t, news)})
	must(err)
	record("delete gone", nil)
}

// sampleInputs are the program's inputs: every required input and the
// constant (the variant), sampled.
func sampleInputs(k *engine.Kind) resource.PropertyMap {
	wire := map[string]any{}
	for _, w := range sortedFieldKeys(k) {
		f := k.Fields[w]
		switch {
		case f.Const != "":
			wire[w] = f.Const
		case f.Required && !f.ReadOnly && !f.OutputOnly:
			wire[w] = sampleWire(f, 0, w)
		}
	}
	return engine.FromWire(k, wire, nil)
}

// changed is in with its first required scalar input changed.
func changed(k *engine.Kind, in resource.PropertyMap) resource.PropertyMap {
	out := resource.PropertyMap{}
	for key, v := range in {
		out[key] = v
	}
	for _, w := range sortedFieldKeys(k) {
		f := k.Fields[w]
		if !f.Required || f.ReadOnly || f.Const != "" {
			continue
		}
		key := resource.PropertyKey(f.Property)
		switch f.Type {
		case "string":
			out[key] = resource.NewStringProperty(in[key].StringValue() + "-changed")
		case "int", "number":
			out[key] = resource.NewNumberProperty(in[key].NumberValue() + 1)
		case "bool":
			out[key] = resource.NewBoolProperty(!in[key].BoolValue())
		case "enum":
			if len(f.Enum) < 2 {
				continue
			}
			next := f.Enum[0]
			if in[key].StringValue() == next {
				next = f.Enum[1]
			}
			out[key] = resource.NewStringProperty(next)
		default:
			continue
		}
		return out
	}
	return out
}

// sampleWire is a wire value of a field: unions take their first variant
// (by its discriminator), lists hold two items.
func sampleWire(f *engine.Field, n int, id string) any {
	switch f.Type {
	case "object":
		// The required subfields; an object with none holds its first
		// settable one (a declared {} manages no path, so it would test
		// nothing).
		o := map[string]any{}
		for _, w := range keysOf(f.Fields) {
			if sf := f.Fields[w]; sf.Required {
				o[w] = sampleWire(sf, n, id+"."+w)
			}
		}
		for _, w := range keysOf(f.Fields) {
			if sf := f.Fields[w]; len(o) == 0 && !sf.ReadOnly && !sf.OutputOnly {
				o[w] = sampleWire(sf, n, id+"."+w)
			}
		}
		return o
	case engine.TypeUnion:
		v := keysOf(f.Variants)[0]
		o := sampleWire(f.Variants[v], n, id).(map[string]any)
		o[f.Discriminator] = v
		return o
	case "array":
		return []any{sampleWire(f.Items, n, id+".0"), sampleWire(f.Items, n+1, id+".1")}
	case "int":
		return float64(n + 1)
	case "number":
		return float64(n) + 0.5
	case "bool":
		return n%2 == 0
	case "any":
		return map[string]any{"free": id}
	case "enum":
		return f.Enum[n%len(f.Enum)]
	default:
		return "v-" + id
	}
}

func sortedFieldKeys(k *engine.Kind) []string { return keysOf(k.Fields) }

func pstruct(t *testing.T, pm resource.PropertyMap) *structpb.Struct {
	t.Helper()
	s, err := plugin.MarshalProperties(pm, marshalOpts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mappable(t *testing.T, s *structpb.Struct) map[string]any {
	t.Helper()
	pm, err := plugin.UnmarshalProperties(s, plugin.MarshalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return pm.Mappable()
}

// declared is the outputs on the fields the kind declares (the framework
// also answered the undeclared ones the console sent).
func declared(t *testing.T, k *engine.Kind, s *structpb.Struct) map[string]any {
	t.Helper()
	all := mappable(t, s)
	out := map[string]any{}
	for _, f := range k.Fields {
		if v, ok := all[f.Property]; ok {
			out[f.Property] = v
		}
	}
	return out
}

func failures(ck *pulumirpc.CheckResponse) []string {
	var out []string
	for _, f := range ck.GetFailures() {
		out = append(out, f.GetProperty()+": "+f.GetReason())
	}
	return out
}
