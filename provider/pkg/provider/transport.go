package provider

import (
	"net/http"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
)

// injectInsecureTransport replaces the client's transport with one that skips
// TLS verification: the controller layer's TLS policy (controller.Transport),
// which mirrors the framework's inner *http.Transport settings so only TLS
// verification changes. The framework builds its client with an unexported
// rateLimitTransport wrapper and exposes no transport setter, so the whole
// Transport is replaced; controller.RetryTransport puts the same 429 retry
// back, so allowInsecure behaves the same for every kind
// (docs/design/public-surface.md §4). The 404 observer (read.go) stays
// outermost.
func injectInsecureTransport(c *http.Client) {
	c.Transport = observeNotFound{controller.RetryTransport(controller.Transport(true))}
}
