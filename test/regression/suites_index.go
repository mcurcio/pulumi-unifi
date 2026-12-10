package regression

import (
	"fmt"
	"testing"
)

// The index group (site-less) and the read-only catalogues: the application
// info, the countries, the sites, and the DPI categories and applications
// (35 and 2112 on 10.4.57: the list check reads every page of both sides).

func init() {
	register(readSuite("index-read", ReadFixture{
		Checks: []ReadCheck{
			{Token: "unifi-native:index:getApplicationInfo", Check: "get", Wire: root("/info")},
			{Token: "unifi-native:index:listCountries", Check: "list", Wire: root("/countries")},
			{Token: "unifi-native:index:listSites", Check: "list", Wire: root("/sites")},
			{Token: "unifi-native:dpi:listApplicationCategories", Check: "list", Wire: root("/dpi/categories")},
			{Token: "unifi-native:dpi:listApplications", Check: "list", Wire: root("/dpi/applications")},
		},
	}))
	// The NTP settings' getter reads the site's one document (as the
	// resource names its fields).
	ntp := func(l *Live, t testing.TB, res map[string]any) {
		t.Helper()
		docs := classicDocs(l, t, "rest/setting/ntp")
		if len(docs) != 1 {
			t.Fatalf("rest/setting/ntp: %d documents, want the one", len(docs))
		}
		for py, wire := range map[string]string{"mode": "setting_preference", "ntp_server1": "ntp_server_1",
			"ntp_server2": "ntp_server_2", "ntp_server3": "ntp_server_3", "ntp_server4": "ntp_server_4"} {
			if got, want := fmt.Sprint(res[py]), fmt.Sprint(docs[0][wire]); got != want {
				t.Errorf("%s = %s, the API answers %s = %s", py, got, wire, want)
			}
		}
	}
	register(readSuite("system-read", ReadFixture{
		Checks: append(siteGets("unifi-native:system:getNtpSettings", ntp),
			// The two system-defined profiles (Default and UID).
			listOf("unifi-native:system:listRadiusProfiles", "/radius/profiles"),
			// No gateway: both lists are empty.
			emptyOf("unifi-native:vpn:listServers", "/vpn/servers"),
			emptyOf("unifi-native:vpn:listSiteToSiteTunnels", "/vpn/site-to-site-tunnels"),
		),
	}))
}
