package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

// TestResourceWireTranscripts (docs/design/contract-first.md §8 steps 4 and
// 5): every official collection the engine serves (engine.Kind.Replace)
// goes through one lifecycle on the plugin's stack (dispatch → engine)
// against a fake console (fakectl.Objects), and sends the requests (method,
// path, query and body, in order) and answers of its frozen transcript:
//
//	create; refresh; a change made in the UI to every optional input the
//	program does not manage, then an update of a managed input (the PUT
//	keeps the UI's values); a refresh; import by id and (a kind with one)
//	by natural key; the diffs of no change, a change, an input added at its
//	live value, a dropped input, every list reordered; delete; a refresh
//	and a delete of the object now gone.
//
// The transcripts were recorded while the framework that served these kinds
// before the engine still ran as the reference (golden_test.go), and were the
// framework's but for the engine's own rules (contract-first.md §15, §16):
// Delete reads a variant kind's object first and checks its variant; a
// firewall policy updates with the spec's PUT.
//
// The framework crashed refreshing some live values (a nested union's
// discriminator read from the outer object: a broadcast's mDNS proxy or
// multicast filter, every firewall policy). Those inputs (a kind's frozen
// "alone") were left out of the compared lifecycle and checked on the engine
// alone, and still are: the engine runs the lifecycle with the UI setting
// every optional input, its update keeps each of them at the UI's value, and
// no refresh adopts one (unmanaged).
//
// A take-over-only kind (engine.Kind.TakesOverOnly; docs/design/
// device-take-over.md, AC15) goes through its own lifecycle (runTakeOver),
// frozen the same way.
func TestResourceWireTranscripts(t *testing.T) {
	schema, surf := artifact(t, "schema.json"), artifact(t, "surface.json")
	s, err := engine.ParseSurface(surf)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []*engine.Kind
	for _, k := range s.Kinds {
		if k.Replace || k.TakesOverOnly() {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 0 {
		t.Skip("no official collection is engine-served")
	}
	var before map[string]struct {
		Alone       []string `json:"alone"`
		EngineAlone []any    `json:"engineAlone"`
	}
	if b, err := os.ReadFile(filepath.Join(goldenDir, "resources.json")); err == nil {
		if err := json.Unmarshal(b, &before); err != nil {
			t.Fatal(err)
		}
	}
	plugin := func(cfg *pulumirpc.ConfigureRequest) pulumirpc.ResourceProviderServer {
		d, err := NewDispatcher("unifi-native", "0.0.0-test", schema, surf)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	all := func(string) bool { return true }
	frozen := map[string]any{}
	for _, k := range kinds {
		t.Run(k.Token, func(t *testing.T) {
			if k.TakesOverOnly() {
				frozen[k.Token] = map[string]any{"compared": goldenSteps(runTakeOver(t, k, s.Source.NetworkVersion, plugin))}
				return
			}
			prior := before[k.Token]
			alone := map[string]bool{}
			for _, w := range prior.Alone {
				alone[w] = true
			}
			en := runLifecycle(t, k, plugin, func(w string) bool { return !alone[w] })
			entry := map[string]any{"compared": goldenSteps(en)}
			if len(alone) > 0 || prior.EngineAlone != nil {
				enAll := runLifecycle(t, k, plugin, all)
				engineAlone(t, k, enAll, alone)
				entry["alone"] = keysOf(alone)
				entry["engineAlone"] = goldenSteps(enAll)
			}
			frozen[k.Token] = entry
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
// optional inputs uiSet selects.
func runLifecycle(t *testing.T, k *engine.Kind, mk func(*pulumirpc.ConfigureRequest) pulumirpc.ResourceProviderServer,
	uiSet func(string) bool) []step {
	t.Helper()
	var steps []step
	srv := fakectl.NewObjects("transcript-key")
	defer srv.Close()
	coll := strings.ReplaceAll(k.Collection, "{siteId}", transcriptSite)
	srv.AddCollection(coll)
	ctx := context.Background()
	cfg := &pulumirpc.ConfigureRequest{SendsOldInputs: true, SendsOldInputsToDelete: true,
		Variables: map[string]string{"unifi-native:config:apiKey": "transcript-key", "unifi-native:config:apiHost": srv.Host(),
			"unifi-native:config:siteId": transcriptSite, "unifi-native:config:allowInsecure": "true"}}
	rp := mk(cfg)
	if _, err := rp.Configure(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	srv.Requests()
	urn := "urn:pulumi:t::p::" + k.Token + "::res"
	record := func(name string, result any) {
		steps = append(steps, step{name: name, wire: wireLines(t, srv), result: result})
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
	return steps
}

// wireLines is the requests the fake received since the last call, in
// order, as the frozen transcript holds them: method, path, query and body.
func wireLines(t *testing.T, srv *fakectl.Objects) []string {
	t.Helper()
	var lines []string
	for _, r := range srv.Requests() {
		// Not frozen: the version moves with every release.
		if r.UserAgent != controller.UserAgent() {
			t.Errorf("%s %s: User-Agent %q, want %q", r.Method, r.Path, r.UserAgent, controller.UserAgent())
		}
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
	return lines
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
