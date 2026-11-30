// The live tiers' shared Go harness: the Pulumi CLI runner, the raw
// controller client and the check helpers that the CLI drivers
// (test/e2e/cli, test/e2e-private) and the regression suite (test/regression)
// share. Standard library only, kept out of the provider module (it must
// never import provider code: it checks the provider from outside).
module github.com/mcurcio/pulumi-unifi/test/live/harness

go 1.26
