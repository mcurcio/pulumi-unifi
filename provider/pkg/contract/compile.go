package contract

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
)

// The operations of an official collection's binding.
const (
	VerbCreate = "create" // POST on the collection
	VerbRead   = "read"   // GET on the item
	VerbUpdate = "update" // PUT on the item
	VerbPatch  = "patch"  // PATCH on the item
	VerbDelete = "delete" // DELETE on the item
)

// Surface compiles the engine's surface: every kind the engine serves and
// every engine-served function that is not a kind's getter (functions), each kind
// from its contract facts (token, getter, shape, natural key, and each
// field's public name, requiredness, secrecy, ownership and ordering) and its
// binding's wire facts. m is the pinned model: a bound field marked
// modelPattern takes its value check (a validation pattern) from it, so no
// such pattern is committed; a nil m leaves those fields unchecked (the
// model-free gates).
func (p *Package) Surface(m *kind.Model) (*engine.Surface, error) {
	s := &engine.Surface{Source: engine.SurfaceSource{UOSVersion: p.Provider.Versions.UOS, NetworkVersion: p.Provider.Versions.Network}}
	var errs []string
	for _, mn := range sortedKeys(p.Bindings) {
		b, mod := p.Bindings[mn], p.Modules[mn]
		for _, rn := range sortedKeys(b.Resources) {
			kb := b.Resources[rn]
			r := mod.Resources[rn]
			if kb.ContractTyped() {
				k, err := p.collectionKind(mn, rn, r, kb, m)
				if err != nil {
					return nil, fmt.Errorf("%s.%s: %w", mn, rn, err)
				}
				s.Kinds = append(s.Kinds, k)
				continue
			}
			if r.Create != "" || r.Delete != "" || kb.Write != nil {
				return nil, fmt.Errorf("%s.%s: create:, delete: and write: are for an official collection whose verbs are only read "+
					"(docs/design/device-take-over.md §2)", mn, rn)
			}
			k, err := p.modelKind(mn, rn, r, kb, m)
			if err != nil {
				return nil, err
			}
			k.Token, k.Getter, k.Shape, k.KeyedBySite = p.Token(mn, rn), p.Token(mn, r.Getter), r.Shape, r.KeyedBySite
			for _, nk := range r.NaturalKey {
				bf := kb.Fields[nk]
				if bf == nil {
					errs = append(errs, fmt.Sprintf("%s.%s: natural key %q has no binding field", mn, rn, nk))
					continue
				}
				k.NaturalKey = append(k.NaturalKey, wireOf(bf, nk))
			}
			s.Kinds = append(s.Kinds, k)
		}
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("surface: %s", strings.Join(errs, "; "))
	}
	sort.SliceStable(s.Kinds, func(i, j int) bool { return s.Kinds[i].Token < s.Kinds[j].Token })
	fns, err := p.functions()
	if err != nil {
		return nil, fmt.Errorf("surface: %w", err)
	}
	s.Functions = fns
	return s, nil
}

// modelKind compiles the wire of a kind of a model-sourced API (a model
// kind, or an official collection's writer): its paths, id field, envelope,
// variant, create defaults and version policy, and each bound field with the
// public facts of the contract resource r's field of that name and (a
// modelPattern field) the pinned model m's value check. The token, getter,
// shape and natural key are the caller's.
func (p *Package) modelKind(mn, rn string, r *Resource, kb *KindBinding, m *kind.Model) (*engine.Kind, error) {
	k := &engine.Kind{
		Kind: kb.Kind, API: kb.API, Collection: kb.Collection, ListPath: kb.ListPath, ItemPath: kb.ItemPath, CreatePath: kb.CreatePath,
		ItemGet: kb.ItemGet, ListGet: kb.ListGet, CreateList: kb.CreateList, IDField: kb.IDField,
		Envelope: kb.Envelope, SingletonKey: kb.SingletonKey,
		OfficialTokens: kb.OfficialTokens, VersionPolicy: kb.VersionPolicy, Fields: map[string]*engine.Field{},
	}
	if kb.Variant != nil {
		k.Variant = &engine.Variant{Field: kb.Variant.Field, Value: kb.Variant.Value}
	}
	for _, w := range sortedKeys(kb.CreateDefaults) {
		raw, err := json.Marshal(kb.CreateDefaults[w])
		if err != nil {
			return nil, err
		}
		if k.CreateDefaults == nil {
			k.CreateDefaults = map[string]json.RawMessage{}
		}
		k.CreateDefaults[w] = raw
	}
	for _, prop := range sortedKeys(kb.Fields) {
		bf := kb.Fields[prop]
		var cf *Field
		if !bf.Hidden {
			cf = r.Fields.Get(prop)
		}
		f, err := p.field(mn, prop, bf, cf, true)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", mn, rn, err)
		}
		if _, dup := k.Fields[f.Wire]; dup {
			return nil, fmt.Errorf("%s.%s: wire field %q is bound twice", mn, rn, f.Wire)
		}
		if bf.ModelPattern && m != nil {
			if f.Pattern, err = modelPattern(m, kb, f.Wire); err != nil {
				return nil, fmt.Errorf("%s.%s.%s: %w", mn, rn, prop, err)
			}
		}
		k.Fields[f.Wire] = f
	}
	return k, nil
}

// modelPattern is the value check the pinned model states for a kind's
// wire field (docs/design/contract-first.md §12: the binding names the
// field, the model supplies the pattern at generate).
func modelPattern(m *kind.Model, kb *KindBinding, wire string) (string, error) {
	mk := m.Find(kb.API, kb.Kind)
	if mk == nil {
		return "", fmt.Errorf("modelPattern: the model has no %s kind %q", kb.API, kb.Kind)
	}
	mf := mk.Fields[wire]
	if mf == nil || mf.Pattern == "" {
		return "", fmt.Errorf("modelPattern: the model states no pattern for %s.%s", kb.Kind, wire)
	}
	return mf.Pattern, nil
}

// collectionKind compiles an official collection the engine serves with its
// contract's fields (KindBinding.ContractTyped): the paths and the variant
// are the binding's, every field is the contract's resource field read
// through the official wire's names (propertyNames), typed as its getter's
// result is (unions by their discriminator), with its requiredness, secrecy,
// ownership (an output-only field is never sent), constancy (the variant's
// discriminator) and set-ness; its natural key is the one its getter and
// its import resolve (the resource's naturalKey, else a required name). Its
// getter stays a read on its path (a surface function), so the kind names
// none.
//
// A collection whose verbs are only read and that names a write: is read
// here and written there (docs/design/device-take-over.md §2): a take-over-
// only kind (Replace false) whose Writer is the write: binding compiled as a
// model kind is, keyed by the write's key in the resource's naturalKey
// order, and whose version policy is the writer's.
func (p *Package) collectionKind(mn, rn string, r *Resource, kb *KindBinding, m *kind.Model) (*engine.Kind, error) {
	names := p.wireNames()
	k := &engine.Kind{Token: p.Token(mn, rn), API: kb.API, Collection: kb.Collection, ListPath: kb.Collection,
		ItemPath: kb.ItemPath, ItemGet: true, ListGet: true, IDField: "id", VersionPolicy: kb.VersionPolicy,
		Replace: true, DeleteQuery: kb.DeleteQuery, Create: r.Create, Delete: r.Delete, Fields: map[string]*engine.Field{}}
	if err := lifecycle(r, kb); err != nil {
		return nil, err
	}
	if kb.Write == nil {
		for _, v := range []string{VerbCreate, VerbRead, VerbUpdate, VerbDelete} {
			if !contains(kb.Verbs, v) {
				return nil, fmt.Errorf("an official collection needs the verbs create, read, update and delete (has %v)", kb.Verbs)
			}
		}
	}
	if kb.Variant != nil {
		k.Variant = &engine.Variant{Field: kb.Variant.Field, Value: kb.Variant.Value}
	}
	key := r.NaturalKey
	if len(key) == 0 {
		if nf := r.Fields.Get("name"); nf != nil && nf.Required && !nf.OutputOnly {
			key = []string{"name"}
		}
	}
	for _, nk := range key {
		k.NaturalKey = append(k.NaturalKey, wireName(names, nk))
	}
	legacy := p.legacyNames()
	sh := &shaper{p: p, names: names, open: map[string]bool{}, inputs: true}
	for _, fn := range r.Fields.Names() {
		cf := r.Fields.Get(fn)
		f, err := sh.field(mn, cf)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", fn, err)
		}
		f.Wire, f.Property = wireName(names, fn), fn
		f.Required = cf.Required && !cf.OutputOnly
		f.OutputOnly, f.ReadOnly = cf.OutputOnly, cf.OutputOnly
		if cf.Const != nil {
			f.Const = fmt.Sprint(cf.Const)
		}
		if _, dup := k.Fields[f.Wire]; dup {
			return nil, fmt.Errorf("wire field %q is bound twice", f.Wire)
		}
		withLegacy(f, legacy)
		k.Fields[f.Wire] = f
	}
	if kb.Write != nil {
		w, err := p.modelKind(mn, rn, r, &kb.Write.KindBinding, m)
		if err != nil {
			return nil, fmt.Errorf("write: %w", err)
		}
		for _, nk := range r.NaturalKey {
			w.NaturalKey = append(w.NaturalKey, kb.Write.Key[nk])
		}
		k.Replace, k.Writer, k.VersionPolicy = false, w, w.VersionPolicy
	}
	return k, nil
}

// lifecycle checks a resource's create and delete behaviours against its
// binding (docs/design/device-take-over.md §2): a take-over-only resource
// has a natural key; a release resource is take-over-only (a kind the
// provider makes is deleted); an official collection whose verbs are only
// read names a write: and takes over only; a write: is on such a
// collection alone, holds no write:, has a key for each naturalKey property
// and writes only the resource's inputs.
func lifecycle(r *Resource, kb *KindBinding) error {
	switch r.Create {
	case "", engine.CreateTakeOverOnly:
	default:
		return fmt.Errorf("create %q: want %s", r.Create, engine.CreateTakeOverOnly)
	}
	switch r.Delete {
	case "", engine.DeleteRelease:
	default:
		return fmt.Errorf("delete %q: want %s", r.Delete, engine.DeleteRelease)
	}
	takesOver := r.Create == engine.CreateTakeOverOnly
	readOnly := len(kb.Verbs) == 1 && kb.Verbs[0] == VerbRead
	w := kb.Write
	switch {
	case takesOver && len(r.NaturalKey) == 0:
		return fmt.Errorf("create: takeOverOnly needs a naturalKey to find the object by")
	case r.Delete == engine.DeleteRelease && !takesOver:
		return fmt.Errorf("delete: release without create: takeOverOnly: a kind the provider makes is deleted")
	case w != nil && !readOnly:
		return fmt.Errorf("a write: on a binding whose verbs write (%v): the kind writes through its own api", kb.Verbs)
	case readOnly && w == nil:
		return fmt.Errorf("verbs [read] with no write: the kind has nothing to write through")
	case w != nil && !takesOver:
		return fmt.Errorf("a write: needs create: takeOverOnly (the api that reads it cannot make one)")
	case takesOver && w == nil:
		return fmt.Errorf("create: takeOverOnly on a kind with no write: (takeOverOrMake and own-api take-overs are not built)")
	}
	if w == nil {
		return nil
	}
	if w.Write != nil {
		return fmt.Errorf("write: holds a write:")
	}
	for _, nk := range r.NaturalKey {
		if w.Key[nk] == "" {
			return fmt.Errorf("write: key has no wire path for the naturalKey property %s", nk)
		}
	}
	for _, k := range sortedKeys(w.Key) {
		if !contains(r.NaturalKey, k) {
			return fmt.Errorf("write: key names %s, which is not a naturalKey property", k)
		}
	}
	for _, fn := range sortedKeys(w.Fields) {
		if f := r.Fields.Get(fn); f == nil || f.OutputOnly {
			return fmt.Errorf("write: field %s is not an input of the resource", fn)
		}
	}
	return nil
}

// legacyNames are the former public names of each renamed official property
// (bindings/<module>.yaml propertyNames legacy:), by its current name.
func (p *Package) legacyNames() map[string][]string {
	out := map[string][]string{}
	for _, mn := range sortedKeys(p.Bindings) {
		for pn, n := range p.Bindings[mn].PropertyNames {
			out[pn] = append(out[pn], n.Legacy...)
		}
	}
	return out
}

// withLegacy gives every field of a compiled tree its former names, so state
// written under one is read as the current name (engine.CurrentNames).
func withLegacy(f *engine.Field, legacy map[string][]string) {
	if f == nil {
		return
	}
	if f.Property != "" {
		for _, l := range legacy[f.Property] {
			if l != f.Property && !contains(f.Legacy, l) {
				f.Legacy = append(f.Legacy, l)
			}
		}
	}
	for _, w := range sortedKeys(f.Fields) {
		withLegacy(f.Fields[w], legacy)
	}
	withLegacy(f.Items, legacy)
	for _, v := range sortedKeys(f.Variants) {
		withLegacy(f.Variants[v], legacy)
	}
}

func contains(xs []string, x string) bool {
	for _, s := range xs {
		if s == x {
			return true
		}
	}
	return false
}

func wireOf(bf *BindField, prop string) string {
	if bf.Wire != "" {
		return bf.Wire
	}
	return prop
}

// field compiles one bound field; named is false for a list's items, which
// have no name of their own.
func (p *Package) field(mod, prop string, bf *BindField, cf *Field, named bool) (*engine.Field, error) {
	f := &engine.Field{Type: bf.Type, Enum: bf.Enum, Pattern: bf.Pattern, Nullable: bf.Nullable, ReadOnly: bf.ReadOnly,
		CreateOnly: bf.CreateOnly, NotReturned: bf.NotReturned, Hidden: bf.Hidden, Legacy: bf.Legacy}
	if named {
		f.Wire, f.Property = wireOf(bf, prop), prop
	}
	if cf != nil {
		f.Required = cf.Required && !cf.OutputOnly
		f.Secret, f.OutputOnly, f.Merge = cf.Secret, cf.OutputOnly, cf.Ordering
	}
	if bf.Default != nil {
		raw, err := json.Marshal(bf.Default)
		if err != nil {
			return nil, err
		}
		f.Default = raw
	}
	if c := bf.Constraints; c != nil {
		f.Constraints = &engine.Constraints{MinLen: c.MinLen, MaxLen: c.MaxLen, MinItems: c.MinItems, MaxItems: c.MaxItems,
			Min: (*float64)(c.Min), Max: (*float64)(c.Max), NonEmpty: c.NonEmpty}
	}
	var err error
	if bf.Items != nil {
		var ci *Field
		if cf != nil && cf.Type == "list" {
			ci = cf.Items
		}
		if f.Items, err = p.field(mod, "", bf.Items, ci, false); err != nil {
			return nil, err
		}
	}
	if bf.Values != nil {
		if f.Values, err = p.field(mod, "", bf.Values, nil, false); err != nil {
			return nil, err
		}
	}
	if len(bf.Fields) > 0 {
		f.Fields = map[string]*engine.Field{}
		tmod, t := p.objectOf(mod, cf)
		for _, sp := range sortedKeys(bf.Fields) {
			sb := bf.Fields[sp]
			var sc *Field
			if t != nil && !sb.Hidden {
				sc = t.Fields.Get(sp)
			}
			sf, err := p.field(tmod, sp, sb, sc, true)
			if err != nil {
				return nil, err
			}
			f.Fields[sf.Wire] = sf
		}
	}
	return f, nil
}

// objectOf is the object type a contract field holds, if any.
func (p *Package) objectOf(mod string, cf *Field) (string, *Type) {
	if cf == nil || cf.Type == "" || primitives[cf.Type] || cf.Type == "list" {
		return mod, nil
	}
	m, _, t := p.typeRef(mod, cf.Type)
	if t == nil || t.Enum != "" {
		return mod, nil
	}
	return m, t
}

// MarshalSurface is surface.json's serialization: kinds by token, keys
// sorted (the generator's form).
func MarshalSurface(s *engine.Surface) ([]byte, error) {
	sort.SliceStable(s.Kinds, func(i, j int) bool { return s.Kinds[i].Token < s.Kinds[j].Token })
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return kind.CanonicalJSON(raw)
}

// ResolveDocs reads the borrowed descriptions out of the pinned spec (its
// raw JSON bytes). A pointer that does not resolve to a string is an error:
// the spec moved and the contract must say it in its own words.
func (p *Package) ResolveDocs(spec []byte) (Docs, error) {
	var doc any
	if err := json.Unmarshal(spec, &doc); err != nil {
		return nil, fmt.Errorf("reading the pinned spec: %w", err)
	}
	out := Docs{}
	for _, mn := range sortedKeys(p.Bindings) {
		b := p.Bindings[mn]
		for _, k := range sortedKeys(b.Docs) {
			s, err := pointer(doc, b.Docs[k])
			if err != nil {
				return nil, fmt.Errorf("bindings/%s.yaml: docs %s: %w", mn, k, err)
			}
			if out[mn] == nil {
				out[mn] = map[string]string{}
			}
			out[mn][k] = s
		}
	}
	return out, nil
}

// pointer resolves an RFC 6901 JSON pointer to a string.
func pointer(doc any, ptr string) (string, error) {
	if !strings.HasPrefix(ptr, "/") {
		return "", fmt.Errorf("%q is not a JSON pointer", ptr)
	}
	cur := doc
	for _, tok := range strings.Split(ptr[1:], "/") {
		tok = strings.ReplaceAll(strings.ReplaceAll(tok, "~1", "/"), "~0", "~")
		switch c := cur.(type) {
		case map[string]any:
			v, ok := c[tok]
			if !ok {
				return "", fmt.Errorf("%s: no %q", ptr, tok)
			}
			cur = v
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(c) {
				return "", fmt.Errorf("%s: no element %q", ptr, tok)
			}
			cur = c[i]
		default:
			return "", fmt.Errorf("%s: %q is not inside an object or a list", ptr, tok)
		}
	}
	s, ok := cur.(string)
	if !ok {
		return "", fmt.Errorf("%s is not a string", ptr)
	}
	return s, nil
}

// ModelKindTokens lists the tokens of the kinds a model-sourced backend
// serves (bound to v2 or classic), public and former (their aliases),
// sorted: what a committed JSON file must never name (the generated
// unified schema and surface carry them; TestNoUbiquitiArtifacts).
func (p *Package) ModelKindTokens() []string {
	var out []string
	for _, mn := range sortedKeys(p.Bindings) {
		for _, rn := range sortedKeys(p.Bindings[mn].Resources) {
			if api := p.Bindings[mn].Resources[rn].API; api != "v2" && api != "classic" {
				continue
			}
			out = append(out, p.Token(mn, rn))
			if r := p.Modules[mn].Resources[rn]; r != nil {
				out = append(out, r.Aliases...)
			}
		}
	}
	sort.Strings(out)
	return out
}

// functions compiles the engine-served functions that are not an engine
// kind's getter (a function binding with a path): each
// with its path, whether it lists, its site scope, a getter's pinned variant
// and natural key, and its result shape, typed by the contract (every field
// by its wire name, public name and secrecy; a union by its discriminator).
func (p *Package) functions() ([]*engine.Function, error) {
	names := p.wireNames()
	var out []*engine.Function
	for _, mn := range sortedKeys(p.Bindings) {
		b, m := p.Bindings[mn], p.Modules[mn]
		for _, fname := range sortedKeys(b.Functions) {
			fb := b.Functions[fname]
			if fb.Path == "" {
				continue
			}
			f := m.Functions[fname]
			tok := p.Token(mn, fname)
			sh := &shaper{p: p, names: names, open: map[string]bool{}}
			tm, _, t := p.typeRef(mn, f.Returns)
			if t == nil || t.Enum != "" {
				return nil, fmt.Errorf("%s: its result %s is not an object type", tok, f.Returns)
			}
			list := strings.HasPrefix(fname, "list")
			if list && !IsItemsPage(t) {
				return nil, fmt.Errorf("%s: a list returns its items: its result %s holds one field, %s, a required list",
					tok, f.Returns, ItemsField)
			}
			res, err := sh.object(tm, f.Returns, t)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", tok, err)
			}
			if list {
				// The items are no wire field: the engine fills them with the
				// collection's rows (the binding reads its pages).
				it := res.Fields[wireName(names, ItemsField)]
				delete(res.Fields, it.Wire)
				it.Wire = ItemsField
				res.Fields[ItemsField] = it
			}
			fn := &engine.Function{Token: tok, API: fb.API, Path: fb.Path, List: list,
				SiteScoped: f.SiteScoped, Result: res}
			if !fn.List {
				fn.Variant = resultVariant(t, names)
				if nk, coll := p.getterKey(mn, fname, names); len(nk) > 0 && fn.HasID() {
					fn.NaturalKey, fn.ListPath = nk, coll
				}
			}
			out = append(out, fn)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Token < out[j].Token })
	return out, nil
}

// wireNames is the property name map of the official wire: a public name
// whose wire name differs (bindings/<module>.yaml propertyNames:), across
// the modules.
func (p *Package) wireNames() map[string]string {
	out := map[string]string{}
	for _, mn := range sortedKeys(p.Bindings) {
		for pn, n := range p.Bindings[mn].PropertyNames {
			out[pn] = n.Wire
		}
	}
	return out
}

func wireName(names map[string]string, pub string) string {
	if w, ok := names[pub]; ok {
		return w
	}
	return pub
}

// resultVariant is the discriminator a getter's result type pins: its one
// field with a constant value, if it has exactly one.
func resultVariant(t *Type, names map[string]string) *engine.Variant {
	var v *engine.Variant
	for _, fn := range t.Fields.Names() {
		if c := t.Fields.Get(fn).Const; c != nil {
			if v != nil {
				return nil
			}
			v = &engine.Variant{Field: wireName(names, fn), Value: fmt.Sprint(c)}
		}
	}
	return v
}

// getterKey is the natural key of the resource whose getter fname is (its
// naturalKey, else a required name input: docs/design/public-surface.md
// §3.4), as wire paths, and the collection it is matched in.
func (p *Package) getterKey(mn, fname string, names map[string]string) ([]string, string) {
	m, b := p.Modules[mn], p.Bindings[mn]
	for _, rn := range sortedKeys(m.Resources) {
		r, kb := m.Resources[rn], b.Resources[rn]
		if r.Getter != fname || kb == nil || kb.Collection == "" {
			continue
		}
		key := r.NaturalKey
		if len(key) == 0 {
			if nf := r.Fields.Get("name"); nf != nil && nf.Required && !nf.OutputOnly {
				key = []string{"name"}
			}
		}
		var out []string
		for _, k := range key {
			out = append(out, wireName(names, k))
		}
		return out, kb.Collection
	}
	return nil, ""
}

// shaper compiles contract types into result shapes, or (inputs) into a
// kind's field tree, which also carries each nested field's requiredness and
// set-ness.
type shaper struct {
	p      *Package
	names  map[string]string
	open   map[string]bool // the types being compiled: a cycle is an error
	inputs bool
}

// object is a named object type's shape.
func (s *shaper) object(mod, name string, t *Type) (*engine.Field, error) {
	key := mod + ":" + name
	if s.open[key] {
		return nil, fmt.Errorf("type %s holds itself", key)
	}
	s.open[key] = true
	defer delete(s.open, key)
	out := &engine.Field{Type: "object", Fields: map[string]*engine.Field{}}
	for _, fn := range t.Fields.Names() {
		f, err := s.field(mod, t.Fields.Get(fn))
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", name, fn, err)
		}
		f.Wire, f.Property = wireName(s.names, fn), fn
		if s.inputs {
			f.Required = t.Fields.Get(fn).Required
		}
		if _, dup := out.Fields[f.Wire]; dup {
			return nil, fmt.Errorf("%s: wire field %q is bound twice", name, f.Wire)
		}
		out.Fields[f.Wire] = f
	}
	return out, nil
}

// shapeTypes are the result shape's leaf types, by contract primitive.
var shapeTypes = map[string]string{"string": "string", "integer": "int", "number": "number", "boolean": "bool", "any": "any"}

func (s *shaper) field(mod string, f *Field) (*engine.Field, error) {
	out := &engine.Field{Secret: f.Secret}
	if s.inputs {
		out.Set = f.Set
	}
	switch {
	case len(f.OneOf) > 0:
		out.Type, out.Discriminator, out.Variants = engine.TypeUnion, wireName(s.names, f.Discriminator), map[string]*engine.Field{}
		for _, o := range f.OneOf {
			tm, short, t := s.p.typeRef(mod, o)
			if t == nil {
				return nil, fmt.Errorf("union member %s does not resolve", o)
			}
			v, err := s.object(tm, short, t)
			if err != nil {
				return nil, err
			}
			// The member's discriminator: a constant, or an enum whose every
			// value selects it (the schema's mapping, contract emit).
			d := t.Fields.Get(f.Discriminator)
			switch {
			case d == nil:
				return nil, fmt.Errorf("union member %s has no %s", o, f.Discriminator)
			case d.Const != nil:
				out.Variants[fmt.Sprint(d.Const)] = v
			default:
				_, _, et := s.p.typeRef(tm, d.Type)
				if et == nil || et.Enum == "" {
					return nil, fmt.Errorf("union member %s: discriminator %s is neither a constant nor an enum", o, f.Discriminator)
				}
				for _, ev := range et.Values {
					out.Variants[fmt.Sprint(ev.Value)] = v
				}
			}
		}
	case f.Type == "list":
		if f.Items == nil {
			return nil, fmt.Errorf("a list has no items")
		}
		it, err := s.field(mod, f.Items)
		if err != nil {
			return nil, err
		}
		out.Type, out.Items = "array", it
	case primitives[f.Type]:
		out.Type = shapeTypes[f.Type]
	default:
		tm, short, t := s.p.typeRef(mod, f.Type)
		switch {
		case t == nil:
			return nil, fmt.Errorf("type %s does not resolve", f.Type)
		case t.Enum != "":
			out.Type = shapeTypes[t.Enum]
			if s.inputs && t.Enum == "string" {
				// A kind's input holds one of the declared values (a
				// closed set, refused at Check).
				out.Type = "enum"
				for _, ev := range t.Values {
					out.Enum = append(out.Enum, fmt.Sprint(ev.Value))
				}
			}
		default:
			o, err := s.object(tm, short, t)
			if err != nil {
				return nil, err
			}
			o.Secret = f.Secret
			return o, nil
		}
	}
	return out, nil
}
