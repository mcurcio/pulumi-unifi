package regression

import "testing"

// TestLeaksFlagsWireDetail: the not-found and config checks fail on an error
// that names a wire path, as the live transcript showed them before the
// provider worded its errors (docs/design/public-surface.md I2).
func TestLeaksFlagsWireDetail(t *testing.T) {
	for _, out := range []string{
		`    error: invoke of unifi-native:acl:getIpv4Rule failed: http request failed (status: 404 ): {"requestPath":"/integration/v1/sites/88f7af54/acl-rules/0000"}`,
		`    error: executing http request: Post "https://127.0.0.1:9/proxy/network/integration/v1/sites/default/dns/policies": dial tcp`,
		`    error: reading the console's UniFi Network version: GET https://127.0.0.1:11443/proxy/network/api/s/default/stat/sysinfo: HTTP 401`,
		`    error: create qos:Rule: served by the classic API`,
	} {
		if leaks(out) == "" {
			t.Errorf("not flagged: %s", out)
		}
	}
	for _, out := range []string{
		`    error: invoke acl:getIpv4Rule: HTTP 404: api.err.NotFound: Entity not found`,
		`    error: create dns:TxtRecord: the console did not answer: dial tcp 127.0.0.1:9: connect: connection refused`,
		"Updating (reg1-cfg-x):\n  unifi-native:qos:BandwidthProfile bwp  creating (0s) private notes are fine outside diagnostics",
	} {
		if w := leaks(out); w != "" {
			t.Errorf("flagged %q: %s", w, out)
		}
	}
}
