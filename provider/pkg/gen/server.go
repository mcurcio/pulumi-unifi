package gen

import (
	"fmt"

	"github.com/getkin/kin-openapi/openapi3"
)

const (
	// integrationBasePath is the absolute path prefix the controller serves
	// the official API under. The pinned spec ships a relative
	// "/integration" server.
	integrationBasePath = "/proxy/network/integration"
	// placeholderHost is a stand-in host in the mock's server URL: the mock
	// serves any host.
	placeholderHost = "localhost"
	// expectedServerURL is the exact relative server URL the pinned spec is
	// expected to ship. rewriteServerURL errors if the incoming server
	// differs, so an upstream change to the base path (e.g. /v2/integration)
	// is loud instead of 404-ing every mock request.
	expectedServerURL = "/integration"
)

// rewriteServerURL replaces the relative "/integration" server with an
// absolute URL ending in the controller's base path, the path the provider
// requests (controller.Client) and the Prism mock must serve.
//
// It first asserts the incoming server is exactly the expected relative
// URL; an entirely absent server is tolerated.
func rewriteServerURL(doc *openapi3.T) error {
	absolute := "https://" + placeholderHost + integrationBasePath
	if len(doc.Servers) == 0 {
		doc.Servers = openapi3.Servers{&openapi3.Server{URL: absolute}}
		return nil
	}
	if got := doc.Servers[0].URL; got != expectedServerURL {
		return fmt.Errorf("spec server URL %q is not the expected relative %q; the base path may have moved — re-evaluate rewriteServerURL on this spec bump", got, expectedServerURL)
	}
	doc.Servers[0].URL = absolute
	return nil
}
