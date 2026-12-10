package engine_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/binding/official"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

// The official collections the engine serves since contract-first.md §8
// step 4 (engine.Kind.Replace): a kind of the official API whose PUT
// replaces the object, typed by its contract.

const replaceSite = "5f8a0c3e-0000-4000-8000-00000000a001"

const ruleColl = "/v1/sites/" + replaceSite + "/rules"

// ruleKind is a variant rule with a set, a union and an output-only field,
// the shapes of the ACL rules.
func ruleKind(t *testing.T) *engine.Kind {
	t.Helper()
	raw := `{"kinds":[{"token":"unifi-native:fake:Ipv4Rule","api":"official","collection":"/v1/sites/{siteId}/rules",
	  "listPath":"/v1/sites/{siteId}/rules","itemPath":"/v1/sites/{siteId}/rules/{ruleId}","itemGet":true,"listGet":true,
	  "idField":"id","naturalKey":["name"],"replace":true,"variant":{"field":"type","value":"IPV4"},
	  "fields":{
	    "type":{"property":"type","type":"string","const":"IPV4"},
	    "name":{"property":"name","type":"string","required":true},
	    "description":{"property":"description","type":"string"},
	    "protocolFilter":{"property":"protocolFilter","type":"array","set":true,"items":{"type":"string"}},
	    "sourceFilter":{"property":"sourceFilter","type":"union","discriminator":"type","variants":{
	      "PORTS":{"type":"object","fields":{"type":{"property":"type","type":"string","required":true},"portFilter":{"property":"portFilter","type":"array","items":{"type":"int"}}}},
	      "NETWORKS":{"type":"object","fields":{"type":{"property":"type","type":"string","required":true},"networkIds":{"property":"networkIds","type":"array","items":{"type":"string"}}}}}},
	    "index":{"property":"index","type":"int","outputOnly":true,"readOnly":true}}}]}`
	s, err := engine.ParseSurface([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return s.Kinds[0]
}

func replaceSetup(t *testing.T) (*engine.Engine, *engine.Kind, *fakectl.Objects) {
	t.Helper()
	srv := fakectl.NewObjects("k")
	t.Cleanup(srv.Close)
	srv.AddCollection(ruleColl)
	k := ruleKind(t)
	c := controller.New(controller.Config{APIHost: srv.Host(), APIKey: "k", AllowInsecure: true})
	e := &engine.Engine{Surface: &engine.Surface{Kinds: []*engine.Kind{k}},
		Bindings: map[string]engine.Binding{engine.APIOfficial: official.New(c)},
		Site:     func() string { return replaceSite }}
	return e, k, srv
}

func lines(srv *fakectl.Objects) []string {
	var out []string
	for _, r := range srv.Requests() {
		out = append(out, r.Method+" "+strings.TrimPrefix(r.Path, fakectl.ReadsRoot+ruleColl))
	}
	return out
}

// TestReplaceLifecycle: create answers the object (no read-back) and never
// refuses a duplicate name (a lookup key, not unique on the console); an
// update PUTs the inputs only, keeping an unmanaged input at its live value
// (read through its declared shape), leaving out a dropped one and every
// output-only field; a dropped input needs no recorded default.
func TestReplaceLifecycle(t *testing.T) {
	e, k, srv := replaceSetup(t)
	ctx := context.Background()
	in := pm(map[string]any{"type": "IPV4", "name": "web", "protocolFilter": []any{"TCP", "UDP"}})
	id, _, err := e.Create(ctx, k, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Create(ctx, k, in); err != nil {
		t.Errorf("a second rule of the same name: %v; the console allows it", err)
	}
	if got := lines(srv); !reflect.DeepEqual(got, []string{"POST ", "POST "}) {
		t.Errorf("creates sent %q, want two POSTs and no read-back or duplicate lookup", got)
	}
	// The UI sets a description and a source filter (with a field the
	// contract does not declare).
	srv.Set(ruleColl, id, map[string]any{"description": "from the UI", "index": 3.0,
		"sourceFilter": map[string]any{"type": "PORTS", "portFilter": []any{80.0}, "undeclared": true}})
	news := pm(map[string]any{"type": "IPV4", "name": "web2"})
	if fails := e.Check(k, in, news); len(fails) != 0 {
		t.Errorf("dropping protocolFilter: %s; the console resets it, no default needed", failures(fails))
	}
	srv.Requests()
	if _, err := e.Update(ctx, k, id, in, news); err != nil {
		t.Fatal(err)
	}
	reqs := srv.Requests()
	if len(reqs) != 2 || reqs[0].Method != "GET" || reqs[1].Method != "PUT" {
		t.Fatalf("update sent %v, want GET then PUT", reqs)
	}
	got, _ := json.Marshal(reqs[1].Body)
	want := `{"description":"from the UI","name":"web2","sourceFilter":{"portFilter":[80],"type":"PORTS"},"type":"IPV4"}`
	if string(got) != want {
		t.Errorf("PUT body %s\n want %s", got, want)
	}
}

// TestReplaceDiffAndRefresh: a set answered in another order is no change; a
// refresh keeps a managed input the console leaves out of its answer.
func TestReplaceDiffAndRefresh(t *testing.T) {
	e, k, srv := replaceSetup(t)
	ctx := context.Background()
	in := pm(map[string]any{"type": "IPV4", "name": "web", "protocolFilter": []any{"TCP", "UDP"}, "description": ""})
	id, _, err := e.Create(ctx, k, in)
	if err != nil {
		t.Fatal(err)
	}
	d, err := e.Diff(k, in, pm(map[string]any{"type": "IPV4", "name": "web", "protocolFilter": []any{"UDP", "TCP"}, "description": ""}))
	if err != nil || len(d.Changed) != 0 {
		t.Errorf("a reordered set: %+v %v, want no change", d, err)
	}
	d, _ = e.Diff(k, in, pm(map[string]any{"type": "IPV4", "name": "web", "protocolFilter": []any{"TCP"}, "description": ""}))
	if !reflect.DeepEqual(d.Changed, []string{"protocolFilter"}) {
		t.Errorf("another member set: %+v, want protocolFilter", d)
	}
	srv.Set(ruleColl, id, map[string]any{"description": nil})
	r, err := e.Read(ctx, k, id, in, false)
	if err != nil {
		t.Fatal(err)
	}
	if v := r.Inputs["description"]; !v.IsString() || v.StringValue() != "" {
		t.Errorf("refreshed description %v, want the declared \"\" kept (the console leaves it out)", v)
	}
}

// TestReplaceImport: an import names the object by id or by its name (within
// the variant), then reads the item; it reads back the required inputs and
// the constant; an unknown name names the candidates, two of the same name
// are named by id.
func TestReplaceImport(t *testing.T) {
	e, k, srv := replaceSetup(t)
	ctx := context.Background()
	id, _, err := e.Create(ctx, k, pm(map[string]any{"type": "IPV4", "name": "web", "description": "d"}))
	if err != nil {
		t.Fatal(err)
	}
	srv.Requests()
	for _, x := range []string{id, "web"} {
		r, err := e.Read(ctx, k, x, nil, true)
		if err != nil {
			t.Fatalf("import %q: %v", x, err)
		}
		if r.ID != id || !reflect.DeepEqual(r.Inputs.Mappable(), map[string]any{"type": "IPV4", "name": "web"}) {
			t.Errorf("import %q: %s %v", x, r.ID, r.Inputs)
		}
		got := lines(srv)
		if len(got) != 2 || !strings.HasPrefix(got[0], "GET") || got[1] != "GET /"+id {
			t.Errorf("import %q sent %q, want the list then the item", x, got)
		}
	}
	if _, err := e.Read(ctx, k, "nope", nil, true); err == nil || !strings.Contains(err.Error(), "candidates: web") {
		t.Errorf("unknown name: %v", err)
	}
	if _, _, err := e.Create(ctx, k, pm(map[string]any{"type": "IPV4", "name": "web"})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Read(ctx, k, "web", nil, true); err == nil || !strings.Contains(err.Error(), "names 2") {
		t.Errorf("two of one name: %v", err)
	}
}

// TestReplaceCheck: the constant is the variant's; a union input is one of
// its variants by its discriminator.
func TestReplaceCheck(t *testing.T) {
	_, k, _ := replaceSetup(t)
	e := &engine.Engine{}
	if f := failures(e.Check(k, nil, pm(map[string]any{"type": "MAC", "name": "a"}))); !strings.Contains(f, `must be "IPV4"`) {
		t.Errorf("another constant: %q", f)
	}
	bad := pm(map[string]any{"type": "IPV4", "name": "a", "sourceFilter": map[string]any{"type": "GONE"}})
	if f := failures(e.Check(k, nil, bad)); !strings.Contains(f, "want one of the variants NETWORKS, PORTS by its type") {
		t.Errorf("an unknown variant: %q", f)
	}
	w, err := engine.ToWire(k, pm(map[string]any{"name": "a", "sourceFilter": map[string]any{"type": "NETWORKS", "networkIds": []any{"n"}}}))
	if err != nil || !reflect.DeepEqual(w["sourceFilter"], map[string]any{"type": "NETWORKS", "networkIds": []any{"n"}}) {
		t.Errorf("a union input: %v %v", w, err)
	}
	_, err = engine.ToWire(k, resource.PropertyMap{"sourceFilter": resource.NewObjectProperty(resource.PropertyMap{
		"type": resource.MakeComputed(resource.NewStringProperty(""))})})
	if err != nil {
		t.Errorf("a union whose discriminator is not known yet: %v", err)
	}
}

// TestReplaceStateFromTheFramework: old inputs a former runtime recorded with
// a property the kind does not declare (the framework's callers put the id
// there) are read without it: a diff, a refresh and an update all work.
func TestReplaceStateFromTheFramework(t *testing.T) {
	e, k, _ := replaceSetup(t)
	ctx := context.Background()
	in := pm(map[string]any{"type": "IPV4", "name": "web"})
	id, _, err := e.Create(ctx, k, in)
	if err != nil {
		t.Fatal(err)
	}
	old := pm(map[string]any{"type": "IPV4", "name": "web", "id": id})
	if d, err := e.DiffLive(k, old, in, old); err != nil || len(d.Changed) != 0 {
		t.Errorf("diff: %+v %v, want no change", d, err)
	}
	if r, err := e.Read(ctx, k, id, old, false); err != nil || r.Inputs["id"].V != nil {
		t.Errorf("refresh: %v %v", r, err)
	}
	if _, err := e.Update(ctx, k, id, old, pm(map[string]any{"type": "IPV4", "name": "web2"})); err != nil {
		t.Errorf("update: %v", err)
	}
}
