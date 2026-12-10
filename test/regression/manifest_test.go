package regression

import (
	"strings"
	"testing"
)

// TestCoverageManifest is the Tier-1 gate (`make test`): coverage.yaml lists
// every resource and function token of the one schema and every config
// variable, names no token the schema lacks, classifies each entry soundly,
// and agrees with the registered suites.
func TestCoverageManifest(t *testing.T) {
	m, err := LoadManifest("coverage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range m.Validate(mustInventory(t), Suites()) {
		t.Error(e)
	}
}

// TestValidateCatchesGaps: the gate fails for a token without an entry and
// an entry without a token (so the bijection is not vacuous).
func TestValidateCatchesGaps(t *testing.T) {
	inv := Inventory{
		Resources: map[string]bool{"unifi-native:a:X": true, "unifi-native:a:Y": true},
		Functions: map[string]bool{"unifi-native:a:getX": true},
		Config:    map[string]bool{"apiKey": true},
	}
	m := &Manifest{Version: 1,
		Resources: map[string]Entry{"unifi-native:a:X": {Class: CRUD}, "unifi-native:a:Gone": {Class: CRUD}},
		Functions: map[string]Entry{"unifi-native:a:getX": {Class: Read, Checks: []string{"get"}}},
		Config:    map[string][]Behaviour{"apiKey": {{ID: "required", Class: Config}}},
	}
	got := errText(m.Validate(inv, nil))
	for _, want := range []string{"unifi-native:a:Y is in the schema but has no manifest entry", "unifi-native:a:Gone names no token"} {
		if !strings.Contains(got, want) {
			t.Errorf("Validate missed %q:\n%s", want, got)
		}
	}
}

// TestValidateClasses: blocked needs a reason, a read entry its checks, a
// class fits its kind, a named suite exists and covers the entry.
func TestValidateClasses(t *testing.T) {
	inv := Inventory{
		Resources: map[string]bool{"unifi-native:a:X": true, "unifi-native:a:Y": true},
		Functions: map[string]bool{"unifi-native:a:getX": true, "unifi-native:a:listX": true},
		Config:    map[string]bool{"apiKey": true},
	}
	m := &Manifest{Version: 1,
		Resources: map[string]Entry{"unifi-native:a:X": {Class: Blocked}, "unifi-native:a:Y": {Class: Read, Checks: []string{"get"}}},
		Functions: map[string]Entry{"unifi-native:a:getX": {Class: Read}, "unifi-native:a:listX": {Class: Read, Checks: []string{"list"}, Suite: "nope"}},
		Config:    map[string][]Behaviour{"apiKey": {{ID: "required", Class: Config}}},
	}
	got := errText(m.Validate(inv, map[string]*Suite{"orphan": {Name: "orphan", Covers: []string{"unifi-native:a:Y"}}}))
	for _, want := range []string{
		"unifi-native:a:X: blocked without a reason",
		`unifi-native:a:Y: class "read" is not one of`,
		"unifi-native:a:getX: a read entry lists no checks",
		"unifi-native:a:listX: suite nope is not registered",
		`suite orphan covers unifi-native:a:Y, but the manifest names suite ""`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Validate missed %q:\n%s", want, got)
		}
	}
}

// TestReport: an item passes only when every promised step passed.
func TestReport(t *testing.T) {
	m := &Manifest{Version: 1,
		Resources: map[string]Entry{"unifi-native:a:X": {Class: CRUD, Suite: "s"}, "unifi-native:a:Y": {Class: Blocked, Reason: "needs a gateway"}, "unifi-native:b:Z": {Class: CRUD}},
		Functions: map[string]Entry{"unifi-native:a:getX": {Class: Read, Checks: []string{"get", "not-found"}, Suite: "s"}},
	}
	var res []Result
	for _, s := range CRUDSteps {
		res = append(res, Result{Item: "unifi-native:a:X", Step: s, Status: "passed"})
	}
	res = append(res, Result{Item: "unifi-native:a:getX", Step: "get", Status: "passed"})
	rep := BuildReport(m, res, map[string]bool{"s": true})
	want := map[string]Status{"unifi-native:a:X": Passed, "unifi-native:a:Y": StatusBlocked, "unifi-native:b:Z": Pending, "unifi-native:a:getX": Failed}
	for _, it := range rep.Items {
		if it.Status != want[it.Key] {
			t.Errorf("%s: %s (%s), want %s", it.Key, it.Status, it.Detail, want[it.Key])
		}
	}
	if g := rep.PendingGroups(); len(g) != 1 || g[0] != "b" {
		t.Errorf("pending groups %v, want [b]", g)
	}
}

func TestPyName(t *testing.T) {
	for in, want := range map[string]string{
		"getARecord": "get_a_record", "getIpv4Rule": "get_ipv4_rule", "listMcLagDomains": "list_mc_lag_domains",
		"ipv4Address": "ipv4_address", "ttlSeconds": "ttl_seconds", "ntpServer1": "ntp_server1",
		"getAaaaRecord": "get_aaaa_record", "broadcastingFrequenciesGHz": "broadcasting_frequencies_g_hz",
		"listSites": "list_sites", "siteId": "site_id",
	} {
		if got := PyName(in); got != want {
			t.Errorf("PyName(%q) = %q, want %q", in, got, want)
		}
	}
}

func errText(errs []error) string {
	var b strings.Builder
	for _, e := range errs {
		b.WriteString(e.Error() + "\n")
	}
	return b.String()
}
