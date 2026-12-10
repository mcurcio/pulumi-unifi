package engine_test

// The take-over-only lifecycle (docs/design/device-take-over.md §5): Tier-1
// tests on the engine. Each runs on a synthetic kind the fake controller
// serves (no Ubiquiti names): "Gadget", read through an official-style
// collection keyed by a UUID id with a macAddress natural key, written
// through a classic-style collection (Writer) keyed by "_id" with the key at
// "mac". Gadgets are seeded on both sides (the console made them; none can
// be created). A seeded gadget may be offline (state OFFLINE) forever.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/binding/classic"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/binding/official"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

// The refusal is an error (E1); its Is is ErrNoTakeOverTarget (AC2).
var _ interface {
	error
	Is(error) bool
} = (*engine.NoTakeOverTarget)(nil)

const (
	gadgetToken = "unifi-native:fake:Gadget"
	gadgetColl  = "/v1/sites/" + replaceSite + "/gadgets"
	gadgetList  = "stat/gadget" // the writer's list
	gadgetItems = "rest/gadget" // the writer's collection and item path
	macA        = "00:00:5e:00:53:01"
	macB        = "00:00:5e:00:53:02"
)

// gadgetSurface is the surface.json of the Gadget kind.
const gadgetSurface = `{"kinds":[{"token":"` + gadgetToken + `","api":"official","collection":"/v1/sites/{siteId}/gadgets",
	  "listPath":"/v1/sites/{siteId}/gadgets","itemPath":"/v1/sites/{siteId}/gadgets/{gadgetId}","itemGet":true,"listGet":true,
	  "idField":"id","naturalKey":["macAddress"],"create":"takeOverOnly","delete":"release",
	  "writer":{"kind":"Gadget","api":"classic","collection":"rest/gadget","listPath":"stat/gadget","itemPath":"rest/gadget/{id}",
	    "listGet":true,"idField":"_id","envelope":"meta-data","naturalKey":["mac"],
	    "fields":{"name":{"property":"name","type":"string"}}},
	  "fields":{
	    "macAddress":{"property":"macAddress","type":"string","required":true},
	    "name":{"property":"name","type":"string","required":true},
	    "model":{"property":"model","type":"string","outputOnly":true,"readOnly":true},
	    "state":{"property":"state","type":"string","outputOnly":true,"readOnly":true}}}]}`

func gadgetKind(t *testing.T) *engine.Kind {
	t.Helper()
	s, err := engine.ParseSurface([]byte(gadgetSurface))
	if err != nil {
		t.Fatal(err)
	}
	return s.Kinds[0]
}

// gadgets is the fake console of the take-over tests: the reading API (rd)
// and the writing API (wr), each with its own request log.
type gadgets struct {
	e      *engine.Engine
	k      *engine.Kind
	rd     *fakectl.Objects
	wr     *fakectl.Server
	warned []string
}

func gadgetSetup(t *testing.T) *gadgets {
	t.Helper()
	rd := fakectl.NewObjects("k")
	t.Cleanup(rd.Close)
	rd.AddCollection(gadgetColl)
	wr := fakectl.New(replaceSite, &fakectl.Coll{Path: gadgetItems, ListPath: gadgetList, IDField: "_id", Classic: true, NoCreate: true})
	t.Cleanup(wr.Close)
	g := &gadgets{k: gadgetKind(t), rd: rd, wr: wr}
	c := controller.New(controller.Config{APIHost: rd.Host(), APIKey: "k", AllowInsecure: true})
	g.e = &engine.Engine{Surface: &engine.Surface{Kinds: []*engine.Kind{g.k}},
		Bindings: map[string]engine.Binding{
			engine.APIOfficial: official.New(c),
			engine.APIClassic:  &classic.Binding{BaseURL: wr.URL, Site: replaceSite},
		},
		Site: func() string { return replaceSite },
		Warn: func(m string) { g.warned = append(g.warned, m) }}
	return g
}

// seed adds a gadget the console holds on both APIs: the reading side's row
// (with its UUID) and the writing side's (with its own id and settings the
// program never declares), and returns both ids.
func (g *gadgets) seed(mac, name, state string) (uuid, own string) {
	uuid = g.rd.Add(gadgetColl, map[string]any{"macAddress": mac, "name": name, "model": "G1", "state": state})
	own = g.wr.Put(gadgetItems, map[string]any{"mac": mac, "name": name, "state": 0.0, "led_override": "on",
		"port_table": []any{map[string]any{"port_idx": 1.0}}, "stat": map[string]any{"bytes": 7.0}})
	return uuid, own
}

// wire is the requests both APIs received since the last call, as
// "METHOD path" lines, with the bodies of the writes.
func (g *gadgets) wire() (reads, writes []string, bodies []any) {
	for _, r := range g.rd.Requests() {
		reads = append(reads, r.Method+" "+strings.TrimPrefix(r.Path, fakectl.ReadsRoot))
	}
	for _, r := range g.wr.Requests() {
		writes = append(writes, r.Method+" "+strings.TrimPrefix(r.Path, "/api/s/"+replaceSite+"/"))
		if r.Method != "GET" {
			bodies = append(bodies, r.Body)
		}
	}
	return reads, writes, bodies
}

func gadgetIn(mac, name string) map[string]any {
	return map[string]any{"macAddress": mac, "name": name}
}

// noneBut fails on a request line that starts with none of allowed.
func noneBut(t *testing.T, what string, got []string, allowed ...string) {
	t.Helper()
	for _, l := range got {
		ok := false
		for _, a := range allowed {
			if strings.HasPrefix(l, a) {
				ok = true
			}
		}
		if !ok {
			t.Errorf("%s sent %q; want only %v", what, l, allowed)
		}
	}
}

// AC1. Create of a take-over-only kind with a seeded macAddress returns the
// seeded object's id (its UUID) and outputs holding every read field, and
// sends no POST. When the declared name equals the live one it sends no PUT.
func TestTakeOverCreateTakesTheHeldObject(t *testing.T) {
	g := gadgetSetup(t)
	uuid, _ := g.seed(macA, "lobby", "ONLINE")
	g.seed(macB, "hall", "ONLINE")
	g.wire()
	id, out, err := g.e.Create(context.Background(), g.k, pm(gadgetIn(macA, "lobby")))
	if err != nil {
		t.Fatal(err)
	}
	if id != uuid {
		t.Errorf("id %q, want the held object's %q", id, uuid)
	}
	for p, want := range map[string]string{"macAddress": macA, "name": "lobby", "model": "G1", "state": "ONLINE"} {
		if v := out[resource.PropertyKey(p)]; !v.IsString() || v.StringValue() != want {
			t.Errorf("output %s = %v, want %q", p, v, want)
		}
	}
	reads, writes, _ := g.wire()
	noneBut(t, "the take-over", reads, "GET "+gadgetColl)
	if len(writes) != 0 {
		t.Errorf("the take-over of a gadget whose name is the declared one wrote %q; want nothing", writes)
	}
	if g.rd.Count(gadgetColl) != 2 {
		t.Errorf("the reading side holds %d gadgets, want the 2 seeded", g.rd.Count(gadgetColl))
	}
}

// AC2. Create with a macAddress no seeded object has fails with an error
// that errors.Is ErrNoTakeOverTarget, whose message is E1 with the held
// keys listed; the request log holds reads only (no POST, no PUT).
// Probe P2: let Create fall through to the make path (post a new object)
// when nothing matches -> this test fails.
func TestTakeOverCreateRefusesAMissingKey(t *testing.T) {
	g := gadgetSetup(t)
	g.seed(macB, "hall", "ONLINE")
	g.seed(macA, "lobby", "ONLINE")
	g.wire()
	const missing = "00:00:5e:00:53:99"
	_, _, err := g.e.Create(context.Background(), g.k, pm(gadgetIn(missing, "new")))
	if !errors.Is(err, engine.ErrNoTakeOverTarget) {
		t.Fatalf("create on an unheld MAC: %v; want ErrNoTakeOverTarget", err)
	}
	want := fmt.Sprintf(`no %s on site %q has macAddress="%s" (the site has: %s, %s); %s never creates one, it takes over one `+
		`the controller already holds: add it on the controller first, or correct the key`, gadgetToken, replaceSite, missing, macA, macB, gadgetToken)
	if err.Error() != want {
		t.Errorf("error:\n %s\nwant\n %s", err, want)
	}
	reads, writes, _ := g.wire()
	noneBut(t, "the refused take-over", reads, "GET ")
	if len(writes) != 0 {
		t.Errorf("the refused take-over sent %q to the writer; want nothing", writes)
	}
	if g.rd.Count(gadgetColl) != 2 || g.wr.Count(gadgetItems) != 2 {
		t.Error("the refused take-over changed what the console holds")
	}
	empty := gadgetSetup(t)
	_, _, err = empty.e.Create(context.Background(), empty.k, pm(gadgetIn(missing, "new")))
	if err == nil || !strings.Contains(err.Error(), "(the site has: none)") {
		t.Errorf("a site with no gadget: %v; want the held keys as none", err)
	}
}

// AC3. Two seeded objects with one macAddress: Create fails naming both
// ids (the ambiguous-key error), and writes nothing.
func TestTakeOverCreateRefusesAnAmbiguousKey(t *testing.T) {
	g := gadgetSetup(t)
	a, _ := g.seed(macA, "lobby", "ONLINE")
	b := g.rd.Add(gadgetColl, map[string]any{"macAddress": macA, "name": "twin", "model": "G1", "state": "ONLINE"})
	g.wire()
	_, _, err := g.e.Create(context.Background(), g.k, pm(gadgetIn(macA, "renamed")))
	if err == nil || !strings.Contains(err.Error(), a) || !strings.Contains(err.Error(), b) || errors.Is(err, engine.ErrNoTakeOverTarget) {
		t.Fatalf("an ambiguous key: %v; want the ambiguous-key error naming %s and %s", err, a, b)
	}
	reads, writes, _ := g.wire()
	noneBut(t, "the ambiguous take-over", reads, "GET ")
	if len(writes) != 0 {
		t.Errorf("the ambiguous take-over sent %q to the writer; want nothing", writes)
	}
}

// AC4. Create with a declared name that differs from the live one writes it
// through the Writer: one writer list (found by mac), one PUT on the
// writer's item path whose body is exactly {"name": <declared>}; the
// outputs carry the declared name.
func TestTakeOverCreateWritesTheDeclaredName(t *testing.T) {
	g := gadgetSetup(t)
	g.seed(macB, "hall", "ONLINE")
	uuid, own := g.seed(macA, "lobby", "ONLINE")
	g.wire()
	id, out, err := g.e.Create(context.Background(), g.k, pm(gadgetIn(macA, "front desk")))
	if err != nil {
		t.Fatal(err)
	}
	if id != uuid || out["name"].StringValue() != "front desk" || out["state"].StringValue() != "ONLINE" {
		t.Errorf("create: %s %v; want %s with the declared name and the live state", id, out, uuid)
	}
	_, writes, bodies := g.wire()
	if want := []string{"GET " + gadgetList, "PUT " + gadgetItems + "/" + own}; !reflect.DeepEqual(writes, want) {
		t.Errorf("the writer received %q, want %q", writes, want)
	}
	if len(bodies) != 1 || !reflect.DeepEqual(bodies[0], map[string]any{"name": "front desk"}) {
		t.Errorf("PUT bodies %v, want exactly {\"name\":\"front desk\"}", bodies)
	}
	if o := g.wr.Object(gadgetItems, own); o["name"] != "front desk" || o["led_override"] != "on" {
		t.Errorf("the writer holds %v; want the new name and its other settings kept", o)
	}
}

// AC5. Update of an OFFLINE gadget's name returns nil within a 2 s context
// deadline; after the PUT the log holds at most one read of the item on the
// reading API and no other request. Probe P1: after the PUT, poll the
// reading API until state is ONLINE (the bridged provider's 3-minute wait)
// -> this test fails (deadline, or a second read).
func TestTakeOverUpdateReturnsWhenTheControllerStores(t *testing.T) {
	g := gadgetSetup(t)
	uuid, own := g.seed(macA, "lobby", "OFFLINE")
	g.wire()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := g.e.Update(ctx, g.k, uuid, pm(gadgetIn(macA, "lobby")), pm(gadgetIn(macA, "lobby 2")))
	if err != nil {
		t.Fatalf("update of an offline gadget: %v; want it done when the controller stores it", err)
	}
	if out["name"].StringValue() != "lobby 2" || out["state"].StringValue() != "OFFLINE" {
		t.Errorf("outputs %v; want the new name, the gadget still offline", out)
	}
	reads, writes, _ := g.wire()
	if want := []string{"GET " + gadgetList, "PUT " + gadgetItems + "/" + own}; !reflect.DeepEqual(writes, want) {
		t.Errorf("the writer received %q, want %q", writes, want)
	}
	if len(reads) > 1 || len(reads) == 1 && reads[0] != "GET "+gadgetColl+"/"+uuid {
		t.Errorf("the reading API received %q; want at most one read of the item", reads)
	}
}

// AC6. The Update PUT body holds the managed paths only, on the writer's
// wire names: no live field the writer read (state, stats, port tables) is
// sent back, and the writer's id is in the path, never this kind's UUID.
// Probe P3: build the body with MergeBody over the writer's live object
// -> this test fails. Probe P4: PUT on the writer's item path with this
// kind's id -> this test fails.
func TestTakeOverUpdateSendsTheManagedPathsOnly(t *testing.T) {
	g := gadgetSetup(t)
	uuid, own := g.seed(macA, "lobby", "ONLINE")
	g.wire()
	if _, err := g.e.Update(context.Background(), g.k, uuid, pm(gadgetIn(macA, "lobby")), pm(gadgetIn(macA, "desk"))); err != nil {
		t.Fatal(err)
	}
	_, writes, bodies := g.wire()
	var put string
	for _, w := range writes {
		if strings.HasPrefix(w, "PUT ") {
			put = w
		}
	}
	if put != "PUT "+gadgetItems+"/"+own || strings.Contains(put, uuid) {
		t.Errorf("PUT %q; want it on the writer's own id %s, never the UUID %s", put, own, uuid)
	}
	got, _ := json.Marshal(bodies)
	if string(got) != `[{"name":"desk"}]` {
		t.Errorf("PUT bodies %s; want only the managed path [{\"name\":\"desk\"}]", got)
	}
}

// AC7. Delete of a release kind sends no request, returns nil, warns once
// (the object stays on the controller), and a later list still holds it.
// Probe P5: let Delete call the binding's Delete -> this test fails.
func TestReleaseDeleteSendsNothing(t *testing.T) {
	g := gadgetSetup(t)
	uuid, own := g.seed(macA, "lobby", "ONLINE")
	g.wire()
	if err := g.e.Delete(context.Background(), g.k, uuid, pm(gadgetIn(macA, "lobby"))); err != nil {
		t.Fatal(err)
	}
	if reads, writes, _ := g.wire(); len(reads)+len(writes) != 0 {
		t.Errorf("release sent %q %q; want no request", reads, writes)
	}
	if len(g.warned) != 1 || !strings.Contains(g.warned[0], uuid) || !strings.Contains(g.warned[0], "released") {
		t.Errorf("warnings %q; want one saying %s is released", g.warned, uuid)
	}
	if g.rd.Count(gadgetColl) != 1 || g.wr.Object(gadgetItems, own) == nil {
		t.Error("the released gadget is gone from the console; want it kept")
	}
	if r, err := g.e.Read(context.Background(), g.k, uuid, pm(gadgetIn(macA, "lobby")), false); err != nil || r == nil {
		t.Errorf("a read after the release: %v %v; want the gadget still there", r, err)
	}
}

// AC8. Import (Read with importing) by the UUID or by the macAddress
// returns the UUID and inputs macAddress and name, and a following Diff of
// those inputs plans no change.
func TestTakeOverImportByIDOrKey(t *testing.T) {
	g := gadgetSetup(t)
	g.seed(macB, "hall", "ONLINE")
	uuid, _ := g.seed(macA, "lobby", "OFFLINE")
	program := pm(gadgetIn(macA, "lobby"))
	for _, by := range []string{uuid, macA} {
		r, err := g.e.Read(context.Background(), g.k, by, nil, true)
		if err != nil {
			t.Fatalf("import by %s: %v", by, err)
		}
		if r.ID != uuid || !reflect.DeepEqual(r.Inputs.Mappable(), map[string]any{"macAddress": macA, "name": "lobby"}) {
			t.Errorf("import by %s: %s %v; want %s with inputs macAddress and name", by, r.ID, r.Inputs.Mappable(), uuid)
		}
		d, err := g.e.DiffLive(g.k, r.Inputs, program, r.Outputs)
		if err != nil || len(d.Changed) != 0 {
			t.Errorf("import by %s, then the program: %+v %v; want no change", by, d, err)
		}
	}
	if _, writes, _ := g.wire(); len(writes) != 0 {
		t.Errorf("import sent %q to the writer; want nothing", writes)
	}
}

// AC9. Read of an id the reading API answers 404 for is gone (ErrNotFound),
// so a refresh drops it from state; a Writer lookup that finds no object
// for an Update is an error naming the key, never a create.
func TestTakeOverGoneObject(t *testing.T) {
	g := gadgetSetup(t)
	r, err := g.e.Read(context.Background(), g.k, "00000000-0000-4000-8000-0000000000ff", pm(gadgetIn(macA, "lobby")), false)
	if err != nil || r != nil {
		t.Errorf("refresh of a gone gadget: %v %v; want gone (nil, nil)", r, err)
	}
	// Held on the reading side only: the writer has no object with the key.
	uuid := g.rd.Add(gadgetColl, map[string]any{"macAddress": macA, "name": "lobby", "model": "G1", "state": "ONLINE"})
	g.wire()
	_, err = g.e.Update(context.Background(), g.k, uuid, pm(gadgetIn(macA, "lobby")), pm(gadgetIn(macA, "desk")))
	if err == nil || !strings.HasPrefix(err.Error(), gadgetToken+" "+uuid+" is gone from the controller; run `pulumi refresh`") ||
		!strings.Contains(err.Error(), `macAddress="`+macA+`"`) {
		t.Errorf("update with no writer object: %v; want the update-gone error naming the key", err)
	}
	_, writes, _ := g.wire()
	noneBut(t, "the gone update", writes, "GET ")
	if g.wr.Count(gadgetItems) != 0 {
		t.Error("the gone update made a writer object")
	}
}

// A page boundary that moves between two page reads lists one object twice:
// it is still one object, so a take-over and an import by key find it.
// Probe: drop byKey's
// duplicate-row skip -> the ambiguous-key error, and this test fails.
func TestTakeOverAnObjectListedTwiceIsOne(t *testing.T) {
	g := gadgetSetup(t)
	uuid, _ := g.seed(macA, "lobby", "ONLINE")
	g.rd.Add(gadgetColl, map[string]any{"id": uuid, "macAddress": macA, "name": "lobby", "model": "G1", "state": "ONLINE"})
	id, _, err := g.e.Create(context.Background(), g.k, pm(gadgetIn(macA, "desk")))
	if err != nil || id != uuid {
		t.Fatalf("take-over of a gadget listed twice: %q %v; want %s", id, err, uuid)
	}
	if r, err := g.e.Read(context.Background(), g.k, macA, nil, true); err != nil || r.ID != uuid {
		t.Errorf("import by key of a gadget listed twice: %v %v; want %s", r, err, uuid)
	}
}

// Several writer objects with the key: the write names the count and the
// key, and sends no PUT (it never guesses which one to write).
func TestTakeOverWriteRefusesAnAmbiguousWriterKey(t *testing.T) {
	g := gadgetSetup(t)
	uuid, _ := g.seed(macA, "lobby", "ONLINE")
	g.wr.Put(gadgetItems, map[string]any{"mac": macA, "name": "twin"})
	g.wire()
	_, err := g.e.Update(context.Background(), g.k, uuid, pm(gadgetIn(macA, "lobby")), pm(gadgetIn(macA, "desk")))
	want := fmt.Sprintf(`%s %s: 2 objects on the controller have macAddress="%s"; it writes none of them`, gadgetToken, uuid, macA)
	if err == nil || err.Error() != want {
		t.Errorf("update with two writer objects: %v; want %q", err, want)
	}
	_, writes, _ := g.wire()
	noneBut(t, "the ambiguous write", writes, "GET ")
}

// The surface check refuses every lifecycle a take-over-only kind or its
// writer cannot run (checkLifecycle), each with its own message.
func TestSurfaceRefusesABrokenLifecycle(t *testing.T) {
	for _, c := range []struct {
		name, want string
		mutate     func(k, w map[string]any)
	}{
		{"unknown create", `has create "adopt"`, func(k, _ map[string]any) { k["create"] = "adopt" }},
		{"unknown delete", `has delete "keep"`, func(k, _ map[string]any) { k["delete"] = "keep" }},
		{"release of a kind the provider makes", "only a kind the provider never makes is released", func(k, _ map[string]any) {
			delete(k, "create")
			delete(k, "writer")
		}},
		{"take-over with no natural key", "a take-over-only kind is a listed collection", func(k, _ map[string]any) { delete(k, "naturalKey") }},
		{"take-over with no list", "a take-over-only kind is a listed collection", func(k, _ map[string]any) { k["listGet"] = false }},
		{"take-over that replaces", "a take-over-only kind is a listed collection", func(k, _ map[string]any) { k["replace"] = true }},
		{"take-over with no writer", "a take-over-only kind is a listed collection", func(k, _ map[string]any) { delete(k, "writer") }},
		{"writer on a kind it makes", "only a take-over-only kind has a writer", func(k, _ map[string]any) {
			delete(k, "create")
			delete(k, "delete")
		}},
		{"writer with a token", "its writer has a writer, a token or a getter", func(_, w map[string]any) { w["token"] = "unifi-native:fake:Other" }},
		{"writer api", `its writer has api "rpc"`, func(_, w map[string]any) { w["api"] = "rpc" }},
		{"writer with no id field", "its writer is a listed collection with an id field", func(_, w map[string]any) { delete(w, "idField") }},
		{"writer key length", "its writer's natural key has 2 paths, the kind's 1", func(_, w map[string]any) {
			w["naturalKey"] = []any{"mac", "serial"}
		}},
		{"writer writes an output", "its writer writes model, which is not an input", func(_, w map[string]any) {
			w["fields"] = map[string]any{"model": map[string]any{"property": "model", "type": "string"}}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var s map[string]any
			if err := json.Unmarshal([]byte(gadgetSurface), &s); err != nil {
				t.Fatal(err)
			}
			k := s["kinds"].([]any)[0].(map[string]any)
			c.mutate(k, k["writer"].(map[string]any))
			raw, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := engine.ParseSurface(raw); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("parse: %v; want %q", err, c.want)
			}
		})
	}
}
