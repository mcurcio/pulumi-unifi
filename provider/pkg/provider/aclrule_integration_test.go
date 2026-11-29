//go:build integration

// ACL rule write dispatch against the Prism TLS mock (`make test-mock`), under
// the slice-2 tokens AclRuleIpv4 / AclRuleMac (docs/design/private-binding.md
// §S2.3). Like TestWritePathAgainstMock this is dispatch-and-parse only: Prism
// validates each request against the spec and answers from examples, so it
// proves the plugin's stack (the engine, since contract-first.md §8 step 4)
// sends a spec-valid POST body for both variants (the discriminator const
// injected, AclRuleMac's networkIdFilter present, no `index`), not a round
// trip. The update and delete wire is TestResourceWireTranscripts'; the live
// round trip is Tier 2.
package provider

import (
	"context"
	"os"
	"testing"

	structpb "google.golang.org/protobuf/types/known/structpb"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
)

func TestACLRuleWritesAgainstMock(t *testing.T) {
	apiHost := os.Getenv("UNIFI_MOCK_ADDR")
	if apiHost == "" {
		t.Skip("UNIFI_MOCK_ADDR not set; run via `make test-mock`")
	}
	rp, err := makeProvider(nil, "unifi", "0.0.0-test",
		readArtifact(t, "schema.json"), readArtifact(t, "openapi_generated.yml"), readArtifact(t, "metadata.json"))
	if err != nil {
		t.Fatalf("makeProvider: %v", err)
	}
	// The plugin's stack: the engine serves the ACL rules (contract-first.md
	// §8 step 4).
	rp = wrapPlugin(t, rp)
	ctx := context.Background()
	if _, err := rp.Configure(ctx, &pulumirpc.ConfigureRequest{Variables: map[string]string{
		"unifi:config:apiKey": "mock-api-key", "unifi:config:apiHost": apiHost,
		"unifi:config:siteId": mockSiteID, "unifi:config:allowInsecure": "true",
	}}); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	mustMarshal := func(pm resource.PropertyMap) *structpb.Struct {
		t.Helper()
		s, err := plugin.MarshalProperties(pm, plugin.MarshalOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, c := range []struct {
		token string
		props resource.PropertyMap
	}{
		{"unifi:acl:Ipv4Rule", resource.PropertyMap{
			"type": resource.NewStringProperty("IPV4"), "name": resource.NewStringProperty("mock-acl-ipv4"),
			"enabled": resource.NewBoolProperty(true), "action": resource.NewStringProperty("BLOCK"),
		}},
		{"unifi:acl:MacRule", resource.PropertyMap{
			"type": resource.NewStringProperty("MAC"), "name": resource.NewStringProperty("mock-acl-mac"),
			"enabled": resource.NewBoolProperty(true), "action": resource.NewStringProperty("ALLOW"),
			"networkIdFilter": resource.NewStringProperty(exampleNetworkID),
		}},
	} {
		t.Run(c.token, func(t *testing.T) {
			urn := "urn:pulumi:test::test::" + c.token + "::acl"
			cr, err := rp.Create(ctx, &pulumirpc.CreateRequest{Urn: urn, Properties: mustMarshal(c.props)})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			id := cr.GetId()
			if id == "" {
				t.Fatal("Create returned no id")
			}
			// An update and a delete read the object first and check its
			// variant: Prism answers the spec's placeholder example (type
			// "string"), not the posted rule, so they are proven on the
			// in-process console (TestResourceWireTranscripts) and live.
		})
	}
}
