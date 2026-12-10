package contract

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

// TestCheckPropertyNamesFindsDigitNames: a property name with no ASCII
// letter anywhere (a type, a resource, a function) fails the build.
func TestCheckPropertyNamesFindsDigitNames(t *testing.T) {
	pkg := &pschema.PackageSpec{
		Types: map[string]pschema.ComplexTypeSpec{"m:i:T": {ObjectTypeSpec: pschema.ObjectTypeSpec{
			Properties: map[string]pschema.PropertySpec{"24": {}, "ok5": {}}}}},
		Functions: map[string]pschema.FunctionSpec{"m:i:f": {Outputs: &pschema.ObjectTypeSpec{
			Properties: map[string]pschema.PropertySpec{"6": {}}}}},
	}
	err := checkPropertyNames(pkg)
	if err == nil || !strings.Contains(err.Error(), "m:i:T.24") || !strings.Contains(err.Error(), "m:i:f.6") || strings.Contains(err.Error(), "ok5") {
		t.Fatalf("checkPropertyNames = %v, want m:i:T.24 and m:i:f.6 named", err)
	}
}

// TestPropertyNamesOnThePinnedSpec: the contract's schema has no property
// without a letter, the per-band settings and the abbreviations carry their
// propertyNames names, every unit is a Pascal word, and the name map carries
// the wire names plus the former SDK names (read from state as the current
// ones).
func TestPropertyNamesOnThePinnedSpec(t *testing.T) {
	pkg := loadGoldenSchema(t)
	cp, err := Load(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPropertyNames(&pkg); err != nil {
		t.Fatal(err)
	}
	for tok, want := range map[string][]string{
		"unifi-native:wifi:BasicDataRateConfiguration":      {"band2Point4Ghz", "band5Ghz"},
		"unifi-native:wifi:DtimPeriodConfiguration":         {"band2Point4Ghz", "band5Ghz", "band6Ghz"},
		"unifi-native:wifi:HandoffSuggestionsConfiguration": {"band5GhzRssiThreshold", "band6GhzRssiThreshold"},
		"unifi-native:client:GuestAuthorizationUsage":       {"durationSeconds"},
		"unifi-native:device:LagMember":                     {"portIndexes"},
		"unifi-native:device:WirelessRadio":                 {"frequencyGhz", "channelWidthMhz"},
	} {
		ty, ok := pkg.Types[tok]
		if !ok {
			t.Errorf("no type %s", tok)
			continue
		}
		for _, p := range want {
			if _, ok := ty.Properties[p]; !ok {
				t.Errorf("%s has no %s (properties %v)", tok, p, sortedKeys(ty.Properties))
			}
		}
	}
	for wire, name := range map[string]string{"2.4": "band2Point4Ghz", "5": "band5Ghz", "6": "band6Ghz",
		"broadcastingFrequenciesGHz": "broadcastingFrequenciesGhz", "durationSec": "durationSeconds"} {
		if got := cp.WireName(name); got != wire {
			t.Errorf("name map: %q is bound to %q, want %q", name, got, wire)
		}
	}
	// The wire-derived names and the earlier public names stay readable.
	legacy := map[string]string{}
	for _, b := range cp.Bindings {
		for _, n := range b.PropertyNames {
			for _, l := range n.Legacy {
				legacy[l] = n.Wire
			}
		}
	}
	for former, wire := range map[string]string{"24": "2.4", "6": "6",
		"band2Point4GHz": "2.4", "band5GHz": "5", "band6GHz": "6"} {
		if legacy[former] != wire {
			t.Errorf("former name %q reads as %q, want the wire name %q", former, legacy[former], wire)
		}
	}
}

// checkPropertyNames fails on a property name with no ASCII letter (Pulumi
// refuses one; the wire spells some with digits alone).
func checkPropertyNames(pkg *pschema.PackageSpec) error {
	var bad []string
	check := func(owner string, ps map[string]pschema.PropertySpec) {
		for k := range ps {
			if !strings.ContainsFunc(k, func(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }) {
				bad = append(bad, owner+"."+k)
			}
		}
	}
	check("config", pkg.Config.Variables)
	if pkg.Provider != nil {
		check("provider", pkg.Provider.InputProperties)
	}
	for tok, t := range pkg.Types {
		check(tok, t.Properties)
	}
	for tok, r := range pkg.Resources {
		check(tok, r.Properties)
		check(tok, r.InputProperties)
	}
	for tok, f := range pkg.Functions {
		if f.Inputs != nil {
			check(tok, f.Inputs.Properties)
		}
		if f.Outputs != nil {
			check(tok, f.Outputs.Properties)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	sort.Strings(bad)
	return fmt.Errorf("public-surface: property names with no ASCII letter (name them in bindings/<module>.yaml propertyNames): %s", strings.Join(bad, ", "))
}
