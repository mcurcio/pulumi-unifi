package regression

// The firewall group: the traffic matching lists (official, framework-served).
// A matching list's inputs (name, items) are both required, so none has an
// unmanaged field. Zones and policies are blocked (coverage.yaml).

func init() {
	list := func(token, typ, short string, create, update, drift []map[string]any) {
		in := func(suffix string, items []map[string]any) Values {
			return func(l *Live) map[string]any {
				return map[string]any{"name": l.Prefix + "-ml" + short + suffix, "items": items}
			}
		}
		register(officialSuite("firewall-"+short+"-matching-list", OfficialKind{
			Token: token, Coll: "/traffic-matching-lists", Variant: map[string]any{"type": typ},
			Create: in("", create), Update: in("-renamed", update),
			Drift:       map[string]any{"items": drift},
			NoUnmanaged: "both inputs of a matching list (name, items) are required",
			ByName:      true,
			Owned:       named,
		}))
	}
	list("unifi:firewall:Ipv4MatchingList", "IPV4_ADDRESSES", "ipv4",
		[]map[string]any{{"type": "IP_ADDRESS", "value": "192.0.2.1"}},
		[]map[string]any{{"type": "IP_ADDRESS", "value": "192.0.2.1"}, {"type": "IP_ADDRESS", "value": "192.0.2.2"}},
		[]map[string]any{{"type": "IP_ADDRESS", "value": "192.0.2.99"}})
	list("unifi:firewall:Ipv6MatchingList", "IPV6_ADDRESSES", "ipv6",
		[]map[string]any{{"type": "IP_ADDRESS", "value": "2001:db8::1"}},
		[]map[string]any{{"type": "IP_ADDRESS", "value": "2001:db8::1"}, {"type": "IP_ADDRESS", "value": "2001:db8::2"}},
		[]map[string]any{{"type": "IP_ADDRESS", "value": "2001:db8::99"}})
	list("unifi:firewall:PortMatchingList", "PORTS", "port",
		[]map[string]any{{"type": "PORT_NUMBER", "value": 443}},
		[]map[string]any{{"type": "PORT_NUMBER", "value": 443}, {"type": "PORT_NUMBER", "value": 8443}},
		[]map[string]any{{"type": "PORT_NUMBER", "value": 9999}})
}
