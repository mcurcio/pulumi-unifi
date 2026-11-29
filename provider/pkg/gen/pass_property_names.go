package gen

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"

	openapigen "github.com/cloudy-sky-software/pulschema/pkg"
)

// applyPropertyNames gives a public name to every property whose derived
// name reads badly: the wire fields spelled with no letter (a band "2.4") and
// the abbreviations no SDK should carry (durationSec), both named in
// mappings.yaml publicSurface.propertyNames keyed by the wire name; and, by
// rule, every unit symbol in a property name spelled as a Pascal word
// (publicSurface.units: frequencyGHz -> frequencyGhz, R6 for units).
//
// The rename is in lockstep with the SDK↔API name map, so the wire is
// unchanged: apiToSdk[wire] = the public name, sdkToApi[public] = wire. Every
// former SDK name stays in sdkToApi (sdkToApi[former] = wire) as the record
// of a former name: the wire-derived name, and the earlier public names of
// publicSurface.formerPropertyNames. The framework glue reads every sdkToApi
// entry that is not the current SDK name of its wire name as a legacy name,
// and rewrites it in the state it is handed, so a stack written before the
// rename diffs as no change (as the engine's Field.Legacy does for the model
// kinds). The map is global (the framework applies it at every depth), so a
// public name another wire field already carries is an error.
//
// It is a stage pass (schema.go), so the stage and the unified schema both
// bind; ApplyPublicSurface checks that no name without a letter is left.
// An entry whose former name names no property is a dead entry (an error).
// Deterministic: a pure function of the schema and the mapping.
func applyPropertyNames(s *GenState) error {
	ps := publicSurface()
	rename := map[string]string{} // former SDK name → public name
	wireOf := map[string]string{} // former SDK name → wire name
	explicit := map[string]bool{}
	for _, wire := range sortedKeys(ps.PropertyNames) {
		former := openapigen.ToSdkName(wire)
		if strings.ContainsFunc(ps.PropertyNames[wire], func(r rune) bool { return !isASCIILetterOrDigit(r) }) {
			return fmt.Errorf("propertyNames: %q → %q is not a Pulumi property name", wire, ps.PropertyNames[wire])
		}
		rename[former] = ps.PropertyNames[wire]
		wireOf[former] = wire
		explicit[former] = true
	}
	all := map[string]bool{}
	collect := func(m map[string]pschema.PropertySpec) {
		for k := range m {
			all[k] = true
		}
	}
	for _, t := range s.Pkg.Types {
		collect(t.Properties)
	}
	for _, r := range s.Pkg.Resources {
		collect(r.Properties)
		collect(r.InputProperties)
	}
	for _, f := range s.Pkg.Functions {
		for _, o := range []*pschema.ObjectTypeSpec{f.Inputs, f.Outputs} {
			if o != nil {
				collect(o.Properties)
			}
		}
	}
	for _, k := range sortedKeys(all) {
		cur := k
		if r, ok := rename[k]; ok {
			cur = r
		}
		if u := unitWords(cur); u != cur || explicit[k] {
			rename[k] = u
			if _, ok := wireOf[k]; !ok {
				wireOf[k] = k
				if w, ok := s.Meta.SDKToAPINameMap[k]; ok {
					wireOf[k] = w
				}
			}
		}
	}
	for _, former := range sortedKeys(rename) {
		if pub := rename[former]; all[pub] && rename[pub] == "" && pub != former {
			return fmt.Errorf("propertyNames: %q → %q: another property is already named %q (the name map is global)", former, pub, pub)
		}
	}
	if len(rename) == 0 {
		return nil
	}
	used := map[string]bool{}
	props := func(owner string, ps map[string]pschema.PropertySpec, req []string) (map[string]pschema.PropertySpec, []string, error) {
		if len(ps) == 0 {
			return ps, req, nil
		}
		hit := false
		for k := range ps {
			if _, ok := rename[k]; ok {
				hit = true
			}
		}
		if !hit {
			return ps, req, nil
		}
		out := make(map[string]pschema.PropertySpec, len(ps))
		for k, v := range ps {
			if nk, ok := rename[k]; ok {
				if _, clash := ps[nk]; clash && nk != k {
					return nil, nil, fmt.Errorf("propertyNames: %s already has a property %q", owner, nk)
				}
				used[k] = true
				k = nk
			}
			out[k] = v
		}
		nreq := make([]string, 0, len(req))
		for _, r := range req {
			if nr, ok := rename[r]; ok {
				r = nr
			}
			nreq = append(nreq, r)
		}
		sort.Strings(nreq)
		if len(req) == 0 {
			nreq = req
		}
		return out, nreq, nil
	}
	var err error
	for _, tok := range sortedKeys(s.Pkg.Types) {
		t := s.Pkg.Types[tok]
		if t.Properties, t.Required, err = props(tok, t.Properties, t.Required); err != nil {
			return err
		}
		s.Pkg.Types[tok] = t
	}
	for _, tok := range sortedKeys(s.Pkg.Resources) {
		r := s.Pkg.Resources[tok]
		if r.Properties, r.Required, err = props(tok, r.Properties, r.Required); err != nil {
			return err
		}
		if r.InputProperties, r.RequiredInputs, err = props(tok, r.InputProperties, r.RequiredInputs); err != nil {
			return err
		}
		s.Pkg.Resources[tok] = r
	}
	for _, tok := range sortedKeys(s.Pkg.Functions) {
		f := s.Pkg.Functions[tok]
		for _, o := range []*pschema.ObjectTypeSpec{f.Inputs, f.Outputs} {
			if o != nil {
				if o.Properties, o.Required, err = props(tok, o.Properties, o.Required); err != nil {
					return err
				}
			}
		}
		s.Pkg.Functions[tok] = f
	}
	if s.Meta.APIToSDKNameMap == nil {
		s.Meta.APIToSDKNameMap = map[string]string{}
	}
	if s.Meta.SDKToAPINameMap == nil {
		s.Meta.SDKToAPINameMap = map[string]string{}
	}
	for _, former := range sortedKeys(rename) {
		if !used[former] {
			return fmt.Errorf("propertyNames: %q (SDK name %q) names no property (dead entry)", wireOf[former], former)
		}
		wire, pub := wireOf[former], rename[former]
		s.Meta.APIToSDKNameMap[wire] = pub
		s.Meta.SDKToAPINameMap[pub] = wire
		if former != pub {
			s.Meta.SDKToAPINameMap[former] = wire
		}
		for _, f := range ps.FormerPropertyNames[pub] {
			s.Meta.SDKToAPINameMap[f] = wire
		}
	}
	for _, pub := range sortedKeys(ps.FormerPropertyNames) {
		if _, ok := s.Meta.SDKToAPINameMap[pub]; !ok {
			return fmt.Errorf("formerPropertyNames: %q is not a renamed property (dead entry)", pub)
		}
	}
	return nil
}

// unitWords spells every unit symbol of a property name as a Pascal word
// (publicSurface.units, longest first): "broadcastingFrequenciesGHz" →
// "broadcastingFrequenciesGhz", so every SDK splits it as one word
// (broadcasting_frequencies_ghz, not ..._g_hz).
func unitWords(name string) string {
	units := publicSurface().Units
	keys := sortedKeys(units)
	sort.SliceStable(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, u := range keys {
		for i := 0; ; {
			j := strings.Index(name[i:], u)
			if j < 0 {
				break
			}
			j += i
			end := j + len(u)
			// a whole word: not the tail of an upper-case run, not the head of a longer word
			if (j == 0 || !unicode.IsUpper(rune(name[j-1]))) && (end == len(name) || !unicode.IsLower(rune(name[end]))) {
				name = name[:j] + units[u] + name[end:]
				i = j + len(units[u])
				continue
			}
			i = j + 1
		}
	}
	return name
}

func isASCIILetterOrDigit(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

// checkPropertyNames fails on any property name of the schema with no ASCII
// letter: no SDK can spell it, and Pulumi's schema binding refuses it. Every
// such wire name takes a name in publicSurface.propertyNames.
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
	return fmt.Errorf("public-surface: property names with no ASCII letter (name them in mappings.yaml publicSurface.propertyNames): %s", strings.Join(bad, ", "))
}
