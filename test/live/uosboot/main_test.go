package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParsers(t *testing.T) {
	if s, err := isSetup([]byte(`{"isSetup":false,"owner":null}`)); err != nil || s {
		t.Errorf("isSetup(false) = %v, %v", s, err)
	}
	if s, err := isSetup([]byte(`{"isSetup":true}`)); err != nil || !s {
		t.Errorf("isSetup(true) = %v, %v", s, err)
	}
	for _, bad := range []string{`<html>loading</html>`, `{"name":"x"}`} {
		if _, err := isSetup([]byte(bad)); err == nil {
			t.Errorf("isSetup(%s): want an error", bad)
		}
	}
	if id, err := ownerID([]byte(`{"unique_id":"u-1","username":"o"}`)); err != nil || id != "u-1" {
		t.Errorf("ownerID = %q, %v", id, err)
	}
	if _, err := ownerID([]byte(`{"errors":["Validation error"]}`)); err == nil {
		t.Error("ownerID without unique_id: want an error")
	}
	if k, err := mintedKey([]byte(`{"code":1,"codeS":"SUCCESS","data":{"id":"k","full_api_key":"abc","masked_api_key":"a***c"}}`)); err != nil || k != "abc" {
		t.Errorf("mintedKey = %q, %v", k, err)
	}
	for _, bad := range []string{
		`{"code":-17,"codeS":"CODE_UNAUTHORIZED","msg":"no"}`,
		`{"code":1,"codeS":"SUCCESS","data":{"masked_api_key":"a***c"}}`,
		`not json secret-ish`,
	} {
		_, err := mintedKey([]byte(bad))
		if err == nil {
			t.Errorf("mintedKey(%s): want an error", bad)
		} else if strings.Contains(err.Error(), "secret-ish") {
			t.Errorf("mintedKey error echoes the body: %v", err)
		}
	}
}

func TestBodies(t *testing.T) {
	var s map[string]any
	if err := json.Unmarshal(setupBody("o", "p"), &s); err != nil {
		t.Fatal(err)
	}
	if s["username"] != "o" || s["password"] != "p" || s["name"] == "" || s["updateFirmware"] != false {
		t.Errorf("setup body %v", s)
	}
	if _, ok := s["ssoUser"]; ok {
		t.Error("setup body must not ask for a UI account")
	}
	var m map[string]any
	_ = json.Unmarshal(mintBody("k"), &m)
	if m["name"] != "k" || len(m) != 1 {
		t.Errorf("mint body %v", m)
	}
}

func TestNewPassword(t *testing.T) {
	a, err := newPassword()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := newPassword()
	if a == b || len(a) < 20 || !strings.ContainsAny(a, "!") || !strings.ContainsAny(a, "0123456789") {
		t.Errorf("weak or repeated passwords %d/%d chars", len(a), len(b))
	}
}

// fakeEdge mimics the measured flow: /api/system answers HTML, then JSON;
// setup and login set a TOKEN cookie; mint needs that cookie.
type fakeEdge struct {
	mu      sync.Mutex
	polls   int
	setUp   bool
	pass    string
	minted  int
	setupOK bool
	// refuseLogins makes the first logins after setup answer 403 (the
	// console applying its new configuration).
	refuseLogins int
}

func (f *fakeEdge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/system":
		f.polls++
		if f.polls < 3 {
			io.WriteString(w, "<html>loading</html>")
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"isSetup": f.setUp})
	case r.Method == http.MethodPost && r.URL.Path == "/api/setup":
		if f.setUp {
			w.WriteHeader(500)
			io.WriteString(w, `{"errors":["Device is already setup"]}`)
			return
		}
		f.setUp, f.pass = true, in["password"].(string)
		http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "setup-session", Path: "/"})
		io.WriteString(w, `{"unique_id":"owner-1","username":"`+in["username"].(string)+`"}`)
	case r.Method == http.MethodPost && r.URL.Path == "/api/auth/login":
		if in["password"] != f.pass || f.refuseLogins > 0 {
			f.refuseLogins--
			w.WriteHeader(403)
			io.WriteString(w, `{"error":{"code":403,"message":"Forbidden"}}`)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "login-session", Path: "/"})
		io.WriteString(w, `{"unique_id":"owner-1"}`)
	case r.Method == http.MethodPost && r.URL.Path == "/proxy/users/api/v2/user/owner-1/keys":
		if ck, err := r.Cookie("TOKEN"); err != nil || ck.Value != "login-session" {
			w.WriteHeader(401)
			return
		}
		f.minted++
		io.WriteString(w, `{"code":1,"codeS":"SUCCESS","data":{"id":"k1","name":"`+in["name"].(string)+`","full_api_key":"the-key"}}`)
	default:
		w.WriteHeader(404)
	}
}

func TestBootstrapFlow(t *testing.T) {
	f := &fakeEdge{}
	srv := httptest.NewTLSServer(f)
	defer srv.Close()
	c, err := newClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c.poll = 10 * time.Millisecond
	key, err := c.bootstrap(context.Background(), "o", "k", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if key != "the-key" || f.minted != 1 {
		t.Errorf("key %q, minted %d", key, f.minted)
	}
	// A second run against the now set-up controller refuses.
	c2, _ := newClient(srv.URL)
	if _, err := c2.bootstrap(context.Background(), "o", "k", time.Second); err == nil || !strings.Contains(err.Error(), "already set up") {
		t.Errorf("second bootstrap: %v", err)
	}
}

// TestLoginRetriesAfterSetup: a 403 right after setup is retried.
func TestLoginRetriesAfterSetup(t *testing.T) {
	f := &fakeEdge{refuseLogins: 3}
	srv := httptest.NewTLSServer(f)
	defer srv.Close()
	c, err := newClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c.poll = 10 * time.Millisecond
	key, err := c.bootstrap(context.Background(), "o", "k", 5*time.Second)
	if err != nil || key != "the-key" {
		t.Fatalf("bootstrap after 3 refused logins: %q, %v", key, err)
	}
	f2 := &fakeEdge{refuseLogins: loginTries + 1}
	srv2 := httptest.NewTLSServer(f2)
	defer srv2.Close()
	c2, _ := newClient(srv2.URL)
	c2.poll = time.Millisecond
	if _, err := c2.bootstrap(context.Background(), "o", "k", 5*time.Second); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Errorf("bootstrap with every login refused: %v, want the 403", err)
	}
}

func TestWaitTimesOut(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "<html>loading</html>")
	}))
	defer srv.Close()
	c, _ := newClient(srv.URL)
	c.poll = 10 * time.Millisecond
	if err := c.waitFresh(context.Background(), 50*time.Millisecond); err == nil {
		t.Error("want a timeout")
	}
}
