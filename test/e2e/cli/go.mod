// The Tier-2 Pulumi CLI driver (docs/design/private-binding.md §S2.10, §S2.11):
// the official ACL rules, their ordering, the alias migration and the
// migration proof, driven through the pinned Pulumi CLI and the one SDK
// against the live controller test/e2e/run.sh boots and sets up, over the
// shared live harness (test/live/harness). Kept out of the provider module so
// the default build and `make test` never see it.
module github.com/mcurcio/pulumi-unifi/test/e2e/cli

go 1.26

require github.com/mcurcio/pulumi-unifi/test/live/harness v0.0.0

replace github.com/mcurcio/pulumi-unifi/test/live/harness => ../../live/harness
