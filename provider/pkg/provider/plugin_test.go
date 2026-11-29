package provider

import (
	"encoding/json"
	"testing"

	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/dispatch"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
)

// wrapPlugin puts the dispatcher in front of the framework, as the plugin's
// main does: the engine serves its kinds and every function (contract-
// first.md §8 step 3), the framework the rest. Configure it after wrapping.
func wrapPlugin(t *testing.T, fw pulumirpc.ResourceProviderServer) pulumirpc.ResourceProviderServer {
	t.Helper()
	d, err := dispatch.NewDispatcher(fw, "unifi", readArtifact(t, "schema.json"), readArtifact(t, "surface.json"))
	if err != nil {
		t.Fatalf("NewDispatcher: %v", err)
	}
	return d
}

// referenceMetadata is metadata.json with each engine-served function's read
// path given back to the framework's CRUD map: the framework as it served
// functions before step 3, for the tests of its own paging (OnPostInvoke),
// which stays the reference of the wire transcripts until step 5.
func referenceMetadata(t *testing.T) []byte {
	t.Helper()
	s, err := engine.ParseSurface(readArtifact(t, "surface.json"))
	if err != nil {
		t.Fatal(err)
	}
	var md map[string]any
	if err := json.Unmarshal(readArtifact(t, "metadata.json"), &md); err != nil {
		t.Fatal(err)
	}
	crud := md["crudMap"].(map[string]any)
	for _, fn := range s.Functions {
		crud[fn.Token] = map[string]any{"r": fn.Path}
	}
	b, err := json.Marshal(md)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
