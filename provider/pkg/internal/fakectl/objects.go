package fakectl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Objects is an in-memory stand-in for the official API's collections
// (/proxy/network/integration/...), for the wire transcripts of the
// resources (contract-first.md §8 step 4): a collection answers GET in pages
// (the envelope {offset, limit, count, totalCount, data}; no window asked is
// the first 25 rows; limit is capped at 200) and POST (a new object, with
// its id and the response-only metadata, answered whole); an object (the
// collection's path, then its id) answers GET, PUT (a replace: what the body
// leaves out is gone, the id and metadata stay, measured on the console),
// and DELETE; an unknown object is 404. It serves TLS, requires an
// X-API-Key and records every request with its query and decoded body.
type Objects struct {
	*httptest.Server
	Key string
	// Classic, when set, serves the Network application's classic API
	// behind the same edge: a request under /proxy/network/api/s/ goes to
	// it (recorded here too, in order with the rest), as Start's site and
	// collections serve it (its own site name, its stat/sysinfo version).
	Classic *Server

	mu    sync.Mutex
	colls map[string][]map[string]any // collection path (under ReadsRoot) -> rows, in order
	next  int
	reqs  []Request
}

// NewObjects starts the fake with no collection.
func NewObjects(key string) *Objects {
	o := &Objects{Key: key, colls: map[string][]map[string]any{}}
	o.Server = httptest.NewTLSServer(http.HandlerFunc(o.serve))
	return o
}

// Host is the host:port to configure as apiHost.
func (o *Objects) Host() string { return strings.TrimPrefix(o.URL, "https://") }

// AddCollection serves an (empty) collection on path (under ReadsRoot).
func (o *Objects) AddCollection(path string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, ok := o.colls[path]; !ok {
		o.colls[path] = []map[string]any{}
	}
}

// Add stores an object as the console holds it (one the console made on its
// own, an adopted device), bypassing the API, and returns its id (the
// object's own, or a new one).
func (o *Objects) Add(coll string, obj map[string]any) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	row := clone(obj)
	id, _ := row["id"].(string)
	if id == "" {
		o.next++
		id = fmt.Sprintf("00000000-0000-4000-8000-%012d", o.next)
		row["id"] = id
	}
	o.colls[coll] = append(o.colls[coll], row)
	return id
}

// Count is the number of objects a collection holds.
func (o *Objects) Count(coll string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.colls[coll])
}

// Set changes fields of a live object out of band (as the UI would).
func (o *Objects) Set(coll, id string, fields map[string]any) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, r := range o.colls[coll] {
		if r["id"] == id {
			for k, v := range fields {
				r[k] = v
			}
		}
	}
}

// Requests returns the recorded requests and clears the log.
func (o *Objects) Requests() []Request {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := o.reqs
	o.reqs = nil
	return out
}

func (o *Objects) serve(w http.ResponseWriter, req *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var body any
	raw, _ := io.ReadAll(req.Body)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	o.reqs = append(o.reqs, Request{Method: req.Method, Path: req.URL.Path, APIKey: req.Header.Get("X-API-Key"), UserAgent: req.UserAgent(),
		Query: req.URL.RawQuery, Body: body})
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"statusCode": status, "code": code, "message": http.StatusText(status)})
	}
	if req.Header.Get("X-API-Key") != o.Key {
		fail(http.StatusUnauthorized, "api.authentication.missing-credentials")
		return
	}
	if rest, ok := strings.CutPrefix(req.URL.Path, "/proxy/network"); ok && o.Classic != nil && strings.HasPrefix(rest, "/api/s/") {
		r2 := req.Clone(req.Context())
		r2.URL.Path, r2.Body = rest, io.NopCloser(bytes.NewReader(raw))
		o.Classic.serve(w, r2)
		return
	}
	path, _ := strings.CutPrefix(req.URL.Path, ReadsRoot)
	if rows, ok := o.colls[path]; ok {
		switch req.Method {
		case http.MethodGet:
			q := req.URL.Query()
			offset, limit := 0, 25
			if v := q.Get("offset"); v != "" {
				offset, _ = strconv.Atoi(v)
			}
			if v := q.Get("limit"); v != "" {
				limit, _ = strconv.Atoi(v)
			}
			if limit > 200 {
				limit = 200
			}
			page := []any{}
			for i := offset; i < len(rows) && i < offset+limit; i++ {
				page = append(page, rows[i])
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"offset": offset, "limit": limit, "count": len(page),
				"totalCount": len(rows), "data": page})
		case http.MethodPost:
			sent, ok := body.(map[string]any)
			if !ok {
				fail(http.StatusBadRequest, "api.request.error")
				return
			}
			obj := map[string]any{}
			for k, v := range sent {
				obj[k] = v
			}
			o.next++
			obj["id"] = fmt.Sprintf("00000000-0000-4000-8000-%012d", o.next)
			obj["metadata"] = map[string]any{"origin": "USER_DEFINED"}
			o.colls[path] = append(rows, obj)
			_ = json.NewEncoder(w).Encode(obj)
		default:
			fail(http.StatusMethodNotAllowed, "api.request.method-not-allowed")
		}
		return
	}
	i := strings.LastIndex(path, "/")
	coll, id := path[:i], path[i+1:]
	rows, ok := o.colls[coll]
	at := -1
	for n, r := range rows {
		if r["id"] == id {
			at = n
		}
	}
	if !ok || at < 0 {
		fail(http.StatusNotFound, "api.resource-not-found")
		return
	}
	switch req.Method {
	case http.MethodGet:
		_ = json.NewEncoder(w).Encode(rows[at])
	case http.MethodPut:
		obj, ok := body.(map[string]any)
		if !ok {
			fail(http.StatusBadRequest, "api.request.error")
			return
		}
		next := map[string]any{"id": id, "metadata": rows[at]["metadata"]}
		for k, v := range obj {
			if k != "id" && k != "metadata" {
				next[k] = v
			}
		}
		rows[at] = next
		_ = json.NewEncoder(w).Encode(next)
	case http.MethodDelete:
		o.colls[coll] = append(rows[:at:at], rows[at+1:]...)
		w.WriteHeader(http.StatusOK)
	default:
		fail(http.StatusMethodNotAllowed, "api.request.method-not-allowed")
	}
}

// Collections lists the served collection paths, sorted.
func (o *Objects) Collections() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]string, 0, len(o.colls))
	for c := range o.colls {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}
