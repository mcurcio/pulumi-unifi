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

// The app block (private v2, engine-served).
func init() {
	name := func(l *Live, suffix string) string { return l.Prefix + "-fab" + suffix }
	update := func(l *Live) map[string]any {
		return map[string]any{"name": name(l, "-renamed"), "appIds": []int{5, 6},
			"schedule": map[string]any{"mode": "EVERY_DAY", "timeAllDay": true}}
	}
	register(modelSuite("firewall-app-block", ModelKind{
		Token: "unifi:firewall:AppBlock",
		Store: V2Store{Coll: "firewall-app-blocks", ListPath: "firewall-app-blocks", IDField: "_id"},
		Create: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, ""), "appIds": []int{5}, "schedule": map[string]any{"mode": "ALWAYS"}}
		},
		Update: update,
		WantCreate: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, ""), "app_ids": []int{5}, "schedule.mode": "ALWAYS"}
		},
		WantUpdate: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, "-renamed"), "app_ids": []int{5, 6},
				"schedule.mode": "EVERY_DAY", "schedule.time_all_day": true}
		},
		Drift:      Fixed(map[string]any{"app_ids": []int{7}}),
		DriftField: "appIds",
		Unmanaged:  map[string]any{"client_macs": []string{"02:00:5e:00:00:20"}},
		ImportID:   byName(update),
	}))
}

// The matching list functions, over a list made through the provider.
func init() {
	register(readSuite("firewall-read", ReadFixture{
		Setup: func(l *Live) []Resource {
			return []Resource{{Name: "ml", Token: "unifi:firewall:Ipv4MatchingList", Inputs: map[string]any{
				"name": l.Prefix + "-read-ml", "items": []map[string]any{{"type": "IP_ADDRESS", "value": "192.0.2.1"}}}}}
		},
		Checks: []ReadCheck{
			getOf("unifi:firewall:getMatchingList", "trafficMatchingListId", "ml", "/traffic-matching-lists/%s"),
			missingOf("unifi:firewall:getMatchingList", "trafficMatchingListId"),
			listOf("unifi:firewall:listMatchingLists", "/traffic-matching-lists", "ml"),
		},
	}))
}
