//go:build integration

// device:Device against the Prism TLS mock (`make test-mock`;
// docs/design/device-take-over.md AC17): the plugin takes over the device the
// pinned spec's example lists, reads it and releases it, through the plugin's
// stack. The declared name is the example's, so nothing is written: the mock
// edge serves no classic device list or write (test/mock/Caddyfile), so a
// take-over that tried to write would fail on a device it cannot find. The
// version guard the kind is pinned by (versionPolicy exact) reads the edge's
// stat/sysinfo, which answers the pinned Network version.
package provider

import (
	"context"
	"os"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
)

// The pinned spec's example of an adopted device (Adopted device overview).
const (
	exampleDeviceMAC  = "94:2a:6f:26:c6:ca"
	exampleDeviceName = "IW HD"
)

func TestDeviceTakeOverAgainstMock(t *testing.T) {
	apiHost := os.Getenv("UNIFI_MOCK_ADDR")
	if apiHost == "" {
		t.Skip("UNIFI_MOCK_ADDR not set; run via `make test-mock`")
	}
	rp := newPlugin(t)
	ctx := context.Background()
	if _, err := rp.Configure(ctx, &pulumirpc.ConfigureRequest{Variables: map[string]string{
		"unifi-native:config:apiKey": "mock-api-key", "unifi-native:config:apiHost": apiHost,
		"unifi-native:config:siteId": mockSiteID, "unifi-native:config:allowInsecure": "true",
	}}); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	const urn = "urn:pulumi:test::test::unifi-native:device:Device::mock-device"
	in, err := plugin.MarshalProperties(resource.PropertyMap{
		"macAddress": resource.NewStringProperty(exampleDeviceMAC), "name": resource.NewStringProperty(exampleDeviceName),
	}, plugin.MarshalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cr, err := rp.Create(ctx, &pulumirpc.CreateRequest{Urn: urn, Properties: in})
	if err != nil {
		t.Fatalf("take over the example device: %v", err)
	}
	if cr.GetId() == "" {
		t.Fatal("take over: empty id")
	}
	out, err := plugin.UnmarshalProperties(cr.GetProperties(), plugin.MarshalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if out["macAddress"].StringValue() != exampleDeviceMAC || out["name"].StringValue() != exampleDeviceName {
		t.Errorf("take over outputs %v; want the example device", out)
	}
	if !out["features"].IsObject() {
		t.Errorf("features %v: want the device's own (an object), not its list summary", out["features"])
	}
	rd, err := rp.Read(ctx, &pulumirpc.ReadRequest{Id: cr.GetId(), Urn: urn, Inputs: in, Properties: cr.GetProperties()})
	if err != nil || rd.GetId() == "" {
		t.Fatalf("read: %v %v", rd, err)
	}
	if _, err := rp.Delete(ctx, &pulumirpc.DeleteRequest{Id: cr.GetId(), Urn: urn, Properties: cr.GetProperties(), OldInputs: in}); err != nil {
		t.Fatalf("release: %v", err)
	}
}
