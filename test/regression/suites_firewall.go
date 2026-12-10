package regression

// The firewall group: the traffic matching lists (official, engine-served since contract-first.md §8 step 4).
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
	list("unifi-native:firewall:Ipv4MatchingList", "IPV4_ADDRESSES", "ipv4",
		[]map[string]any{{"type": "IP_ADDRESS", "value": "192.0.2.1"}},
		[]map[string]any{{"type": "IP_ADDRESS", "value": "192.0.2.1"}, {"type": "IP_ADDRESS", "value": "192.0.2.2"}},
		[]map[string]any{{"type": "IP_ADDRESS", "value": "192.0.2.99"}})
	list("unifi-native:firewall:Ipv6MatchingList", "IPV6_ADDRESSES", "ipv6",
		[]map[string]any{{"type": "IP_ADDRESS", "value": "2001:db8::1"}},
		[]map[string]any{{"type": "IP_ADDRESS", "value": "2001:db8::1"}, {"type": "IP_ADDRESS", "value": "2001:db8::2"}},
		[]map[string]any{{"type": "IP_ADDRESS", "value": "2001:db8::99"}})
	list("unifi-native:firewall:PortMatchingList", "PORTS", "port",
		[]map[string]any{{"type": "PORT_NUMBER", "value": 443}},
		[]map[string]any{{"type": "PORT_NUMBER", "value": 443}, {"type": "PORT_NUMBER", "value": 8443}},
		[]map[string]any{{"type": "PORT_NUMBER", "value": 9999}})
}

// The app block (private v2, engine-served).
func init() {
	name := func(l *Live, suffix string) string { return l.Prefix + "-fab" + suffix }
	update := func(l *Live) map[string]any {
		return map[string]any{"name": name(l, "-renamed"), "applicationIds": []int{5, 6},
			"schedule": map[string]any{"mode": "EVERY_DAY", "allDay": true}}
	}
	register(modelSuite("firewall-app-block", ModelKind{
		Token: "unifi-native:firewall:AppBlock",
		Store: V2Store{Coll: "firewall-app-blocks", ListPath: "firewall-app-blocks", IDField: "_id"},
		Create: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, ""), "applicationIds": []int{5}, "schedule": map[string]any{"mode": "ALWAYS"}}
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
		DriftField: "applicationIds",
		Unmanaged:  map[string]any{"client_macs": []string{"02:00:5e:00:00:20"}},
		ImportID:   byName(update),
	}))
}

// The matching list functions, over one list of each variant made through
// the provider (each variant's getter reads its own; the list holds all),
// and the app block's getter over one app block.
func init() {
	fabName := func(l *Live) string { return l.Prefix + "-read-fab" }
	register(readSuite("firewall-read", ReadFixture{
		Setup: func(l *Live) []Resource {
			ml := func(name, token, short string, item map[string]any) Resource {
				return Resource{Name: name, Token: token, Inputs: map[string]any{
					"name": l.Prefix + "-read-ml" + short, "items": []map[string]any{item}}}
			}
			return []Resource{
				ml("ml4", "unifi-native:firewall:Ipv4MatchingList", "4", map[string]any{"type": "IP_ADDRESS", "value": "192.0.2.1"}),
				ml("ml6", "unifi-native:firewall:Ipv6MatchingList", "6", map[string]any{"type": "IP_ADDRESS", "value": "2001:db8::1"}),
				ml("mlp", "unifi-native:firewall:PortMatchingList", "p", map[string]any{"type": "PORT_NUMBER", "value": 443}),
				{Name: "fab", Token: "unifi-native:firewall:AppBlock", Inputs: map[string]any{"name": fabName(l),
					"applicationIds": []int{5}, "schedule": map[string]any{"mode": "ALWAYS"}}},
			}
		},
		Checks: append(engineGets("unifi-native:firewall:getAppBlock", "fab", fabName,
			V2Store{Coll: "firewall-app-blocks", ListPath: "firewall-app-blocks", IDField: "_id"}),
			getOf("unifi-native:firewall:getIpv4MatchingList", "id", "ml4", "/traffic-matching-lists/%s"),
			missingOf("unifi-native:firewall:getIpv4MatchingList", "id"),
			getOf("unifi-native:firewall:getIpv6MatchingList", "id", "ml6", "/traffic-matching-lists/%s"),
			missingOf("unifi-native:firewall:getIpv6MatchingList", "id"),
			getOf("unifi-native:firewall:getPortMatchingList", "id", "mlp", "/traffic-matching-lists/%s"),
			missingOf("unifi-native:firewall:getPortMatchingList", "id"),
			listOf("unifi-native:firewall:listMatchingLists", "/traffic-matching-lists", "ml4", "ml6", "mlp"),
		),
	}))
}
