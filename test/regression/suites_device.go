package regression

// The device group. A freshly set up UniFi OS Server has no adopted device
// and cannot adopt one (measured: devices, pending devices, lags, MC-LAG
// domains, switch stacks and device tags all list empty), so its functions
// are checked for the empty list and the not-found read.

func init() {
	register(readSuite("device-read", ReadFixture{
		Checks: []ReadCheck{
			emptyOf("unifi:device:listDevices", "/devices"),
			emptyOf("unifi:device:listLags", "/switching/lags"),
			emptyOf("unifi:device:listMcLagDomains", "/switching/mc-lag-domains"),
			emptyOf("unifi:device:listSwitchStacks", "/switching/switch-stacks"),
			emptyOf("unifi:device:listTags", "/device-tags"),
			// Site-less: the devices waiting for adoption on the console.
			{Token: "unifi:device:listPendingDevices", Check: "empty", Wire: root("/pending-devices")},
			missingOf("unifi:device:getDevice", "id"),
			missingOf("unifi:device:getLocalLag", "id"),
			missingOf("unifi:device:getMcLag", "id"),
			missingOf("unifi:device:getSwitchStackLag", "id"),
			missingOf("unifi:device:getMcLagDomain", "id"),
			missingOf("unifi:device:getSwitchStack", "id"),
		},
	}))
}
