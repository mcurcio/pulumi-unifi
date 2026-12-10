package dispatch

import (
	"context"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

// The take-over transcript's console: one site, and one object of the kind
// the console made on its own (an adopted device), on the reading API and
// on its writer's; and a key no object has.
const (
	takeOverSiteName = "default"
	takeOverOwnID    = "0000000000000000000000a1"
	takeOverKey      = "00:00:5e:00:53:01"
	takeOverUnheld   = "00:00:5e:00:53:99"
)

// runTakeOver runs a take-over-only kind (docs/design/device-take-over.md
// AC15) on the plugin's stack against a fake console holding one object of
// the kind, and records each step's requests and answer:
//
//	check; take over at the live settings (nothing written); release
//	(nothing sent); take over with every writable input renamed (one write
//	through the writer, found by the key); refresh; rename (an update: one
//	write, at most one read); import by id and by natural key; take over an
//	unheld key (refused, nothing written); release.
//
// network is the Network version the kind's writer is pinned to (the
// console reports it).
func runTakeOver(t *testing.T, k *engine.Kind, network string, mk func(*pulumirpc.ConfigureRequest) pulumirpc.ResourceProviderServer) []step {
	t.Helper()
	w := k.Writer
	if w == nil || len(k.NaturalKey) != 1 || len(w.NaturalKey) != 1 {
		t.Fatalf("%s: a take-over transcript needs a writer and a one-path key", k.Token)
	}
	var steps []step
	srv := fakectl.NewObjects("transcript-key")
	defer srv.Close()
	classic := fakectl.New(takeOverSiteName, &fakectl.Coll{Path: w.Collection, ListPath: w.ListPath, IDField: w.IDField,
		Classic: true, NoCreate: true})
	defer classic.Close()
	classic.NetworkVersion = network
	srv.Classic = classic
	srv.AddCollection("/v1/sites")
	srv.Add("/v1/sites", map[string]any{"id": transcriptSite, "internalReference": takeOverSiteName, "name": "Default"})
	coll := strings.ReplaceAll(k.Collection, "{siteId}", transcriptSite)
	srv.AddCollection(coll)

	// The object as the console holds it: every field sampled, at the key.
	keyProp := k.Fields[k.NaturalKey[0]].Property
	live := map[string]any{}
	for _, wn := range sortedFieldKeys(k) {
		live[wn] = sampleWire(k.Fields[wn], 0, wn)
	}
	live[k.NaturalKey[0]] = takeOverKey
	cr0 := srv.Add(coll, live)
	own := map[string]any{w.IDField: takeOverOwnID, w.NaturalKey[0]: takeOverKey, "state": 1.0, "unmanaged": "kept"}
	for ww, wf := range w.Fields {
		for rw, f := range k.Fields {
			if f.Property == wf.Property {
				own[ww] = live[rw]
			}
		}
	}
	classic.Put(w.Collection, own)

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
	// One console, one store: what the writer stored, the reading API
	// answers (the live tier cannot show it, device-take-over.md §7).
	mirror := func() {
		stored := classic.Object(w.Collection, takeOverOwnID)
		set := map[string]any{}
		for ww, wf := range w.Fields {
			for rw, f := range k.Fields {
				if f.Property == wf.Property {
					set[rw] = stored[ww]
				}
			}
		}
		srv.Set(coll, cr0, set)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// The program's inputs: the key and every required input, at the live
	// values; renamed: every writable string input changed.
	inputs := resource.PropertyMap{}
	for _, wn := range sortedFieldKeys(k) {
		if f := k.Fields[wn]; f.Required && !f.ReadOnly && !f.OutputOnly {
			inputs[resource.PropertyKey(f.Property)] = engine.FromWire(k, map[string]any{wn: live[wn]}, nil)[resource.PropertyKey(f.Property)]
		}
	}
	renamed := func(in resource.PropertyMap, suffix string) resource.PropertyMap {
		out := resource.PropertyMap{}
		for key, v := range in {
			out[key] = v
		}
		for _, wf := range w.Fields {
			if v := out[resource.PropertyKey(wf.Property)]; v.IsString() {
				out[resource.PropertyKey(wf.Property)] = resource.NewStringProperty(v.StringValue() + suffix)
			}
		}
		return out
	}

	in := pstruct(t, inputs)
	ck, err := rp.Check(ctx, &pulumirpc.CheckRequest{Urn: urn, News: in})
	must(err)
	record("check", failures(ck))
	cr, err := rp.Create(ctx, &pulumirpc.CreateRequest{Urn: urn, Properties: in})
	must(err)
	record("take over", cr.GetId())
	id := cr.GetId()
	_, err = rp.Delete(ctx, &pulumirpc.DeleteRequest{Id: id, Urn: urn, Properties: cr.GetProperties(), OldInputs: in})
	must(err)
	record("release", nil)

	news := renamed(inputs, "-taken")
	cr, err = rp.Create(ctx, &pulumirpc.CreateRequest{Urn: urn, Properties: pstruct(t, news)})
	must(err)
	record("take over with a rename", []any{cr.GetId(), declared(t, k, cr.GetProperties())})
	mirror()
	rd, err := rp.Read(ctx, &pulumirpc.ReadRequest{Id: id, Urn: urn, Inputs: pstruct(t, news), Properties: cr.GetProperties()})
	must(err)
	record("refresh", []any{rd.GetId(), mappable(t, rd.GetInputs())})

	again := renamed(news, "-again")
	up, err := rp.Update(ctx, &pulumirpc.UpdateRequest{Id: id, Urn: urn, Olds: rd.GetProperties(), OldInputs: rd.GetInputs(),
		News: pstruct(t, again)})
	must(err)
	record("rename", declared(t, k, up.GetProperties()))
	mirror()

	im, err := rp.Read(ctx, &pulumirpc.ReadRequest{Id: id, Urn: urn})
	must(err)
	record("import by id", []any{im.GetId(), mappable(t, im.GetInputs())})
	imk, err := rp.Read(ctx, &pulumirpc.ReadRequest{Id: takeOverKey, Urn: urn})
	must(err)
	record("import by key", []any{imk.GetId(), mappable(t, imk.GetInputs())})

	unheld := renamed(again, "")
	unheld[resource.PropertyKey(keyProp)] = resource.NewStringProperty(takeOverUnheld)
	_, err = rp.Create(ctx, &pulumirpc.CreateRequest{Urn: urn, Properties: pstruct(t, unheld)})
	if err == nil {
		t.Fatal("a take-over of an unheld key succeeded")
	}
	record("take over an unheld key", err.Error())

	_, err = rp.Delete(ctx, &pulumirpc.DeleteRequest{Id: id, Urn: urn, Properties: up.GetProperties(), OldInputs: pstruct(t, again)})
	must(err)
	record("release after the rename", nil)
	if got := classic.Object(w.Collection, takeOverOwnID); got == nil || got["unmanaged"] != "kept" {
		t.Errorf("the writer's object after the lifecycle: %v; want it kept, with its unmanaged settings", got)
	}
	return steps
}
