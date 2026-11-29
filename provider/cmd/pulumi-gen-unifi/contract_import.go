package main

// contract-import is the ONE-SHOT importer of docs/design/contract-first.md
// §8 step 1: it writes contract/ and bindings/ from today's unified pipeline
// (the generated schema.json, surface.json and metadata.json at this commit),
// then proves its output: emit(contract) is byte-identical to schema.json,
// and compile(contract, bindings) equals surface.json (engine kinds) and
// metadata.json's crudMap (framework kinds). It is deleted once its output
// is reviewed and committed.
//
// Licence: no description text of the pinned spec is written. A description
// that is the spec's own text becomes a docs: pointer into the pinned spec in
// the module's binding; every other description is ours and is written.

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
	"gopkg.in/yaml.v3"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/contract"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/unified"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/uosmodel"
)

func contractImport(args []string) error {
	fs := flag.NewFlagSet("contract-import", flag.ContinueOnError)
	specPath := fs.String("spec", "", "the pinned OpenAPI spec")
	modelPath := fs.String("model", "", "the pinned model (build/uos/model.json)")
	root := fs.String("root", ".", "the repository root (contract/ and bindings/ are written under it)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	specBytes, err := os.ReadFile(*specPath)
	if err != nil {
		return err
	}
	mb, err := os.ReadFile(*modelPath)
	if err != nil {
		return err
	}
	m, err := kind.Parse(mb)
	if err != nil {
		return err
	}
	o, err := uosmodel.Load()
	if err != nil {
		return err
	}
	a, err := unified.Generate(specBytes, m, o)
	if err != nil {
		return err
	}
	im, err := newImporter(a, specBytes)
	if err != nil {
		return err
	}
	if err := im.run(); err != nil {
		return err
	}
	if err := im.write(*root); err != nil {
		return err
	}
	return verify(*root, a, specBytes)
}

type importer struct {
	pkg     pschema.PackageSpec
	returns map[string]string // function token -> result type token
	surface *engine.Surface
	crud    map[string]*contract.CRUD
	spec    map[string]string // spec description text -> its smallest JSON pointer

	provider *contract.Provider
	modules  map[string]*contract.Module
	bindings map[string]*contract.BindingModule
}

func newImporter(a *unified.Artifacts, specBytes []byte) (*importer, error) {
	im := &importer{modules: map[string]*contract.Module{}, bindings: map[string]*contract.BindingModule{}, spec: map[string]string{}}
	if err := json.Unmarshal(a.Schema, &im.pkg); err != nil {
		return nil, err
	}
	var outs struct {
		Functions map[string]struct {
			Outputs map[string]any `json:"outputs"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(a.Schema, &outs); err != nil {
		return nil, err
	}
	im.returns = map[string]string{}
	for tok, f := range outs.Functions {
		ref, _ := f.Outputs["$ref"].(string)
		if ref == "" || len(f.Outputs) != 1 {
			return nil, fmt.Errorf("%s: the result is not a type reference", tok)
		}
		im.returns[tok] = strings.TrimPrefix(ref, "#/types/")
	}
	s, err := engine.ParseSurface(a.Surface)
	if err != nil {
		return nil, err
	}
	im.surface = s
	var meta struct {
		CRUDMap map[string]*contract.CRUD `json:"crudMap"`
	}
	if err := json.Unmarshal(a.Metadata, &meta); err != nil {
		return nil, err
	}
	im.crud = meta.CRUDMap
	var doc any
	if err := json.Unmarshal(specBytes, &doc); err != nil {
		return nil, err
	}
	var walk func(v any, ptr string)
	walk = func(v any, ptr string) {
		switch c := v.(type) {
		case map[string]any:
			for k, x := range c {
				p := ptr + "/" + strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
				if s, ok := x.(string); ok && (k == "description" || k == "summary") {
					if old, seen := im.spec[s]; !seen || p < old {
						im.spec[s] = p
					}
					continue
				}
				walk(x, p)
			}
		case []any:
			for i, x := range c {
				walk(x, fmt.Sprintf("%s/%d", ptr, i))
			}
		}
	}
	walk(doc, "")
	return im, nil
}

func split(tok string) (mod, short string) {
	parts := strings.Split(tok, ":")
	return parts[1], parts[2]
}

func (im *importer) module(mod string) *contract.Module {
	if im.modules[mod] == nil {
		im.modules[mod] = &contract.Module{Module: mod, Resources: map[string]*contract.Resource{},
			Functions: map[string]*contract.Function{}, Types: map[string]*contract.Type{}}
	}
	return im.modules[mod]
}

func (im *importer) binding(mod string) *contract.BindingModule {
	if im.bindings[mod] == nil {
		im.bindings[mod] = &contract.BindingModule{Module: mod, Resources: map[string]*contract.KindBinding{},
			Functions: map[string]*contract.FunctionBinding{}, Docs: map[string]string{}}
	}
	return im.bindings[mod]
}

// desc keeps our own text, and points at the spec's.
func (im *importer) desc(mod, text string, key ...string) string {
	if text == "" {
		return ""
	}
	if ptr, ok := im.spec[text]; ok {
		im.binding(mod).Docs[contract.DocKey(key...)] = ptr
		return ""
	}
	return text
}

// rel names a type token relative to module mod.
func rel(mod, ref string) (string, error) {
	tok := strings.TrimPrefix(ref, "#/types/")
	if tok == ref {
		return "", fmt.Errorf("unexpected reference %q", ref)
	}
	m, s := split(tok)
	if m == mod {
		return s, nil
	}
	return m + ":" + s, nil
}

func (im *importer) typeOf(mod string, ts pschema.TypeSpec, f *contract.Field) error {
	switch {
	case len(ts.OneOf) > 0:
		if ts.Discriminator == nil {
			return fmt.Errorf("a union without a discriminator")
		}
		for _, o := range ts.OneOf {
			n, err := rel(mod, o.Ref)
			if err != nil {
				return err
			}
			f.OneOf = append(f.OneOf, n)
		}
		f.Discriminator = ts.Discriminator.PropertyName
	case ts.Ref == "pulumi.json#/Any":
		f.Type = "any"
	case ts.Ref != "":
		n, err := rel(mod, ts.Ref)
		if err != nil {
			return err
		}
		f.Type = n
	case ts.Type == "array":
		f.Type = "list"
		f.Items = &contract.Field{}
		if err := im.typeOf(mod, *ts.Items, f.Items); err != nil {
			return err
		}
	case ts.Type == "string" || ts.Type == "integer" || ts.Type == "number" || ts.Type == "boolean":
		f.Type = ts.Type
	default:
		return fmt.Errorf("unsupported type %+v", ts)
	}
	if ts.AdditionalProperties != nil || ts.Plain {
		return fmt.Errorf("unsupported type %+v", ts)
	}
	return nil
}

func (im *importer) field(mod string, ps pschema.PropertySpec, key ...string) (*contract.Field, error) {
	if ps.DefaultInfo != nil || ps.DeprecationMessage != "" || ps.Language != nil || ps.WillReplaceOnChanges {
		return nil, fmt.Errorf("%s: unsupported property facts", strings.Join(key, "."))
	}
	f := &contract.Field{Description: im.desc(mod, ps.Description, key...), Const: ps.Const, Default: ps.Default,
		Secret: ps.Secret, ReplaceOnChange: ps.ReplaceOnChanges}
	if err := im.typeOf(mod, ps.TypeSpec, f); err != nil {
		return nil, fmt.Errorf("%s: %w", strings.Join(key, "."), err)
	}
	return f, nil
}

func (im *importer) run() error {
	if err := im.importProvider(); err != nil {
		return err
	}
	for _, tok := range sortedKeys(im.pkg.Types) {
		if err := im.importType(tok, im.pkg.Types[tok]); err != nil {
			return err
		}
	}
	kinds := map[string]*engine.Kind{}
	getters := map[string]*engine.Kind{}
	for _, k := range im.surface.Kinds {
		kinds[k.Token] = k
		getters[k.Getter] = k
	}
	for _, tok := range sortedKeys(im.pkg.Resources) {
		if err := im.importResource(tok, im.pkg.Resources[tok], kinds[tok]); err != nil {
			return err
		}
	}
	for _, tok := range sortedKeys(im.pkg.Functions) {
		if err := im.importFunction(tok, im.pkg.Functions[tok], getters[tok] != nil); err != nil {
			return err
		}
	}
	for _, b := range im.bindings {
		if len(b.Docs) == 0 {
			b.Docs = nil
		}
	}
	return nil
}

func (im *importer) importProvider() error {
	p := im.pkg
	pv := &contract.Provider{Name: p.Name, DisplayName: p.DisplayName, Description: p.Description, Keywords: p.Keywords,
		Homepage: p.Homepage, License: p.License, Repository: p.Repository, PluginDownloadURL: p.PluginDownloadURL,
		Publisher: p.Publisher, Config: map[string]*contract.ConfigEntry{},
		Versions: contract.Versions{Network: im.surface.Source.NetworkVersion, UOS: im.surface.Source.UOSVersion}}
	if im.pkg.Provider == nil {
		return fmt.Errorf("no provider")
	}
	pv.ProviderDescription = im.pkg.Provider.Description
	// The language settings, in their written key order.
	lang := &yaml.Node{Kind: yaml.MappingNode}
	for _, l := range sortedKeys(p.Language) {
		var n yaml.Node
		if err := yaml.Unmarshal(p.Language[l], &n); err != nil {
			return err
		}
		plain(&n)
		lang.Content = append(lang.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: l}, n.Content[0])
	}
	pv.Language = *lang
	for _, k := range sortedKeys(p.Config.Variables) {
		v := p.Config.Variables[k]
		in := im.pkg.Provider.InputProperties[k]
		c := &contract.ConfigEntry{Type: v.Type, Description: v.Description, Secret: v.Secret}
		if in.DefaultInfo != nil {
			c.Env = in.DefaultInfo.Environment
		}
		pv.Config[k] = c
	}
	for _, r := range p.Resources {
		pv.SiteInput.Resource = r.InputProperties["siteId"].Description
		break
	}
	n := map[string]int{}
	for _, f := range p.Functions {
		if f.Inputs != nil {
			if s, ok := f.Inputs.Properties["siteId"]; ok {
				n[s.Description]++
			}
		}
	}
	for d, c := range n {
		if c > n[pv.SiteInput.Function] {
			pv.SiteInput.Function = d
		}
	}
	im.provider = pv
	return nil
}

func plain(n *yaml.Node) {
	n.Style = 0
	for _, c := range n.Content {
		plain(c)
	}
}

func (im *importer) importType(tok string, t pschema.ComplexTypeSpec) error {
	mod, name := split(tok)
	ct := &contract.Type{Description: im.desc(mod, t.Description, "types", name)}
	if len(t.Enum) > 0 {
		ct.Enum = t.Type
		for _, v := range t.Enum {
			if v.DeprecationMessage != "" {
				return fmt.Errorf("%s: a deprecated enum value", tok)
			}
			if _, borrowed := im.spec[v.Description]; borrowed && v.Description != "" {
				return fmt.Errorf("%s: an enum value's description is the spec's text", tok)
			}
			ct.Values = append(ct.Values, contract.EnumValue{Name: v.Name, Value: v.Value, Description: v.Description})
		}
	} else {
		if t.Type != "object" {
			return fmt.Errorf("%s: type %q", tok, t.Type)
		}
		req := set(t.Required)
		for _, fn := range sortedKeys(t.Properties) {
			f, err := im.field(mod, t.Properties[fn], "types", name, fn)
			if err != nil {
				return err
			}
			f.Required = req[fn]
			if err := ct.Fields.Add(fn, f); err != nil {
				return err
			}
		}
	}
	im.module(mod).Types[name] = ct
	return nil
}

func set(l []string) map[string]bool {
	out := map[string]bool{}
	for _, s := range l {
		out[s] = true
	}
	return out
}

// outputOf is what the contract emits on the output side for a field read
// from the input side: the input facts dropped.
func outputOf(in pschema.PropertySpec) pschema.PropertySpec {
	in.Const, in.Default, in.ReplaceOnChanges = nil, nil, false
	return in
}

func (im *importer) importResource(tok string, r pschema.ResourceSpec, k *engine.Kind) error {
	mod, name := split(tok)
	suffix := "\n\n" + contract.SupportedOn(im.provider.Versions.Network)
	if !strings.HasSuffix(r.Description, suffix) {
		return fmt.Errorf("%s: the description does not end with the version sentence", tok)
	}
	cr := &contract.Resource{Description: im.desc(mod, strings.TrimSuffix(r.Description, suffix), "resources", name)}
	for _, al := range r.Aliases {
		cr.Aliases = append(cr.Aliases, al.Type)
	}
	if s, ok := r.InputProperties["siteId"]; ok {
		if s.Description != im.provider.SiteInput.Resource || !s.ReplaceOnChanges || s.Type != "string" {
			return fmt.Errorf("%s: siteId is not the common site input", tok)
		}
		cr.SiteScoped = true
	}
	// Declaration order: the required inputs in their order, then the rest.
	var names []string
	seen := map[string]bool{"siteId": true}
	for _, n := range r.RequiredInputs {
		names = append(names, n)
		seen[n] = true
	}
	rest := map[string]bool{}
	for n := range r.InputProperties {
		rest[n] = true
	}
	for n := range r.Properties {
		rest[n] = true
	}
	for _, n := range sortedKeys(rest) {
		if !seen[n] {
			names = append(names, n)
		}
	}
	reqIn, reqOut := set(r.RequiredInputs), set(r.Required)
	for _, n := range names {
		in, isIn := r.InputProperties[n]
		out, isOut := r.Properties[n]
		var f *contract.Field
		var err error
		switch {
		case isIn && !isOut:
			return fmt.Errorf("%s.%s: an input that is not an output", tok, n)
		case !isIn:
			if f, err = im.field(mod, out, "resources", name, n); err != nil {
				return err
			}
			f.OutputOnly, f.Required = true, reqOut[n]
		default:
			if f, err = im.field(mod, in, "resources", name, n); err != nil {
				return err
			}
			if !reflect.DeepEqual(outputOf(in), out) {
				if f.Output, err = im.field(mod, out, "resources", name, n, "output"); err != nil {
					return err
				}
			}
			f.Required = reqIn[n]
			if reqOut[n] != reqIn[n] {
				v := reqOut[n]
				f.OutputRequired = &v
			}
		}
		if err := cr.Fields.Add(n, f); err != nil {
			return err
		}
	}
	m := im.module(mod)
	if _, ok := im.pkg.Functions["unifi:"+mod+":get"+name]; ok {
		cr.Getter = "get" + name
	}
	b := im.binding(mod)
	if k != nil {
		if err := im.engineKind(tok, cr, k); err != nil {
			return err
		}
	} else {
		c := im.crud[tok]
		if c == nil || c.C == nil || c.R == nil {
			return fmt.Errorf("%s: no CRUD entry", tok)
		}
		kb := &contract.KindBinding{Runtime: contract.RuntimeFramework, API: engine.APIOfficial, Collection: *c.C, ItemPath: *c.R}
		for _, v := range []struct {
			verb string
			p    *string
		}{{contract.VerbCreate, c.C}, {contract.VerbRead, c.R}, {contract.VerbUpdate, c.P}, {contract.VerbPatch, c.U}, {contract.VerbDelete, c.D}} {
			if v.p == nil {
				continue
			}
			if v.verb != contract.VerbCreate && *v.p != *c.R {
				return fmt.Errorf("%s: %s is not on the item path", tok, v.verb)
			}
			kb.Verbs = append(kb.Verbs, v.verb)
		}
		for _, n := range cr.Fields.Names() {
			f := cr.Fields.Get(n)
			if c, ok := f.Const.(string); ok && f.ReplaceOnChange && !f.OutputOnly {
				if kb.Variant != nil {
					return fmt.Errorf("%s: two pinned variants", tok)
				}
				kb.Variant = &contract.Variant{Field: n, Value: c}
			}
		}
		b.Resources[name] = kb
	}
	m.Resources[name] = cr
	return nil
}

func (im *importer) engineKind(tok string, cr *contract.Resource, k *engine.Kind) error {
	mod, name := split(tok)
	gm, gs := split(k.Getter)
	if gm != mod || gs != cr.Getter {
		return fmt.Errorf("%s: getter %s is not get%s", tok, k.Getter, name)
	}
	cr.Shape, cr.KeyedBySite = k.Shape, k.KeyedBySite
	if cr.Shape == engine.ShapeCollection {
		cr.Shape = ""
	}
	kb := &contract.KindBinding{Runtime: contract.RuntimeEngine, API: k.API, Kind: k.Kind, Collection: k.Collection,
		ListPath: k.ListPath, ItemPath: k.ItemPath, CreatePath: k.CreatePath, ItemGet: k.ItemGet, ListGet: k.ListGet,
		CreateList: k.CreateList, IDField: k.IDField, Envelope: k.Envelope, SingletonKey: k.SingletonKey,
		OfficialTokens: k.OfficialTokens, VersionPolicy: k.VersionPolicy, Fields: map[string]*contract.BindField{}}
	if k.Variant != nil {
		kb.Variant = &contract.Variant{Field: k.Variant.Field, Value: k.Variant.Value}
	}
	for w, raw := range k.CreateDefaults {
		v, err := value(raw)
		if err != nil {
			return err
		}
		if kb.CreateDefaults == nil {
			kb.CreateDefaults = map[string]any{}
		}
		kb.CreateDefaults[w] = v
	}
	byWire := map[string]string{}
	for w, f := range k.Fields {
		bf, err := bindField(f, true)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", tok, w, err)
		}
		if f.Property == "" {
			return fmt.Errorf("%s.%s: no property", tok, w)
		}
		kb.Fields[f.Property] = bf
		byWire[w] = f.Property
	}
	for _, w := range k.NaturalKey {
		p, ok := byWire[w]
		if !ok {
			return fmt.Errorf("%s: natural key %q is not a field", tok, w)
		}
		cr.NaturalKey = append(cr.NaturalKey, p)
	}
	for _, f := range k.Fields {
		if f.Merge != "" {
			cf := cr.Fields.Get(f.Property)
			if cf == nil {
				return fmt.Errorf("%s: ordering field %s is not public", tok, f.Property)
			}
			cf.Ordering = f.Merge
		}
	}
	im.binding(mod).Resources[name] = kb
	return nil
}

func value(raw json.RawMessage) (any, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	if f, ok := v.(float64); ok && f == float64(int64(f)) {
		return int64(f), nil
	}
	return v, nil
}

func bindField(f *engine.Field, named bool) (*contract.BindField, error) {
	bf := &contract.BindField{Type: f.Type, Enum: f.Enum, Pattern: f.Pattern, Nullable: f.Nullable, ReadOnly: f.ReadOnly,
		CreateOnly: f.CreateOnly, NotReturned: f.NotReturned, Hidden: f.Hidden, Legacy: f.Legacy}
	if named && f.Wire != f.Property {
		bf.Wire = f.Wire
	}
	if !named && (f.Wire != "" || f.Property != "") {
		return nil, fmt.Errorf("an unnamed field with a name")
	}
	if len(f.Default) > 0 {
		v, err := value(f.Default)
		if err != nil {
			return nil, err
		}
		bf.Default = v
	}
	if c := f.Constraints; c != nil {
		bf.Constraints = &contract.Constraints{MinLen: c.MinLen, MaxLen: c.MaxLen, MinItems: c.MinItems, MaxItems: c.MaxItems,
			Min: (*contract.Number)(c.Min), Max: (*contract.Number)(c.Max), NonEmpty: c.NonEmpty}
	}
	var err error
	if f.Items != nil {
		if bf.Items, err = bindField(f.Items, false); err != nil {
			return nil, err
		}
	}
	if f.Values != nil {
		if bf.Values, err = bindField(f.Values, false); err != nil {
			return nil, err
		}
	}
	for w, sf := range f.Fields {
		sb, err := bindField(sf, true)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", w, err)
		}
		if bf.Fields == nil {
			bf.Fields = map[string]*contract.BindField{}
		}
		bf.Fields[sf.Property] = sb
	}
	return bf, nil
}

func (im *importer) importFunction(tok string, f pschema.FunctionSpec, engineGetter bool) error {
	mod, name := split(tok)
	cf := &contract.Function{Description: im.desc(mod, f.Description, "functions", name)}
	if f.Inputs == nil {
		return fmt.Errorf("%s: no inputs object", tok)
	}
	if f.Inputs.Type == "object" {
		cf.TypedInputs = true
	} else if f.Inputs.Type != "" {
		return fmt.Errorf("%s: inputs of type %q", tok, f.Inputs.Type)
	}
	req := set(f.Inputs.Required)
	for _, n := range sortedKeys(f.Inputs.Properties) {
		ps := f.Inputs.Properties[n]
		if n == "siteId" && ps.Description == im.provider.SiteInput.Function && ps.Type == "string" && !req[n] {
			cf.SiteScoped = true
			continue
		}
		fl, err := im.field(mod, ps, "functions", name, n)
		if err != nil {
			return err
		}
		fl.Required = req[n]
		if err := cf.Inputs.Add(n, fl); err != nil {
			return err
		}
	}
	r, err := rel(mod, "#/types/"+im.returns[tok])
	if err != nil {
		return fmt.Errorf("%s: %w", tok, err)
	}
	cf.Returns = r
	im.module(mod).Functions[name] = cf
	b := im.binding(mod)
	switch c := im.crud[tok]; {
	case engineGetter && c == nil:
		b.Functions[name] = &contract.FunctionBinding{Runtime: contract.RuntimeEngine}
	case !engineGetter && c != nil && c.R != nil && c.C == nil && c.U == nil && c.D == nil && c.P == nil:
		b.Functions[name] = &contract.FunctionBinding{Runtime: contract.RuntimeFramework, API: engine.APIOfficial, Path: *c.R}
	default:
		return fmt.Errorf("%s: neither an engine getter nor a framework read", tok)
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// write writes every file, compacted: a short mapping or list is one line.
func (im *importer) write(root string) error {
	cdir, bdir := filepath.Join(root, contract.ContractDir), filepath.Join(root, contract.BindingsDir)
	if err := writeYAML(filepath.Join(cdir, contract.ProviderFile), im.provider,
		"The package, its connection config and the versions it is built for (docs/design/contract-first.md §4.1).\nThe public API: hand-reviewed; the emitted schema.json is a function of contract/ (C1)."); err != nil {
		return err
	}
	for _, mn := range sortedKeys(im.modules) {
		m := im.modules[mn]
		if len(m.Resources) == 0 {
			m.Resources = nil
		}
		if len(m.Functions) == 0 {
			m.Functions = nil
		}
		if len(m.Types) == 0 {
			m.Types = nil
		}
		if err := writeYAML(filepath.Join(cdir, mn+".yaml"), m,
			"The public API of the "+mn+" module (docs/design/contract-first.md §4.1): public meaning only (C2).\nA field with no description borrows the pinned spec's (bindings/"+mn+".yaml docs:)."); err != nil {
			return err
		}
	}
	for _, mn := range sortedKeys(im.bindings) {
		b := im.bindings[mn]
		if len(b.Resources) == 0 {
			b.Resources = nil
		}
		if len(b.Functions) == 0 {
			b.Functions = nil
		}
		if err := writeYAML(filepath.Join(bdir, mn+".yaml"), b,
			"The wire facts of the "+mn+" module (docs/design/contract-first.md §4.2), keyed by the public names of contract/"+mn+".yaml (C2)."); err != nil {
			return err
		}
	}
	return nil
}

func writeYAML(path string, v any, comment string) error {
	var doc yaml.Node
	if err := doc.Encode(v); err != nil {
		return err
	}
	compact(&doc)
	doc.HeadComment = comment
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// compact makes every mapping or list that fits on one short line a flow.
func compact(n *yaml.Node) {
	for _, c := range n.Content {
		compact(c)
	}
	if n.Kind != yaml.MappingNode && n.Kind != yaml.SequenceNode || len(n.Content) == 0 {
		return
	}
	old := n.Style
	n.Style = yaml.FlowStyle
	b, err := yaml.Marshal(n)
	if err != nil || len(b) > 100 || bytes.Count(bytes.TrimSpace(b), []byte("\n")) > 0 {
		n.Style = old
	}
}

// verify proves the written files: load + validate + lint, then the three
// equalities of step 1.
func verify(root string, a *unified.Artifacts, specBytes []byte) error {
	p, err := contract.Load(root)
	if err != nil {
		return err
	}
	if errs := p.LintSeparation(); len(errs) > 0 {
		return fmt.Errorf("C2: %s", strings.Join(errs, "; "))
	}
	docs, err := p.ResolveDocs(specBytes)
	if err != nil {
		return err
	}
	b, err := p.Emit(docs)
	if err != nil {
		return err
	}
	if !bytes.Equal(b, a.Schema) {
		dbg(root, "emitted-schema.json", b)
		return fmt.Errorf("emit(contract) is not byte-identical to schema.json (the emitted copy is in build/contract-import)")
	}
	s, err := p.Surface()
	if err != nil {
		return err
	}
	sb, err := contract.MarshalSurface(s)
	if err != nil {
		return err
	}
	if !bytes.Equal(sb, a.Surface) {
		dbg(root, "compiled-surface.json", sb)
		return fmt.Errorf("compile(contract, bindings) is not surface.json")
	}
	cm, err := p.CRUDMap()
	if err != nil {
		return err
	}
	var meta struct {
		CRUDMap map[string]*contract.CRUD `json:"crudMap"`
	}
	if err := json.Unmarshal(a.Metadata, &meta); err != nil {
		return err
	}
	got, _ := contract.MarshalCRUDMap(cm)
	want, _ := contract.MarshalCRUDMap(meta.CRUDMap)
	if !bytes.Equal(got, want) {
		return fmt.Errorf("compile(contract, bindings) is not metadata.json's crudMap")
	}
	fmt.Fprintf(os.Stderr, "contract-import: emit, surface and CRUD map are identical; %d descriptions borrowed from the pinned spec\n", p.BorrowedDocs())
	return nil
}

// dbg keeps a mismatching output for review, in the gitignored build/.
func dbg(root, name string, b []byte) {
	d := filepath.Join(root, "build", "contract-import")
	if os.MkdirAll(d, 0o755) == nil {
		_ = os.WriteFile(filepath.Join(d, name), b, 0o644)
	}
}
