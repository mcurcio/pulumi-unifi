package provider

import (
	"context"
	"sort"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
	"google.golang.org/protobuf/types/known/structpb"
)

// TestDiffVariantFieldsUpdateInPlace runs Diff through the framework over the
// generated artifacts: a change to a variant-only field of a discriminated
// resource (AclRuleIpv4.protocolFilter dropped, AclRuleMac.networkIdFilter
// changed, DnsARecord.ipv4Address changed) is an in-place update, as the PUT
// accepts it; only the replaceOnChanges inputs replace. Before OnDiff the
// framework looked only at the shared base's properties and replaced
// (measured live on AclRuleIpv4, slice 2 step 1).
func TestDiffVariantFieldsUpdateInPlace(t *testing.T) {
	for _, rt := range runtimes {
		testDiffVariantFieldsUpdateInPlace(t, lifecycleProvider(t, &officialFake{objs: map[string]map[string]any{}}, rt))
	}
}

func testDiffVariantFieldsUpdateInPlace(t *testing.T, rp pulumirpc.ResourceProviderServer) {
	m := func(pm map[string]any) *structpb.Struct {
		s, err := plugin.MarshalProperties(resource.NewPropertyMapFromMap(pm), plugin.MarshalOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, c := range []struct {
		tok        string
		olds, news map[string]any
		replaces   []string
	}{
		{"unifi:acl:Ipv4Rule",
			map[string]any{"type": "IPV4", "name": "a", "enabled": true, "action": "BLOCK", "protocolFilter": []any{"TCP"}},
			map[string]any{"type": "IPV4", "name": "a", "enabled": true, "action": "ALLOW"}, nil},
		{"unifi:acl:MacRule",
			map[string]any{"type": "MAC", "name": "a", "enabled": true, "action": "ALLOW", "networkIdFilter": "n1"},
			map[string]any{"type": "MAC", "name": "b", "enabled": true, "action": "ALLOW", "networkIdFilter": "n2"}, nil},
		{"unifi:dns:ARecord",
			map[string]any{"type": "A_RECORD", "domain": "a.test", "ipv4Address": "10.0.0.1", "ttlSeconds": 60, "enabled": true},
			map[string]any{"type": "A_RECORD", "domain": "a.test", "ipv4Address": "10.0.0.2", "ttlSeconds": 60, "enabled": true}, nil},
	} {
		resp, err := rp.Diff(context.Background(), &pulumirpc.DiffRequest{Urn: "urn:pulumi:t::p::" + c.tok + "::x", Id: "id-1",
			OldInputs: m(c.olds), Olds: m(c.olds), News: m(c.news)})
		if err != nil {
			t.Fatalf("%s: %v", c.tok, err)
		}
		got := append([]string(nil), resp.GetReplaces()...)
		sort.Strings(got)
		if resp.GetChanges() != pulumirpc.DiffResponse_DIFF_SOME || len(got) != len(c.replaces) {
			t.Errorf("%s: changes %v replaces %v diffs %v; want an in-place update", c.tok, resp.GetChanges(), got, resp.GetDiffs())
		}
	}
}

// TestDiffSetIsUnordered: an array the API declares uniqueItems is a set,
// and the API answers it in an order of its own (measured live,
// test/regression wifi-standard-broadcast: broadcastingFrequenciesGhz [2.4, 5]
// read back as [5, 2.4], so every refresh planned an update). The same
// members in another order are no change; another member set still diffs.
func TestDiffSetIsUnordered(t *testing.T) {
	eachRuntime(t, func() *officialFake { return &officialFake{objs: map[string]map[string]any{}} },
		func(t *testing.T, rp pulumirpc.ResourceProviderServer, _ *officialFake) {
			m := func(freq []any) *structpb.Struct {
				s, err := plugin.MarshalProperties(resource.NewPropertyMapFromMap(standardBroadcast(map[string]any{
					"name": "s", "enabled": true, "broadcastingFrequenciesGhz": freq})), plugin.MarshalOptions{})
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			for _, c := range []struct {
				old, new []any
				want     pulumirpc.DiffResponse_DiffChanges
			}{
				{[]any{5.0, 2.4}, []any{2.4, 5.0}, pulumirpc.DiffResponse_DIFF_NONE},
				{[]any{5.0}, []any{2.4, 5.0}, pulumirpc.DiffResponse_DIFF_SOME},
				{[]any{2.4, 6.0}, []any{2.4, 5.0}, pulumirpc.DiffResponse_DIFF_SOME},
			} {
				resp, err := rp.Diff(context.Background(), &pulumirpc.DiffRequest{Urn: "urn:pulumi:t::p::unifi:wifi:StandardBroadcast::x", Id: "id-1",
					OldInputs: m(c.old), Olds: m(c.old), News: m(c.new)})
				if err != nil {
					t.Fatal(err)
				}
				if resp.GetChanges() != c.want {
					t.Errorf("%v -> %v: changes %v (diffs %v), want %v", c.old, c.new, resp.GetChanges(), resp.GetDiffs(), c.want)
				}
			}
		})
}
