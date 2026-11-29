package provider

import (
	"context"
	"testing"

	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
)

// TestLegacyNamesFromNameMap: the former-name table is the sdkToApi entries
// that are not the current SDK name of their wire name (the broadcast's
// per-band settings, renamed from pulschema's digits, gen
// pass_property_names.go).
func TestLegacyNamesFromNameMap(t *testing.T) {
	n := names{toSDK: map[string]string{"2.4": "band2Point4GHz", "5": "band5GHz"},
		toAPI: map[string]string{"band2Point4GHz": "2.4", "24": "2.4", "band5GHz": "5", "5": "5"}}
	got := n.legacy()
	want := map[string]string{"24": "band2Point4GHz", "5": "band5GHz"}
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
	l := map[string]string{"24": "band2Point4GHz", "5": "band5GHz"}
	in := props(t, map[string]any{
		"name":  "x",
		"rates": map[string]any{"24": 1000.0, "5": 6000.0},
		"list":  []any{map[string]any{"5": 1.0}, "s"},
		"both":  map[string]any{"5": 1.0, "band5GHz": 2.0},
	})
	got := unprops(t, renameLegacy(in, l))
	rates := got["rates"].(map[string]any)
	if rates["band2Point4GHz"] != 1000.0 || rates["band5GHz"] != 6000.0 || len(rates) != 2 {
		t.Errorf("rates %v, want the current names", rates)
	}
	if item := got["list"].([]any)[0].(map[string]any); item["band5GHz"] != 1.0 || len(item) != 1 {
		t.Errorf("list item %v, want the current name", item)
	}
	if both := got["both"].(map[string]any); both["band5GHz"] != 2.0 || len(both) != 1 {
		t.Errorf("both %v, want the current name's value", both)
	}
	plain := props(t, map[string]any{"name": "x"})
	if renameLegacy(plain, l) != plain {
		t.Error("a struct with no former name was copied")
	}
}

// broadcastWith is a standard broadcast's inputs with the per-band rates
// keyed by k24 and k5 (the former or the current names).
func broadcastWith(k24, k5 string) map[string]any {
	return map[string]any{"type": "STANDARD", "name": "ssid", "enabled": true,
		"basicDataRateKbpsByFrequencyGHz": map[string]any{k24: 1000.0, k5: 6000.0}}
}

// TestDiffFormerPropertyNamesIsNoChange: a stack written before the per-band
// properties were renamed (state keyed "24"/"5") diffs as no change against
// a program that sets the same values under the current names; a refresh
// writes the current names.
func TestDiffFormerPropertyNamesIsNoChange(t *testing.T) {
	const id = "33333333-3333-4333-8333-333333333333"
	live := map[string]any{"type": "STANDARD", "id": id, "name": "ssid", "enabled": true,
		"basicDataRateKbpsByFrequencyGHz": map[string]any{"2.4": 1000.0, "5": 6000.0}}
	rp := lifecycleProvider(t, &officialFake{objs: map[string]map[string]any{"/" + id: live}})
	old, state := broadcastWith("24", "5"), broadcastWith("24", "5")
	state["id"] = id
	news := broadcastWith("band2Point4GHz", "band5GHz")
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
		t.Errorf("diff of the former names: changes %v replaces %v detailed %v, want no change",
			resp.GetChanges(), resp.GetReplaces(), resp.GetDetailedDiff())
	}
	rd, err := rp.Read(context.Background(), &pulumirpc.ReadRequest{Id: id, Urn: tok,
		Inputs: props(t, old), Properties: props(t, state)})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []map[string]any{unprops(t, rd.GetInputs()), unprops(t, rd.GetProperties())} {
		rates, _ := s["basicDataRateKbpsByFrequencyGHz"].(map[string]any)
		if rates["band2Point4GHz"] != 1000.0 || rates["band5GHz"] != 6000.0 || len(rates) != 2 {
			t.Errorf("refreshed rates %v, want the current names", rates)
		}
	}
}
