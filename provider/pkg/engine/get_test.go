package engine_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

// readOnly fails the test when the controller saw anything but a read.
func readOnly(t *testing.T, srv *fakectl.Server, what string) {
	t.Helper()
	for _, r := range srv.Requests() {
		if r.Method != "GET" {
			t.Errorf("%s: a getter sent %s %s; it only reads", what, r.Method, r.Path)
		}
	}
}

// TestGetByIDLegacyIDAndName (docs/design/public-surface.md §6.3): a getter
// takes what import takes (the id, a legacy prefixed id, the natural key) and
// returns the resource's outputs with the canonical id; it only reads.
func TestGetByIDLegacyIDAndName(t *testing.T) {
	ctx := context.Background()
	e, srv := setup(t)
	k := e.Surface.Find(fakectl.ThingToken)
	a := srv.Put("things", map[string]any{"name": "alpha", "mode": "SLOW", "created_at": "t", "extra": "unmodelled",
		"window": map[string]any{"mode": "ALWAYS"}})
	srv.Put("things", map[string]any{"name": "beta"})
	srv.Requests()
	for _, id := range []string{a, "private:" + a, "official:" + a, "alpha", "name=alpha"} {
		out, err := e.Get(ctx, k, id, nil)
		if err != nil {
			t.Fatalf("get %q: %v", id, err)
		}
		if out["id"].StringValue() != a || out["name"].StringValue() != "alpha" || out["mode"].StringValue() != "SLOW" {
			t.Errorf("get %q: %v", id, out)
		}
		if out["createdAt"].StringValue() != "t" || out["window"].ObjectValue()["mode"].StringValue() != "ALWAYS" {
			t.Errorf("get %q: read-only and nested outputs are results too: %v", id, out)
		}
		if _, ok := out["extra"]; ok {
			t.Errorf("get %q: an unmodelled field is no output: %v", id, out)
		}
		readOnly(t, srv, id)
	}
	// A kind whose item path answers no GET (list + filter), with its "id".
	g := e.Surface.Find(fakectl.GroupToken)
	gid := srv.Put("groups", map[string]any{"name": "crew", "kind": "A", "members": []any{"m1"}})
	for _, id := range []string{gid, "crew"} {
		if out, err := e.Get(ctx, g, id, nil); err != nil || out["id"].StringValue() != gid || out["kind"].StringValue() != "A" {
			t.Errorf("get group %q: %v %v", id, out, err)
		}
	}
	// A classic collection by name.
	c := e.Surface.Find(fakectl.CrewToken)
	cid := srv.Put("rest/crew", map[string]any{"name": "ops", "rate_max": 5})
	if out, err := e.Get(ctx, c, "ops", nil); err != nil || out["id"].StringValue() != cid || out["rateMax"].V != 5.0 {
		t.Errorf("get crew by name: %v %v", out, err)
	}
	readOnly(t, srv, "group and crew")
}

// TestGetNotFound: an id that names nothing is an error that says not found
// and names the id; two objects with the name ask for the id.
func TestGetNotFound(t *testing.T) {
	ctx := context.Background()
	e, srv := setup(t)
	k := e.Surface.Find(fakectl.ThingToken)
	srv.Put("things", map[string]any{"name": "dup"})
	srv.Put("things", map[string]any{"name": "dup"})
	for _, id := range []string{"nope", "private:nope", "things-0099"} {
		_, err := e.Get(ctx, k, id, nil)
		if !errors.Is(err, engine.ErrNotFound) || !strings.Contains(err.Error(), `"`+id+`" not found: no object has that id or name`) {
			t.Errorf("get %q: %v", id, err)
		}
	}
	if _, err := e.Get(ctx, k, "dup", nil); err == nil || errors.Is(err, engine.ErrNotFound) || !strings.Contains(err.Error(), "name one by its id") {
		t.Errorf("two matches: %v", err)
	}
	if _, err := e.Get(ctx, k, "", nil); err == nil || !strings.Contains(err.Error(), "id is required") {
		t.Errorf("no id: %v", err)
	}
	// The variant kind: another variant's object is not this kind's.
	r := e.Surface.Find(fakectl.Rule6Token)
	v4 := srv.Put("rules", map[string]any{"name": "four", "kind": "V4", "action": "ALLOW"})
	v6 := srv.Put("rules", map[string]any{"name": "six", "kind": "V6", "action": "BLOCK", "slot": 3})
	for _, id := range []string{v4, "private:" + v4, "four"} {
		if _, err := e.Get(ctx, r, id, nil); !errors.Is(err, engine.ErrNotFound) {
			t.Errorf("get the other variant %q: %v", id, err)
		}
	}
	if out, err := e.Get(ctx, r, "six", nil); err != nil || out["id"].StringValue() != v6 || out["slot"].V != 3.0 {
		t.Errorf("get the pinned variant: %v %v", out, err)
	}
	if _, ok := mustGet(t, e, r, v6)["kind"]; ok {
		t.Error("the pinned discriminator is not a field, so no output")
	}
}

func mustGet(t *testing.T, e *engine.Engine, k *engine.Kind, id string) resource.PropertyMap {
	t.Helper()
	out, err := e.Get(context.Background(), k, id, nil)
	if err != nil {
		t.Fatalf("get %q: %v", id, err)
	}
	return out
}

// TestGetSingletonBySite: a singleton keyed by its site is read by the site's
// name or id, or by the legacy forms import takes; its id is the site's.
func TestGetSingletonBySite(t *testing.T) {
	ctx := context.Background()
	e, srv := setup(t)
	k := e.Surface.Find(fakectl.TickToken)
	srv.Requests()
	for _, id := range []string{"default", fakectl.TickSiteUUID, "tick", fakectl.TickID, "private:" + fakectl.TickID} {
		out, err := e.Get(ctx, k, id, nil)
		if err != nil {
			t.Fatalf("get %q: %v", id, err)
		}
		if out["id"].StringValue() != fakectl.TickSiteUUID || out["mode"].StringValue() != "auto" || out["server"].StringValue() != "time.example.test" {
			t.Errorf("get %q: %v", id, out)
		}
		readOnly(t, srv, id)
	}
	// The site given twice must agree; a name that is no site is not found.
	args := resource.PropertyMap{"siteId": resource.NewStringProperty("default")}
	if _, err := e.Get(ctx, k, fakectl.TickSiteUUID, args); err != nil {
		t.Errorf("id and siteId naming one site: %v", err)
	}
	if _, err := e.Get(ctx, k, "nosuch", nil); !errors.Is(err, engine.ErrNotFound) ||
		!strings.Contains(err.Error(), `"nosuch" not found: no object has that site name or id`) {
		t.Errorf("get by a name that is no site: %v", err)
	}
}

// TestGetSecretsAndHidden: a secret field the controller returns is a secret
// result (as the resource's outputs are); a hidden field is never a result;
// a field the controller does not return is absent.
func TestGetSecretsAndHidden(t *testing.T) {
	ctx := context.Background()
	e, srv := setup(t)
	base := e.Surface.Find(fakectl.ThingToken)
	k := *base
	k.Fields = map[string]*engine.Field{}
	for w, f := range base.Fields {
		c := *f
		k.Fields[w] = &c
	}
	k.Fields["token"] = &engine.Field{Wire: "token", Property: "token", Type: "string", Secret: true}
	k.Fields["attr_x"] = &engine.Field{Wire: "attr_x", Property: "attrX", Type: "bool", Hidden: true}
	id := srv.Put("things", map[string]any{"name": "s", "token": "s3cret", "attr_x": true})
	out, err := e.Get(ctx, &k, id, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v := out["token"]; !v.IsSecret() || v.SecretValue().Element.StringValue() != "s3cret" {
		t.Errorf("a returned secret: %v, want a secret value", v)
	}
	if _, ok := out["attrX"]; ok {
		t.Error("a hidden field is never a result")
	}
	if _, ok := out["psk"]; ok {
		t.Error("a field the controller does not return is absent")
	}
}
