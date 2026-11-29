package regression

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/mcurcio/pulumi-unifi/test/live/harness"
)

// The independent wire checks the fixtures use: raw requests through the
// console edge, by API. Nothing here knows a Pulumi token.

// official is an Integration API path under the run's site.
func (l *Live) official(rel string) string {
	return harness.OfficialRoot + "/v1/sites/" + l.Site.ID + rel
}

// officialGet reads one official object; found=false on 404.
func officialGet(l *Live, t testing.TB, rel string) (map[string]any, bool) {
	t.Helper()
	code, b := l.Ctl.Do("GET", l.official(rel), nil)
	if code == 404 {
		return nil, false
	}
	if code != 200 {
		t.Fatalf("GET %s: %d %.300s", rel, code, b)
	}
	var o map[string]any
	decode(t, b, &o)
	return o, true
}

// officialList reads every object of an official collection (one page of
// 200 is the most the suites create).
func officialList(l *Live, t testing.TB, rel string) []map[string]any {
	t.Helper()
	page, _ := l.Ctl.JSON("GET", l.official(rel)+"?limit=200", nil, 200).(map[string]any)
	var out []map[string]any
	for _, v := range page["data"].([]any) {
		out = append(out, v.(map[string]any))
	}
	return out
}

// officialPut replaces one official object with the live object after edit
// (the way another tool would change it).
func officialPut(l *Live, t testing.TB, rel string, edit func(map[string]any)) {
	t.Helper()
	o, ok := officialGet(l, t, rel)
	if !ok {
		t.Fatalf("PUT %s: no such object", rel)
	}
	// The response-only fields; the PUT refuses an unknown property
	// (measured: 400 api.request.unknown-property for a network's default).
	for _, f := range []string{"id", "metadata", "default"} {
		delete(o, f)
	}
	edit(o)
	if code, b := l.Ctl.Do("PUT", l.official(rel), o); code/100 != 2 {
		t.Fatalf("raw PUT %s: %d %.300s", rel, code, b)
	}
}

// classic is a classic API path under the run's site name.
func (l *Live) classic(rel string) string {
	return harness.NetworkRoot + "/api/s/" + l.Site.Name + "/" + rel
}

// classicDocs reads a classic collection's data.
func classicDocs(l *Live, t testing.TB, rel string) []map[string]any {
	t.Helper()
	code, b := l.Ctl.Do("GET", l.classic(rel), nil)
	var env struct {
		Data []map[string]any `json:"data"`
	}
	if code != 200 || json.Unmarshal(b, &env) != nil {
		t.Fatalf("GET classic %s: %d %.300s", rel, code, b)
	}
	return env.Data
}

// classicPut writes one classic document whole.
func classicPut(l *Live, t testing.TB, rel string, doc map[string]any) {
	t.Helper()
	if code, b := l.Ctl.Do("PUT", l.classic(rel+"/"+fmt.Sprint(doc["_id"])), doc); code != 200 {
		t.Fatalf("raw classic PUT %s: %d %.300s", rel, code, b)
	}
}

// v2 is a private v2 API path under the run's site name.
func (l *Live) v2(rel string) string {
	return harness.NetworkRoot + "/v2/api/site/" + l.Site.Name + "/" + rel
}

// v2Get finds one object of a v2 collection by id (listing works for every
// v2 kind, including those whose item GET answers 405).
func v2Get(l *Live, t testing.TB, list, idField, id string) (map[string]any, bool) {
	t.Helper()
	for _, o := range v2List(l, t, list) {
		if fmt.Sprint(o[idField]) == id {
			return o, true
		}
	}
	return nil, false
}

// v2List reads a v2 collection (a bare array).
func v2List(l *Live, t testing.TB, list string) []map[string]any {
	t.Helper()
	code, b := l.Ctl.Do("GET", l.v2(list), nil)
	var out []map[string]any
	if code != 200 || json.Unmarshal(b, &out) != nil {
		t.Fatalf("GET v2 %s: %d %.300s", list, code, b)
	}
	return out
}

// v2Put replaces one v2 object with the live object after edit.
func v2Put(l *Live, t testing.TB, list, item, idField, id string, edit func(map[string]any)) {
	t.Helper()
	o, ok := v2Get(l, t, list, idField, id)
	if !ok {
		t.Fatalf("PUT v2 %s/%s: no such object", item, id)
	}
	edit(o)
	if code, b := l.Ctl.Do("PUT", l.v2(item+"/"+id), o); code/100 != 2 {
		t.Fatalf("raw PUT v2 %s/%s: %d %.300s", item, id, code, b)
	}
}

// defaultNetworkID is the id of the site's system-defined Default network
// (every fresh site has it).
func (l *Live) defaultNetworkID(t testing.TB) string {
	t.Helper()
	if l.defaultNet != "" {
		return l.defaultNet
	}
	for _, o := range officialList(l, t, "/networks") {
		if d, _ := o["default"].(bool); d {
			l.defaultNet = fmt.Sprint(o["id"])
			return l.defaultNet
		}
	}
	t.Fatalf("the site has no default network")
	return ""
}
