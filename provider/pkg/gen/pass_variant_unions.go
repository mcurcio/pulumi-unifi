package gen

import (
	"fmt"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"

	openapigen "github.com/cloudy-sky-software/pulschema/pkg"
)

// variantUnionsPass completes the unions pulschema emits for the variant
// families (openapi_variant_unions.go; contract-first.md §5.2):
//
//   - each union's discriminator mapping is rebuilt from the spec (pulschema
//     matches a mapping target to a member by substring, which a member whose
//     name contains another's gets wrong), value → the member's type;
//   - each member's discriminator property is fixed to the values that select
//     it: a const (with that value as its default, so an input need not
//     repeat it) when one value does, else a closed enum of exactly its
//     values (the named-protocol variant that ~48 protocol names share, which
//     leaves out the names with variants of their own); it is required, so
//     the members are told apart on the wire (a value carries the
//     discriminator, and no two members admit one value);
//   - each member keeps its variant's own required fields (the `required`
//     next to a variant's allOf, which pulschema drops).
//
// A member whose type names no component, a union over a variant set no
// family has, two families mapping one variant set differently, or two
// members of one union sharing a value is a spec or derivation drift: an
// error. Deterministic: every decision is a function of the spec and the
// union; types and values are visited sorted.
func variantUnionsPass(s *GenState) error {
	if s.Doc == nil || s.Doc.Components == nil {
		return nil
	}
	keyByName := map[string]string{}
	for _, key := range sortedKeys(s.Doc.Components.Schemas) {
		keyByName[openapigen.ToPascalCase(key)] = key
	}
	type family struct {
		prop    string            // the discriminator, API name
		byValue map[string]string // value → variant component key
	}
	families := map[string]*family{} // signature (SDK prop + variant keys) → family
	bases := familyBases(s.Doc)
	for _, ref := range sortedKeys(bases) {
		d := bases[ref].Discriminator
		f := &family{prop: d.PropertyName, byValue: map[string]string{}}
		keys := map[string]bool{}
		for v, m := range d.Mapping {
			k := strings.TrimPrefix(m.Ref, "#/components/schemas/")
			f.byValue[v] = k
			keys[k] = true
		}
		sig := openapigen.ToSdkName(f.prop) + "|" + strings.Join(sortedKeys(keys), ",")
		if prev, ok := families[sig]; ok && !sameMapping(prev.byValue, f.byValue) {
			return fmt.Errorf("variant-unions: two families over %s map their variants differently", sig)
		}
		families[sig] = f
	}

	values := map[string]map[string]bool{} // member type token → its values
	propOf := map[string]string{}          // member type token → discriminator (API name)
	keyOf := map[string]string{}           // member type token → variant component key
	var err error
	fail := func(f string, a ...any) {
		if err == nil {
			err = fmt.Errorf("variant-unions: "+f, a...)
		}
	}
	forEachTypeSpec(s, func(ts *pschema.TypeSpec) {
		walkTypeSpec(ts, func(t *pschema.TypeSpec) {
			if len(t.OneOf) == 0 || t.Discriminator == nil {
				return
			}
			tokOfKey := map[string]string{}
			for _, m := range t.OneOf {
				tok := refTypeToken(m.Ref)
				_, short := splitToken(tok)
				key, ok := keyByName[short]
				if tok == "" || !ok {
					fail("union member %q names no component", m.Ref)
					return
				}
				tokOfKey[key] = tok
			}
			sig := t.Discriminator.PropertyName + "|" + strings.Join(sortedKeys(tokOfKey), ",")
			f, ok := families[sig]
			if !ok {
				fail("a union over %s is no family of the spec", sig)
				return
			}
			mapping := map[string]string{}
			for _, v := range sortedKeys(f.byValue) {
				tok := tokOfKey[f.byValue[v]]
				mapping[v] = "#/types/" + tok
				if values[tok] == nil {
					values[tok] = map[string]bool{}
				}
				values[tok][v] = true
				if p, ok := propOf[tok]; ok && p != f.prop {
					fail("%s is a variant of two discriminators, %s and %s", tok, p, f.prop)
				}
				propOf[tok], keyOf[tok] = f.prop, f.byValue[v]
			}
			t.Discriminator.Mapping = mapping
		})
	})
	if err != nil {
		return err
	}
	// A family of one variant is used as the variant itself (no union): its
	// type, wherever pulschema built it, takes the family's value too.
	typesByName := map[string][]string{}
	for _, tok := range sortedKeys(s.Pkg.Types) {
		_, short := splitToken(tok)
		typesByName[short] = append(typesByName[short], tok)
	}
	for _, sig := range sortedKeys(families) {
		f := families[sig]
		keys := map[string]bool{}
		for _, k := range f.byValue {
			keys[k] = true
		}
		if len(keys) != 1 {
			continue
		}
		for _, v := range sortedKeys(f.byValue) {
			for _, tok := range typesByName[openapigen.ToPascalCase(f.byValue[v])] {
				if values[tok] == nil {
					values[tok] = map[string]bool{}
				}
				values[tok][v] = true
				if p, ok := propOf[tok]; ok && p != f.prop {
					return fmt.Errorf("variant-unions: %s is a variant of two discriminators, %s and %s", tok, p, f.prop)
				}
				propOf[tok], keyOf[tok] = f.prop, f.byValue[v]
			}
		}
	}

	// Members of one union must not share a value (a member's values are
	// every value any family selects it by).
	forEachTypeSpec(s, func(ts *pschema.TypeSpec) {
		walkTypeSpec(ts, func(t *pschema.TypeSpec) {
			if len(t.OneOf) == 0 || t.Discriminator == nil {
				return
			}
			owner := map[string]string{}
			for _, m := range t.OneOf {
				tok := refTypeToken(m.Ref)
				for v := range values[tok] {
					if o, dup := owner[v]; dup && o != tok {
						fail("%s and %s both admit %s=%q", o, tok, t.Discriminator.PropertyName, v)
					}
					owner[v] = tok
				}
			}
		})
	})
	if err != nil {
		return err
	}

	replaced := map[string]bool{} // types a discriminator was typed by before
	for _, tok := range sortedKeys(values) {
		ct, ok := s.Pkg.Types[tok]
		if !ok {
			return fmt.Errorf("variant-unions: union member %s is not a type", tok)
		}
		prop := openapigen.ToSdkName(propOf[tok])
		ps := ct.Properties[prop]
		if old := refTypeToken(ps.Ref); old != "" {
			replaced[old] = true
		}
		vals := sortedKeys(values[tok])
		if len(vals) == 1 {
			ps.TypeSpec = pschema.TypeSpec{Type: "string"}
			ps.Const, ps.Default = vals[0], vals[0]
		} else {
			enumTok := tok + openapigen.ToPascalCase(propOf[tok])
			if _, clash := s.Pkg.Types[enumTok]; clash {
				return fmt.Errorf("variant-unions: the enum of %s.%s would be %s, which exists", tok, prop, enumTok)
			}
			var ev []pschema.EnumValueSpec
			for _, v := range vals {
				ev = append(ev, pschema.EnumValueSpec{Name: openapigen.ToPascalCase(v), Value: v})
			}
			s.Pkg.Types[enumTok] = pschema.ComplexTypeSpec{ObjectTypeSpec: pschema.ObjectTypeSpec{Type: "string"}, Enum: ev}
			ps.TypeSpec = pschema.TypeSpec{Ref: "#/types/" + enumTok}
			ps.Const, ps.Default = nil, nil
		}
		if ct.Properties == nil {
			ct.Properties = map[string]pschema.PropertySpec{}
		}
		ct.Properties[prop] = ps
		req := map[string]bool{prop: true}
		for _, r := range ct.Required {
			req[r] = true
		}
		for r := range flattenRequired(s.Doc, s.Doc.Components.Schemas[keyOf[tok]], 0) {
			if _, has := ct.Properties[openapigen.ToSdkName(r)]; has {
				req[openapigen.ToSdkName(r)] = true
			}
		}
		ct.Required = sortedKeys(req)
		s.Pkg.Types[tok] = ct
	}
	// A type only a discriminator was typed by (an enum of every value the
	// base admits) goes with it.
	refs := referencedTypeTokens(s)
	for _, tok := range sortedKeys(replaced) {
		if !refs[tok] {
			delete(s.Pkg.Types, tok)
		}
	}
	return retargetVariantGetters(s, keyByName, values)
}

// retargetVariantGetters makes a per-variant getter return its variant's
// union member type. pulschema names a per-variant getter "get" + the
// variant's title (its component key) and builds its result as a second
// type, "Get" + the key, of the same schema; with the variant also a union
// member, the two would be one type twice (and one public name: R7 strips
// "Get"). The getter takes the member type, and its own type goes.
func retargetVariantGetters(s *GenState, keyByName map[string]string, members map[string]map[string]bool) error {
	byKey := map[string]string{}
	for tok := range members {
		_, short := splitToken(tok)
		byKey[keyByName[short]] = tok
	}
	dropped := map[string]bool{}
	for _, ftok := range sortedKeys(s.Pkg.Functions) {
		f := s.Pkg.Functions[ftok]
		_, short := splitToken(ftok)
		prefix := strings.TrimSuffix(ftok, short)
		key, ok := strings.CutPrefix(short, "get")
		if !ok || f.ReturnType == nil || f.ReturnType.TypeSpec == nil {
			continue
		}
		member, ok := byKey[key]
		if !ok {
			continue
		}
		own := refTypeToken(f.ReturnType.TypeSpec.Ref)
		if want := prefix + "Get" + openapigen.ToPascalCase(key); own != want {
			return fmt.Errorf("variant-unions: %s returns %q, not its variant's %q", ftok, own, want)
		}
		f.ReturnType.TypeSpec = &pschema.TypeSpec{Ref: "#/types/" + member}
		s.Pkg.Functions[ftok] = f
		dropped[own] = true
	}
	for _, tok := range sortedKeys(dropped) {
		delete(s.Pkg.Types, tok)
	}
	refs := referencedTypeTokens(s)
	for _, tok := range sortedKeys(dropped) {
		if refs[tok] {
			return fmt.Errorf("variant-unions: %s is still referenced after its getter moved to the variant type", tok)
		}
	}
	return nil
}

func sameMapping(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// flattenRequired is the required fields of a schema: its own and its allOf
// members' (a member $ref resolves to its component).
func flattenRequired(doc *openapi3.T, sr *openapi3.SchemaRef, depth int) map[string]bool {
	out := map[string]bool{}
	if sr == nil || sr.Value == nil || depth > 8 {
		return out
	}
	for _, r := range sr.Value.Required {
		out[r] = true
	}
	for _, m := range sr.Value.AllOf {
		for r := range flattenRequired(doc, m, depth+1) {
			out[r] = true
		}
	}
	return out
}

// unionMemberTokens lists every type token that is a member of a union in
// the schema, sorted (the variant types).
func unionMemberTokens(s *GenState) []string {
	set := map[string]bool{}
	forEachTypeSpec(s, func(ts *pschema.TypeSpec) {
		walkTypeSpec(ts, func(t *pschema.TypeSpec) {
			for _, m := range t.OneOf {
				if tok := refTypeToken(m.Ref); tok != "" {
					set[tok] = true
				}
			}
		})
	})
	out := sortedKeys(set)
	sort.Strings(out)
	return out
}
