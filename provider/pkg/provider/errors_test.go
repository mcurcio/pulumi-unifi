package provider

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"testing"

	pkgerrors "github.com/pkg/errors"
)

// TestPublicErrorDropsWireDetail: the framework's own error forms (as the
// live transcript shows them) come out as the status and the console's
// message, or the transport failure, with no URL and no request path
// (docs/design/public-surface.md I2).
func TestPublicErrorDropsWireDetail(t *testing.T) {
	reWire := regexp.MustCompile(`https?://|/proxy/|/v1/|/integration|requestPath`)
	cases := map[string]struct {
		err  error
		want string
	}{
		"not found": {pkgerrors.Errorf("http request failed (status: %s): %s", "404 ",
			`{"code":"api.err.NotFound","message":"Entity not found","requestPath":"/integration/v1/sites/88f7af54/acl-rules/00000000"}`),
			"HTTP 404: api.err.NotFound: Entity not found"},
		"transport": {pkgerrors.Wrap(&url.Error{Op: "Post", URL: "https://127.0.0.1:9/proxy/network/integration/v1/sites/default/dns/policies",
			Err: errors.New("dial tcp 127.0.0.1:9: connect: connection refused")}, "executing http request"),
			"the console did not answer: dial tcp 127.0.0.1:9: connect: connection refused"},
		"other": {fmt.Errorf("unknown resource type x"), "unknown resource type x"},
	}
	for name, c := range cases {
		got := publicError(c.err).Error()
		if got != c.want || reWire.MatchString(got) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if publicError(nil) != nil {
		t.Error("nil is not an error")
	}
}
