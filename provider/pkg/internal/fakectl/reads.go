package fakectl

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
)

// Reads is an in-memory stand-in for the official API's read endpoints
// (/proxy/network/integration/...): objects by their item path, collections
// by their path, each collection answered in pages as the console does (the
// envelope {offset, limit, count, totalCount, data}; no window asked is the
// first DefaultLimit rows; limit is capped at 200). It serves TLS, requires
// an X-API-Key and records every request with its query.
type Reads struct {
	*httptest.Server
	Key string
	// DefaultLimit is the page size of a read that asks for no window
	// (default 25, the console's).
	DefaultLimit int

	mu      sync.Mutex
	objs    map[string]any
	colls   map[string][]any
	refusal map[string]refusal
	reqs    []Request
}

type refusal struct {
	status int
	code   string
}

// ReadsRoot is the path the official API's paths are under.
const ReadsRoot = "/proxy/network/integration"

// NewReads starts the fake.
func NewReads(key string) *Reads {
	r := &Reads{Key: key, DefaultLimit: 25, objs: map[string]any{}, colls: map[string][]any{}, refusal: map[string]refusal{}}
	r.Server = httptest.NewTLSServer(http.HandlerFunc(r.serve))
	return r
}

// Host is the host:port to configure as apiHost.
func (r *Reads) Host() string { return strings.TrimPrefix(r.URL, "https://") }

// PutObject serves obj on GET path (relative to ReadsRoot).
func (r *Reads) PutObject(path string, obj any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.objs[path] = obj
}

// PutCollection serves rows, in pages, on GET path.
func (r *Reads) PutCollection(path string, rows []any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.colls[path] = rows
}

// PutRefusal answers GET path with this status and error code.
func (r *Reads) PutRefusal(path string, status int, code string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refusal[path] = refusal{status, code}
}

// Requests returns the recorded requests and clears the log.
func (r *Reads) Requests() []Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.reqs
	r.reqs = nil
	return out
}

func (r *Reads) serve(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs = append(r.reqs, Request{Method: req.Method, Path: req.URL.Path, APIKey: req.Header.Get("X-API-Key"), UserAgent: req.UserAgent(), Query: req.URL.RawQuery})
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"statusCode": status, "code": code, "message": http.StatusText(status)})
	}
	if req.Header.Get("X-API-Key") != r.Key {
		fail(http.StatusUnauthorized, "api.authentication.missing-credentials")
		return
	}
	path, ok := strings.CutPrefix(req.URL.Path, ReadsRoot)
	if !ok || req.Method != http.MethodGet {
		fail(http.StatusNotFound, "api.request.missing-route")
		return
	}
	if rf, ok := r.refusal[path]; ok {
		fail(rf.status, rf.code)
		return
	}
	if o, ok := r.objs[path]; ok {
		_ = json.NewEncoder(w).Encode(o)
		return
	}
	rows, ok := r.colls[path]
	if !ok {
		fail(http.StatusNotFound, "api.resource-not-found")
		return
	}
	q := req.URL.Query()
	offset, limit := 0, r.DefaultLimit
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
}
