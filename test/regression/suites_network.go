package regression

import "testing"

// The network group: the unmanaged network (official, engine-served since contract-first.md §8 step 4).
// Gateway and switch networks are blocked (coverage.yaml).

func init() {
	net := func(suffix string, vlan int) Values {
		return func(l *Live) map[string]any {
			return map[string]any{"name": l.Prefix + "-net" + suffix, "enabled": true, "vlanId": vlan}
		}
	}
	register(officialSuite("network-unmanaged-network", OfficialKind{
		Token: "unifi-native:network:UnmanagedNetwork", Coll: "/networks", Variant: map[string]any{"management": "UNMANAGED"},
		Create: net("", 3001), Update: net("-renamed", 3002),
		Drift: map[string]any{"vlanId": 3099},
		// DHCP guarding is optional; set elsewhere, the update keeps it.
		Unmanaged: map[string]any{"dhcpGuarding": map[string]any{"trustedDhcpServerIpAddresses": []string{"192.0.2.53"}}},
		ByName:    true,
		Owned:     named,
	}))
}

// The network functions: the system-defined Default network (a gateway
// network, the only kind there is without a gateway) and an unmanaged
// network made through the provider.
func init() {
	register(readSuite("network-read", ReadFixture{
		Setup: func(l *Live) []Resource {
			return []Resource{{Name: "un", Token: "unifi-native:network:UnmanagedNetwork", Inputs: map[string]any{
				"name": l.Prefix + "-read-net", "enabled": true, "vlanId": 3010}}}
		},
		Raw: func(l *Live, t testing.TB) map[string]string {
			return map[string]string{"default": l.DefaultNetwork()}
		},
		Checks: []ReadCheck{
			{Token: "unifi-native:network:getGatewayNetwork", Check: "get", Args: siteArgs(nil),
				RawRefs: map[string]string{"id": "default"}, Wire: at("/networks/%s", "default")},
			missingOf("unifi-native:network:getGatewayNetwork", "id"),
			missingOf("unifi-native:network:getSwitchNetwork", "id"),
			getOf("unifi-native:network:getUnmanagedNetwork", "id", "un", "/networks/%s"),
			missingOf("unifi-native:network:getUnmanagedNetwork", "id"),
			listOf("unifi-native:network:listNetworks", "/networks", "un", "default"),
			emptyOf("unifi-native:network:listWans", "/wans"),
		},
	}))
}
