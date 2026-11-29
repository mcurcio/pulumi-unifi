package gen

import (
	"fmt"
	"sort"
	"strings"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"

	openapigen "github.com/cloudy-sky-software/pulschema/pkg"
)

// applyPropertyNames gives a public name to every property the wire spells
// with no letter (mappings.yaml publicSurface.propertyNames, keyed by the
// wire name). pulschema's SDK name of such a field is its digits ("2.4" →
// "24"), which no SDK can spell and newer Pulumi schema binding refuses.
//
// The rename is in lockstep with the SDK↔API name map, so the wire is
// unchanged: apiToSdk[wire] = the public name, sdkToApi[public] = wire. The
// former SDK name stays in sdkToApi (sdkToApi[former] = wire) as the record
// of a former name: the framework glue reads every sdkToApi entry that is not
// the current SDK name of its wire name as a legacy name, and rewrites it in
// the state it is handed, so a stack written before the rename diffs as no
// change (as the engine's Field.Legacy does for the model kinds).
//
// It is a stage pass (schema.go), so the stage and the unified schema both
// bind; ApplyPublicSurface checks that no name without a letter is left.
// An entry whose former name names no property is a dead entry (an error).
// Deterministic: a pure function of the schema and the mapping.
func applyPropertyNames(s *GenState) error {
	m := publicSurface().PropertyNames
	if len(m) == 0 {
		return nil
	}
	rename := map[string]string{} // former SDK name → public name
	for _, wire := range sortedKeys(m) {
		former := openapigen.ToSdkName(wire)
		if strings.ContainsFunc(m[wire], func(r rune) bool { return !isASCIILetterOrDigit(r) }) {
			return fmt.Errorf("propertyNames: %q → %q is not a Pulumi property name", wire, m[wire])
		}
		rename[former] = m[wire]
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
				if _, clash := ps[nk]; clash {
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
	for _, wire := range sortedKeys(m) {
		former := openapigen.ToSdkName(wire)
		if !used[former] {
			return fmt.Errorf("propertyNames: %q (SDK name %q) names no property (dead entry)", wire, former)
		}
		if s.Meta.APIToSDKNameMap == nil {
			s.Meta.APIToSDKNameMap = map[string]string{}
		}
		if s.Meta.SDKToAPINameMap == nil {
			s.Meta.SDKToAPINameMap = map[string]string{}
		}
		s.Meta.APIToSDKNameMap[wire] = m[wire]
		s.Meta.SDKToAPINameMap[m[wire]] = wire
		s.Meta.SDKToAPINameMap[former] = wire
	}
	return nil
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
