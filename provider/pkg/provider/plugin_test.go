package provider

import (
	"context"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
)

// newPlugin is the plugin's server as its main builds it (New over the
// generated schema.json and surface.json), not yet configured.
func newPlugin(t *testing.T) pulumirpc.ResourceProviderServer {
	t.Helper()
	d, err := New("unifi-native", "0.0.0-test", readArtifact(t, "schema.json"), readArtifact(t, "surface.json"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return d
}

// invokeDataSource invokes the function tok with no arguments and returns
// its result.
func invokeDataSource(t *testing.T, rp pulumirpc.ResourceProviderServer, tok string) resource.PropertyMap {
	t.Helper()
	args, err := plugin.MarshalProperties(resource.PropertyMap{}, plugin.MarshalOptions{})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	resp, err := rp.Invoke(context.Background(), &pulumirpc.InvokeRequest{Tok: tok, Args: args})
	if err != nil {
		t.Fatalf("Invoke(%s): %v", tok, err)
	}
	if fs := resp.GetFailures(); len(fs) > 0 {
		t.Fatalf("Invoke(%s) failures: %v", tok, fs)
	}
	out, err := plugin.UnmarshalProperties(resp.GetReturn(), plugin.MarshalOptions{})
	if err != nil {
		t.Fatalf("unmarshal return: %v", err)
	}
	return out
}
