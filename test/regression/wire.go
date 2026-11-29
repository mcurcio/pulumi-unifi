package regression

import (
	"encoding/json"
	"fmt"
	"strings"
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
	code, b := l.Ctl.With(t).Do("GET", l.official(rel), nil)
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
	page, _ := l.Ctl.With(t).JSON("GET", l.official(rel)+"?limit=200", nil, 200).(map[string]any)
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
	if code, b := l.Ctl.With(t).Do("PUT", l.official(rel), o); code/100 != 2 {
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
	code, b := l.Ctl.With(t).Do("GET", l.classic(rel), nil)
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
	if code, b := l.Ctl.With(t).Do("PUT", l.classic(rel+"/"+fmt.Sprint(doc["_id"])), doc); code != 200 {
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
	code, b := l.Ctl.With(t).Do("GET", l.v2(list), nil)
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
	if code, b := l.Ctl.With(t).Do("PUT", l.v2(item+"/"+id), o); code/100 != 2 {
		t.Fatalf("raw PUT v2 %s/%s: %d %.300s", item, id, code, b)
	}
}

// DefaultNetwork is the Default network's id, read once when the run starts
// (LoadDefaultNetwork), so the inputs that name it need no test to report to.
func (l *Live) DefaultNetwork() string { return l.defaultNet }

// LoadDefaultNetwork reads the id of the site's system-defined Default network
// (every fresh site has it).
func (l *Live) LoadDefaultNetwork(t testing.TB) string {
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

// Store is one model kind's collection on the wire (v2 or classic): the
// independent read, write and delete a fixture needs. It knows a path and an
// id field, never a Pulumi token.
type Store interface {
	Get(l *Live, t testing.TB, id string) (map[string]any, bool)
	List(l *Live, t testing.TB) []map[string]any
	// Put replaces the object with the live one after edit (as another tool
	// would change it).
	Put(l *Live, t testing.TB, id string, edit func(map[string]any))
	// Delete removes it; a missing object is not an error.
	Delete(l *Live, t testing.TB, id string) int
	ID(o map[string]any) string
}

// V2Store is a private v2 collection: Coll is the item path's collection,
// List the list path (they differ for some kinds), IDField "_id" or "id".
type V2Store struct{ Coll, ListPath, IDField string }

func (s V2Store) Get(l *Live, t testing.TB, id string) (map[string]any, bool) {
	t.Helper()
	return v2Get(l, t, s.ListPath, s.IDField, id)
}
func (s V2Store) List(l *Live, t testing.TB) []map[string]any {
	t.Helper()
	return v2List(l, t, s.ListPath)
}
func (s V2Store) Put(l *Live, t testing.TB, id string, edit func(map[string]any)) {
	t.Helper()
	v2Put(l, t, s.ListPath, s.Coll, s.IDField, id, edit)
}
func (s V2Store) Delete(l *Live, t testing.TB, id string) int {
	t.Helper()
	code, _ := l.Ctl.With(t).Do("DELETE", l.v2(s.Coll+"/"+id), nil)
	return code
}
func (s V2Store) ID(o map[string]any) string { return fmt.Sprint(o[s.IDField]) }

// ClassicStore is a classic rest collection (rest/<name>), id field _id.
type ClassicStore struct{ Path string }

func (s ClassicStore) Get(l *Live, t testing.TB, id string) (map[string]any, bool) {
	t.Helper()
	for _, o := range classicDocs(l, t, s.Path) {
		if fmt.Sprint(o["_id"]) == id {
			return o, true
		}
	}
	return nil, false
}
func (s ClassicStore) List(l *Live, t testing.TB) []map[string]any {
	t.Helper()
	return classicDocs(l, t, s.Path)
}
func (s ClassicStore) Put(l *Live, t testing.TB, id string, edit func(map[string]any)) {
	t.Helper()
	o, ok := s.Get(l, t, id)
	if !ok {
		t.Fatalf("PUT classic %s/%s: no such object", s.Path, id)
	}
	edit(o)
	classicPut(l, t, s.Path, o)
}
func (s ClassicStore) Delete(l *Live, t testing.TB, id string) int {
	t.Helper()
	code, _ := l.Ctl.With(t).Do("DELETE", l.classic(s.Path+"/"+id), nil)
	return code
}
func (s ClassicStore) ID(o map[string]any) string { return fmt.Sprint(o["_id"]) }

// officialListAll reads every object of an official collection (rel may be
// site-less: a path from /v1), page by page, and the collection's totalCount.
func officialListAll(l *Live, t testing.TB, path string) ([]map[string]any, int) {
	t.Helper()
	var out []map[string]any
	total := -1
	for offset := 0; ; {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		page, _ := l.Ctl.With(t).JSON("GET", fmt.Sprintf("%s%soffset=%d&limit=200", path, sep, offset), nil, 200).(map[string]any)
		data, _ := page["data"].([]any)
		for _, v := range data {
			out = append(out, v.(map[string]any))
		}
		if tc, ok := page["totalCount"].(float64); ok {
			total = int(tc)
		}
		offset += len(data)
		if len(data) == 0 || (total >= 0 && offset >= total) {
			return out, total
		}
	}
}
