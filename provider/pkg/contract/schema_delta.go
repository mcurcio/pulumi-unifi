package contract

import (
	"encoding/json"
	"fmt"
	"sort"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

// SchemaDelta lists the breaking changes between two emitted schemas
// (docs/design/contract-first.md §7.2): what Delta, which compares the two
// contracts, cannot see when the schema moves without a contract edit (a
// change to Emit itself, or to a borrowed description's source). The
// classes are the schema-level ones: a removed resource, function or type
// (a resource is compared through its alias when renamed), a removed input
// or output, a new required input, a changed property type (an enum's
// removed value included), a removed secret and an added replaceOnChanges.
// Each change's subject is a token or token.property, so Unacknowledged
// reads the same CHANGELOG bullets. Additions are not listed: Delta
// classifies them from the contract.
func SchemaDelta(base, head pschema.PackageSpec) []Change {
	s := &schemaDelta{base: base, head: head}
	s.resources()
	s.functions()
	s.types()
	s.props("config:", base.Config.Variables, head.Config.Variables, true)
	sort.SliceStable(s.out, func(i, j int) bool {
		if s.out[i].Subject != s.out[j].Subject {
			return s.out[i].Subject < s.out[j].Subject
		}
		return s.out[i].Detail < s.out[j].Detail
	})
	return s.out
}

type schemaDelta struct {
	base, head pschema.PackageSpec
	out        []Change
}

func (s *schemaDelta) add(subject, f string, a ...any) {
	s.out = append(s.out, Change{Class: Breaking, Subject: subject, Detail: "schema: " + fmt.Sprintf(f, a...)})
}

func (s *schemaDelta) resources() {
	aliasedBy := map[string]string{}
	for _, tok := range sortedKeys(s.head.Resources) {
		for _, a := range s.head.Resources[tok].Aliases {
			if a.Type != "" {
				aliasedBy[a.Type] = tok
			}
		}
	}
	for _, tok := range sortedKeys(s.base.Resources) {
		b := s.base.Resources[tok]
		h, ok := s.head.Resources[tok]
		if !ok {
			renamed, aliased := aliasedBy[tok]
			if !aliased {
				s.add(tok, "resource removed")
				continue
			}
			tok, h = renamed, s.head.Resources[renamed]
		}
		s.required(tok, b.RequiredInputs, h.RequiredInputs)
		s.props(tok+".", b.InputProperties, h.InputProperties, true)
		s.props(tok+".", b.Properties, h.Properties, false)
	}
}

func (s *schemaDelta) functions() {
	for _, tok := range sortedKeys(s.base.Functions) {
		b := s.base.Functions[tok]
		h, ok := s.head.Functions[tok]
		if !ok {
			s.add(tok, "function removed")
			continue
		}
		if b.Inputs != nil {
			hin := h.Inputs
			if hin == nil {
				hin = &pschema.ObjectTypeSpec{}
			}
			s.required(tok, b.Inputs.Required, hin.Required)
			s.props(tok+".", b.Inputs.Properties, hin.Properties, true)
		} else if h.Inputs != nil {
			s.required(tok, nil, h.Inputs.Required)
		}
		if b.Outputs != nil {
			hout := h.Outputs
			if hout == nil {
				hout = &pschema.ObjectTypeSpec{}
			}
			s.props(tok+".", b.Outputs.Properties, hout.Properties, false)
		}
		if b.ReturnType != nil && !sameJSON(b.ReturnType, h.ReturnType) {
			s.add(tok, "result type changed")
		}
	}
}

func (s *schemaDelta) types() {
	for _, tok := range sortedKeys(s.base.Types) {
		b := s.base.Types[tok]
		h, ok := s.head.Types[tok]
		if !ok {
			s.add(tok, "type removed")
			continue
		}
		if (len(b.Enum) > 0) != (len(h.Enum) > 0) || b.Type != h.Type {
			s.add(tok, "kind of type changed")
			continue
		}
		if len(b.Enum) > 0 {
			values := map[string]bool{}
			for _, v := range h.Enum {
				values[fmt.Sprint(v.Value)] = true
			}
			for _, v := range b.Enum {
				if !values[fmt.Sprint(v.Value)] {
					s.add(tok, "value %v removed", v.Value)
				}
			}
			continue
		}
		s.required(tok, b.Required, h.Required)
		s.props(tok+".", b.Properties, h.Properties, false)
	}
}

// required: a name required in head that base did not require.
func (s *schemaDelta) required(owner string, b, h []string) {
	was := map[string]bool{}
	for _, n := range b {
		was[n] = true
	}
	for _, n := range h {
		if !was[n] {
			s.add(owner+"."+n, "new required input")
		}
	}
}

// props compares a property map: removed, type changed, no longer secret,
// a change now replaces.
func (s *schemaDelta) props(prefix string, b, h map[string]pschema.PropertySpec, input bool) {
	side := "output"
	if input {
		side = "input"
	}
	for _, n := range sortedKeys(b) {
		bp := b[n]
		hp, ok := h[n]
		where := prefix + n
		switch {
		case !ok:
			s.add(where, "%s removed", side)
			continue
		case !sameJSON(bp.TypeSpec, hp.TypeSpec):
			s.add(where, "%s type %s became %s", side, typeString(bp.TypeSpec), typeString(hp.TypeSpec))
		}
		if bp.Secret && !hp.Secret {
			s.add(where, "%s no longer secret", side)
		}
		if !bp.ReplaceOnChanges && hp.ReplaceOnChanges {
			s.add(where, "a change to the %s now replaces the object", side)
		}
	}
}

func sameJSON(a, b any) bool {
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

func typeString(t pschema.TypeSpec) string {
	switch {
	case t.Ref != "":
		return t.Ref
	case t.Type == "array" && t.Items != nil:
		return "array of " + typeString(*t.Items)
	case t.Type == "object" && t.AdditionalProperties != nil:
		return "map of " + typeString(*t.AdditionalProperties)
	case len(t.OneOf) > 0:
		return fmt.Sprintf("union of %d", len(t.OneOf))
	case t.Type != "":
		return t.Type
	}
	return "untyped"
}

// EmittedDelta is SchemaDelta between a base's emitted schema (its bytes)
// and the schema head emits with docs, both read back from JSON so the two
// sides compare alike.
func EmittedDelta(baseSchema []byte, head *Package, docs Docs) ([]Change, error) {
	var base, cur pschema.PackageSpec
	if err := json.Unmarshal(baseSchema, &base); err != nil {
		return nil, fmt.Errorf("the base schema: %w", err)
	}
	b, err := head.Emit(docs)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &cur); err != nil {
		return nil, err
	}
	return SchemaDelta(base, cur), nil
}
