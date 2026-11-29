package regression

import "testing"

// The device group. A freshly set up UniFi OS Server has no adopted device
// and cannot adopt one (measured: devices, pending devices, lags, switch
// stacks and device tags all list empty), so its functions are checked for
// the empty list and the not-found read.

func init() {
	register(readSuite("device-read", ReadFixture{
		Checks: []ReadCheck{
			{Token: "unifi:device:listDevices", Check: "empty", Args: siteArgs(nil),
				Want: func(t testing.TB, res map[string]any, _ map[string]string) { expectEmpty(t, res) }},
			{Token: "unifi:device:getDevice", Check: "not-found", Args: siteArgs(map[string]any{"deviceId": Missing})},
		},
	}))
}
