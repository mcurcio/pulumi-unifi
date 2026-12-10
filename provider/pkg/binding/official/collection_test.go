package official_test

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/binding/official"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

const collSite = "5f8a0c3e-0000-4000-8000-00000000a001"

var thing = &engine.Kind{Token: "unifi-native:fake:Thing", API: engine.APIOfficial, Collection: "/v1/sites/{siteId}/things",
	ItemPath: "/v1/sites/{siteId}/things/{thingId}", IDField: "id", ItemGet: true, ListGet: true, Replace: true}

// TestCollectionCRUD: a collection is listed whole, in pages of 200 from
// offset 0; an object is posted, read, replaced and deleted on its item
// path (the call's site, the object's id); a 404 is gone, on a read and a
// delete alike.
func TestCollectionCRUD(t *testing.T) {
	srv := fakectl.NewObjects("k")
	t.Cleanup(srv.Close)
	coll := "/v1/sites/" + collSite + "/things"
	srv.AddCollection(coll)
	b := official.New(controller.New(controller.Config{APIHost: srv.Host(), APIKey: "k", AllowInsecure: true}))
	ctx := engine.WithSite(context.Background(), collSite)
	for i := 0; i < 230; i++ {
		if _, err := b.Create(ctx, thing, map[string]any{"name": fmt.Sprintf("t%03d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	srv.Requests()
	all, err := b.List(ctx, thing)
	if err != nil || len(all) != 230 {
		t.Fatalf("list: %d rows, %v", len(all), err)
	}
	var queries []string
	for _, r := range srv.Requests() {
		queries = append(queries, r.Method+" "+r.Query)
	}
	if want := []string{"GET limit=200&offset=0", "GET limit=200&offset=200"}; !reflect.DeepEqual(queries, want) {
		t.Errorf("list sent %q, want %q", queries, want)
	}
	id := all[0]["id"].(string)
	if obj, found, err := b.Get(ctx, thing, id); err != nil || !found || obj["name"] != "t000" {
		t.Errorf("get: %v %v %v", obj, found, err)
	}
	if out, err := b.Update(ctx, thing, id, map[string]any{"name": "renamed"}); err != nil || out.(map[string]any)["name"] != "renamed" {
		t.Errorf("replace: %v %v", out, err)
	}
	if found, err := b.Delete(ctx, thing, id); err != nil || !found {
		t.Errorf("delete: %v %v", found, err)
	}
	if _, found, err := b.Get(ctx, thing, id); err != nil || found {
		t.Errorf("get of a gone object: found %v, %v; want not found", found, err)
	}
	if found, err := b.Delete(ctx, thing, id); err != nil || found {
		t.Errorf("delete of a gone object: found %v, %v; want gone", found, err)
	}
	reqs := srv.Requests()
	want := "/proxy/network/integration" + coll + "/" + id
	for _, r := range reqs {
		if r.Path != want {
			t.Errorf("%s %s, want the item path %s", r.Method, r.Path, want)
		}
	}
}

// TestCollectionDeleteQuery: a kind's DELETE carries its delete query (the
// wire's own parameters); its other requests carry none.
func TestCollectionDeleteQuery(t *testing.T) {
	srv := fakectl.NewObjects("k")
	t.Cleanup(srv.Close)
	srv.AddCollection("/v1/sites/" + collSite + "/things")
	b := official.New(controller.New(controller.Config{APIHost: srv.Host(), APIKey: "k", AllowInsecure: true}))
	ctx := engine.WithSite(context.Background(), collSite)
	k := *thing
	k.DeleteQuery = map[string]string{"force": "false"}
	out, err := b.Create(ctx, &k, map[string]any{"name": "t"})
	if err != nil {
		t.Fatal(err)
	}
	id := out.(map[string]any)["id"].(string)
	if _, _, err := b.Get(ctx, &k, id); err != nil {
		t.Fatal(err)
	}
	if found, err := b.Delete(ctx, &k, id); err != nil || !found {
		t.Fatalf("delete: %v %v", found, err)
	}
	var got []string
	for _, r := range srv.Requests() {
		got = append(got, r.Method+" "+r.Query)
	}
	if want := []string{"POST ", "GET ", "DELETE force=false"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}
