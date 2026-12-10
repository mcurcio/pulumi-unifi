package regression

// The qos group: the QoS rule (private v2) and the bandwidth profile
// (classic usergroup), both engine-served, and their getters.

func init() {
	name := func(l *Live, short, suffix string) string { return l.Prefix + "-" + short + suffix }
	ruleUpdate := func(l *Live) map[string]any {
		return map[string]any{
			"name": name(l, "qos", "-renamed"), "objective": "LIMIT",
			"schedule": map[string]any{"mode": "ALWAYS"},
			"source":   map[string]any{"matchingTarget": "ANY"},
			// portMatchingType and port dropped: reset to ANY and cleared.
			"destination":       map[string]any{"matchingTarget": "ANY"},
			"downloadLimitKbps": 3000,
		}
	}
	register(modelSuite("qos-rule", ModelKind{
		Token: "unifi-native:qos:Rule",
		Store: V2Store{Coll: "qos-rules", ListPath: "qos-rules", IDField: "_id"},
		Create: func(l *Live) map[string]any {
			return map[string]any{
				"name": name(l, "qos", ""), "objective": "LIMIT",
				"schedule":          map[string]any{"mode": "ALWAYS"},
				"source":            map[string]any{"matchingTarget": "ANY"},
				"destination":       map[string]any{"matchingTarget": "ANY", "portMatchingType": "SPECIFIC", "port": "443"},
				"downloadLimitKbps": 1000,
			}
		},
		Update: ruleUpdate,
		WantCreate: func(l *Live) map[string]any {
			return map[string]any{
				"name": name(l, "qos", ""), "objective": "LIMIT", "schedule.mode": "ALWAYS",
				"source.matching_target": "ANY", "destination.matching_target": "ANY",
				"destination.port_matching_type": "SPECIFIC", "destination.port": "443",
				"download_limit_kbps": 1000,
			}
		},
		WantUpdate: func(l *Live) map[string]any {
			return map[string]any{
				"name": name(l, "qos", "-renamed"), "download_limit_kbps": 3000,
				"destination.matching_target":    "ANY",
				"destination.port_matching_type": "ANY", // dropped: the model default
				"destination.port":               nil,   // dropped: cleared
			}
		},
		Drift:      Fixed(map[string]any{"download_limit_kbps": 777}),
		DriftField: "downloadLimitKbps",
		Unmanaged:  map[string]any{"enabled": true, "download_burst": "SHORT"},
		ImportID:   byName(ruleUpdate),
	}))

	bpUpdate := func(l *Live) map[string]any {
		return map[string]any{"name": name(l, "bwp", "-renamed"), "downloadLimitKbps": 800}
	}
	register(modelSuite("qos-bandwidth-profile", ModelKind{
		Token: "unifi-native:qos:BandwidthProfile",
		Store: ClassicStore{Path: "rest/usergroup"},
		Create: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, "bwp", ""), "downloadLimitKbps": 500}
		},
		Update: bpUpdate,
		WantCreate: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, "bwp", ""), "qos_rate_max_down": 500}
		},
		WantUpdate: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, "bwp", "-renamed"), "qos_rate_max_down": 800}
		},
		Drift:      Fixed(map[string]any{"qos_rate_max_down": 999}),
		DriftField: "downloadLimitKbps",
		Unmanaged:  map[string]any{"qos_rate_max_up": 250},
		ImportID:   byName(bpUpdate),
	}))
}

// The getters, over one rule and one bandwidth profile made through the
// provider.
func init() {
	rule := func(l *Live) string { return l.Prefix + "-read-qos" }
	bwp := func(l *Live) string { return l.Prefix + "-read-bwp" }
	register(readSuite("qos-read", ReadFixture{
		Setup: func(l *Live) []Resource {
			return []Resource{
				{Name: "qr", Token: "unifi-native:qos:Rule", Inputs: map[string]any{
					"name": rule(l), "objective": "LIMIT", "schedule": map[string]any{"mode": "ALWAYS"},
					"source": map[string]any{"matchingTarget": "ANY"}, "destination": map[string]any{"matchingTarget": "ANY"},
					"downloadLimitKbps": 1000}},
				{Name: "bp", Token: "unifi-native:qos:BandwidthProfile", Inputs: map[string]any{"name": bwp(l), "downloadLimitKbps": 500}},
			}
		},
		Checks: append(engineGets("unifi-native:qos:getRule", "qr", rule, V2Store{Coll: "qos-rules", ListPath: "qos-rules", IDField: "_id"}),
			engineGets("unifi-native:qos:getBandwidthProfile", "bp", bwp, ClassicStore{Path: "rest/usergroup"})...),
	}))
}
