// Package version exposes the provider's package name and build version. The
// version is injected by
// the Go linker (-ldflags "-X .../version.Version=<v>") at build time (see the
// Makefile), so the binary reports its real release version while the committed
// default stays a placeholder.
package version

// Package is the Pulumi package name: the first part of every public token,
// the configuration namespace and the plugin's name
// (pulumi-resource-<Package>). It equals the contract's provider name
// (contract/provider.yaml) and every release artifact's (TestContractPackageName).
const Package = "unifi-native"

// Version is set by the Go linker (-X) at build time to the provider's semver.
var Version = "0.0.1"
