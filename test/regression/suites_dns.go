package regression

import (
	"testing"
)

// The dns group: the record kinds (official, framework-served) and their
// functions. Every input of a record kind is required, so none has an
// unmanaged field; a record has no name, so it imports by its id.

func init() {
	// record declares one record kind: its discriminator, the variant's
	// fields on create and on update, and the field drift changes.
	record := func(suite, token, typ string, create, update, drift map[string]any) {
		in := func(f map[string]any) Values {
			return func(l *Live) map[string]any {
				m := map[string]any{"domain": l.Prefix + "-" + suite + ".regression.test", "enabled": true}
				for k, v := range f {
					m[k] = v
				}
				return m
			}
		}
		register(officialSuite(suite, OfficialKind{
			Token: token, Coll: "/dns/policies", Variant: map[string]any{"type": typ},
			Create: in(create), Update: in(update), Drift: drift,
			NoUnmanaged: "every input of a DNS record is required (the schema's requiredInputs)",
			Owned:       domained,
		}))
	}
	record("dns-a-record", "unifi:dns:ARecord", "A_RECORD",
		map[string]any{"ipv4Address": "192.0.2.10", "ttlSeconds": 300},
		map[string]any{"ipv4Address": "192.0.2.11", "ttlSeconds": 600},
		map[string]any{"ipv4Address": "192.0.2.99"})
	record("dns-aaaa-record", "unifi:dns:AaaaRecord", "AAAA_RECORD",
		map[string]any{"ipv6Address": "2001:db8::10", "ttlSeconds": 300},
		map[string]any{"ipv6Address": "2001:db8::11", "ttlSeconds": 600},
		map[string]any{"ipv6Address": "2001:db8::99"})
	record("dns-cname-record", "unifi:dns:CnameRecord", "CNAME_RECORD",
		map[string]any{"targetDomain": "target-1.regression.test", "ttlSeconds": 300},
		map[string]any{"targetDomain": "target-2.regression.test", "ttlSeconds": 600},
		map[string]any{"targetDomain": "target-drift.regression.test"})
	record("dns-forward-domain", "unifi:dns:ForwardDomain", "FORWARD_DOMAIN",
		map[string]any{"ipAddress": "192.0.2.53"},
		map[string]any{"ipAddress": "192.0.2.54"},
		map[string]any{"ipAddress": "192.0.2.99"})
	record("dns-mx-record", "unifi:dns:MxRecord", "MX_RECORD",
		map[string]any{"mailServerDomain": "mx-1.regression.test", "priority": 10},
		map[string]any{"mailServerDomain": "mx-2.regression.test", "priority": 20},
		map[string]any{"priority": 99})
	record("dns-srv-record", "unifi:dns:SrvRecord", "SRV_RECORD",
		map[string]any{"service": "_sip", "protocol": "_tcp", "serverDomain": "sip-1.regression.test", "port": 5060, "priority": 10, "weight": 5},
		map[string]any{"service": "_sip", "protocol": "_tcp", "serverDomain": "sip-2.regression.test", "port": 5061, "priority": 20, "weight": 10},
		map[string]any{"weight": 99})
	record("dns-txt-record", "unifi:dns:TxtRecord", "TXT_RECORD",
		map[string]any{"text": "v=regression1"},
		map[string]any{"text": "v=regression2"},
		map[string]any{"text": "v=drift"})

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
