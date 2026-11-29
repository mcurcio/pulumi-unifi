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
