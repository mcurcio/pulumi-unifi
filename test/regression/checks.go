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

// listItems is a list function's items (the page's data).
func listItems(res map[string]any) []map[string]any {
	var out []map[string]any
	items, _ := res["data"].([]any)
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

// expectEmpty requires an empty list result (data [] and, when present,
// total_count 0).
func expectEmpty(t testing.TB, res map[string]any) {
	t.Helper()
	data, ok := res["data"].([]any)
	if !ok && res["data"] != nil {
		b, _ := json.Marshal(res)
		t.Fatalf("result has no data list: %.300s", b)
	}
	if len(data) != 0 {
		t.Fatalf("want an empty list, got %d items", len(data))
	}
	if tc, ok := res["total_count"]; ok && fmt.Sprint(tc) != "0" {
		t.Fatalf("total_count %v, want 0", tc)
	}
}
