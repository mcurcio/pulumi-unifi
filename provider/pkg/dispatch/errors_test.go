package dispatch

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"testing"

	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

// reWire is what no returned error may hold (docs/design/public-surface.md
// I2): a URL, an API path or the framework's request path, a backend word.
var reWire = regexp.MustCompile(`https?://|/proxy/|/v1/|/v2/|/api/s/|/integration|requestPath|\b(classic|private|official)\b`)

// failingFramework refuses every call the way the framework words it.
type failingFramework struct {
	pulumirpc.UnimplementedResourceProviderServer
	err error
}

func (f *failingFramework) Configure(context.Context, *pulumirpc.ConfigureRequest) (*pulumirpc.ConfigureResponse, error) {
	return &pulumirpc.ConfigureResponse{}, nil
}

func (f *failingFramework) Create(context.Context, *pulumirpc.CreateRequest) (*pulumirpc.CreateResponse, error) {
	return nil, f.err
}

func (f *failingFramework) Invoke(context.Context, *pulumirpc.InvokeRequest) (*pulumirpc.InvokeResponse, error) {
	return nil, f.err
}

// TestNoWirePathInErrors: every error a resource or function returns names
// the operation and the public token, and no wire detail, whatever backend
// refused it: a v2 refusal, a classic refusal, a console that does not
// answer, and an error that still quotes a request path.
func TestNoWirePathInErrors(t *testing.T) {
	ctx := context.Background()
	check := func(what string, err error, want string) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: no error", what)
		}
		if reWire.MatchString(err.Error()) {
			t.Errorf("%s: the message names wire detail: %s", what, err)
		}
		if want != "" && !regexp.MustCompile(want).MatchString(err.Error()) {
			t.Errorf("%s: %q, want %s", what, err, want)
		}
	}

	d, _, srv := newDispatcher(t)
	// A key the console refuses: every engine backend's refusal (the
	// version read first, then the call itself).
	bad := edgeConfig(srv, "default")
	bad.Variables["unifi:config:apiKey"] = "not-the-key"
	if _, err := d.Configure(ctx, bad); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{fakectl.ThingToken, fakectl.CrewToken} {
		_, err := d.Create(ctx, &pulumirpc.CreateRequest{Urn: "urn:pulumi:dev::proj::" + tok + "::x",
			Properties: mustStruct(t, map[string]any{"name": "x"})})
		check("refused key "+tok, err, `^create fake:\w+: .*HTTP 401`)
	}
	if _, err := d.Configure(ctx, edgeConfig(srv, "default")); err != nil {
		t.Fatal(err)
	}
	// classic: a rate the pattern refuses.
	_, err := d.Create(ctx, &pulumirpc.CreateRequest{Urn: "urn:pulumi:dev::proj::" + fakectl.CrewToken + "::c",
		Properties: mustStruct(t, map[string]any{"name": "c", "rateMax": 1})})
	check("classic refusal", err, `^create fake:Crew: HTTP \d+`)

	// A console that does not answer.
	srv.Close()
	_, err = d.Create(ctx, &pulumirpc.CreateRequest{Urn: thingURN, Properties: mustStruct(t, map[string]any{"name": "t", "mode": "SLOW"})})
	check("no answer", err, `^create fake:Thing: `)

	// The framework side: a refusal whose body quotes its request path, and a
	// transport error naming the URL, as the framework glue may still pass
	// them (the last scrub).
	for name, ferr := range map[string]error{
		"refusal": errors.New(`HTTP 404: {"code":"api.err.NotFound","message":"not found","requestPath":"/integration/v1/sites/x/acl-rules/y"}`),
		"transport": fmt.Errorf("executing http request: %w", &url.Error{Op: "Post", URL: "https://127.0.0.1:9/proxy/network/integration/v1/sites/default/dns/policies",
			Err: errors.New("dial tcp 127.0.0.1:9: connect: connection refused")}),
	} {
		fd, err := NewDispatcher(&failingFramework{err: ferr}, "unifi", []byte(`{"name":"unifi"}`), fakectl.SurfaceJSON())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fd.Configure(ctx, &pulumirpc.ConfigureRequest{Variables: map[string]string{
			"unifi:config:apiKey": "k", "unifi:config:siteId": "88f7af54-0000-4000-8000-000000000001"}}); err != nil {
			t.Fatal(err)
		}
		_, err = fd.Create(ctx, &pulumirpc.CreateRequest{Urn: officialURN})
		check("framework "+name, err, `^create firewall:Zone: `)
		// A function never reaches the framework.
		_, err = fd.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: "unifi:acl:getIpv4Rule"})
		check("framework invoke "+name, err, `^invoke acl:getIpv4Rule: unknown function$`)
	}
}
