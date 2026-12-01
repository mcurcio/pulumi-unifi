package regression

import (
	"encoding/json"
	"fmt"
	"sort"
	"testing"

	"github.com/mcurcio/pulumi-unifi/test/live/harness"
)

// The read checks' independent half: what the raw API answers for the same
// read, compared with the function's result in the SDK's names.

// rawGet reads one object from a path from the edge root; found=false on 404.
func rawGet(l *Live, t testing.TB, path string) (map[string]any, bool) {
	t.Helper()
	code, b := l.Ctl.With(t).Do("GET", path, nil)
	if code == 404 {
		return nil, false
	}
	if code != 200 {
		t.Fatalf("raw GET %s: %d %.300s", path, code, b)
	}
	var o map[string]any
	decode(t, b, &o)
	return o, true
}

// sdkNames is a wire value with every object key in the SDK's Python name:
// the provider's name map first (a wire name the schema renames, as a
// broadcast's "2.4" → band2Point4Ghz), then PyName.
func sdkNames(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[PyName(schemaName(k))] = sdkNames(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = sdkNames(e)
		}
		return out
	}
	return v
}

// expectSameAsWire requires every field of the raw object in the result, at
// the same value (a field the SDK result drops is a failure: the function
// would hide what the API answers).
func expectSameAsWire(t testing.TB, res, raw map[string]any) {
	t.Helper()
	want := sdkNames(raw).(map[string]any)
	var keys []string
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		got, ok := res[k]
		wj, _ := json.Marshal(want[k])
		gj, _ := json.Marshal(normalize(got))
		if !ok {
			t.Errorf("result drops the wire field %s (= %s)", k, wj)
		} else if string(wj) != string(gj) {
			t.Errorf("result %s = %s, the API answers %s", k, gj, wj)
		}
	}
}

// expectSameAsOutputs requires a getter's result to be the resource's
// outputs, field by field (SDK names; a null field is an unset one), with the
// resource's id: what the resource reads, the getter reads.
func expectSameAsOutputs(t testing.TB, res, outs map[string]any, id string) {
	t.Helper()
	if outs == nil {
		t.Fatal("no outputs of the fixture to compare with")
	}
	if got := fmt.Sprint(res["id"]); got != id {
		t.Errorf("result id %s, the resource's %s", got, id)
	}
	got, want := normalize(res).(map[string]any), normalize(outs).(map[string]any)
	keys := map[string]bool{}
	for k := range got {
		keys[k] = true
	}
	for k := range want {
		keys[k] = true
	}
	var sorted []string
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		if k == "id" {
			continue
		}
		gj, _ := json.Marshal(got[k])
		wj, _ := json.Marshal(want[k])
		if string(gj) != string(wj) {
			t.Errorf("result %s = %s, the resource's output %s", k, gj, wj)
		}
	}
}

// normalize drops null object fields (an unset optional output) so a result
// compares with the wire, which omits them.
func normalize(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			if e != nil {
				out[k] = normalize(e)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = normalize(e)
		}
		return out
	}
	return v
}

// expectSameList requires the list result to hold exactly the raw list's
// items (every page of it, as many as its total) and nothing else; empty:
// both are empty.
func expectSameList(t testing.TB, l *Live, res map[string]any, path string, empty bool) {
	t.Helper()
	raw, total := officialListAll(l, t, path)
	items := listItems(res)
	if empty {
		if len(raw) != 0 {
			t.Fatalf("raw GET %s lists %d items; the empty check needs an empty list", path, len(raw))
		}
		expectEmpty(t, res)
		return
	}
	if len(raw) == 0 {
		t.Fatalf("raw GET %s lists nothing; the list check needs items", path)
	}
	expectItemsOnly(t, res)
	if total >= 0 && len(raw) != total {
		t.Errorf("the API pages %d items but answers a total of %d", len(raw), total)
	}
	if len(items) != len(raw) {
		t.Fatalf("the result lists %d items, the API %d (every page)", len(items), len(raw))
	}
	// Item by item, in the API's order, field by field.
	for i := range raw {
		expectSameAsWire(t, items[i], raw[i])
	}
}

// at is the wire path of a site-scoped read: format under the run's site,
// its %s verbs filled with the ids of refs.
func at(format string, refs ...string) func(*Live, map[string]string) string {
	return func(l *Live, ids map[string]string) string {
		args := make([]any, len(refs))
		for i, r := range refs {
			args[i] = ids[r]
		}
		return l.official(fmt.Sprintf(format, args...))
	}
}

// root is the wire path of a site-less read (under /v1).
func root(rel string) func(*Live, map[string]string) string {
	return func(*Live, map[string]string) string { return harness.OfficialRoot + "/v1" + rel }
}

// The check shapes every group uses.

// getOf reads the fixture ref (a declared resource) through its id argument.
func getOf(token, arg, ref, wire string) ReadCheck {
	return ReadCheck{Token: token, Check: "get", Args: siteArgs(nil), Refs: map[string]string{arg: ref}, Wire: at(wire, ref)}
}

// missingOf reads an id no object has.
func missingOf(token, arg string) ReadCheck {
	return ReadCheck{Token: token, Check: "not-found", Args: siteArgs(map[string]any{arg: Missing})}
}

// listOf lists a site collection; holds are fixtures the list must hold.
func listOf(token, wire string, holds ...string) ReadCheck {
	c := ReadCheck{Token: token, Check: "list", Args: siteArgs(nil), Wire: at(wire)}
	if len(holds) > 0 {
		c.Want = func(t testing.TB, res map[string]any, ids map[string]string) {
			for _, h := range holds {
				if !listHas(res, ids[h]) {
					t.Errorf("%s does not hold the fixture %s (%s)", token, h, ids[h])
				}
			}
		}
	}
	return c
}

// emptyOf lists a site collection that is empty on this controller.
func emptyOf(token, wire string) ReadCheck {
	return ReadCheck{Token: token, Check: "empty", Args: siteArgs(nil), Wire: at(wire)}
}
