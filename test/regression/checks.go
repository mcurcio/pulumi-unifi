package regression

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/mcurcio/pulumi-unifi/test/live/harness"
)

// siteArgs is a function's arguments plus siteId, the run's site id (optional
// since every function defaults to the provider's site; given explicitly here).
func siteArgs(args map[string]any) Values {
	return func(l *Live) map[string]any {
		out := map[string]any{"siteId": l.Site.ID}
		for k, v := range args {
			out[k] = v
		}
		return out
	}
}

// expectResult checks an invoke result (SDK Python names) by JSON value.
func expectResult(t testing.TB, res map[string]any, want map[string]any) {
	t.Helper()
	harness.Expect(t, "result", res, want)
}

// listItems is a list function's items.
func listItems(res map[string]any) []map[string]any {
	var out []map[string]any
	items, _ := res["items"].([]any)
	for _, v := range items {
		if m, ok := v.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// listHas reports whether a list result holds an item with the id.
func listHas(res map[string]any, id string) bool {
	for _, it := range listItems(res) {
		if fmt.Sprint(it["id"]) == id {
			return true
		}
	}
	return false
}

// expectItemsOnly requires a list result to hold its items alone: a list
// is every row, so it says nothing of how the API pages it (no count, total,
// offset or limit).
func expectItemsOnly(t testing.TB, res map[string]any) {
	t.Helper()
	b, _ := json.Marshal(res)
	if _, ok := res["items"].([]any); !ok && res["items"] != nil {
		t.Fatalf("result has no items list: %.300s", b)
	}
	for k := range res {
		if k != "items" {
			t.Errorf("a list result holds %q beside its items: %.300s", k, b)
		}
	}
}

// expectEmpty requires an empty list result (items [] and nothing else).
func expectEmpty(t testing.TB, res map[string]any) {
	t.Helper()
	expectItemsOnly(t, res)
	if n := len(listItems(res)); n != 0 {
		t.Fatalf("want an empty list, got %d items", n)
	}
}

// The getters of the engine-served kinds (docs/design/public-surface.md
// §6.3). Their wire names are the model's, so a get is compared with the
// fixture resource's own outputs (Same) and, independently, with the raw
// object (Raw): the getter must read what the resource reads, and that must
// be what the controller holds.

// engineGets are a collection kind's getter checks over the declared fixture
// ref: by its id, by its name (the natural key), and not found. name is the
// fixture's name; store reads it raw.
func engineGets(fn, ref string, name func(*Live) string, store Store) []ReadCheck {
	raw := func(l *Live, t testing.TB, res map[string]any, ids map[string]string) {
		t.Helper()
		o, ok := store.Get(l, t, ids[ref])
		if !ok {
			t.Fatalf("raw read of %s %s: not found", ref, ids[ref])
		}
		if store.ID(o) != fmt.Sprint(res["id"]) || fmt.Sprint(o["name"]) != fmt.Sprint(res["name"]) {
			t.Errorf("result id %v name %v, the raw object %s %v", res["id"], res["name"], store.ID(o), o["name"])
		}
	}
	return []ReadCheck{
		{Token: fn, Check: "get", Args: siteArgs(nil), Refs: map[string]string{"id": ref}, Same: ref, Raw: raw},
		{Token: fn, Check: "get", Args: func(l *Live) map[string]any { return siteArgs(map[string]any{"id": name(l)})(l) },
			Same: ref, Raw: raw},
		missingOf(fn, "id"),
	}
}

// siteGets are a singleton's getter checks: read by the site's name and by
// its id (raw checks what the controller holds), and not found (a site the
// controller does not have; no siteId, which would name another site).
func siteGets(fn string, raw func(l *Live, t testing.TB, res map[string]any)) []ReadCheck {
	check := func(l *Live, t testing.TB, res map[string]any, _ map[string]string) {
		t.Helper()
		if got := fmt.Sprint(res["id"]); got != l.Site.ID {
			t.Errorf("result id %s, want the site's id %s", got, l.Site.ID)
		}
		raw(l, t, res)
	}
	return []ReadCheck{
		{Token: fn, Check: "get", Args: func(l *Live) map[string]any { return map[string]any{"id": l.Site.Name} }, Raw: check},
		{Token: fn, Check: "get", Args: func(l *Live) map[string]any { return map[string]any{"id": l.Site.ID, "siteId": l.Site.ID} },
			Raw: check},
		{Token: fn, Check: "not-found", Args: Fixed(map[string]any{"id": Missing})},
	}
}
