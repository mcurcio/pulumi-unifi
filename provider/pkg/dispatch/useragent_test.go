package dispatch

import (
	"context"
	"strings"
	"testing"

	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

// TestEveryRequestNamesTheProvider: through the plugin's gRPC surface,
// every request to the console carries User-Agent pulumi-unifi/<version>,
// on every backend the engine routes to: the site resolution at Configure
// and an official read, a v2 kind's lifecycle and a classic kind's. The
// expected value is controller.UserAgent(), never a frozen version, so a
// release changes nothing here.
func TestEveryRequestNamesTheProvider(t *testing.T) {
	ctx := context.Background()
	d, srv := newDispatcher(t)
	t.Setenv("UNIFI_APIKEY", "")
	t.Setenv("UNIFI_API_HOST", "")
	if _, err := d.Configure(ctx, edgeConfig(srv, "default")); err != nil {
		t.Fatal(err)
	}
	if _, err := invoke(t, d, fakectl.SpotsToken, map[string]any{"siteId": "default"}); err != nil {
		t.Fatal(err)
	}
	thing, err := d.Create(ctx, &pulumirpc.CreateRequest{Urn: thingURN, Properties: mustStruct(t, map[string]any{"name": "ua-thing", "mode": "SLOW"})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Delete(ctx, &pulumirpc.DeleteRequest{Urn: thingURN, Id: thing.Id}); err != nil {
		t.Fatal(err)
	}
	crewURN := "urn:pulumi:dev::proj::" + fakectl.CrewToken + "::c"
	crew, err := d.Create(ctx, &pulumirpc.CreateRequest{Urn: crewURN, Properties: mustStruct(t, map[string]any{"name": "ua-crew", "rateMax": 300})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Delete(ctx, &pulumirpc.DeleteRequest{Urn: crewURN, Id: crew.Id}); err != nil {
		t.Fatal(err)
	}

	want := controller.UserAgent()
	if !strings.HasPrefix(want, "pulumi-unifi/") || want == "pulumi-unifi/" {
		t.Fatalf("UserAgent() = %q, want pulumi-unifi/<version>", want)
	}
	seen := map[string]bool{}
	for _, r := range srv.Requests() {
		switch {
		case strings.HasPrefix(r.Path, "/integration/"):
			seen["official"] = true
		case strings.HasPrefix(r.Path, "/v2/"):
			seen["v2"] = true
		case strings.HasPrefix(r.Path, "/api/s/"):
			seen["classic"] = true
		}
		if r.UserAgent != want {
			t.Errorf("%s %s: User-Agent %q, want %q", r.Method, r.Path, r.UserAgent, want)
		}
	}
	for _, api := range []string{"official", "v2", "classic"} {
		if !seen[api] {
			t.Errorf("no %s request was sent: the test no longer covers it (%v)", api, seen)
		}
	}
}
