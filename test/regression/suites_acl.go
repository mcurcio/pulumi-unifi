package regression

import (
	"fmt"
	"slices"
	"testing"
)

// The acl group: the IPv4 and MAC rule kinds (official, engine-served since contract-first.md §8 step 4)
// and the site's rule ordering (official, engine-served singleton).

func init() {
	name := func(l *Live, suffix string) string { return l.Prefix + "-acl" + suffix }
	register(officialSuite("acl-ipv4-rule", OfficialKind{
		Token: "unifi-native:acl:Ipv4Rule", Coll: "/acl-rules", Variant: map[string]any{"type": "IPV4"},
		Create: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, "4"), "enabled": true, "action": "BLOCK", "protocolFilter": []string{"TCP"}}
		},
		Update: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, "4-renamed"), "enabled": true, "action": "ALLOW"}
		},
		// protocolFilter dropped: the rule applies to every protocol again.
		Dropped:   []string{"protocolFilter"},
		Drift:     map[string]any{"enabled": false},
		Unmanaged: map[string]any{"description": "set out of band"},
		ByName:    true,
		Owned:     named,
	}))
	register(officialSuite("acl-mac-rule", OfficialKind{
		Token: "unifi-native:acl:MacRule", Coll: "/acl-rules", Variant: map[string]any{"type": "MAC"},
		Create: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, "mac"), "enabled": true, "action": "BLOCK", "networkIdFilter": l.DefaultNetwork()}
		},
		Update: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, "mac-renamed"), "enabled": true, "action": "ALLOW", "networkIdFilter": l.DefaultNetwork()}
		},
		Drift:     map[string]any{"action": "BLOCK"},
		Unmanaged: map[string]any{"description": "set out of band"},
		ByName:    true,
		Owned:     named,
	}))

	// The ordering orders three rules made raw: r[0] and r[1] managed, r[2]
	// left unmanaged (the tail every ordering PUT must keep).
	const ordering = "/acl-rules/ordering"
	var r []string
	order := func(l *Live, t testing.TB) map[string]any {
		t.Helper()
		o, ok := officialGet(l, t, ordering)
		if !ok {
			t.Fatalf("GET %s: not found", ordering)
		}
		return o
	}
	ids := func(idx ...int) []string {
		var out []string
		for _, i := range idx {
			out = append(out, r[i])
		}
		return out
	}
	put := func(l *Live, t testing.TB, ids []string) {
		t.Helper()
		if code, b := l.Ctl.With(t).Do("PUT", l.official(ordering), map[string]any{"orderedAclRuleIds": ids}); code != 200 {
			t.Fatalf("raw PUT %s: %d %.300s", ordering, code, b)
		}
	}
	register(singletonSuite("acl-rule-ordering", SingletonFixture{
		Token: "unifi-native:acl:RuleOrdering",
		Setup: func(l *Live, t testing.TB) {
			r = nil
			// The order before the fixtures; once they are deleted the site's
			// order must be this again. Registered before any rule is made,
			// and each rule recorded as it is made, so a setup that fails
			// halfway still deletes what it made.
			before := order(l, t)
			t.Cleanup(func() {
				for _, id := range r {
					if code, b := l.Ctl.With(t).Do("DELETE", l.official("/acl-rules/"+id), nil); code != 200 && code != 404 {
						t.Errorf("deleting the ordering fixture rule %s: %d %.300s", id, code, b)
					}
				}
				var want, got []string
				for _, v := range before["orderedAclRuleIds"].([]any) {
					want = append(want, fmt.Sprint(v))
				}
				for _, v := range order(l, t)["orderedAclRuleIds"].([]any) {
					got = append(got, fmt.Sprint(v))
				}
				if !slices.Equal(got, want) {
					t.Errorf("the rule order after the fixtures are deleted: %v, want %v", got, want)
				}
			})
			for i := 0; i < 3; i++ {
				o := l.Ctl.With(t).JSON("POST", l.official("/acl-rules"), map[string]any{
					"type": "IPV4", "name": fmt.Sprintf("%s-ord%d", l.Prefix, i), "enabled": true, "action": "BLOCK"}, 201).(map[string]any)
				r = append(r, fmt.Sprint(o["id"]))
			}
		},
		Get: order,
		// One per site: the id is the site's.
		ID:         func(l *Live, _ map[string]any) string { return l.Site.ID },
		Create:     func(*Live) map[string]any { return map[string]any{"orderedRuleIds": ids(1, 0)} },
		Update:     func(*Live) map[string]any { return map[string]any{"orderedRuleIds": ids(0, 1)} },
		WantCreate: func(*Live) map[string]any { return map[string]any{"orderedAclRuleIds": ids(1, 0, 2)} },
		WantUpdate: func(*Live) map[string]any { return map[string]any{"orderedAclRuleIds": ids(0, 1, 2)} },
		// The unmanaged rule moved ahead of the managed ones.
		Drift:      func(l *Live, t testing.TB) { put(l, t, ids(2, 0, 1)) },
		DriftField: "orderedRuleIds",
		// No Restore: the setup's cleanup deletes the fixture rules and checks
		// the order is the one before them (it runs after the destroy).
	}))
}

// The rule functions, over one rule of each served type made through the
// provider, and the site's rule ordering (its getter reads the whole order).
func init() {
	order := func(l *Live, t testing.TB, res map[string]any) {
		t.Helper()
		o, ok := officialGet(l, t, "/acl-rules/ordering")
		if !ok {
			t.Fatal("raw GET /acl-rules/ordering: not found")
		}
		want := fmt.Sprint(o["orderedAclRuleIds"])
		if got := fmt.Sprint(res["ordered_rule_ids"]); got != want {
			t.Errorf("ordered_rule_ids %s, the API answers %s", got, want)
		}
		if got := fmt.Sprint(res["effective_order"]); got != want {
			t.Errorf("effective_order %s, the API answers %s", got, want)
		}
		if res["unlisted"] != "LAST" {
			t.Errorf("unlisted %v, want LAST (what an import adopts)", res["unlisted"])
		}
	}
	register(readSuite("acl-read", ReadFixture{
		Setup: func(l *Live) []Resource {
			return []Resource{
				{Name: "r4", Token: "unifi-native:acl:Ipv4Rule", Inputs: map[string]any{
					"name": l.Prefix + "-read-acl4", "enabled": true, "action": "BLOCK", "protocolFilter": []string{"TCP"}}},
				{Name: "rmac", Token: "unifi-native:acl:MacRule", Inputs: map[string]any{
					"name": l.Prefix + "-read-aclmac", "enabled": true, "action": "BLOCK", "networkIdFilter": l.DefaultNetwork()}},
			}
		},
		Checks: append(siteGets("unifi-native:acl:getRuleOrdering", order),
			getOf("unifi-native:acl:getIpv4Rule", "id", "r4", "/acl-rules/%s"),
			missingOf("unifi-native:acl:getIpv4Rule", "id"),
			getOf("unifi-native:acl:getMacRule", "id", "rmac", "/acl-rules/%s"),
			missingOf("unifi-native:acl:getMacRule", "id"),
			listOf("unifi-native:acl:listRules", "/acl-rules", "r4", "rmac"),
		),
	}))
}
