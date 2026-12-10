package regression

import (
	"regexp"
	"testing"

	"github.com/mcurcio/pulumi-unifi/test/live/harness"
)

// The device group. A freshly set up UniFi OS Server has no adopted device
// and cannot adopt one (measured: devices, pending devices, lags, MC-LAG
// domains, switch stacks and device tags all list empty), so its functions
// are checked for the empty list and the not-found read, and device:Device
// (take-over only, docs/design/device-take-over.md §7) for the one step such
// a controller allows: a create on a MAC it does not hold fails, naming the
// MACs it does hold, and makes nothing.

func init() {
	register(&Suite{Name: "device-take-over", Covers: []string{"unifi-native:device:Device"}, Run: runDeviceTakeOver})
	register(readSuite("device-read", ReadFixture{
		Checks: []ReadCheck{
			emptyOf("unifi-native:device:listDevices", "/devices"),
			emptyOf("unifi-native:device:listLags", "/switching/lags"),
			emptyOf("unifi-native:device:listMcLagDomains", "/switching/mc-lag-domains"),
			emptyOf("unifi-native:device:listSwitchStacks", "/switching/switch-stacks"),
			emptyOf("unifi-native:device:listTags", "/device-tags"),
			// Site-less: the devices waiting for adoption on the console.
			{Token: "unifi-native:device:listPendingDevices", Check: "empty", Wire: root("/pending-devices")},
			missingOf("unifi-native:device:getDevice", "id"),
			missingOf("unifi-native:device:getLocalLag", "id"),
			missingOf("unifi-native:device:getMcLag", "id"),
			missingOf("unifi-native:device:getSwitchStackLag", "id"),
			missingOf("unifi-native:device:getMcLagDomain", "id"),
			missingOf("unifi-native:device:getSwitchStack", "id"),
		},
	}))
}

// unheldMAC is a MAC address of the documentation range (RFC 7042), which no
// device has.
const unheldMAC = "00:00:5e:00:53:99"

// refusedTakeOver is E1 (docs/design/device-take-over.md §3) on a site that
// holds no device.
var refusedTakeOver = regexp.MustCompile(`no unifi-native:device:Device on site "[^"]+" has macAddress="` + regexp.QuoteMeta(unheldMAC) +
	`" \(the site has: none\); unifi-native:device:Device never creates one`)

func runDeviceTakeOver(r *Run) {
	const item = "unifi-native:device:Device"
	l := r.Live
	r.Step(item, "refuse-unheld", func(t *testing.T) {
		s := r.Stack("device-take-over")
		s.Declare(Spec{Resources: []Resource{{Name: "res", Token: item,
			Inputs: map[string]any{"macAddress": unheldMAC, "name": l.Prefix + "-device"}}}})
		out, err := s.Run("up", "--yes", "--skip-preview", "-s", s.Name)
		switch {
		case err == nil:
			t.Errorf("up succeeded; want it to fail with %q", refusedTakeOver)
		case crash.MatchString(out):
			t.Errorf("the provider crashed:\n%s", harness.Tail(out, 30))
		case !refusedTakeOver.MatchString(out):
			t.Errorf("up failed without %q:\n%s", refusedTakeOver, harness.Tail(out, 20))
		case leaks(out) != "":
			t.Errorf("the error names wire detail (%q):\n%s", leaks(out), harness.Tail(out, 20))
		}
		if got := officialList(l, t, "/devices"); len(got) != 0 {
			t.Errorf("the devices list after the refused take-over holds %d devices, want none", len(got))
		}
	})
}
