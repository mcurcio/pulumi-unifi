// Command uosboot completes the first-run setup of a fresh UniFi OS Server
// through its edge and mints an X-API-Key, with no UI and no seed
// (docs/research/private-api-model-source.md "Headless bootstrap probe"):
//
//  1. wait  GET  /api/system until it answers JSON; refuse a controller that
//     is already set up (the throwaway owner's password would be unknown)
//  2. setup POST /api/setup {name, username, password, ...} with a local owner
//     whose password is generated here and never leaves this process
//  3. login POST /api/auth/login (cookie TOKEN, held in memory)
//  4. mint  POST /proxy/users/api/v2/user/{unique_id}/keys {name}
//
// The minted key is the ONLY thing written to stdout (one line), so a caller
// captures it into its environment with KEY=$(uosboot ...); progress goes to
// stderr and never carries the key or the password. The controller serves a
// self-signed certificate, so TLS is not verified: point it only at a
// throwaway test controller.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"time"
)

func main() {
	host := flag.String("host", "127.0.0.1:11443", "the controller edge, host:port")
	user := flag.String("user", "e2e-owner", "the throwaway local owner's username")
	keyName := flag.String("key-name", "pulumi-unifi-e2e", "the minted key's name")
	wait := flag.Duration("wait", 10*time.Minute, "how long to wait for the edge")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), *wait+5*time.Minute)
	defer cancel()
	c, err := newClient("https://" + *host)
	if err != nil {
		fail(err)
	}
	key, err := c.bootstrap(ctx, *user, *keyName, *wait)
	if err != nil {
		fail(err)
	}
	fmt.Println(key)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "uosboot: ERROR:", err)
	os.Exit(1)
}

func logf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "uosboot: "+format+"\n", a...)
}

type client struct {
	base string
	http *http.Client
	// poll is the interval between edge readiness checks.
	poll time.Duration
}

func newClient(base string) (*client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // throwaway self-signed controller
	tr.Proxy = nil                                             // the edge is local; never send it through a proxy
	return &client{base: base, http: &http.Client{Jar: jar, Transport: tr, Timeout: 5 * time.Minute}, poll: 3 * time.Second}, nil
}

// bootstrap runs the four steps and returns the minted key.
func (c *client) bootstrap(ctx context.Context, user, keyName string, wait time.Duration) (string, error) {
	start := time.Now()
	if err := c.waitFresh(ctx, wait); err != nil {
		return "", err
	}
	logf("edge answers /api/system (not set up) after %s", time.Since(start).Round(time.Second))
	pass, err := newPassword()
	if err != nil {
		return "", err
	}
	t := time.Now()
	body, err := c.do(ctx, http.MethodPost, "/api/setup", setupBody(user, pass))
	if err != nil {
		return "", fmt.Errorf("setup: %w", err)
	}
	if _, err := ownerID(body); err != nil {
		return "", fmt.Errorf("setup: %w", err)
	}
	logf("setup done in %s", time.Since(t).Round(time.Second))
	body, err = c.login(ctx, user, pass)
	if err != nil {
		return "", fmt.Errorf("login: %w", err)
	}
	id, err := ownerID(body)
	if err != nil {
		return "", fmt.Errorf("login: %w", err)
	}
	logf("logged in as the owner")
	body, err = c.do(ctx, http.MethodPost, "/proxy/users/api/v2/user/"+url.PathEscape(id)+"/keys", mintBody(keyName))
	if err != nil {
		return "", fmt.Errorf("mint: %w", err)
	}
	key, err := mintedKey(body)
	if err != nil {
		return "", fmt.Errorf("mint: %w", err)
	}
	logf("minted key %q; bootstrap took %s", keyName, time.Since(start).Round(time.Second))
	return key, nil
}

// loginTries bounds the login retries (c.poll apart).
const loginTries = 20

// login logs the owner in. Right after setup the console can refuse the
// first logins with a bare 403 while it applies the new configuration
// (measured on a fresh 5.1.15 boot, 2026-11-28); a 403 is retried, c.poll
// apart, up to loginTries times. Any other error is final.
func (c *client) login(ctx context.Context, user, pass string) ([]byte, error) {
	var err error
	for i := 0; i < loginTries; i++ {
		var body []byte
		if body, err = c.do(ctx, http.MethodPost, "/api/auth/login", loginBody(user, pass)); err == nil {
			if i > 0 {
				logf("login accepted after %d refusals", i)
			}
			return body, nil
		}
		if !strings.Contains(err.Error(), "HTTP 403") {
			return nil, err
		}
		// The session cookie the setup answer may set is dropped before the
		// next try: a login is a fresh session (measured: a refusal that
		// outlasted 20 tries on two fresh boots in a row, 2026-11-29).
		if u, perr := url.Parse(c.base); perr == nil && i == 0 {
			logf("login refused (403) right after setup; %d cookie(s) held; retrying without them", len(c.http.Jar.Cookies(u)))
		}
		if jar, jerr := cookiejar.New(nil); jerr == nil {
			c.http.Jar = jar
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(c.poll):
		}
	}
	return nil, err
}

// waitFresh polls GET /api/system until it answers JSON, then requires
// isSetup=false.
func (c *client) waitFresh(ctx context.Context, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	var last error
	for {
		body, err := c.do(ctx, http.MethodGet, "/api/system", nil)
		if err == nil {
			setUp, perr := isSetup(body)
			if perr == nil {
				if setUp {
					return errors.New("the controller is already set up; uosboot needs a fresh one")
				}
				return nil
			}
			err = perr
		}
		last = err
		if time.Now().After(deadline) {
			return fmt.Errorf("edge not answering /api/system within %s: %w", wait, last)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.poll):
		}
	}
}

// do sends a JSON request and returns the body of a 2xx answer. An error
// carries the status and at most 300 bytes of the body, which on these
// endpoints never holds a credential (the mint answer is 2xx).
func (c *client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		if len(b) > 300 {
			b = b[:300]
		}
		return nil, fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, bytes.TrimSpace(b))
	}
	return b, nil
}

// newPassword returns a random password that meets UniFi OS's rules (upper,
// lower, digit, symbol; well over 8 characters).
func newPassword() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "Uo1!" + base64.RawURLEncoding.EncodeToString(b), nil
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// setupBody is the first-run wizard's payload for a local owner, offline:
// no UI account (ssoUser), no firmware update, no diagnostics.
func setupBody(user, pass string) []byte {
	return mustJSON(map[string]any{
		"name":            "pulumi-unifi-e2e",
		"username":        user,
		"password":        pass,
		"country":         840,
		"timezone":        "Etc/UTC",
		"updateFirmware":  false,
		"sendDiagnostics": "none",
	})
}

func loginBody(user, pass string) []byte {
	return mustJSON(map[string]any{"username": user, "password": pass, "rememberMe": false})
}

// mintBody names the key; no expired_at, so it does not expire.
func mintBody(name string) []byte { return mustJSON(map[string]any{"name": name}) }

// isSetup reads /api/system's isSetup flag.
func isSetup(body []byte) (bool, error) {
	var v struct {
		IsSetup *bool `json:"isSetup"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return false, fmt.Errorf("/api/system: not JSON: %w", err)
	}
	if v.IsSetup == nil {
		return false, errors.New("/api/system: no isSetup field")
	}
	return *v.IsSetup, nil
}

// ownerID reads the owner's unique_id from a setup or login answer.
func ownerID(body []byte) (string, error) {
	var v struct {
		UniqueID string `json:"unique_id"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return "", fmt.Errorf("answer is not JSON: %w", err)
	}
	if v.UniqueID == "" {
		return "", errors.New("answer carries no unique_id")
	}
	return v.UniqueID, nil
}

// mintedKey reads full_api_key from the users service's mint answer
// ({code:1, codeS:"SUCCESS", data:{full_api_key, ...}}). The error never
// includes the body.
func mintedKey(body []byte) (string, error) {
	var v struct {
		CodeS string `json:"codeS"`
		Msg   string `json:"msg"`
		Data  struct {
			FullAPIKey string `json:"full_api_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return "", errors.New("answer is not JSON")
	}
	if v.CodeS != "SUCCESS" {
		return "", fmt.Errorf("users service answered %q (%s)", v.CodeS, v.Msg)
	}
	if v.Data.FullAPIKey == "" {
		return "", errors.New("answer carries no full_api_key")
	}
	return v.Data.FullAPIKey, nil
}
