package regression

// The index group (site-less) and the read-only catalogues: the application
// info, the countries, the sites, and the DPI categories and applications
// (35 and 2112 on 10.4.57: the list check reads every page of both sides).

func init() {
	register(readSuite("index-read", ReadFixture{
		Checks: []ReadCheck{
			{Token: "unifi:index:getApplicationInfo", Check: "get", Wire: root("/info")},
			{Token: "unifi:index:listCountries", Check: "list", Wire: root("/countries")},
			{Token: "unifi:index:listSites", Check: "list", Wire: root("/sites")},
			{Token: "unifi:dpi:listApplicationCategories", Check: "list", Wire: root("/dpi/categories")},
			{Token: "unifi:dpi:listApplications", Check: "list", Wire: root("/dpi/applications")},
		},
	}))
	register(readSuite("system-read", ReadFixture{
		Checks: []ReadCheck{
			// The two system-defined profiles (Default and UID).
			listOf("unifi:system:listRadiusProfiles", "/radius/profiles"),
			// No gateway: both lists are empty.
			emptyOf("unifi:vpn:listServers", "/vpn/servers"),
			emptyOf("unifi:vpn:listSiteToSiteTunnels", "/vpn/site-to-site-tunnels"),
		},
	}))
}
