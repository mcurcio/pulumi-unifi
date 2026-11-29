// pulumi-resource-unifi is the UniFi Pulumi provider plugin binary. It embeds
// the four generated files of the one build (docs/design/public-surface.md
// §7.1) and serves them through the cloudy-sky-software REST CRUD framework,
// wrapped by the dispatcher that routes the engine-served kinds to the engine
// (docs/design/private-binding.md §2, §S2.2).
//
// All four are written by `make generate_schema` from the pinned spec and the
// pinned model, and are gitignored except metadata.json.
package main

import (
	"context"
	_ "embed"

	pprovider "github.com/pulumi/pulumi/pkg/v3/resource/provider"
	"github.com/pulumi/pulumi/sdk/v3/go/common/diag"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	rpc "github.com/pulumi/pulumi/sdk/v3/proto/go"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/dispatch"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/provider"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/version"
)

const providerName = "unifi"

// The one schema: the framework is built from it and GetSchema serves it.
//
//go:embed schema.json
var pulumiSchema []byte

//go:embed openapi_generated.yml
var openapiDocBytes []byte

//go:embed metadata.json
var metadataBytes []byte

// The kinds the engine serves, each with the backend that serves it.
//
//go:embed surface.json
var surface []byte

func main() {
	provider.Serve(providerName, version.Version, pulumiSchema, openapiDocBytes, metadataBytes,
		func(host *pprovider.HostClient, fw rpc.ResourceProviderServer) (rpc.ResourceProviderServer, error) {
			d, err := dispatch.NewDispatcher(fw, providerName, pulumiSchema, surface)
			if err != nil || host == nil {
				return d, err
			}
			d.Warning = func(ctx context.Context, urn, msg string) {
				_ = host.Log(ctx, diag.Warning, resource.URN(urn), msg)
			}
			return d, nil
		})
}
