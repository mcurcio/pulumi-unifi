package regression

// The network group: the unmanaged network (official, framework-served).
// Gateway and switch networks are blocked (coverage.yaml).

func init() {
	net := func(suffix string, vlan int) Values {
		return func(l *Live) map[string]any {
			return map[string]any{"name": l.Prefix + "-net" + suffix, "enabled": true, "vlanId": vlan}
		}
	}
	register(officialSuite("network-unmanaged-network", OfficialKind{
		Token: "unifi:network:UnmanagedNetwork", Coll: "/networks", Variant: map[string]any{"management": "UNMANAGED"},
		Create: net("", 3001), Update: net("-renamed", 3002),
		Drift: map[string]any{"vlanId": 3099},
		// DHCP guarding is optional; set elsewhere, the update keeps it.
		Unmanaged: map[string]any{"dhcpGuarding": map[string]any{"trustedDhcpServerIpAddresses": []string{"192.0.2.53"}}},
		ByName:    true,
		Owned:     named,
	}))
}
