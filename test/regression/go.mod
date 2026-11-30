// The live regression suite (test/regression/README.md): every resource and
// function token of the one schema and every provider config behaviour,
// classified in coverage.yaml and driven through the pinned Pulumi CLI and the
// one Python SDK against one freshly, headlessly set up controller per run
// (test/e2e/run.sh, E2E_DRIVERS=regression). The manifest test is Tier-1
// (`make test`); the live entry point is behind the `regression` build tag.
module github.com/mcurcio/pulumi-unifi/test/regression

go 1.26

require (
	github.com/mcurcio/pulumi-unifi/test/live/harness v0.0.0
	gopkg.in/yaml.v3 v3.0.1
)

replace github.com/mcurcio/pulumi-unifi/test/live/harness => ../live/harness
