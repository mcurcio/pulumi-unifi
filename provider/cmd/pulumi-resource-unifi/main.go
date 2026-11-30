// pulumi-resource-unifi is the UniFi Pulumi provider plugin binary. It embeds
// the two generated files of the one build (docs/design/public-surface.md
// §7.1, docs/design/contract-first.md §8 step 5) and serves them through the
// dispatcher over the one engine (docs/design/private-binding.md §2, §S2.2).
//
// Both are written by `make generate_schema` from the contract (contract/ +
// bindings/), after conformance against the pinned spec and model, and are
// gitignored.
package main

import (
	_ "embed"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/provider"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/version"
)

const providerName = "unifi"

// The one schema GetSchema serves.
//
//go:embed schema.json
var pulumiSchema []byte

// The kinds and functions the engine serves, each with the backend that
// serves it.
//
//go:embed surface.json
var surface []byte

func main() {
	provider.Serve(providerName, version.Version, pulumiSchema, surface)
}
