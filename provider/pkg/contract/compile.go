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

// CRUD is one entry of the framework's CRUD map (metadata.json crudMap).
type CRUD struct {
	C *string `json:"c,omitempty"`
	R *string `json:"r,omitempty"`
	U *string `json:"u,omitempty"`
	D *string `json:"d,omitempty"`
	P *string `json:"p,omitempty"`
}

// The framework verbs of a binding.
const (
	VerbCreate = "create" // POST on the collection
	VerbRead   = "read"   // GET on the item
	VerbUpdate = "update" // PUT on the item
	VerbPatch  = "patch"  // PATCH on the item
	VerbDelete = "delete" // DELETE on the item
)

// CRUDMap compiles the framework's CRUD map: every resource and function
// the framework serves, by public token.
func (p *Package) CRUDMap() (map[string]*CRUD, error) {
	out := map[string]*CRUD{}
	for _, mn := range sortedKeys(p.Bindings) {
		b := p.Bindings[mn]
		for _, rn := range sortedKeys(b.Resources) {
			kb := b.Resources[rn]
			if kb.Runtime != RuntimeFramework {
				continue
			}
			c := &CRUD{}
			for _, v := range kb.Verbs {
				coll, item := kb.Collection, kb.ItemPath
				switch v {
				case VerbCreate:
					c.C = &coll
				case VerbRead:
					c.R = &item
				case VerbUpdate:
					c.P = &item
				case VerbPatch:
					c.U = &item
				case VerbDelete:
					c.D = &item
				default:
					return nil, fmt.Errorf("bindings/%s.yaml: %s: unknown verb %q", mn, rn, v)
				}
			}
			out[p.Token(mn, rn)] = c
		}
		for _, fn := range sortedKeys(b.Functions) {
			fb := b.Functions[fn]
			if fb.Runtime != RuntimeFramework {
				continue
			}
			path := fb.Path
			out[p.Token(mn, fn)] = &CRUD{R: &path}
		}
	}
	return out, nil
}

// MarshalCRUDMap is the CRUD map's serialization (metadata.json's form).
func MarshalCRUDMap(m map[string]*CRUD) ([]byte, error) { return json.MarshalIndent(m, "", "    ") }

// Metadata is the framework's input (metadata.json), compiled from the
// bindings alone: the CRUD map and the global property name maps (until the
// framework is removed, contract-first.md §8 step 5).
type Metadata struct {
	CRUDMap          map[string]*CRUD  `json:"crudMap"`
	AutoNameMap      map[string]string `json:"autoNameMap"`
	SDKToAPINameMap  map[string]string `json:"sdkToApiNameMap"`
	APIToSDKNameMap  map[string]string `json:"apiToSdkNameMap"`
	PathParamNameMap map[string]string `json:"pathParamNameMap"`
}

// Metadata compiles metadata.json: a public name maps to its wire name, as
// does each legacy name; the wire name maps back to the public one.
func (p *Package) Metadata() (*Metadata, error) {
	crud, err := p.CRUDMap()
	if err != nil {
		return nil, err
	}
	m := &Metadata{CRUDMap: crud, AutoNameMap: map[string]string{}, SDKToAPINameMap: map[string]string{},
		APIToSDKNameMap: map[string]string{}, PathParamNameMap: map[string]string{}}
	for _, mn := range sortedKeys(p.Bindings) {
		b := p.Bindings[mn]
		for _, pn := range sortedKeys(b.PropertyNames) {
			n := b.PropertyNames[pn]
			m.SDKToAPINameMap[pn] = n.Wire
			for _, l := range n.Legacy {
				m.SDKToAPINameMap[l] = n.Wire
			}
			m.APIToSDKNameMap[n.Wire] = pn
		}
	}
	return m, nil
}

// MarshalMetadata is metadata.json's serialization (four-space indent, the
// framework's own form).
func MarshalMetadata(m *Metadata) ([]byte, error) { return json.MarshalIndent(m, "", "    ") }

// Surface compiles the engine's surface: every kind the engine serves,
// from its contract facts (token, getter, shape, natural key, and each
// field's public name, requiredness, secrecy, ownership and ordering) and its
// binding's wire facts.
func (p *Package) Surface() (*engine.Surface, error) {
	s := &engine.Surface{Source: engine.SurfaceSource{UOSVersion: p.Provider.Versions.UOS, NetworkVersion: p.Provider.Versions.Network}}
	var errs []string
	for _, mn := range sortedKeys(p.Bindings) {
		b, m := p.Bindings[mn], p.Modules[mn]
		for _, rn := range sortedKeys(b.Resources) {
			kb := b.Resources[rn]
			if kb.Runtime != RuntimeEngine {
				continue
			}
			r := m.Resources[rn]
			k := &engine.Kind{
				Token: p.Token(mn, rn), Getter: p.Token(mn, r.Getter), Kind: kb.Kind, API: kb.API,
				Collection: kb.Collection, ListPath: kb.ListPath, ItemPath: kb.ItemPath, CreatePath: kb.CreatePath,
				ItemGet: kb.ItemGet, ListGet: kb.ListGet, CreateList: kb.CreateList, IDField: kb.IDField,
				Envelope: kb.Envelope, Shape: r.Shape, KeyedBySite: r.KeyedBySite, SingletonKey: kb.SingletonKey,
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
			for _, nk := range r.NaturalKey {
				bf := kb.Fields[nk]
				if bf == nil {
					errs = append(errs, fmt.Sprintf("%s.%s: natural key %q has no binding field", mn, rn, nk))
					continue
				}
				k.NaturalKey = append(k.NaturalKey, wireOf(bf, nk))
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
				k.Fields[f.Wire] = f
			}
			s.Kinds = append(s.Kinds, k)
		}
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("surface: %s", strings.Join(errs, "; "))
	}
	sort.SliceStable(s.Kinds, func(i, j int) bool { return s.Kinds[i].Token < s.Kinds[j].Token })
	return s, nil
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
