package controller

import (
	"context"
	"net/http"
	"testing"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/version"
)

// TestUserAgent: every request names the provider and the version the
// linker injected (the Pulumi Registry's requirement), whatever the
// transport (the TLS policy, or a round tripper of the caller's own).
func TestUserAgent(t *testing.T) {
	saved := version.Version
	t.Cleanup(func() { version.Version = saved })
	version.Version = "9.8.7-test"
	if got := UserAgent(); got != "pulumi-unifi/9.8.7-test" {
		t.Fatalf("UserAgent() = %q", got)
	}
	var got []string
	c, srv := tlsClient(t, func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.UserAgent())
		_, _ = w.Write([]byte(`{}`))
	}, "k")
	root, _ := c.IntegrationRoot()
	if err := c.Do(context.Background(), "POST", root+"/v1/x", map[string]any{"a": 1}, nil); err != nil {
		t.Fatal(err)
	}
	own := New(Config{APIHost: c.Host, APIKey: "k", Transport: srv.Client().Transport})
	if _, _, err := own.Send(context.Background(), "GET", root+"/v1/x", nil); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "pulumi-unifi/9.8.7-test" || got[1] != got[0] {
		t.Errorf("User-Agent sent %q, want pulumi-unifi/9.8.7-test on each", got)
	}
}
