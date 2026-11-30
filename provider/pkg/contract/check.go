package contract

import (
	"fmt"
	"sort"
	"strings"
)

// Primitive field types of the contract.
var primitives = map[string]bool{"string": true, "integer": true, "number": true, "boolean": true, "any": true}

// DocKey names a description location in a module: resources.<Name>,
// resources.<Name>.<field>, resources.<Name>.<field>.output, functions.<name>,
// functions.<name>.<input>, types.<Name> or types.<Name>.<field>.
func DocKey(parts ...string) string { return strings.Join(parts, ".") }

// typeRef resolves a named type used in module m: Name (m's own) or
// module:Name.
func (p *Package) typeRef(m, name string) (mod, short string, t *Type) {
	mod, short = m, name
	if i := strings.IndexByte(name, ':'); i >= 0 {
		mod, short = name[:i], name[i+1:]
	}
	if mm := p.Modules[mod]; mm != nil {
		t = mm.Types[short]
	}
	return mod, short, t
}

// TypeOf resolves a named type used in module m (Name or module:Name): the
// module that declares it and the type, nil when it does not resolve.
func (p *Package) TypeOf(m, name string) (string, *Type) {
	mod, _, t := p.typeRef(m, name)
	return mod, t
}

// IsPrimitive says whether a contract field type is a primitive.
func IsPrimitive(t string) bool { return primitives[t] }

// WireName is the wire name of a public property of the framework kinds
// and types: its propertyNames binding (the map is global, bound once across
// modules), else the public name itself.
func (p *Package) WireName(public string) string {
	for _, b := range p.Bindings {
		if n := b.PropertyNames[public]; n != nil {
			return n.Wire
		}
	}
	return public
}

// Token is the public token of a name in a module.
func (p *Package) Token(mod, short string) string { return p.Provider.Name + ":" + mod + ":" + short }

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Check resolves every name the contract and the bindings use.
func (p *Package) Check() []string {
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	for _, mn := range sortedKeys(p.Modules) {
		m := p.Modules[mn]
		var field func(where string, f *Field)
		field = func(where string, f *Field) {
			switch {
			case len(f.OneOf) > 0:
				if f.Type != "" || f.Discriminator == "" {
					bad("%s.%s: a union names its members and a discriminator, and no type", mn, where)
				}
				for _, o := range f.OneOf {
					_, _, t := p.typeRef(mn, o)
					if t == nil || t.Enum != "" {
						bad("%s.%s: union member %q is not an object type", mn, where, o)
					} else if t.Fields.Get(f.Discriminator) == nil {
						bad("%s.%s: union member %q has no %q field", mn, where, o, f.Discriminator)
					}
				}
			case f.Type == "list":
				if f.Items == nil {
					bad("%s.%s: a list has items", mn, where)
				} else {
					field(where+"[]", f.Items)
				}
			case primitives[f.Type]:
			default:
				if _, _, t := p.typeRef(mn, f.Type); t == nil {
					bad("%s.%s: type %q does not resolve", mn, where, f.Type)
				}
			}
			if f.Output != nil {
				field(where+".output", f.Output)
			}
			if f.Set && f.Type != "list" {
				bad("%s.%s: only a list is an order-free set", mn, where)
			}
		}
		for _, rn := range sortedKeys(m.Resources) {
			r := m.Resources[rn]
			for _, fn := range r.Fields.Names() {
				field(rn+"."+fn, r.Fields.Get(fn))
			}
			if r.Getter != "" && m.Functions[r.Getter] == nil {
				bad("%s.%s: getter %q is not a function of the module", mn, rn, r.Getter)
			}
			for _, k := range r.NaturalKey {
				if r.Fields.Get(k) == nil {
					bad("%s.%s: natural key %q is not a field", mn, rn, k)
				}
			}
		}
		for _, fname := range sortedKeys(m.Functions) {
			f := m.Functions[fname]
			for _, in := range f.Inputs.Names() {
				field(fname+"."+in, f.Inputs.Get(in))
			}
			if _, _, t := p.typeRef(mn, f.Returns); t == nil {
				bad("%s.%s: result type %q does not resolve", mn, fname, f.Returns)
			}
		}
		for _, tn := range sortedKeys(m.Types) {
			t := m.Types[tn]
			if t.Enum != "" && t.Fields.Len() > 0 {
				bad("%s.%s: a type is an enum or an object, not both", mn, tn)
			}
			for _, fn := range t.Fields.Names() {
				field(tn+"."+fn, t.Fields.Get(fn))
			}
		}
	}
	errs = append(errs, p.checkBindings()...)
	return errs
}

// checkBindings: every resource and function has exactly one binding, and a
// binding names only public names that exist (contract-first.md §7.1).
func (p *Package) checkBindings() []string {
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	for _, mn := range sortedKeys(p.Bindings) {
		if p.Modules[mn] == nil {
			bad("bindings/%s.yaml: no contract module %q", mn, mn)
		}
	}
	for _, mn := range sortedKeys(p.Modules) {
		m := p.Modules[mn]
		b := p.Bindings[mn]
		if b == nil {
			if len(m.Resources)+len(m.Functions) > 0 {
				bad("contract/%s.yaml: no bindings/%s.yaml", mn, mn)
			}
			continue
		}
		for _, rn := range sortedKeys(m.Resources) {
			kb := b.Resources[rn]
			if kb == nil {
				bad("%s.%s: no binding", mn, rn)
				continue
			}
			r := m.Resources[rn]
			switch kb.Runtime {
			case RuntimeFramework:
				if kb.Collection == "" || kb.ItemPath == "" || len(kb.Verbs) == 0 || len(kb.Fields) > 0 {
					bad("%s.%s: a framework binding names its collection, item path and verbs, and no fields", mn, rn)
				}
			case RuntimeEngine:
				if kb.ContractTyped() && (kb.API != "official" || kb.Collection == "" || kb.ItemPath == "" || len(kb.Fields) > 0) {
					bad("%s.%s: an engine binding with verbs is an official collection: it names its collection, item path and verbs, and no fields", mn, rn)
				}
				if len(kb.DeleteQuery) > 0 && !kb.ContractTyped() {
					bad("%s.%s: only an official collection the engine serves names a delete query", mn, rn)
				}
				for _, fn := range sortedKeys(kb.Fields) {
					if !kb.Fields[fn].Hidden && r.Fields.Get(fn) == nil {
						bad("%s.%s: binding field %q is not a contract field", mn, rn, fn)
					}
				}
				if r.Getter == "" {
					bad("%s.%s: an engine kind names its getter", mn, rn)
				} else if fb := b.Functions[r.Getter]; fb == nil || fb.Runtime != RuntimeEngine {
					bad("%s.%s: its getter %s is not bound to the engine", mn, rn, r.Getter)
				} else if kb.ContractTyped() && fb.Path == "" {
					bad("%s.%s: the getter %s of an official collection reads its item path", mn, rn, r.Getter)
				}
			}
			if v := kb.Variant; v != nil {
				f := r.Fields.Get(v.Field)
				if f == nil || f.Const != v.Value {
					bad("%s.%s: the variant %s=%s is not the contract's constant of that field", mn, rn, v.Field, v.Value)
				}
			}
		}
		for _, rn := range sortedKeys(b.Resources) {
			if m.Resources[rn] == nil {
				bad("bindings/%s.yaml: resource %q is not in the contract", mn, rn)
			}
		}
		for _, fn := range sortedKeys(m.Functions) {
			fb := b.Functions[fn]
			if fb == nil {
				bad("%s.%s: no binding", mn, fn)
			} else if fb.Runtime == RuntimeFramework && fb.Path == "" {
				bad("%s.%s: a framework function names its path", mn, fn)
			} else if fb.Runtime == RuntimeEngine && engineGetter(m, b, fn) != (fb.Path == "") {
				bad("%s.%s: an engine function is the getter of an engine kind (no path) or a read on its path", mn, fn)
			} else if fb.Runtime == RuntimeEngine && fb.Path != "" && fb.API == "" {
				bad("%s.%s: an engine read names its api", mn, fn)
			}
		}
		for _, fn := range sortedKeys(b.Functions) {
			if m.Functions[fn] == nil {
				bad("bindings/%s.yaml: function %q is not in the contract", mn, fn)
			}
		}
		for _, pn := range sortedKeys(b.PropertyNames) {
			if !moduleHasField(m, pn) {
				bad("bindings/%s.yaml: propertyNames %q is not a field of the module", mn, pn)
			}
		}
		locs := DocLocations(m)
		for _, k := range sortedKeys(b.Docs) {
			own, ok := locs[k]
			switch {
			case !ok:
				bad("bindings/%s.yaml: docs %q names no contract location", mn, k)
			case own:
				bad("bindings/%s.yaml: docs %q: the contract has its own description there", mn, k)
			}
		}
	}
	errs = append(errs, p.checkNameMap()...)
	return errs
}

// checkNameMap: the framework's name map is global, so a public name and a
// wire name are each bound once across the modules.
func (p *Package) checkNameMap() []string {
	var errs []string
	pubs, wires := map[string]string{}, map[string]string{}
	for _, mn := range sortedKeys(p.Bindings) {
		for _, pn := range sortedKeys(p.Bindings[mn].PropertyNames) {
			w := p.Bindings[mn].PropertyNames[pn].Wire
			if o, dup := pubs[pn]; dup {
				errs = append(errs, fmt.Sprintf("bindings/%s.yaml: propertyNames %q is also bound in %s", mn, pn, o))
			}
			if o, dup := wires[w]; dup {
				errs = append(errs, fmt.Sprintf("bindings/%s.yaml: wire name %q is also bound in %s", mn, w, o))
			}
			pubs[pn], wires[w] = mn, mn
		}
	}
	return errs
}

// moduleHasField says whether a resource, a function result or a type of
// the module has a field of that name.
func moduleHasField(m *Module, name string) bool {
	for _, r := range m.Resources {
		if r.Fields.Get(name) != nil {
			return true
		}
	}
	for _, t := range m.Types {
		if t.Fields.Get(name) != nil {
			return true
		}
	}
	return false
}

// engineGetter says whether fn is the getter of an engine-bound resource
// read as its resource is (Engine.Get). An official collection's getter is a
// read on its path instead, as it was while the framework served the kind.
func engineGetter(m *Module, b *BindingModule, fn string) bool {
	for rn, r := range m.Resources {
		if kb := b.Resources[rn]; r.Getter == fn && kb != nil && kb.Runtime == RuntimeEngine && !kb.ContractTyped() {
			return true
		}
	}
	return false
}

// DocLocations lists every description location of a module (see DocKey),
// each with whether the contract holds its own text there.
func DocLocations(m *Module) map[string]bool {
	out := map[string]bool{}
	for rn, r := range m.Resources {
		out[DocKey("resources", rn)] = r.Description != ""
		for _, fn := range r.Fields.Names() {
			f := r.Fields.Get(fn)
			out[DocKey("resources", rn, fn)] = f.Description != ""
			if f.Output != nil {
				out[DocKey("resources", rn, fn, "output")] = f.Output.Description != ""
			}
		}
	}
	for name, f := range m.Functions {
		out[DocKey("functions", name)] = f.Description != ""
		for _, in := range f.Inputs.Names() {
			out[DocKey("functions", name, in)] = f.Inputs.Get(in).Description != ""
		}
	}
	for tn, t := range m.Types {
		out[DocKey("types", tn)] = t.Description != ""
		for _, fn := range t.Fields.Names() {
			out[DocKey("types", tn, fn)] = t.Fields.Get(fn).Description != ""
		}
	}
	return out
}
