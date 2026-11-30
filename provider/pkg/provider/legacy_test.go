package provider

import (
	"context"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"

	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
)

// TestLegacyNamesFromNameMap: the former-name table is the sdkToApi entries
// that are not the current SDK name of their wire name (the broadcast's
// per-band settings, renamed from pulschema's digits, gen
// pass_property_names.go).
func TestLegacyNamesFromNameMap(t *testing.T) {
	n := names{toSDK: map[string]string{"2.4": "band2Point4Ghz", "5": "band5Ghz"},
		toAPI: map[string]string{"band2Point4Ghz": "2.4", "band2Point4GHz": "2.4", "24": "2.4", "band5Ghz": "5", "5": "5"}}
	got := n.legacy()
	want := map[string]string{"24": "band2Point4Ghz", "band2Point4GHz": "band2Point4Ghz", "5": "band5Ghz"}
	if len(got) != len(want) {
		t.Fatalf("legacy %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("legacy[%s] = %q, want %q", k, got[k], v)
		}
	}
}

// TestRenameLegacyAtEveryDepth: a former name is rewritten in nested objects
// and list items; a struct with none is returned as is; a value the current
// name already holds wins.
func TestRenameLegacyAtEveryDepth(t *testing.T) {
	l := map[string]string{"24": "band2Point4Ghz", "5": "band5Ghz"}
	in := props(t, map[string]any{
		"name":  "x",
		"rates": map[string]any{"24": 1000.0, "5": 6000.0},
		"list":  []any{map[string]any{"5": 1.0}, "s"},
		"both":  map[string]any{"5": 1.0, "band5Ghz": 2.0},
	})
	got := unprops(t, renameLegacy(in, l))
	rates := got["rates"].(map[string]any)
	if rates["band2Point4Ghz"] != 1000.0 || rates["band5Ghz"] != 6000.0 || len(rates) != 2 {
		t.Errorf("rates %v, want the current names", rates)
	}
	if item := got["list"].([]any)[0].(map[string]any); item["band5Ghz"] != 1.0 || len(item) != 1 {
		t.Errorf("list item %v, want the current name", item)
	}
	if both := got["both"].(map[string]any); both["band5Ghz"] != 2.0 || len(both) != 1 {
		t.Errorf("both %v, want the current name's value", both)
	}
	plain := props(t, map[string]any{"name": "x"})
	if renameLegacy(plain, l) != plain {
		t.Error("a struct with no former name was copied")
	}
}

// standardBroadcast is m (a standard broadcast's name, enabled flag and
// what the test is about) with every other required input of the variant:
// the engine's Check requires them all, as the console's create does.
func standardBroadcast(m map[string]any) map[string]any {
	out := map[string]any{"type": "STANDARD", "advertiseDeviceName": false, "arpProxyEnabled": false,
		"broadcastingFrequenciesGhz": []any{2.4}, "bssTransitionEnabled": false, "channel2gLockedTo6": false,
		"clientIsolationEnabled": false, "dtimPeriod2gLockedTo3": false, "hideName": false,
		"multicastToUnicastConversionEnabled": false, "uapsdEnabled": false,
		"securityConfiguration": map[string]any{"type": "OPEN"}}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// broadcastWith is a standard broadcast's inputs with the per-band rates
// under rates and keyed by k24 and k5 (the former or the current names).
func broadcastWith(rates, k24, k5 string) map[string]any {
	return standardBroadcast(map[string]any{"name": "ssid", "enabled": true,
		rates: map[string]any{k24: 1000.0, k5: 6000.0}})
}

// TestDiffFormerPropertyNamesIsNoChange: a stack written before a property
// rename diffs as no change against a program that sets the same values under
// the current names, and a refresh writes the current names. Two former
// generations: the per-band keys as pulschema's digits ("24"/"5") and as
// band2Point4GHz/band5GHz, each under the former unit spelling of the rates
// (basicDataRateKbpsByFrequencyGHz).
func TestDiffFormerPropertyNamesIsNoChange(t *testing.T) {
	const id = "33333333-3333-4333-8333-333333333333"
	const formerRates, rates = "basicDataRateKbpsByFrequencyGHz", "basicDataRateKbpsByFrequencyGhz"
	for _, rt := range runtimes {
		for _, former := range [][2]string{{"24", "5"}, {"band2Point4GHz", "band5GHz"}} {
			live := standardBroadcast(map[string]any{"id": id, "name": "ssid", "enabled": true,
				"broadcastingFrequenciesGHz":      []any{2.4},
				"basicDataRateKbpsByFrequencyGHz": map[string]any{"2.4": 1000.0, "5": 6000.0}})
			delete(live, "broadcastingFrequenciesGhz")
			rp := lifecycleProvider(t, &officialFake{objs: map[string]map[string]any{"/" + id: live}}, rt)
			old, state := broadcastWith(formerRates, former[0], former[1]), broadcastWith(formerRates, former[0], former[1])
			state["id"] = id
			news := broadcastWith(rates, "band2Point4Ghz", "band5Ghz")
			tok := urn("unifi:wifi:StandardBroadcast")
			ck, err := rp.Check(context.Background(), &pulumirpc.CheckRequest{Urn: tok, Olds: props(t, old), News: props(t, news)})
			if err != nil {
				t.Fatal(err)
			}
			if len(ck.GetFailures()) != 0 {
				t.Fatalf("check failures %v", ck.GetFailures())
			}
			resp, err := rp.Diff(context.Background(), &pulumirpc.DiffRequest{Id: id, Urn: tok,
				Olds: props(t, state), OldInputs: props(t, old), News: ck.GetInputs()})
			if err != nil {
				t.Fatal(err)
			}
			if resp.GetChanges() == pulumirpc.DiffResponse_DIFF_SOME || len(resp.GetReplaces()) != 0 {
				t.Errorf("%v: diff of the former names: changes %v replaces %v detailed %v, want no change",
					former, resp.GetChanges(), resp.GetReplaces(), resp.GetDetailedDiff())
			}
			rd, err := rp.Read(context.Background(), &pulumirpc.ReadRequest{Id: id, Urn: tok,
				Inputs: props(t, old), Properties: props(t, state)})
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range []map[string]any{unprops(t, rd.GetInputs()), unprops(t, rd.GetProperties())} {
				r, _ := s[rates].(map[string]any)
				if r["band2Point4Ghz"] != 1000.0 || r["band5Ghz"] != 6000.0 || len(r) != 2 {
					t.Errorf("%v: refreshed rates %v, want the current names", former, s)
				}
				if _, stale := s[formerRates]; stale {
					t.Errorf("%v: the refresh kept %s", former, formerRates)
				}
			}
		}
	}
}

// TestVariantUnionNestedValuesRoundTrip: a nested variant value (a
// broadcast's WPA2 personal security configuration, a union in the schema)
// passes Check, refreshes its variant fields from the object (projected on
// the variant, not the family base) and diffs as no change at the live value.
func TestVariantUnionNestedValuesRoundTrip(t *testing.T) {
	const id = "44444444-4444-4444-8444-444444444444"
	sec := func(pass string) map[string]any {
		return map[string]any{"type": "WPA2_PERSONAL", "passphrase": pass, "fastRoamingEnabled": false}
	}
	live := standardBroadcast(map[string]any{"id": id, "name": "ssid", "enabled": true, "securityConfiguration": sec("live-passphrase"),
		"broadcastingFrequenciesGHz": []any{2.4}})
	delete(live, "broadcastingFrequenciesGhz")
	eachRuntime(t, func() *officialFake { return &officialFake{objs: map[string]map[string]any{"/" + id: copyObj(live)}} },
		func(t *testing.T, rp pulumirpc.ResourceProviderServer, _ *officialFake) {
			tok := urn("unifi:wifi:StandardBroadcast")
			old := standardBroadcast(map[string]any{"name": "ssid", "enabled": true, "securityConfiguration": sec("old-passphrase")})
			ck, err := rp.Check(context.Background(), &pulumirpc.CheckRequest{Urn: tok, News: props(t, old)})
			if err != nil || len(ck.GetFailures()) != 0 {
				t.Fatalf("check: %v %v", err, ck.GetFailures())
			}
			state := standardBroadcast(map[string]any{"id": id, "name": "ssid", "enabled": true, "securityConfiguration": sec("old-passphrase")})
			rd, err := rp.Read(context.Background(), &pulumirpc.ReadRequest{Id: id, Urn: tok, Inputs: props(t, old), Properties: props(t, state)})
			if err != nil {
				t.Fatal(err)
			}
			in := unprops(t, rd.GetInputs())
			got, _ := in["securityConfiguration"].(map[string]any)
			pass := got["passphrase"]
			if s, ok := pass.(*resource.Secret); ok {
				pass = s.Element.V // the engine marks the controller-sent secret
			}
			if pass != "live-passphrase" || got["type"] != "WPA2_PERSONAL" || got["fastRoamingEnabled"] != false {
				t.Errorf("refreshed securityConfiguration %v, want the live WPA2 personal variant", got)
			}
			news := standardBroadcast(map[string]any{"name": "ssid", "enabled": true, "securityConfiguration": sec("live-passphrase")})
			resp, err := rp.Diff(context.Background(), &pulumirpc.DiffRequest{Id: id, Urn: tok,
				Olds: rd.GetProperties(), OldInputs: rd.GetInputs(), News: props(t, news)})
			if err != nil {
				t.Fatal(err)
			}
			if resp.GetChanges() == pulumirpc.DiffResponse_DIFF_SOME {
				t.Errorf("diff at the live value: %v %v, want no change", resp.GetChanges(), resp.GetDetailedDiff())
			}
		})
}
