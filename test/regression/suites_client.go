package regression

import (
	"fmt"
	"testing"
)

// The client group: the network members group (private v2, engine-served)
// and the client and voucher functions.

func init() {
	name := func(l *Live, suffix string) string { return l.Prefix + "-nmg" + suffix }
	const mac1, mac2 = "02:00:5e:00:00:10", "02:00:5e:00:00:11"
	update := func(l *Live) map[string]any {
		return map[string]any{"name": name(l, "-renamed"), "type": "CLIENTS", "members": []string{mac1, mac2}}
	}
	register(modelSuite("client-member-group", ModelKind{
		Token: "unifi-native:client:MemberGroup",
		// Its item path is singular, its list plural, and its id field "id".
		Store: V2Store{Coll: "network-members-group", ListPath: "network-members-groups", IDField: "id"},
		Create: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, ""), "type": "CLIENTS", "members": []string{mac1}}
		},
		Update: update,
		WantCreate: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, ""), "type": "CLIENTS", "members": []string{mac1}}
		},
		WantUpdate: func(l *Live) map[string]any {
			return map[string]any{"name": name(l, "-renamed"), "type": "CLIENTS", "members": []string{mac1, mac2}}
		},
		Drift:       Fixed(map[string]any{"members": []string{"02:00:5e:00:00:99"}}),
		DriftField:  "members",
		NoUnmanaged: "every input of a members group (name, type, members) is required",
		// The field=value form of the natural key (public-surface.md 3.4).
		ImportID: func(l *Live, _ string) string { return "name=" + name(l, "-renamed") },
	}))
}

// The client functions. No client can connect to a device-less controller
// (the clients list is empty), so the per-type client reads are checked
// not-found only. A voucher is made raw (no resource makes one: POST
// /hotspot/vouchers answers 201 with the vouchers made); the vouchers list
// must hold it. The members group's
// getter reads one group made through the provider.
func init() {
	nmgName := func(l *Live) string { return l.Prefix + "-read-nmg" }
	register(readSuite("client-read", ReadFixture{
		Setup: func(l *Live) []Resource {
			return []Resource{{Name: "nmg", Token: "unifi-native:client:MemberGroup",
				Inputs: map[string]any{"name": nmgName(l), "type": "CLIENTS", "members": []string{"02:00:5e:00:00:30"}}}}
		},
		Raw: func(l *Live, t testing.TB) map[string]string {
			var made []string // every voucher the POST made, deleted even if the check below fails
			t.Cleanup(func() {
				for _, id := range made {
					if code, b := l.Ctl.With(t).Do("DELETE", l.official("/hotspot/vouchers/"+id), nil); code/100 != 2 {
						t.Errorf("deleting the voucher fixture %s: %d %.300s", id, code, b)
					}
				}
			})
			res := l.Ctl.With(t).JSON("POST", l.official("/hotspot/vouchers"), map[string]any{
				"count": 1, "name": l.Prefix + "-voucher", "timeLimitMinutes": 60}, 201).(map[string]any)
			vs, _ := res["vouchers"].([]any)
			for _, v := range vs {
				if m, ok := v.(map[string]any); ok {
					made = append(made, fmt.Sprint(m["id"]))
				}
			}
			if len(made) != 1 {
				t.Fatalf("POST /hotspot/vouchers: %d vouchers, want 1: %.300v", len(made), res)
			}
			return map[string]string{"voucher": made[0]}
		},
		Checks: append(engineGets("unifi-native:client:getMemberGroup", "nmg", nmgName,
			V2Store{Coll: "network-members-group", ListPath: "network-members-groups", IDField: "id"}),
			ReadCheck{Token: "unifi-native:client:getVoucher", Check: "get", Args: siteArgs(nil),
				RawRefs: map[string]string{"id": "voucher"}, Wire: at("/hotspot/vouchers/%s", "voucher")},
			missingOf("unifi-native:client:getVoucher", "id"),
			listOf("unifi-native:client:listVouchers", "/hotspot/vouchers", "voucher"),
			emptyOf("unifi-native:client:listClients", "/clients"),
			missingOf("unifi-native:client:getTeleportClient", "id"),
			missingOf("unifi-native:client:getVpnClient", "id"),
			missingOf("unifi-native:client:getWiredClient", "id"),
			missingOf("unifi-native:client:getWirelessClient", "id"),
		),
	}))
}
