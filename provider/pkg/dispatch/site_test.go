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
	// A function: the name resolved, and no siteId left for the provider's.
	if _, err := d.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: "unifi:dns:listPolicies", Args: mustStruct(t, map[string]any{"siteId": "default"})}); err != nil {
		t.Fatal(err)
	}
	if got := fw.invoke.GetArgs().GetFields()["siteId"].GetStringValue(); got != fakectl.EdgeSiteUUID {
		t.Errorf("function siteId %q, want %s", got, fakectl.EdgeSiteUUID)
	}
	if _, err := d.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: "unifi:dns:listPolicies", Args: mustStruct(t, map[string]any{})}); err != nil {
		t.Fatal(err)
	}
	if _, set := fw.invoke.GetArgs().GetFields()["siteId"]; set {
		t.Error("a function without siteId gets one (the framework uses the provider's)")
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
