// Package provider assembles the plugin's gRPC server: the dispatcher
// (provider/pkg/dispatch) over the one engine, built from the two files the
// plugin embeds (schema.json, the one schema; surface.json, the engine's
// kinds and functions), with the engine host's log for the diagnostics the
// user sees. There is one runtime (docs/design/contract-first.md §8 step 5):
// nothing here serves a kind.
package provider

import (
	"context"

	pprovider "github.com/pulumi/pulumi/pkg/v3/resource/provider"
	"github.com/pulumi/pulumi/sdk/v3/go/common/diag"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/util/cmdutil"
	rpc "github.com/pulumi/pulumi/sdk/v3/proto/go"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/dispatch"
)

// New builds the plugin's server from the embedded files, with no engine
// host (the tests that drive it in-process).
func New(name, version string, schema, surface []byte) (*dispatch.Dispatcher, error) {
	return dispatch.NewDispatcher(name, version, schema, surface)
}

// Serve launches the plugin's gRPC server.
func Serve(name, version string, schema, surface []byte) {
	err := pprovider.Main(name, func(host *pprovider.HostClient) (rpc.ResourceProviderServer, error) {
		d, err := New(name, version, schema, surface)
		if err != nil || host == nil {
			return d, err
		}
		d.Warning = func(ctx context.Context, urn, msg string) {
			_ = host.Log(ctx, diag.Warning, resource.URN(urn), msg)
		}
		return d, nil
	})
	if err != nil {
		cmdutil.ExitError(err.Error())
	}
}
