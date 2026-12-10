// Package gen is the model-side generator (docs/design/private-binding.md §5,
// §S2.7, §S2.8; docs/design/public-surface.md §7): the extracted model +
// kinds.yaml → each exposed model kind's stage resource and types, merged into
// a base schema, and its engine Kind. It builds and checks every exposed kind,
// served or not (acl:Ipv6Rule is built and not served), and checks the G-Q4
// variant exception against the pinned spec (CheckTwinVariants). The served
// kinds' public API and surface are the contract's (contract/, bindings/,
// provider/pkg/contract), never this package's output, which is not written
// anywhere (tests and make model-check only).
package gen

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/getkin/kin-openapi/openapi3"
	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/contract"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/uosmodel"
)

// reserved property names (Pulumi) that a field may not take unrenamed.
var reserved = map[string]bool{"id": true, "urn": true, "siteId": true}

// Output is the generator's result.
type Output struct {
	Schema  []byte // the stage schema with the model kinds merged in
	Surface []byte // surface.json
	// Tokens lists the model kinds' stage tokens ("resource:unifi:network:QosRule").
	Tokens []string
	// NotServed lists the exposed kinds that were built and checked but not
	// served, by stage token, with why.
	NotServed []NotServed
}

// NotServed is an exposed kind built and checked but not served.
type NotServed struct {
	Stage string // the stage token (unifi:network:<kinds.yaml token>)
	Why   string // "servedFrom unset"
}

// StagePackage is the package's name when the stage tokens were public; the
// package is now version.Package. The stage tokens keep it, being aliases.
const StagePackage = "unifi"

// StageTokenPrefix is the stage module of the model kinds: their legacy
// token, which the public surface keeps as each resource's alias
// (docs/design/public-surface.md §2.5). It is never a public token.
const StageTokenPrefix = StagePackage + ":network:"

// StageToken is a model kind's stage token for its kinds.yaml token.
func StageToken(t string) string { return StageTokenPrefix + t }

// MarshalSurface writes surface.json canonically (kinds sorted by token).
func MarshalSurface(s *engine.Surface) ([]byte, error) {
	sort.SliceStable(s.Kinds, func(i, j int) bool { return s.Kinds[i].Token < s.Kinds[j].Token })
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return kind.CanonicalJSON(raw)
}

// Generate merges the model kinds into the base schema (golden: the one
// schema the contract emits, whose entries it leaves as they are). The model
// is required: there is no build without it.
func Generate(m *kind.Model, o *uosmodel.Overrides, golden []byte) (*Output, error) {
	if m == nil {
		return nil, errors.New("model gen: no model (the pinned UniFi OS Server model is required)")
	}
	if err := o.Resolve(m); err != nil {
		return nil, err
	}
	var spec pschema.PackageSpec
	if err := json.Unmarshal(golden, &spec); err != nil {
		return nil, fmt.Errorf("parsing the golden schema: %w", err)
	}
	g := &generator{m: m, o: o, spec: &spec, types: map[string]pschema.ComplexTypeSpec{}}
	surf := &engine.Surface{Source: engine.SurfaceSource{UOSVersion: m.Source.UOSVersion, NetworkVersion: m.Source.NetworkVersion}}
	exp := append([]uosmodel.Expose(nil), o.Expose...)
	sort.Slice(exp, func(i, j int) bool { return exp[i].Token < exp[j].Token })
	var errs []string
	var notServed []NotServed
	for _, e := range exp {
		if why := notServedReason(e, m.Source.NetworkVersion); why != "" {
			// Built and checked against a scratch schema, then left out.
			scratch := &generator{m: m, o: o, spec: &pschema.PackageSpec{Resources: map[string]pschema.ResourceSpec{}},
				types: map[string]pschema.ComplexTypeSpec{}}
			if _, err := scratch.kind(e); err != nil {
				errs = append(errs, err.Error())
				continue
			}
			notServed = append(notServed, NotServed{Stage: StageToken(e.Token), Why: why})
			continue
		}
		k, err := g.kind(e)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		surf.Kinds = append(surf.Kinds, k)
	}
	if len(errs) > 0 {
		return nil, errors.New("model gen:\n  " + strings.Join(errs, "\n  "))
	}
	for name, t := range g.types {
		if _, clash := spec.Types[name]; clash {
			return nil, fmt.Errorf("model gen: type %s already exists in the official schema", name)
		}
		if spec.Types == nil {
			spec.Types = map[string]pschema.ComplexTypeSpec{}
		}
		spec.Types[name] = t
	}
	sb, err := contract.MarshalSchema(spec)
	if err != nil {
		return nil, err
	}
	out := &Output{Schema: sb, NotServed: notServed}
	for _, k := range surf.Kinds {
		out.Tokens = append(out.Tokens, "resource:"+k.Token)
	}
	if out.Surface, err = MarshalSurface(surf); err != nil {
		return nil, err
	}
	sort.Strings(out.Tokens)
	return out, nil
}

// notServedReason says why an exposed kind is not served on this Network
// version; "" when it is served. Only a variant-exception kind carries
// servedFrom, and without it it is not served.
func notServedReason(e uosmodel.Expose, network string) string {
	if e.Variant == nil && e.ServedFrom == "" {
		return ""
	}
	if e.ServedFrom == "" {
		return "servedFrom unset"
	}
	if compareVersions(network, e.ServedFrom) < 0 {
		return fmt.Sprintf("Network %s is older than servedFrom %s", network, e.ServedFrom)
	}
	return ""
}

// compareVersions compares dotted numeric versions ("10.4.57"); a non-numeric
// suffix of a part is ignored.
func compareVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = leadingInt(pa[i])
		}
		if i < len(pb) {
			y = leadingInt(pb[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func leadingInt(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// CheckTwinVariants checks each official twin's officialVariants against the
// pinned spec: the variants the wire's create body offers on the collection
// of the twin's official resources (each named by the stage token the
// contract keeps as its resource's alias) are exactly the listed values. So
// a new official variant (an official IPV6 ACL rule) fails, and the variant
// exception moves to the official API (private-binding.md §S2.7, rule 3 of
// the exception). The contract's own variants are conformance's
// (make conform).
func CheckTwinVariants(o *uosmodel.Overrides, p *contract.Package, spec *openapi3.T) error {
	owner := map[string][2]string{} // alias → module, resource
	for mn, m := range p.Modules {
		for rn, r := range m.Resources {
			for _, a := range r.Aliases {
				owner[a] = [2]string{mn, rn}
			}
		}
	}
	var errs []string
	for _, t := range o.OfficialTwins {
		if t.OfficialVariants == nil {
			continue
		}
		got := map[string]bool{}
		for _, tok := range t.Official {
			mr, ok := owner[strings.TrimPrefix(tok, "resource:")]
			if !ok {
				errs = append(errs, fmt.Sprintf("officialTwins %s: %s is no contract resource's alias", t.Ref, tok))
				continue
			}
			kb := p.Bindings[mr[0]].Resources[mr[1]]
			if kb == nil || kb.Variant == nil || kb.Variant.Field != t.OfficialVariants.Field {
				errs = append(errs, fmt.Sprintf("officialTwins %s: %s:%s pins no %s variant", t.Ref, mr[0], mr[1], t.OfficialVariants.Field))
				continue
			}
			offered, err := offeredVariants(spec, kb.Collection)
			if err != nil {
				errs = append(errs, fmt.Sprintf("officialTwins %s: %v", t.Ref, err))
				continue
			}
			for _, v := range offered {
				got[v] = true
			}
		}
		want := map[string]bool{}
		for _, v := range t.OfficialVariants.Values {
			want[v] = true
		}
		for _, c := range sortedTrue(got) {
			if !want[c] {
				errs = append(errs, fmt.Sprintf("officialTwins %s: the official API now serves %s=%s, which officialVariants does not list; "+
					"a private variant of that value must move to the official API (G-Q4 variant exception)", t.Ref, t.OfficialVariants.Field, c))
			}
		}
		for _, v := range sortedTrue(want) {
			if !got[v] {
				errs = append(errs, fmt.Sprintf("officialTwins %s: officialVariants lists %s=%s, but the official API offers no such variant", t.Ref, t.OfficialVariants.Field, v))
			}
		}
	}
	if len(errs) > 0 {
		sort.Strings(errs)
		return errors.New("model gen:\n  " + strings.Join(errs, "\n  "))
	}
	return nil
}

// offeredVariants are the discriminator values a collection's create body
// maps to a variant.
func offeredVariants(spec *openapi3.T, collection string) ([]string, error) {
	pi := spec.Paths.Value(collection)
	if pi == nil || pi.Post == nil || pi.Post.RequestBody == nil || pi.Post.RequestBody.Value == nil {
		return nil, fmt.Errorf("the spec has no create on %s", collection)
	}
	mt := pi.Post.RequestBody.Value.Content.Get("application/json")
	if mt == nil || mt.Schema == nil || mt.Schema.Value == nil || mt.Schema.Value.Discriminator == nil {
		return nil, fmt.Errorf("the create body on %s has no discriminator", collection)
	}
	var out []string
	for v := range mt.Schema.Value.Discriminator.Mapping {
		out = append(out, v)
	}
	sort.Strings(out)
	return out, nil
}

func sortedTrue(m map[string]bool) []string {
	var out []string
	for k, ok := range m {
		if ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

type generator struct {
	m     *kind.Model
	o     *uosmodel.Overrides
	spec  *pschema.PackageSpec
	types map[string]pschema.ComplexTypeSpec
}

type facts struct {
	createOnly, notReturned, notSecret, implicitRequired, outputOnly, hidden map[string]bool
	defaults                                                                 map[string]json.RawMessage
	rename                                                                   map[string]string
}

func (g *generator) facts(r uosmodel.Ref) (*facts, error) {
	f := &facts{createOnly: map[string]bool{}, notReturned: map[string]bool{}, notSecret: map[string]bool{},
		implicitRequired: map[string]bool{}, outputOnly: map[string]bool{}, hidden: map[string]bool{}, defaults: map[string]json.RawMessage{}, rename: map[string]string{}}
	for dst, ls := range map[*map[string]bool][]uosmodel.FieldList{&f.createOnly: g.o.CreateOnly, &f.notReturned: g.o.NotReturned,
		&f.notSecret: g.o.NotSecret, &f.implicitRequired: g.o.ImplicitRequired, &f.outputOnly: g.o.OutputOnly,
		&f.hidden: g.o.Hidden} {
		for _, l := range ls {
			if l.Ref.String() == r.String() {
				for _, p := range l.Fields {
					(*dst)[p] = true
				}
			}
		}
	}
	for _, d := range g.o.Defaults {
		if d.Ref.String() != r.String() {
			continue
		}
		var v any
		if err := d.Value.Decode(&v); err != nil {
			return nil, fmt.Errorf("defaults %s.%s: %w", r, d.Field, err)
		}
		b, err := json.Marshal(normalizeYAML(v))
		if err != nil {
			return nil, fmt.Errorf("defaults %s.%s: %w", r, d.Field, err)
		}
		f.defaults[d.Field] = b
	}
	for _, rn := range g.o.Rename {
		if rn.Ref.String() == r.String() {
			f.rename[rn.Field] = rn.Property
		}
	}
	return f, nil
}

func normalizeYAML(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range t {
			out[k] = normalizeYAML(e)
		}
		return out
	case []any:
		for i := range t {
			t[i] = normalizeYAML(t[i])
		}
		return t
	default:
		return v
	}
}

func (g *generator) kind(e uosmodel.Expose) (*engine.Kind, error) {
	mk := g.m.Find(e.APIName(), e.Kind)
	if mk == nil {
		return nil, fmt.Errorf("%s: not in the model", e.Ref)
	}
	if mk.Polymorph != nil && !e.AllowPolymorph {
		return nil, fmt.Errorf("%s: polymorphic body (opt in with allowPolymorph)", e.Ref)
	}
	verbs := mk.Verbs
	switch {
	case verbs == "" && e.Verbs == "":
		return nil, fmt.Errorf("%s: the model does not know its verbs (classic); state the measured ones with verbs:", e.Ref)
	case verbs == "":
		verbs = e.Verbs
	case e.Verbs != "" && e.Verbs != verbs:
		return nil, fmt.Errorf("%s: verbs: %s contradicts the model's %s", e.Ref, e.Verbs, verbs)
	}
	need := "CUD" // a collection resource creates, updates and deletes
	if e.ShapeName() == uosmodel.ShapeSingleton {
		need = "RU" // a singleton is read and updated; create adopts, delete releases
	}
	for _, v := range need {
		if !strings.ContainsRune(verbs, v) {
			return nil, fmt.Errorf("%s: verbs %q lack %c; a %s resource needs %s", e.Ref, verbs, v, e.ShapeName(), need)
		}
	}
	var twinTokens []string
	for _, t := range g.o.OfficialTwins {
		if t.Ref.String() != e.Ref.String() {
			continue
		}
		if e.Variant == nil {
			return nil, fmt.Errorf("%s: an official resource serves it (%s); whole kinds (G-Q4)", e.Ref, strings.Join(t.Official, ", "))
		}
		for _, tok := range t.Official {
			twinTokens = append(twinTokens, strings.TrimPrefix(tok, "resource:"))
		}
	}
	token := StageToken(e.Token)
	if _, clash := g.spec.Resources[token]; clash {
		return nil, fmt.Errorf("%s: token %s already exists in the official schema", e.Ref, token)
	}
	ff, err := g.facts(e.Ref)
	if err != nil {
		return nil, err
	}
	k := &engine.Kind{
		Token: token, Kind: mk.Name, API: mk.API,
		Collection: mk.Collection, ListPath: mk.Collection, ItemPath: mk.ItemPath, CreatePath: mk.CreatePath,
		ItemGet: mk.ItemGet, ListGet: mk.ListGet, CreateList: mk.CreateList,
		IDField: mk.IDField, Envelope: mk.Envelope, NaturalKey: append([]string(nil), e.NaturalKey...),
		// A model-sourced kind has no compatibility guarantee across Network
		// versions (public-surface.md §5.2).
		VersionPolicy: engine.VersionExact,
	}
	if k.CreatePath == "" {
		k.CreatePath = k.Collection
	}
	if e.ShapeName() == uosmodel.ShapeSingleton {
		// A singleton is named by its site (docs/design/public-surface.md
		// §3.1); the section name stays a legacy import id.
		k.Shape, k.KeyedBySite = engine.ShapeSingleton, true
		k.SingletonKey = mk.Name[strings.LastIndex(mk.Name, ".")+1:]
	}
	if e.Variant != nil {
		k.Variant = &engine.Variant{Field: e.Variant.Field, Value: e.Variant.Value}
		k.OfficialTokens = twinTokens
	}
	for _, cd := range g.o.CreateDefaults {
		if cd.Ref.String() != e.Ref.String() {
			continue
		}
		k.CreateDefaults = map[string]json.RawMessage{}
		for _, w := range sortedKeys(cd.Fields) {
			var v any
			n := cd.Fields[w]
			if err := n.Decode(&v); err != nil {
				return nil, fmt.Errorf("%s: createDefaults %s: %w", e.Ref, w, err)
			}
			b, err := json.Marshal(normalizeYAML(v))
			if err != nil {
				return nil, fmt.Errorf("%s: createDefaults %s: %w", e.Ref, w, err)
			}
			k.CreateDefaults[w] = b
		}
	}
	for _, ig := range g.o.ItemGet {
		if ig.Ref.String() == e.Ref.String() {
			k.ItemGet = ig.ItemGet
		}
	}
	for _, lp := range g.o.ListPath {
		if lp.Ref.String() == e.Ref.String() {
			k.ListPath, k.ListGet = lp.Path, true
		}
	}
	if !k.ItemGet && !k.ListGet {
		return nil, fmt.Errorf("%s: neither the item nor the collection answers GET; it cannot be read", e.Ref)
	}
	if k.ItemPath == "" || k.IDField == "" {
		return nil, fmt.Errorf("%s: no item path or id field", e.Ref)
	}
	nk := map[string]bool{}
	for _, p := range e.NaturalKey {
		nk[p] = true
	}
	fields, err := g.fields(e.Token, mk.Fields, "", ff, nk, true, mk.IDField)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", e.Ref, err)
	}
	if k.Variant != nil {
		// The binding owns the discriminator: not an input, not an output.
		delete(fields, k.Variant.Field)
	}
	for w := range k.CreateDefaults {
		if f := fields[w]; f == nil || !f.OutputOnly {
			return nil, fmt.Errorf("%s: createDefaults %s must be an outputOnly field (sent on create, never managed)", e.Ref, w)
		}
	}
	if mk.API == kind.APIClassic {
		for _, w := range sortedKeys(fields) {
			if strings.HasPrefix(w, "x_") && !fields[w].Secret {
				return nil, fmt.Errorf("%s: classic field %s is an x_ field but not secret (the controller's secret convention; probe f2)", e.Ref, w)
			}
		}
	}
	k.Fields = fields
	for _, p := range e.NaturalKey {
		f := engine.FieldAt(k, strings.Split(p, "."))
		if f == nil || f.ReadOnly || f.Secret {
			return nil, fmt.Errorf("%s: natural key %s is missing, read-only or secret", e.Ref, p)
		}
	}
	res, err := g.resource(e, k)
	if err != nil {
		return nil, err
	}
	g.spec.Resources[token] = res
	return k, nil
}

// fields converts a model field set (plus nested polymorphic variants,
// flattened) into engine fields.
func (g *generator) fields(tok string, fs map[string]*kind.Field, pre string, ff *facts, nk map[string]bool, top bool, idField string) (map[string]*engine.Field, error) {
	out := map[string]*engine.Field{}
	props := map[string]string{}
	for _, w := range sortedKeys(fs) {
		if top && w == idField {
			continue // the id is the resource id, not a property
		}
		mf := fs[w]
		path := pre + w
		if !top && mf.ReadOnly {
			continue // nested read-only fields are left out of the shared types
		}
		f, err := g.field(tok, mf, w, path, ff, nk)
		if err != nil {
			return nil, err
		}
		if prev, dup := props[f.Property]; dup {
			return nil, fmt.Errorf("fields %s and %s both map to property %q (add a rename)", prev, path, f.Property)
		}
		props[f.Property] = path
		out[w] = f
	}
	return out, nil
}

var reProp = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)

func (g *generator) field(tok string, mf *kind.Field, wire, path string, ff *facts, nk map[string]bool) (*engine.Field, error) {
	prop := lowerCamel(wire)
	var legacy []string
	if r, ok := ff.rename[path]; ok && r != prop {
		// The default name stays readable from existing state (a renamed
		// property migrates in place, like a renamed token).
		legacy = []string{prop}
		prop = r
	}
	if reserved[prop] {
		return nil, fmt.Errorf("field %s maps to the reserved property %q: add a kinds.yaml rename", path, prop)
	}
	if !reProp.MatchString(prop) {
		return nil, fmt.Errorf("field %s maps to property %q, which is not lowerCamel: add a kinds.yaml rename", path, prop)
	}
	f := &engine.Field{
		Wire: wire, Property: prop, Type: mf.Type, Enum: mf.Enum, Pattern: mf.Pattern,
		ReadOnly: mf.ReadOnly, Secret: (mf.Secret || mf.WriteOnly) && !ff.notSecret[path],
		CreateOnly: ff.createOnly[path], NotReturned: ff.notReturned[path] || mf.WriteOnly,
		Nullable: mf.Optional, Legacy: legacy, Hidden: ff.hidden[path],
	}
	f.Default = mf.Default
	if d, ok := ff.defaults[path]; ok {
		f.Default = d
	}
	f.OutputOnly = ff.outputOnly[path]
	f.Required = (mf.Required && len(f.Default) == 0 || ff.implicitRequired[path] || nk[path]) && !mf.ReadOnly && !f.OutputOnly
	if f.Hidden && (f.Required || nk[path]) {
		return nil, fmt.Errorf("field %s is hidden but required or a natural key (a hidden field is never an input)", path)
	}
	f.Constraints = constraints(mf)
	switch mf.Type {
	case kind.TypeObject:
		sub := mf.Fields
		if mf.Polymorph != nil {
			merged, err := flatten(mf)
			if err != nil {
				return nil, fmt.Errorf("field %s: %w", path, err)
			}
			sub = merged
		}
		fs, err := g.fields(tok, sub, path+".", ff, nk, false, "")
		if err != nil {
			return nil, err
		}
		f.Fields = fs
	case kind.TypeArray:
		if mf.Items == nil {
			f.Items = &engine.Field{Type: kind.TypeAny}
			break
		}
		it, err := g.field(tok, mf.Items, wire, path+"[]", ff, nk)
		if err != nil {
			return nil, err
		}
		it.Wire, it.Property, it.Required, it.Default, it.Nullable = "", "", false, nil, false
		f.Items = it
	case kind.TypeMap:
		if mf.Values != nil {
			vf, err := g.field(tok, mf.Values, wire, path+"{}", ff, nk)
			if err != nil {
				return nil, err
			}
			vf.Wire, vf.Property, vf.Required, vf.Default, vf.Nullable = "", "", false, nil, false
			f.Values = vf
		}
	}
	return f, nil
}

// flatten merges an object field's base fields with every variant's fields
// (a nested tagged union, e.g. a rule's `destination`). Variant fields are
// optional; a field two variants define differently is an error.
func flatten(mf *kind.Field) (map[string]*kind.Field, error) {
	out := map[string]*kind.Field{}
	for n, f := range mf.Fields {
		out[n] = f
	}
	vs := sortedKeys(mf.Polymorph.Variants)
	owner := map[string]string{}
	for _, v := range vs {
		for _, n := range sortedKeys(mf.Polymorph.Variants[v]) {
			f := *mf.Polymorph.Variants[v][n]
			f.Required = false // only some variants carry it
			if prev, ok := out[n]; ok {
				a, _ := json.Marshal(stripReq(prev))
				b, _ := json.Marshal(stripReq(&f))
				if string(a) != string(b) {
					return nil, fmt.Errorf("variants %s and %s define %s differently", owner[n], v, n)
				}
				continue
			}
			out[n] = &f
			owner[n] = v
		}
	}
	return out, nil
}

func stripReq(f *kind.Field) *kind.Field {
	c := *f
	c.Required = false
	return &c
}

func constraints(mf *kind.Field) *engine.Constraints {
	c := mf.Constraints
	if c == nil {
		return nil
	}
	out := &engine.Constraints{Min: c.Min, Max: c.Max, NonEmpty: c.NonEmpty}
	pick := func(r *kind.Range) {
		if r == nil {
			return
		}
		if mf.Type == kind.TypeArray {
			out.MinItems, out.MaxItems = r.Min, r.Max
		} else {
			out.MinLen, out.MaxLen = r.Min, r.Max
		}
	}
	pick(c.Size)
	if c.Len != nil {
		out.MinLen, out.MaxLen = c.Len.Min, c.Len.Max
	}
	if *out == (engine.Constraints{}) {
		return nil
	}
	return out
}

// lowerCamel turns a wire name into a property name: download_limit_kbps ->
// downloadLimitKbps.
func lowerCamel(w string) string {
	parts := strings.FieldsFunc(w, func(r rune) bool { return r == '_' || r == '-' || r == '.' || r == ' ' })
	var b strings.Builder
	for i, p := range parts {
		if i == 0 {
			b.WriteString(strings.ToLower(p[:1]) + p[1:])
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	return b.String()
}

func pascal(s string) string {
	c := lowerCamel(s)
	if c == "" {
		return c
	}
	r := []rune(c)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
