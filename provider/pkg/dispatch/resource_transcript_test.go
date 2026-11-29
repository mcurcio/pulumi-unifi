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
//	live value, a dropped input; delete; a refresh and a delete of the
//	object now gone.
//
// One difference is the engine's own rule, the same for every kind with a
// variant: Delete reads the object first and checks its variant (an object
// whose discriminator changed outside Pulumi is never deleted through another
// variant's token), so the engine's delete is the framework's preceded by the
// item's GET, and a delete of a gone object is that GET alone (404: gone, no
// DELETE).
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
	for _, k := range kinds {
		t.Run(k.Token, func(t *testing.T) {
			fw := runLifecycle(t, k, func(cfg *pulumirpc.ConfigureRequest) pulumirpc.ResourceProviderServer {
				p, err := provider.New("unifi", "0.0.0-test", schema, doc, refMeta)
				if err != nil {
					t.Fatal(err)
				}
				return p
			})
			en := runLifecycle(t, k, func(cfg *pulumirpc.ConfigureRequest) pulumirpc.ResourceProviderServer {
				p, err := provider.New("unifi", "0.0.0-test", schema, doc, meta)
				if err != nil {
					t.Fatal(err)
				}
				d, err := NewDispatcher(p, "unifi", schema, surf)
				if err != nil {
					t.Fatal(err)
				}
				return d
			})
			for i, st := range fw {
				if i >= len(en) {
					t.Fatalf("the engine stopped after %d steps", len(en))
				}
				want := st.wire
				t.Logf("%s: %q -> %v", st.name, st.wire, st.result)
				if strings.HasPrefix(st.name, "delete") && len(want) > 0 {
					get := "GET " + strings.TrimPrefix(want[0], "DELETE ")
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
}

type step struct {
	name   string
	wire   []string
	result any
}

// runLifecycle runs the lifecycle on the server mk builds, against a fresh
// fake, and records each step's requests and answer.
func runLifecycle(t *testing.T, k *engine.Kind, mk func(*pulumirpc.ConfigureRequest) pulumirpc.ResourceProviderServer) []step {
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
	var steps []step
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
		steps = append(steps, step{name: name, wire: lines, result: result})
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
	for _, w := range sortedFieldKeys(k) {
		f := k.Fields[w]
		if !f.Required && f.Const == "" && !f.ReadOnly && !f.OutputOnly && inputs[resource.PropertyKey(f.Property)].IsNull() {
			ui[w] = sampleWire(f, 7, "ui")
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
		var keys []string
		for _, d := range resp.GetDiffs() {
			keys = append(keys, d)
		}
		record(name, []any{resp.GetChanges().String(), keys, resp.GetReplaces()})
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
		o := map[string]any{}
		for _, w := range keysOf(f.Fields) {
			if sf := f.Fields[w]; sf.Required {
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
