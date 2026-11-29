package provider

import (
	"google.golang.org/protobuf/types/known/structpb"
)

// Former property names (docs/design/public-surface.md §3.3: state migrates in
// place). A property renamed in gen keeps its former SDK name in the name
// map's sdkToApi half (gen/pass_property_names.go): every sdkToApi entry that
// is not the current SDK name of its wire name is a former name. The state
// Pulumi hands the framework (the old inputs and outputs of Check, Diff,
// Update, Read and Delete) is rewritten to the current names first, so a
// stack written before a rename diffs as no change and a refresh writes the
// current names; the new inputs are never rewritten (a program that still
// spells a former name is refused by Check as an unknown property would be).
// The rewrite is by key at every depth, as the framework's own name map is;
// that is safe because the schema has no free-form maps, so every key is a
// property name of a known type (TestNoFreeFormMaps in provider/pkg/unified).

// legacy is n's former-name table: former SDK name → current SDK name.
func (n names) legacy() map[string]string {
	out := map[string]string{}
	for sdk, api := range n.toAPI {
		if cur := n.sdk(api); cur != sdk {
			out[sdk] = cur
		}
	}
	return out
}

// renameLegacy returns s with every key in legacy renamed, at every depth,
// or s itself when no key is (a value the current name already holds wins).
func renameLegacy(s *structpb.Struct, legacy map[string]string) *structpb.Struct {
	if s == nil || len(legacy) == 0 {
		return s
	}
	v, changed := renameValue(structpb.NewStructValue(s), legacy)
	if !changed {
		return s
	}
	return v.GetStructValue()
}

func renameValue(v *structpb.Value, legacy map[string]string) (*structpb.Value, bool) {
	switch x := v.GetKind().(type) {
	case *structpb.Value_StructValue:
		changed := false
		fields := make(map[string]*structpb.Value, len(x.StructValue.GetFields()))
		for k, e := range x.StructValue.GetFields() {
			ne, c := renameValue(e, legacy)
			changed = changed || c
			if cur, ok := legacy[k]; ok {
				changed = true
				if _, has := x.StructValue.GetFields()[cur]; has {
					continue
				}
				k = cur
			}
			fields[k] = ne
		}
		if !changed {
			return v, false
		}
		return structpb.NewStructValue(&structpb.Struct{Fields: fields}), true
	case *structpb.Value_ListValue:
		changed := false
		items := make([]*structpb.Value, len(x.ListValue.GetValues()))
		for i, e := range x.ListValue.GetValues() {
			var c bool
			items[i], c = renameValue(e, legacy)
			changed = changed || c
		}
		if !changed {
			return v, false
		}
		return structpb.NewListValue(&structpb.ListValue{Values: items}), true
	}
	return v, false
}
