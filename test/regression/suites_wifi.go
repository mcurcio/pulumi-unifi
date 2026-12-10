package regression

// The wifi group: the AP group (private v2, engine-served).

func init() {
	name := func(suffix string) func(*Live) string {
		return func(l *Live) string { return l.Prefix + "-apg" + suffix }
	}
	// No device MACs: a device that is not adopted is refused
	// (api.err.InvalidDeviceInApGroup), and nothing can be adopted here.
	apg := func(n func(*Live) string) Values {
		return func(l *Live) map[string]any { return map[string]any{"name": n(l), "deviceMacAddresses": []string{}} }
	}
	wire := func(n func(*Live) string) Values {
		return func(l *Live) map[string]any { return map[string]any{"name": n(l), "device_macs": []string{}} }
	}
	update := apg(name("-renamed"))
	register(modelSuite("wifi-ap-group", ModelKind{
		Token:      "unifi-native:wifi:ApGroup",
		Store:      V2Store{Coll: "apgroups", ListPath: "apgroups", IDField: "_id"},
		Create:     apg(name("")),
		Update:     update,
		WantCreate: wire(name("")),
		WantUpdate: wire(name("-renamed")),
		Drift:      func(l *Live) map[string]any { return map[string]any{"name": name("-drift")(l)} },
		DriftField: "name",
		// Measured on a fresh 5.1.15 boot: a raw PUT of for_wlanconf=true
		// answers 400 api.err.ApGroupForWlanMustHaveDevices, and a PUT of
		// another external_id is ignored (the server-minted value stays).
		NoUnmanaged: "no optional input can change without devices: for_wlanconf=true is refused (400 api.err.ApGroupForWlanMustHaveDevices) and external_id is server-minted (a PUT of another value is ignored)",
		// The natural key: an AP group imports by its name.
		ImportID: byName(update),
	}))
}

// The WiFi broadcasts (official, engine-served since contract-first.md §8 step 4): a throwaway SSID each,
// WPA2 personal on the native network (the controller requires a network
// with a passphrase), on a controller with no AP to broadcast it.

func broadcastBase(l *Live, short, suffix string, isolate bool) map[string]any {
	return map[string]any{
		"name": l.Prefix + "-" + short + suffix, "enabled": true, "hideName": false,
		"clientIsolationEnabled": isolate, "multicastToUnicastConversionEnabled": false,
		"uapsdEnabled": false, "channel2gLockedTo6": false, "dtimPeriod2gLockedTo3": false,
		"network": map[string]any{"type": "NATIVE"},
	}
}

func broadcastSecurity(extra map[string]any) map[string]any {
	s := map[string]any{"type": "WPA2_PERSONAL", "passphrase": "regression-only-passphrase"}
	for k, v := range extra {
		s[k] = v
	}
	return s
}

// standardBroadcast is a standard broadcast's inputs.
func standardBroadcast(short, suffix string, isolate bool) Values {
	return func(l *Live) map[string]any {
		m := broadcastBase(l, short, suffix, isolate)
		for k, v := range map[string]any{
			"advertiseDeviceName": false, "arpProxyEnabled": false, "bssTransitionEnabled": false,
			"broadcastingFrequenciesGhz": []float64{2.4, 5},
			// WPA with a standard broadcast needs the fast roaming setting
			// (measured: 400 without it).
			"securityConfiguration": broadcastSecurity(map[string]any{"fastRoamingEnabled": false}),
		} {
			m[k] = v
		}
		return m
	}
}

// iotBroadcast is an IoT-optimized broadcast's inputs.
func iotBroadcast(short, suffix string, isolate bool) Values {
	return func(l *Live) map[string]any {
		m := broadcastBase(l, short, suffix, isolate)
		m["securityConfiguration"] = broadcastSecurity(nil)
		return m
	}
}

func init() {
	register(officialSuite("wifi-standard-broadcast", OfficialKind{
		Token: "unifi-native:wifi:StandardBroadcast", Coll: "/wifi/broadcasts", Variant: map[string]any{"type": "STANDARD"},
		Create: standardBroadcast("ssid", "", false), Update: standardBroadcast("ssid", "-renamed", true),
		Drift:     map[string]any{"hideName": true},
		Unmanaged: map[string]any{"bandSteeringEnabled": true},
		Sets:      []string{"broadcastingFrequenciesGHz"},
		ByName:    true,
		Owned:     named,
	}))
	register(officialSuite("wifi-iot-optimized-broadcast", OfficialKind{
		Token: "unifi-native:wifi:IotOptimizedBroadcast", Coll: "/wifi/broadcasts", Variant: map[string]any{"type": "IOT_OPTIMIZED"},
		Create: iotBroadcast("iot", "", false), Update: iotBroadcast("iot", "-renamed", true),
		Drift:     map[string]any{"hideName": true},
		Unmanaged: map[string]any{"clientFilteringPolicy": map[string]any{"action": "BLOCK", "macAddressFilter": []string{"02:00:00:00:00:01"}}},
		ByName:    true,
		Owned:     named,
	}))

	// The broadcast functions, over one broadcast of each variant made
	// through the provider, and the AP group's getter over one AP group.
	register(readSuite("wifi-read", ReadFixture{
		Setup: func(l *Live) []Resource {
			return []Resource{
				{Name: "std", Token: "unifi-native:wifi:StandardBroadcast", Inputs: standardBroadcast("read-ssid", "", false)(l)},
				{Name: "iot", Token: "unifi-native:wifi:IotOptimizedBroadcast", Inputs: iotBroadcast("read-iot", "", false)(l)},
				{Name: "apg", Token: "unifi-native:wifi:ApGroup", Inputs: map[string]any{"name": apgName(l), "deviceMacAddresses": []string{}}},
			}
		},
		Checks: append(engineGets("unifi-native:wifi:getApGroup", "apg", apgName, V2Store{Coll: "apgroups", ListPath: "apgroups", IDField: "_id"}),
			getOf("unifi-native:wifi:getStandardBroadcast", "id", "std", "/wifi/broadcasts/%s"),
			missingOf("unifi-native:wifi:getStandardBroadcast", "id"),
			getOf("unifi-native:wifi:getIotOptimizedBroadcast", "id", "iot", "/wifi/broadcasts/%s"),
			missingOf("unifi-native:wifi:getIotOptimizedBroadcast", "id"),
			listOf("unifi-native:wifi:listBroadcasts", "/wifi/broadcasts", "std", "iot"),
		),
	}))
}

// apgName is the read suite's AP group (engine-served; no device MACs, as
// nothing can be adopted).
func apgName(l *Live) string { return l.Prefix + "-read-apg" }
