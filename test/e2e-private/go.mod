// The engine-kind e2e driver (docs/design/private-binding.md §11): the Go
// driver (e2e_test.go, build tag e2e_private) over the shared live harness
// (test/live/harness). Kept out of the provider module so the default build
// and `make test` never see it.
module github.com/mcurcio/pulumi-unifi/test/e2e-private

go 1.26

require github.com/mcurcio/pulumi-unifi/test/live/harness v0.0.0

replace github.com/mcurcio/pulumi-unifi/test/live/harness => ../live/harness
