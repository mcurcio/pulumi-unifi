// Package controller is the controller-access layer (docs/design/private-binding.md
// §S2.2, L1): one HTTP client per configured controller (TLS policy, the
// X-API-Key header, 429 retry), the endpoint roots derived from apiHost, and the
// site resolver. Bindings build on it; it knows nothing about kinds, envelopes
// or lifecycles.
package controller

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"time"
)

// IntegrationBasePath is where the edge serves the official Integration API;
// spec paths (/v1/...) are relative to it.
const IntegrationBasePath = "/proxy/network/integration"

// NetworkBasePath is where the edge serves the Network application itself:
// the private v2 (/v2/api/site/{name}/...) and classic (/api/s/{name}/...)
// APIs (docs/design/private-binding.md §S2.6).
const NetworkBasePath = "/proxy/network"

// Client calls one controller. The zero value is not usable; use New.
type Client struct {
	// Host is apiHost: a bare host[:port] reached over https.
	Host string
	// apiKey is sent as X-API-Key. Never logged, never in an error.
	apiKey string
	http   *http.Client
	// Sleep waits between 429 retries (tests replace it).
	Sleep func(time.Duration)
	// MaxRetries is the number of retries after a 429.
	MaxRetries int
}

// Config is what the provider configuration gives the controller layer.
type Config struct {
	APIHost       string
	APIKey        string
	AllowInsecure bool
	// Transport overrides the TLS policy (tests); nil uses the default.
	Transport http.RoundTripper
}

// New builds a client. With AllowInsecure the transport skips TLS
// verification (self-signed controller certificates); otherwise the system
// trust store (or SSL_CERT_FILE) applies.
func New(c Config) *Client {
	rt := c.Transport
	if rt == nil {
		rt = Transport(c.AllowInsecure)
	}
	return &Client{Host: c.APIHost, apiKey: c.APIKey, http: &http.Client{Timeout: 60 * time.Second, Transport: rt},
		Sleep: time.Sleep, MaxRetries: 3}
}

// Transport is the one TLS policy of a controller connection: the
// framework's inner *http.Transport settings, with TLS verification off only
// when insecure (allowInsecure). The framework's client uses it too
// (provider/pkg/provider, allowInsecure), so the two clients differ only in
// the framework's own 429 wrapper.
func Transport(insecure bool) *http.Transport {
	t := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if insecure {
		t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // #nosec G402 -- opt-in allowInsecure for self-signed controller certs
	}
	return t
}

// HasKey reports whether an API key is configured.
func (c *Client) HasKey() bool { return c.apiKey != "" }

// IntegrationRoot is the official API root, e.g.
// https://192.168.1.1/proxy/network/integration.
func (c *Client) IntegrationRoot() (string, error) {
	if c.Host == "" {
		return "", fmt.Errorf("apiHost is not set (set unifi:apiHost or the UNIFI_API_HOST env var)")
	}
	return "https://" + c.Host + IntegrationBasePath, nil
}

// NetworkRoot is the Network application root the v2 and classic bindings
// append their paths to: the authenticated edge, https://<apiHost>/proxy/network
// (one connection model: the same apiKey and apiHost as every kind).
func (c *Client) NetworkRoot() (string, error) {
	if c.Host == "" {
		return "", fmt.Errorf("apiHost is not set (set unifi:apiHost or the UNIFI_API_HOST env var)")
	}
	return "https://" + c.Host + NetworkBasePath, nil
}

// ValidateHost checks apiHost: a bare host or host:port (or unset). A pasted
// URL (a scheme or a path) would silently corrupt every request URL, so it
// is refused at Configure with what to write instead.
func ValidateHost(host string) error {
	if strings.Contains(host, "/") {
		return fmt.Errorf("apiHost %q must be a bare host or host:port (no scheme, no path), e.g. \"192.168.1.1\" or \"unifi.example.com:443\"", host)
	}
	return nil
}

// ErrNoAPIKey is the one missing-key error, for every resource and function
// (docs/design/public-surface.md §5.1).
var ErrNoAPIKey = errors.New("unifi:apiKey (or UNIFI_APIKEY) is required")

// A request's method and URL are wire detail (docs/design/public-surface.md
// I2): no error message the user sees names them. Every error type here keeps
// them for the plugin log (Request).

// Error is a non-2xx answer: the status and a short server message (never an
// HTML page, never the request headers, never the request path).
type Error struct {
	Method, URL string
	Status      int
	// Code is the server's error code when the body carries one
	// (e.g. api.acl-rule.ordering.not-all-acl-rules-specified).
	Code    string
	Message string
}

func (e *Error) Error() string {
	msg := e.Message
	if e.Code != "" && !strings.Contains(msg, e.Code) {
		msg = e.Code + ": " + msg
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, msg)
}

// Request is the request that was refused, for the plugin log only.
func (e *Error) Request() string { return e.Method + " " + e.URL }

// TransportError is a request that got no answer (the console could not be
// reached, or TLS failed). Err never carries the URL.
type TransportError struct {
	Method, URL string
	Err         error
}

func (e *TransportError) Error() string { return "the console did not answer: " + e.Err.Error() }

func (e *TransportError) Unwrap() error { return e.Err }

// Request is the request that failed, for the plugin log only.
func (e *TransportError) Request() string { return e.Method + " " + e.URL }

// NewTransportError builds the error for a request that got no answer; the
// URL of a *url.Error is dropped from the message (kept for the log).
func NewTransportError(method, u string, err error) *TransportError {
	var ue *neturl.Error
	if errors.As(err, &ue) {
		if method == "" {
			method = ue.Op
		}
		if u == "" {
			u = ue.URL
		}
		err = ue.Err
	}
	return &TransportError{Method: strings.ToUpper(method), URL: u, Err: err}
}

// NewError is the error of a non-2xx answer (status and body).
func NewError(method, url string, status int, raw []byte) *Error {
	return newError(method, url, status, raw)
}

// Send sends one request and returns the status and body of the answer,
// whatever the status: the caller maps statuses to outcomes. It sets the
// X-API-Key header when a key is configured, and retries a 429 up to
// MaxRetries times, honouring Retry-After (seconds, capped at 30 s). Only a
// transport failure is an error; it never carries the key.
func (c *Client) Send(ctx context.Context, method, url string, body any) (int, []byte, error) {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		payload = b
	}
	for attempt := 0; ; attempt++ {
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, url, rd)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if c.apiKey != "" {
			req.Header.Set("X-API-Key", c.apiKey)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return 0, nil, NewTransportError(method, url, err)
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if rerr != nil {
			return resp.StatusCode, nil, NewTransportError(method, url, fmt.Errorf("reading the response: %w", rerr))
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < c.MaxRetries {
			c.Sleep(retryAfter(resp.Header.Get("Retry-After"), attempt))
			continue
		}
		return resp.StatusCode, raw, nil
	}
}

// Do sends one JSON request (through Send) and decodes a JSON answer into out
// (when out is non-nil and the body is non-empty). A non-2xx answer is an
// *Error.
func (c *Client) Do(ctx context.Context, method, url string, body, out any) error {
	status, raw, err := c.Send(ctx, method, url, body)
	if err != nil {
		return err
	}
	if status < 200 || status > 299 {
		return newError(method, url, status, raw)
	}
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decoding the console's answer: %w", err)
	}
	return nil
}

func retryAfter(h string, attempt int) time.Duration {
	if s, err := strconv.Atoi(strings.TrimSpace(h)); err == nil && s >= 0 {
		if s > 30 {
			s = 30
		}
		return time.Duration(s) * time.Second
	}
	return time.Duration(1<<attempt) * time.Second
}

// newError keeps the server's code and message from a JSON error body; a non-
// JSON body (an HTML error page) is reduced to its status text.
func newError(method, url string, status int, raw []byte) *Error {
	e := &Error{Method: method, URL: url, Status: status}
	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' && json.Unmarshal(trimmed, &body) == nil {
		e.Code, e.Message = body.Code, body.Message
		if e.Message == "" && body.Error != nil {
			e.Message = body.Error.Message
		}
	}
	if e.Message == "" {
		e.Message = http.StatusText(status)
		if len(trimmed) > 0 && trimmed[0] != '<' && len(trimmed) <= 300 {
			e.Message = string(trimmed)
		}
	}
	return e
}

// RetryTransport wraps a transport with the client's 429 policy (up to
// MaxRetries retries, honouring Retry-After, capped at 30 s), for a client
// this package does not build: the framework's, whose own 429 wrapper is lost
// when allowInsecure replaces its transport. A request whose body cannot be
// replayed is sent once.
func RetryTransport(inner http.RoundTripper) http.RoundTripper {
	return &retryTransport{inner: inner, sleep: time.Sleep, max: 3}
}

type retryTransport struct {
	inner http.RoundTripper
	sleep func(time.Duration)
	max   int
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		resp, err := t.inner.RoundTrip(req)
		if err != nil || resp.StatusCode != http.StatusTooManyRequests || attempt >= t.max || req.Body != nil && req.GetBody == nil {
			return resp, err
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		t.sleep(retryAfter(resp.Header.Get("Retry-After"), attempt))
		if req.GetBody != nil {
			b, err := req.GetBody()
			if err != nil {
				return nil, err
			}
			req = req.Clone(req.Context())
			req.Body = b
		}
	}
}

// Unwrap returns the wrapped transport (the TLS policy).
func (t *retryTransport) Unwrap() http.RoundTripper { return t.inner }
