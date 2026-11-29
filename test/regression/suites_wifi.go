package regression

import (
	"strings"
	"testing"
)

// The wifi group: the AP group (private v2, engine-served).

func init() {
	const coll = "apgroups"
	name := func(suffix string) func(*Live) string {
		return func(l *Live) string { return l.Prefix + "-apg" + suffix }
	}
	apg := func(n func(*Live) string) Values {
		// No device MACs: a device that is not adopted is refused
		// (api.err.InvalidDeviceInApGroup), and nothing can be adopted here.
		return func(l *Live) map[string]any { return map[string]any{"name": n(l), "deviceMacs": []string{}} }
	}
	wire := func(n func(*Live) string) Values {
		return func(l *Live) map[string]any { return map[string]any{"name": n(l), "device_macs": []string{}} }
	}
	setName := func(n func(*Live) string) func(l *Live, t testing.TB, id string) {
		return func(l *Live, t testing.TB, id string) {
			v2Put(l, t, coll, coll, "_id", id, func(o map[string]any) { o["name"] = n(l) })
		}
	}
	register(crudSuite("wifi-ap-group", CRUDFixture{
		Token:      "unifi:wifi:ApGroup",
		Create:     apg(name("")),
		Update:     apg(name("-renamed")),
		Get:        func(l *Live, t testing.TB, id string) (map[string]any, bool) { return v2Get(l, t, coll, "_id", id) },
		WantCreate: wire(name("")),
		WantUpdate: wire(name("-renamed")),
		Drift:      setName(name("-drift")),
		DriftField: "name",
		Undo:       setName(name("-renamed")),
		// Measured on a fresh 5.1.15 boot: a raw PUT of for_wlanconf=true
		// answers 400 api.err.ApGroupForWlanMustHaveDevices, and a PUT of
		// another external_id is ignored (the server-minted value stays).
		NoUnmanaged: "no optional input can change without devices: for_wlanconf=true is refused (400 api.err.ApGroupForWlanMustHaveDevices) and external_id is server-minted (a PUT of another value is ignored)",
		Remove: func(l *Live, t testing.TB, id string) {
			if code, b := l.Ctl.Do("DELETE", l.v2(coll+"/"+id), nil); code/100 != 2 {
				t.Fatalf("raw DELETE v2 %s/%s: %d %.300s", coll, id, code, b)
			}
		},
		// The natural key: an AP group imports by its name.
		ImportID: func(l *Live, _ string) string { return name("-renamed")(l) },
		Sweep: func(l *Live, t testing.TB) {
			for _, o := range v2List(l, t, coll) {
				if n, _ := o["name"].(string); strings.HasPrefix(n, l.Prefix) {
					code, _ := l.Ctl.Do("DELETE", l.v2(coll+"/"+o["_id"].(string)), nil)
					t.Errorf("swept leftover AP group %s (%s): %d", o["_id"], n, code)
				}
			}
		},
	}))
}

// The WiFi broadcasts (official, framework-served): a throwaway SSID each,
// WPA2 personal on the native network (the controller requires a network
// with a passphrase), on a controller with no AP to broadcast it.
func init() {
	base := func(l *Live, short, suffix string, isolate bool) map[string]any {
		return map[string]any{
			"name": l.Prefix + "-" + short + suffix, "enabled": true, "hideName": false,
			"clientIsolationEnabled": isolate, "multicastToUnicastConversionEnabled": false,
			"uapsdEnabled": false, "channel2gLockedTo6": false, "dtimPeriod2gLockedTo3": false,
			"network": map[string]any{"type": "NATIVE"},
		}
	}
	security := func(extra map[string]any) map[string]any {
		s := map[string]any{"type": "WPA2_PERSONAL", "passphrase": "regression-only-passphrase"}
		for k, v := range extra {
			s[k] = v
		}
		return s
	}
	standard := func(suffix string, isolate bool) Values {
		return func(l *Live) map[string]any {
			m := base(l, "ssid", suffix, isolate)
			for k, v := range map[string]any{
				"advertiseDeviceName": false, "arpProxyEnabled": false, "bssTransitionEnabled": false,
				"broadcastingFrequenciesGHz": []float64{2.4, 5},
				// WPA with a standard broadcast needs the fast roaming setting
				// (measured: 400 without it).
				"securityConfiguration": security(map[string]any{"fastRoamingEnabled": false}),
			} {
				m[k] = v
			}
			return m
		}
	}
	register(officialSuite("wifi-standard-broadcast", OfficialKind{
		Token: "unifi:wifi:StandardBroadcast", Coll: "/wifi/broadcasts", Variant: map[string]any{"type": "STANDARD"},
		Create: standard("", false), Update: standard("-renamed", true),
		Drift:     map[string]any{"hideName": true},
		Unmanaged: map[string]any{"bandSteeringEnabled": true},
		ByName:    true,
		Owned:     named,
	}))
	iot := func(suffix string, isolate bool) Values {
		return func(l *Live) map[string]any {
			m := base(l, "iot", suffix, isolate)
			m["securityConfiguration"] = security(nil)
			return m
		}
	}
	register(officialSuite("wifi-iot-optimized-broadcast", OfficialKind{
		Token: "unifi:wifi:IotOptimizedBroadcast", Coll: "/wifi/broadcasts", Variant: map[string]any{"type": "IOT_OPTIMIZED"},
		Create: iot("", false), Update: iot("-renamed", true),
		Drift:     map[string]any{"hideName": true},
		Unmanaged: map[string]any{"clientFilteringPolicy": map[string]any{"action": "BLOCK", "macAddressFilter": []string{"02:00:00:00:00:01"}}},
		ByName:    true,
		Owned:     named,
	}))
}
