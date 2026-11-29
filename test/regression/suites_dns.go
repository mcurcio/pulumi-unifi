package regression

import (
	"strings"
	"testing"
)

// The dns group: the record kinds (official, framework-served) and their
// functions.

func init() {
	aRecord := func(ip string, ttl int) Values {
		return func(l *Live) map[string]any {
			return map[string]any{"domain": l.Prefix + "-a.regression.test", "enabled": true, "ipv4Address": ip, "ttlSeconds": ttl}
		}
	}
	wire := func(in Values) Values {
		return func(l *Live) map[string]any {
			w := map[string]any{"type": "A_RECORD"}
			for k, v := range in(l) {
				w[k] = v
			}
			return w
		}
	}
	register(crudSuite("dns-a-record", CRUDFixture{
		Token:  "unifi:dns:ARecord",
		Create: aRecord("192.0.2.10", 300),
		Update: aRecord("192.0.2.11", 600),
		Get: func(l *Live, t testing.TB, id string) (map[string]any, bool) {
			return officialGet(l, t, "/dns/policies/"+id)
		},
		WantCreate: wire(aRecord("192.0.2.10", 300)),
		WantUpdate: wire(aRecord("192.0.2.11", 600)),
		Drift: func(l *Live, t testing.TB, id string) {
			officialPut(l, t, "/dns/policies/"+id, func(o map[string]any) { o["ipv4Address"] = "192.0.2.99" })
		},
		DriftField: "ipv4Address",
		Undo: func(l *Live, t testing.TB, id string) {
			officialPut(l, t, "/dns/policies/"+id, func(o map[string]any) { o["ipv4Address"] = "192.0.2.11" })
		},
		Sweep: sweepDNS,
	}))

	register(readSuite("dns-read", ReadFixture{
		Setup: func(l *Live) []Resource {
			return []Resource{{Name: "rec", Token: "unifi:dns:ARecord", Inputs: map[string]any{
				"domain": l.Prefix + "-read.regression.test", "enabled": true, "ipv4Address": "192.0.2.20", "ttlSeconds": 300}}}
		},
		Checks: []ReadCheck{
			{Token: "unifi:dns:getARecord", Check: "get", Args: siteArgs(nil), Refs: map[string]string{"dnsPolicyId": "rec"},
				Want: func(t testing.TB, res map[string]any, ids map[string]string) {
					expectResult(t, res, map[string]any{"ipv4_address": "192.0.2.20", "ttl_seconds": 300, "enabled": true})
				}},
			{Token: "unifi:dns:listPolicies", Check: "list", Args: siteArgs(nil),
				Want: func(t testing.TB, res map[string]any, ids map[string]string) {
					if !listHas(res, ids["rec"]) {
						t.Fatalf("listPolicies does not hold the fixture %s: %.400v", ids["rec"], res)
					}
				}},
			{Token: "unifi:dns:getARecord", Check: "not-found", Args: siteArgs(map[string]any{"dnsPolicyId": Missing})},
		},
	}))
}

func sweepDNS(l *Live, t testing.TB) {
	for _, o := range officialList(l, t, "/dns/policies") {
		if d, _ := o["domain"].(string); strings.HasPrefix(d, l.Prefix) {
			code, _ := l.Ctl.Do("DELETE", l.official("/dns/policies/"+o["id"].(string)), nil)
			t.Errorf("swept leftover dns policy %s (%s): %d", o["id"], d, code)
		}
	}
}
