package harness

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"
)

// Controller sends raw requests to the console edge (https://<Host>), with
// the key, as the independent check of what the provider did. It knows the
// three wire roots and nothing about any kind.
type Controller struct {
	T    testing.TB
	Host string // the edge, e.g. 127.0.0.1:11443
	Key  string // X-API-Key; never logged
	HTTP *http.Client
}

// NewController returns a Controller for the throwaway controller's edge,
// whose certificate is self-signed (as the provider's allowInsecure accepts).
func NewController(t testing.TB, host, key string) *Controller {
	return &Controller{T: t, Host: host, Key: key, HTTP: &http.Client{Timeout: 60 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}} // #nosec G402 -- throwaway local controller
}

// With is the controller reporting to t: a raw call made from a subtest (a
// step, a suite, a cleanup) must fail that subtest, never the test that
// built the controller (FailNow on a parent from a child goroutine panics
// the whole binary and loses the report).
func (c *Controller) With(t testing.TB) *Controller {
	cc := *c
	cc.T = t
	return &cc
}

// The wire roots behind the edge.
const (
	OfficialRoot = "/proxy/network/integration"
	NetworkRoot  = "/proxy/network"
)

// Do sends one request to path (from the edge root) with the key.
func (c *Controller) Do(method, path string, body any) (int, []byte) {
	c.T.Helper()
	return c.DoKey(method, path, body, true)
}

// DoKey is Do; withKey=false omits the key (the edge must refuse it).
func (c *Controller) DoKey(method, path string, body any, withKey bool) (int, []byte) {
	c.T.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.T.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "https://"+c.Host+path, rd)
	if err != nil {
		c.T.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if withKey && c.Key != "" {
		req.Header.Set("X-API-Key", c.Key)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		c.T.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

// JSON sends one request, requires the status want and decodes the body
// (nil for an empty body) into a value of type any.
func (c *Controller) JSON(method, path string, body any, want int) any {
	c.T.Helper()
	code, b := c.Do(method, path, body)
	if code != want {
		c.T.Fatalf("%s %s: %d %.400s (want %d)", method, path, code, b, want)
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		c.T.Fatalf("%s %s: %v: %.400s", method, path, err, b)
	}
	return out
}

// Site is the first site the official API lists: its UUID and its name
// (internalReference, e.g. "default").
type Site struct{ ID, Name string }

// FirstSite reads the official sites list.
func (c *Controller) FirstSite() Site {
	c.T.Helper()
	code, b := c.Do("GET", OfficialRoot+"/v1/sites", nil)
	var sites struct {
		Data []struct {
			ID                string `json:"id"`
			InternalReference string `json:"internalReference"`
		} `json:"data"`
	}
	if code != 200 || json.Unmarshal(b, &sites) != nil || len(sites.Data) == 0 {
		c.T.Fatalf("GET sites: %d %.300s", code, b)
	}
	return Site{ID: sites.Data[0].ID, Name: sites.Data[0].InternalReference}
}
