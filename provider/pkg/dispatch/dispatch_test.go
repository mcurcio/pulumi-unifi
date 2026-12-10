package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	pbempty "github.com/golang/protobuf/ptypes/empty"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/binding/classic"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

const (
	thingURN    = "urn:pulumi:dev::proj::unifi-native:fake:Thing::t1"
	officialURN = "urn:pulumi:dev::proj::unifi-native:firewall:Zone::z1"
	missingURN  = "urn:pulumi:dev::proj::unifi:network:Nope::n1"
)

// edgeConfig is the one connection model aimed at a fakectl edge: apiHost,
// the (fake) key, a site, and allowInsecure for its self-signed cert.
func edgeConfig(srv *fakectl.Server, site string) *pulumirpc.ConfigureRequest {
	return &pulumirpc.ConfigureRequest{Variables: map[string]string{
		"unifi-native:config:apiHost": srv.Host(), "unifi-native:config:apiKey": fakectl.EdgeKey,
		"unifi-native:config:siteId": site, "unifi-native:config:allowInsecure": "true"}}
}

func mustStruct(t *testing.T, m map[string]any) *structpb.Struct {
	t.Helper()
	s, err := plugin.MarshalProperties(resource.NewPropertyMapFromMap(m), plugin.MarshalOptions{KeepSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newDispatcher(t *testing.T) (*Dispatcher, *fakectl.Server) {
	t.Helper()
	srv := fakectl.StartEdge("default")
	t.Cleanup(srv.Close)
	d, err := NewDispatcher("unifi-native", "0.0.0-test", []byte(`{"name":"unifi-native"}`), fakectl.SurfaceJSON())
	if err != nil {
		t.Fatal(err)
	}
	return d, srv
}

func TestDispatcherConfigAndRouting(t *testing.T) {
	ctx := context.Background()
	d, srv := newDispatcher(t)
	t.Setenv("UNIFI_APIKEY", "")
	t.Setenv("UNIFI_API_HOST", "")

	if s, _ := d.GetSchema(ctx, &pulumirpc.GetSchemaRequest{}); s.Schema != `{"name":"unifi-native"}` {
		t.Errorf("GetSchema must return the one schema, got %s", s.Schema)
	}
	if info, _ := d.GetPluginInfo(ctx, &pbempty.Empty{}); info.Version != "0.0.0-test" {
		t.Errorf("plugin version %q", info.Version)
	}
	if c, _ := d.CheckConfig(ctx, &pulumirpc.CheckRequest{News: mustStruct(t, map[string]any{"siteId": "x"})}); c.GetInputs().GetFields()["siteId"].GetStringValue() != "x" {
		t.Errorf("CheckConfig keeps the configuration: %v", c)
	}
	if df, _ := d.DiffConfig(ctx, &pulumirpc.DiffRequest{}); df.GetChanges() != pulumirpc.DiffResponse_DIFF_UNKNOWN || len(df.GetReplaces()) != 0 {
		t.Errorf("DiffConfig: %v", df)
	}

	// Configure without an apiKey: nothing is served, every kind gets the
	// one missing-key error (one connection model).
	if _, err := d.Configure(ctx, &pulumirpc.ConfigureRequest{Variables: map[string]string{"unifi-native:config:apiHost": srv.Host()}}); err != nil {
		t.Fatal(err)
	}
	for _, urn := range []string{officialURN, thingURN} {
		if _, err := d.Create(ctx, &pulumirpc.CreateRequest{Urn: urn}); err == nil || err.Error() != "unifi-native:apiKey (or UNIFI_APIKEY) is required" {
			t.Errorf("%s without a key: %v", urn, err)
		}
	}
	if _, err := d.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: "unifi-native:index:listSites"}); err == nil || !strings.Contains(err.Error(), "apiKey") {
		t.Errorf("a function without a key: %v", err)
	}

	// A pasted URL as apiHost fails Configure, naming what to write.
	cfg := edgeConfig(srv, "default")
	cfg.Variables["unifi-native:config:apiHost"] = "https://" + srv.Host() + "/"
	if _, err := d.Configure(ctx, cfg); err == nil || !strings.Contains(err.Error(), "must be a bare host or host:port") {
		t.Errorf("a URL apiHost: %v", err)
	}

	// With the key: every binding is configured from the same values,
	// through the authenticated edge.
	if _, err := d.Configure(ctx, edgeConfig(srv, "default")); err != nil {
		t.Fatal(err)
	}
	if d.v2.BaseURL != "https://"+srv.Host()+"/proxy/network" || d.v2.Site != "default" || !d.v2.Ctl.HasKey() || *d.classic != v2Conn(d) {
		t.Errorf("bindings %+v %+v", d.v2, d.classic)
	}

	// Private lifecycle through the gRPC surface.
	in := mustStruct(t, map[string]any{"name": "t1", "mode": "SLOW"})
	chk, err := d.Check(ctx, &pulumirpc.CheckRequest{Urn: thingURN, News: in})
	if err != nil || len(chk.Failures) != 0 {
		t.Fatalf("check: %v %v", chk, err)
	}
	cr, err := d.Create(ctx, &pulumirpc.CreateRequest{Urn: thingURN, Properties: in})
	if err != nil {
		t.Fatal(err)
	}
	if cr.Id == "" || strings.Contains(cr.Id, ":") || srv.Count("things") != 1 {
		t.Fatalf("create: %v (want the canonical id)", cr)
	}
	// The outputs record the site the object was written to, as its id,
	// though the inputs set none (TestDiffEffectiveSite compares with it).
	if got := cr.Properties.GetFields()["siteId"].GetStringValue(); got != fakectl.EdgeSiteUUID {
		t.Errorf("create outputs' siteId %q, want the provider's site id %s", got, fakectl.EdgeSiteUUID)
	}
	rr, err := d.Read(ctx, &pulumirpc.ReadRequest{Urn: thingURN, Id: cr.Id, Inputs: in, Properties: cr.Properties})
	if err != nil || rr.Id != cr.Id || len(rr.Inputs.GetFields()) != 2 {
		t.Fatalf("read: %v %v", rr, err)
	}
	if got := rr.Properties.GetFields()["siteId"].GetStringValue(); got != fakectl.EdgeSiteUUID {
		t.Errorf("read outputs' siteId %q, want %s", got, fakectl.EdgeSiteUUID)
	}
	// A declared secret input stays secret through a refresh (the engine
	// does not re-apply secretness for a provider that accepts secrets).
	sec := mustStruct(t, map[string]any{"name": "t1", "mode": "SLOW", "psk": "s3cret"})
	sr, err := d.Read(ctx, &pulumirpc.ReadRequest{Urn: thingURN, Id: cr.Id, Inputs: sec, Properties: cr.Properties})
	if err != nil {
		t.Fatal(err)
	}
	for name, st := range map[string]*structpb.Struct{"inputs": sr.Inputs, "properties": sr.Properties} {
		got, err := plugin.UnmarshalProperties(st, marshalOpts)
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := got["psk"]; !ok || !v.IsSecret() {
			t.Errorf("%s: psk must stay a secret after a refresh: %v", name, got["psk"])
		}
	}
	news := mustStruct(t, map[string]any{"name": "t1", "mode": "FAST"})
	df, err := d.Diff(ctx, &pulumirpc.DiffRequest{Urn: thingURN, Id: cr.Id, OldInputs: in, News: news})
	if err != nil || df.Changes != pulumirpc.DiffResponse_DIFF_SOME || df.DetailedDiff["mode"].Kind != pulumirpc.PropertyDiff_UPDATE {
		t.Fatalf("diff: %v %v", df, err)
	}
	codeChange := mustStruct(t, map[string]any{"name": "t1", "mode": "SLOW", "code": "ABC"})
	df, _ = d.Diff(ctx, &pulumirpc.DiffRequest{Urn: thingURN, Id: cr.Id, OldInputs: in, News: codeChange})
	if df.DetailedDiff["code"].Kind != pulumirpc.PropertyDiff_ADD_REPLACE || len(df.Replaces) != 1 {
		t.Errorf("createOnly diff: %v", df)
	}
	if _, err := d.Update(ctx, &pulumirpc.UpdateRequest{Urn: thingURN, Id: cr.Id, OldInputs: in, News: news}); err != nil {
		t.Fatal(err)
	}
	if got := srv.Object("things", cr.Id); got["mode"] != "FAST" {
		t.Errorf("after update %v", got)
	}
	// A legacy private: id still reads, and Read returns the canonical id.
	lg, err := d.Read(ctx, &pulumirpc.ReadRequest{Urn: thingURN, Id: "private:" + cr.Id, Inputs: news, Properties: cr.Properties})
	if err != nil || lg.Id != cr.Id {
		t.Errorf("a legacy id: %v %v", lg, err)
	}
	// Import by natural key (no inputs, no properties).
	imp, err := d.Read(ctx, &pulumirpc.ReadRequest{Urn: thingURN, Id: "t1"})
	if err != nil || imp.Id != cr.Id {
		t.Fatalf("import: %v %v", imp, err)
	}
	if _, err := d.Delete(ctx, &pulumirpc.DeleteRequest{Urn: thingURN, Id: cr.Id}); err != nil {
		t.Fatal(err)
	}
	if srv.Count("things") != 0 {
		t.Error("not deleted")
	}
	gone, err := d.Read(ctx, &pulumirpc.ReadRequest{Urn: thingURN, Id: cr.Id, Inputs: in})
	if err != nil || gone.Id != "" {
		t.Errorf("a gone object reads as empty: %v %v", gone, err)
	}
	// A token the surface does not list is unknown: there is one runtime.
	for _, urn := range []string{missingURN, officialURN} {
		if _, err := d.Create(ctx, &pulumirpc.CreateRequest{Urn: urn}); err == nil || !strings.HasPrefix(err.Error(), "unknown resource type ") {
			t.Errorf("an unlisted token %s: %v", urn, err)
		}
	}
	// Preview never calls the controller.
	srv.Requests()
	if _, err := d.Create(ctx, &pulumirpc.CreateRequest{Urn: thingURN, Properties: in, Preview: true}); err != nil {
		t.Fatal(err)
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("preview made %d requests", n)
	}
}

// The Network root is the authenticated edge on apiHost (there is no other).
func TestDispatcherNetworkRootIsTheEdge(t *testing.T) {
	d, _ := newDispatcher(t)
	if _, err := d.Configure(context.Background(), &pulumirpc.ConfigureRequest{Variables: map[string]string{
		"unifi-native:config:apiHost": "192.0.2.1", "unifi-native:config:apiKey": "k"}}); err != nil {
		t.Fatal(err)
	}
	if got := d.v2.BaseURL; got != "https://192.0.2.1/proxy/network" {
		t.Errorf("base URL %s", got)
	}
}

// v2Conn is the v2 binding's connection as a classic binding: both private
// bindings share one controller client, site and resolver.
func v2Conn(d *Dispatcher) classic.Binding {
	return classic.Binding{BaseURL: d.v2.BaseURL, Site: d.v2.Site, Ctl: d.v2.Ctl, Sites: d.v2.Sites}
}

// One surface, one engine: every engine kind routes to the engine side by
// side, whichever backend serves it, and they share one id rule.
func TestDispatcherRoutesEveryEngineKindByTheSurface(t *testing.T) {
	var mixed map[string]any
	if err := json.Unmarshal(fakectl.SurfaceJSON(), &mixed); err != nil {
		t.Fatal(err)
	}
	var ord map[string]any
	if err := json.Unmarshal([]byte(orderingSurface), &ord); err != nil {
		t.Fatal(err)
	}
	mixed["kinds"] = append(mixed["kinds"].([]any), ord["kinds"].([]any)...)
	b, _ := json.Marshal(mixed)
	d, err := NewDispatcher("unifi-native", "0.0.0-test", []byte(`{}`), b)
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{fakectl.ThingToken, fakectl.CrewToken, "unifi-native:acl:RuleOrdering"} {
		k := d.served("urn:pulumi:dev::proj::" + tok + "::x")
		if k == nil {
			t.Fatalf("%s is not routed to the engine", tok)
		}
		// One id rule for every kind: the canonical id, no backend prefix.
		if got := d.engine.StoredID(k, "x"); got != "x" {
			t.Errorf("%s: stored id %s, want x", tok, got)
		}
	}
	if got := d.Surface().VersionCoupled(); len(got) != 5 {
		t.Errorf("version-coupled tokens %v", got)
	}
}

// TestOneSiteResolver (docs/design/public-surface.md §4, §9.2): a site name is
// resolved once, by the one resolver every binding shares.
func TestOneSiteResolver(t *testing.T) {
	ctx := context.Background()
	d, srv := newDispatcher(t)
	t.Setenv("UNIFI_SITEID", "")
	if _, err := d.Configure(ctx, edgeConfig(srv, "default")); err != nil {
		t.Fatal(err)
	}
	if got, err := d.v2.Sites.UUID(ctx, "default"); err != nil || got != fakectl.EdgeSiteUUID {
		t.Errorf("the engine kinds resolve %q %v", got, err)
	}
	n := 0
	for _, r := range srv.Requests() {
		if strings.HasSuffix(r.Path, "/integration/v1/sites") {
			n++
		}
	}
	if d.v2.Sites != d.classic.Sites || n != 1 {
		t.Errorf("one resolver, one site list per Configure: shared %v, %d lists", d.v2.Sites == d.classic.Sites, n)
	}
}

// TestUnknownSiteFailsEveryResource (docs/design/public-surface.md §4): a
// site name the console does not have fails every resource with the one
// resolver's message naming the
// site, before any request uses it; functions, which take the site as an
// argument, are not affected. Measured live before the fix
// (test/regression config:siteId/unknown): a framework kind sent the name on
// as the site id (400 "'no-such-site' is not a valid 'siteId' value") and an
// engine kind read the version under it (401 api.err.NoSiteContext).
func TestUnknownSiteFailsEveryResource(t *testing.T) {
	ctx := context.Background()
	for _, site := range []string{"no-such-site", "No Such Site"} {
		d, srv := newDispatcher(t)
		if _, err := d.Configure(ctx, edgeConfig(srv, site)); err != nil {
			t.Fatalf("%s: Configure: %v (a resource reports the site, not Configure)", site, err)
		}
		want := fmt.Sprintf("site %q not found on the controller", site)
		for _, urn := range []string{thingURN, "urn:pulumi:dev::proj::" + fakectl.CrewToken + "::c1"} {
			_, cerr := d.Check(ctx, &pulumirpc.CheckRequest{Urn: urn})
			_, err := d.Create(ctx, &pulumirpc.CreateRequest{Urn: urn})
			for what, e := range map[string]error{"Check": cerr, "Create": err} {
				if e == nil || !strings.Contains(e.Error(), want) {
					t.Errorf("%s: %s %s: %v; want %q", site, what, urn, e, want)
				}
			}
		}
		// A function that reads no site is not concerned; a site-scoped one
		// without a siteId reads the provider's, which the console lacks.
		if _, err := d.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: fakectl.InfoToken, Args: mustStruct(t, map[string]any{})}); err != nil {
			t.Errorf("%s: a function of no site: %v; the configured site does not concern it", site, err)
		}
		if _, err := d.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: fakectl.SpotsToken, Args: mustStruct(t, map[string]any{})}); err == nil ||
			!strings.Contains(err.Error(), want) {
			t.Errorf("%s: a function of the provider's site: %v; want %q", site, err, want)
		}
	}
}
