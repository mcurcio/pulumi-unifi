package dispatch

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

func invoke(t *testing.T, d *Dispatcher, tok string, args map[string]any) (resource.PropertyMap, error) {
	t.Helper()
	resp, err := d.Invoke(context.Background(), &pulumirpc.InvokeRequest{Tok: tok, Args: mustStruct(t, args)})
	if err != nil {
		return nil, err
	}
	out, err := plugin.UnmarshalProperties(resp.GetReturn(), marshalOpts)
	if err != nil {
		t.Fatal(err)
	}
	return out, nil
}

// expectErr checks a getter's error: its public form and no wire detail.
func expectErr(t *testing.T, what string, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: no error", what)
	}
	if reWire.MatchString(err.Error()) {
		t.Errorf("%s: the message names wire detail: %s", what, err)
	}
	if !regexp.MustCompile(want).MatchString(err.Error()) {
		t.Errorf("%s: %q, want %s", what, err, want)
	}
}

// TestGetterThroughTheDispatcher (docs/design/public-surface.md §6.3): an
// engine-served kind's getter is routed to the engine by the surface, as its
// resource is: by id, legacy id and name, with the site argument through the
// one resolver; not found names the public token and the id; it only reads.
func TestGetterThroughTheDispatcher(t *testing.T) {
	ctx := context.Background()
	d, fw, srv := newDispatcher(t)
	if _, err := d.Configure(ctx, edgeConfig(srv, "default")); err != nil {
		t.Fatal(err)
	}
	fn := fakectl.GetterToken(fakectl.ThingToken)
	id := srv.Put("things", map[string]any{"name": "alpha", "mode": "SLOW", "psk": "s3cret"})
	srv.Requests()
	for _, args := range []map[string]any{{"id": id}, {"id": "private:" + id}, {"id": "alpha"},
		{"id": "alpha", "siteId": "default"}, {"id": id, "siteId": fakectl.EdgeSiteUUID}} {
		out, err := invoke(t, d, fn, args)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if out["id"].StringValue() != id || out["name"].StringValue() != "alpha" || out["mode"].StringValue() != "SLOW" {
			t.Errorf("%v: %v", args, out)
		}
		// A secret the controller returns stays a secret on the wire back.
		if v := out["psk"]; !v.IsSecret() {
			t.Errorf("%v: psk %v, want a secret", args, v)
		}
	}
	for _, r := range srv.Requests() {
		if r.Method != "GET" {
			t.Errorf("a getter sent %s %s", r.Method, r.Path)
		}
	}
	if len(fw.calls) != 1 || fw.calls[0] != "Configure" {
		t.Errorf("an engine getter reached the framework: %v", fw.calls)
	}
	_, err := invoke(t, d, fn, map[string]any{"id": "nope"})
	expectErr(t, "not found", err, `^get fake:Thing: "nope" not found: no object has that id or name$`)
	_, err = invoke(t, d, fn, map[string]any{})
	expectErr(t, "no id", err, `^get fake:Thing: id is required$`)
	_, err = invoke(t, d, fn, map[string]any{"id": "alpha", "siteId": "no-such-site"})
	expectErr(t, "unknown site", err, `^get fake:Thing: site "no-such-site" not found`)

	// The singleton keyed by its site: by the site's name or id.
	tick := fakectl.GetterToken(fakectl.TickToken)
	for _, site := range []string{"default", fakectl.EdgeSiteUUID} {
		out, err := invoke(t, d, tick, map[string]any{"id": site})
		if err != nil || out["id"].StringValue() != fakectl.EdgeSiteUUID || out["server"].StringValue() != "time.example.test" {
			t.Errorf("get the singleton of %q: %v %v", site, out, err)
		}
	}
	_, err = invoke(t, d, tick, map[string]any{"id": "nosuch"})
	expectErr(t, "singleton not found", err, `^get fake:SettingTick: "nosuch" not found: no object has that site name or id$`)

	// Every function is the engine's: one the surface does not list is
	// unknown, and never reaches the framework.
	if _, err := d.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: "unifi:index:listSites"}); err == nil ||
		err.Error() != "invoke index:listSites: unknown function" {
		t.Errorf("an unknown function: %v", err)
	}
	// An engine-served read: every page, declared fields only, a secret
	// marked secret, the site resolved.
	srv.Requests()
	out, err := invoke(t, d, fakectl.SpotsToken, map[string]any{"siteId": "default"})
	if err != nil {
		t.Fatal(err)
	}
	rows := out["data"].ArrayValue()
	if len(rows) != 1 || rows[0].ObjectValue()["name"].StringValue() != "Lobby" || !rows[0].ObjectValue()["pin"].IsSecret() {
		t.Errorf("listSpots: %v", out)
	}
	if _, ok := out["offset"]; ok {
		t.Errorf("an undeclared field is no result: %v", out)
	}
	if reqs := srv.Requests(); len(reqs) != 1 || reqs[0].Path != "/integration/v1/sites/"+fakectl.EdgeSiteUUID+"/spots" ||
		reqs[0].Query != "limit=25&offset=0" {
		t.Errorf("listSpots requests: %+v", reqs)
	}
	if len(fw.calls) != 1 {
		t.Errorf("a function reached the framework: %v", fw.calls)
	}

	// Without a key, a getter gets the one missing-key error.
	d2, _, _ := newDispatcher(t)
	t.Setenv("UNIFI_APIKEY", "")
	if _, err := d2.Configure(ctx, &pulumirpc.ConfigureRequest{Variables: map[string]string{"unifi:config:apiHost": srv.Host()}}); err != nil {
		t.Fatal(err)
	}
	if _, err := invoke(t, d2, fn, map[string]any{"id": id}); err == nil || err.Error() != "unifi:apiKey (or UNIFI_APIKEY) is required" {
		t.Errorf("a getter without a key: %v", err)
	}
}

// TestGetterVersionGuard: versionPolicy exact applies to the getter as to
// the resource: on another Network version it fails, naming both.
func TestGetterVersionGuard(t *testing.T) {
	ctx := context.Background()
	d, _, srv := newDispatcher(t)
	srv.NetworkVersion = "10.9.1"
	if _, err := d.Configure(ctx, edgeConfig(srv, "default")); err != nil {
		t.Fatal(err)
	}
	id := srv.Put("things", map[string]any{"name": "alpha"})
	_, err := invoke(t, d, fakectl.GetterToken(fakectl.ThingToken), map[string]any{"id": id})
	expectErr(t, "guard", err, `^get fake:Thing: this provider release supports UniFi Network 0\.0\.0-test; the console runs 10\.9\.1`)
}

// TestGetterOrdering: the ordering's getter reads the site's whole live order
// by the site's name or id and never writes it; another site is not found.
func TestGetterOrdering(t *testing.T) {
	d, _, off := newOrderingDispatcher(t, "r1", "r2")
	for _, site := range []string{"default", siteUUID, "official:" + siteUUID} {
		out, err := invoke(t, d, "unifi:acl:getRuleOrdering", map[string]any{"id": site})
		if err != nil {
			t.Fatalf("%s: %v", site, err)
		}
		if out["id"].StringValue() != siteUUID || strings.Join(idsOf(t, out, "orderedAclRuleIds"), ",") != "r1,r2" ||
			strings.Join(idsOf(t, out, "effectiveOrder"), ",") != "r1,r2" || out["unlisted"].StringValue() != "LAST" {
			t.Errorf("%s: %v", site, out)
		}
	}
	if off.Puts != 0 {
		t.Errorf("a getter wrote the order (%d PUTs)", off.Puts)
	}
	for _, site := range []string{"8c7d8f04-0000-4000-8000-0000000000ff", "nosuch"} {
		_, err := invoke(t, d, "unifi:acl:getRuleOrdering", map[string]any{"id": site})
		expectErr(t, site, err, `^get acl:RuleOrdering: "`+site+`" not found: no object has that site name or id$`)
	}
}
