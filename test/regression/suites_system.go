package regression

import (
	"fmt"
	"testing"
)

// The system group: the NTP settings singleton (classic, engine-served).

func init() {
	const ntp = "rest/setting/ntp"
	doc := func(l *Live, t testing.TB) map[string]any {
		t.Helper()
		docs := classicDocs(l, t, ntp)
		if len(docs) != 1 {
			t.Fatalf("%s: %d documents, want the one", ntp, len(docs))
		}
		return docs[0]
	}
	register(singletonSuite("system-ntp-settings", SingletonFixture{
		Token:  "unifi:system:NtpSettings",
		Create: Fixed(map[string]any{"settingPreference": "manual", "ntpServer1": "time-reg-1.example.invalid"}),
		Update: Fixed(map[string]any{"settingPreference": "manual", "ntpServer1": "time-reg-2.example.invalid"}),
		Get:    doc,
		// One per site: the id is the site's (whatever backend serves it).
		ID:         func(l *Live, _ map[string]any) string { return l.Site.ID },
		WantCreate: Fixed(map[string]any{"setting_preference": "manual", "ntp_server_1": "time-reg-1.example.invalid"}),
		WantUpdate: Fixed(map[string]any{"setting_preference": "manual", "ntp_server_1": "time-reg-2.example.invalid"}),
		Drift: func(l *Live, t testing.TB) {
			o := doc(l, t)
			o["ntp_server_1"] = "time-reg-drift.example.invalid"
			classicPut(l, t, ntp, o)
		},
		DriftField: "ntpServer1",
		Restore: func(l *Live, t testing.TB, original map[string]any) {
			classicPut(l, t, ntp, original)
			got := doc(l, t)
			for k, v := range original {
				if fmt.Sprint(got[k]) != fmt.Sprint(v) {
					t.Errorf("ntp settings after the restore: %s = %v, want %v", k, got[k], v)
				}
			}
		},
	}))
}
