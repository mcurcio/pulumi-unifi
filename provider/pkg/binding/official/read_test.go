package official_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/binding/official"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

func reader(t *testing.T) (*official.Binding, *fakectl.Reads) {
	t.Helper()
	srv := fakectl.NewReads("k")
	t.Cleanup(srv.Close)
	return official.New(controller.New(controller.Config{APIHost: srv.Host(), APIKey: "k", AllowInsecure: true})), srv
}

var fn = &engine.Function{Token: "unifi:fake:listThings"}

// TestReadAllPages: a collection is read whole: the first page in the
// console's default window, then offset/limit pages of 200.
func TestReadAllPages(t *testing.T) {
	b, srv := reader(t)
	var rows []any
	for i := 0; i < 230; i++ {
		rows = append(rows, map[string]any{"id": fmt.Sprintf("t%03d", i)})
	}
	srv.PutCollection("/v1/sites/s1/things", rows)
	page, err := b.ReadAll(context.Background(), fn, "/v1/sites/{siteId}/things", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(page["data"].([]any)); got != 230 || page["count"] != 230 || page["totalCount"] != 230.0 {
		t.Errorf("rows %d, page %v %v", got, page["count"], page["totalCount"])
	}
	var got []string
	for _, r := range srv.Requests() {
		got = append(got, r.Method+" "+r.Path+"?"+r.Query)
	}
	want := []string{"GET /proxy/network/integration/v1/sites/s1/things?limit=25&offset=0",
		"GET /proxy/network/integration/v1/sites/s1/things?limit=200&offset=25",
		"GET /proxy/network/integration/v1/sites/s1/things?limit=200&offset=225"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("requests:\n got %v\nwant %v", got, want)
	}
}

// TestReadOne: an object by its path; a 404 is no such object, a 400 on a
// read by id an error that Is engine.ErrRefusedID (with the console's
// message); any other refusal is an error.
func TestReadOne(t *testing.T) {
	b, srv := reader(t)
	srv.PutObject("/v1/sites/s1/things/t1", map[string]any{"id": "t1"})
	ctx := context.Background()
	o, found, err := b.Read(ctx, fn, "/v1/sites/{siteId}/things/{thingId}", "s1", "t1")
	if err != nil || !found || o["id"] != "t1" {
		t.Errorf("found: %v %v %v", o, found, err)
	}
	if _, found, err := b.Read(ctx, fn, "/v1/sites/{siteId}/things/{thingId}", "s1", "t2"); err != nil || found {
		t.Errorf("404: %v %v", found, err)
	}
	srv.PutRefusal("/v1/sites/s1/things/my-name", 400, "api.request.argument-type-mismatch")
	_, found, err = b.Read(ctx, fn, "/v1/sites/{siteId}/things/{thingId}", "s1", "my-name")
	if found || !errors.Is(err, engine.ErrRefusedID) || !strings.Contains(err.Error(), "argument-type-mismatch") {
		t.Errorf("400 on an id: %v %v", found, err)
	}
	srv.PutRefusal("/v1/info", 400, "api.request.other")
	if _, _, err := b.Read(ctx, fn, "/v1/info", "", ""); err == nil || errors.Is(err, engine.ErrRefusedID) {
		t.Errorf("400 on a read of no id: %v", err)
	}
	bad := official.New(controller.New(controller.Config{APIHost: srv.Host(), APIKey: "wrong", AllowInsecure: true}))
	_, _, err = bad.Read(ctx, fn, "/v1/info", "", "")
	var ce *controller.Error
	if !errors.As(err, &ce) || ce.Status != 401 {
		t.Errorf("401: %v", err)
	}
}

// TestAggregateBounded: a console that ignores offset cannot loop forever,
// and one that reports no total ends on an empty page.
func TestAggregateBounded(t *testing.T) {
	ctx := context.Background()
	full := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = i
		}
		return out
	}
	calls := 0
	page, err := official.Aggregate(ctx, map[string]any{"data": full(200), "totalCount": 400.0},
		func(int, int) (map[string]any, error) { calls++; return map[string]any{"data": full(200)}, nil })
	if err != nil || calls != 1 || page["count"] != 400 {
		t.Errorf("bounded by total: calls %d count %v %v", calls, page["count"], err)
	}
	calls = 0
	page, err = official.Aggregate(ctx, map[string]any{"data": full(3)},
		func(off, _ int) (map[string]any, error) {
			calls++
			if off >= 5 {
				return map[string]any{"data": []any{}}, nil
			}
			return map[string]any{"data": full(2)}, nil
		})
	if err != nil || page["totalCount"] != 5 || calls != 2 {
		t.Errorf("no total: calls %d page %v %v", calls, page["totalCount"], err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := official.Aggregate(cctx, map[string]any{"data": full(1), "totalCount": 9.0},
		func(int, int) (map[string]any, error) { return nil, nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("cancel: %v", err)
	}
}
