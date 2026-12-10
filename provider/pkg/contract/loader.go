package contract

import (
	"context"
	"fmt"

	"github.com/blang/semver"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

// SelfContainedLoader is the schema loader for binding the one schema, which
// references no other package: Pulumi's binder requires a loader, and any
// reference it is asked to load is a defect (an error, not a plugin lookup).
func SelfContainedLoader() pschema.Loader { return selfContained{} }

type selfContained struct{}

func (selfContained) LoadPackage(pkg string, _ *semver.Version) (*pschema.Package, error) {
	return nil, fmt.Errorf("the unifi-native schema references package %q; it must reference none", pkg)
}

func (selfContained) LoadPackageV2(_ context.Context, d *pschema.PackageDescriptor) (*pschema.Package, error) {
	return nil, fmt.Errorf("the unifi-native schema references package %q; it must reference none", d.Name)
}
