package dispatch

import (
	"context"
	"strings"
	"testing"

	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

// recordingFramework records the Check and Invoke requests it is handed.
type recordingFramework struct {
	failingFramework
	check  *pulumirpc.CheckRequest
	invoke *pulumirpc.InvokeRequest
	diff   *pulumirpc.DiffRequest
}

func (f *recordingFramework) Check(_ context.Context, r *pulumirpc.CheckRequest) (*pulumirpc.CheckResponse, error) {
	f.check = r
	return &pulumirpc.CheckResponse{Inputs: r.GetNews()}, nil
}

func (f *recordingFramework) Invoke(_ context.Context, r *pulumirpc.InvokeRequest) (*pulumirpc.InvokeResponse, error) {
	f.invoke = r
	return &pulumirpc.InvokeResponse{}, nil
}

// TestOneSiteConcept (docs/design/public-surface.md §4, I6): every resource's
// and every function's siteId goes through the one site resolver, whichever
// backend serves the kind: a site name becomes the site's id, a site the
// console does not have is a check failure, and no siteId is the provider's.
func TestOneSiteConcept(t *testing.T) {
	ctx := context.Background()
	srv := fakectl.StartEdge("default")
	t.Cleanup(srv.Close)
	fw := &recordingFramework{}
	d, err := NewDispatcher(fw, "unifi", []byte(`{"name":"unifi"}`), fakectl.SurfaceJSON())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Configure(ctx, edgeConfig(srv, "default")); err != nil {
		t.Fatal(err)
	}
	// A framework resource and an engine resource alike.
	for _, urn := range []string{officialURN, thingURN} {
		resp, err := d.Check(ctx, &pulumirpc.CheckRequest{Urn: urn, News: mustStruct(t, map[string]any{"name": "t1", "siteId": "default"})})
		if err != nil || len(resp.GetFailures()) != 0 {
			t.Fatalf("%s: check %v %v", urn, resp, err)
		}
		got := resp.GetInputs().GetFields()["siteId"].GetStringValue()
		if urn == officialURN {
			got = fw.check.GetNews().GetFields()["siteId"].GetStringValue()
		}
		if got != fakectl.EdgeSiteUUID {
			t.Errorf("%s: siteId %q, want the site's id %s", urn, got, fakectl.EdgeSiteUUID)
		}
		resp, err = d.Check(ctx, &pulumirpc.CheckRequest{Urn: urn, News: mustStruct(t, map[string]any{"name": "t1", "siteId": "nope"})})
		if err != nil || len(resp.GetFailures()) != 1 || resp.GetFailures()[0].GetProperty() != "siteId" ||
			!strings.Contains(resp.GetFailures()[0].GetReason(), `"nope" not found`) {
			t.Errorf("%s: an unknown site: %v %v", urn, resp, err)
		}
	}
	// A function: the site's name resolved to its id, and no siteId the
	// provider's; an unknown site is an error. It never reaches the
	// framework.
	for _, args := range []map[string]any{{"siteId": "default"}, {"siteId": fakectl.EdgeSiteUUID}, {}} {
		srv.Requests()
		if _, err := d.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: fakectl.SpotsToken, Args: mustStruct(t, args)}); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if reqs := srv.Requests(); len(reqs) != 1 || reqs[0].Path != "/integration/v1/sites/"+fakectl.EdgeSiteUUID+"/spots" {
			t.Errorf("%v: function requests %+v, want the site's id", args, reqs)
		}
	}
	if _, err := d.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: fakectl.SpotsToken, Args: mustStruct(t, map[string]any{"siteId": "nope"})}); err == nil ||
		!strings.Contains(err.Error(), `"nope" not found`) {
		t.Errorf("a function of an unknown site: %v", err)
	}
	if fw.invoke != nil {
		t.Error("a function reached the framework")
	}
	// The diff of a state that holds the site's name against its id: no change.
	resp, err := d.Diff(ctx, &pulumirpc.DiffRequest{Urn: thingURN, Id: "x",
		OldInputs: mustStruct(t, map[string]any{"name": "t1", "siteId": "default"}),
		News:      mustStruct(t, map[string]any{"name": "t1", "siteId": fakectl.EdgeSiteUUID})})
	if err != nil || resp.GetChanges() != pulumirpc.DiffResponse_DIFF_NONE {
		t.Errorf("diff of a site name against its id: %v %v", resp, err)
	}
	resp, err = d.Diff(ctx, &pulumirpc.DiffRequest{Urn: thingURN, Id: "x",
		OldInputs: mustStruct(t, map[string]any{"name": "t1", "siteId": fakectl.EdgeSiteUUID}),
		News:      mustStruct(t, map[string]any{"name": "t1", "siteId": "8c7d8f04-0000-4000-8000-0000000000e2"})})
	if err != nil || len(resp.GetReplaces()) != 1 || resp.GetReplaces()[0] != "siteId" {
		t.Errorf("a resource moved to another site: %v %v, want a replacement", resp, err)
	}
}

func (f *recordingFramework) Diff(_ context.Context, r *pulumirpc.DiffRequest) (*pulumirpc.DiffResponse, error) {
	f.diff = r
	if r.GetOldInputs().GetFields()["siteId"].GetStringValue() != r.GetNews().GetFields()["siteId"].GetStringValue() {
		return &pulumirpc.DiffResponse{Changes: pulumirpc.DiffResponse_DIFF_SOME, Replaces: []string{"siteId"}}, nil
	}
	return &pulumirpc.DiffResponse{Changes: pulumirpc.DiffResponse_DIFF_NONE}, nil
}

// TestDiffEffectiveSite: a siteId equal to the provider's site (its name or
// its id) on one side of a diff, and absent on the other, is no move, for a
// framework resource and an engine resource alike; another site is still a
// replacement.
func TestDiffEffectiveSite(t *testing.T) {
	ctx := context.Background()
	srv := fakectl.StartEdge("default")
	t.Cleanup(srv.Close)
	fw := &recordingFramework{}
	d, err := NewDispatcher(fw, "unifi", []byte(`{"name":"unifi"}`), fakectl.SurfaceJSON())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Configure(ctx, edgeConfig(srv, "default")); err != nil {
		t.Fatal(err)
	}
	const other = "8c7d8f04-0000-4000-8000-0000000000e2"
	none := map[string]any{"name": "t1"}
	site := func(s string) map[string]any { return map[string]any{"name": "t1", "siteId": s} }
	cases := []struct {
		name       string
		olds, news map[string]any
		move       bool
	}{
		{"added as the provider's site name", none, site("default"), false},
		{"added as the provider's site id", none, site(fakectl.EdgeSiteUUID), false},
		{"removed, was the provider's site id", site(fakectl.EdgeSiteUUID), none, false},
		{"removed, was the provider's site name", site("default"), none, false},
		{"added as another site", none, site(other), true},
		{"removed, was another site", site(other), none, true},
	}
	for _, urn := range []string{officialURN, thingURN} {
		for _, c := range cases {
			resp, err := d.Diff(ctx, &pulumirpc.DiffRequest{Urn: urn, Id: "x",
				OldInputs: mustStruct(t, c.olds), Olds: mustStruct(t, c.olds), News: mustStruct(t, c.news)})
			if err != nil {
				t.Fatalf("%s: %s: %v", urn, c.name, err)
			}
			moved := len(resp.GetReplaces()) == 1 && resp.GetReplaces()[0] == "siteId"
			if moved != c.move || (!c.move && resp.GetChanges() != pulumirpc.DiffResponse_DIFF_NONE) {
				t.Errorf("%s: %s: changes %v replaces %v, want a move: %v", urn, c.name, resp.GetChanges(), resp.GetReplaces(), c.move)
			}
		}
	}
	// The framework is handed both sides on the one site.
	if _, err := d.Diff(ctx, &pulumirpc.DiffRequest{Urn: officialURN, Id: "x", OldInputs: mustStruct(t, none), News: mustStruct(t, site("default"))}); err != nil {
		t.Fatal(err)
	}
	if o, n := fw.diff.GetOldInputs().GetFields()["siteId"].GetStringValue(), fw.diff.GetNews().GetFields()["siteId"].GetStringValue(); o != fakectl.EdgeSiteUUID || n != fakectl.EdgeSiteUUID {
		t.Errorf("framework diff: old siteId %q, new %q, want both %s", o, n, fakectl.EdgeSiteUUID)
	}
}
