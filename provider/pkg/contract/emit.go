package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
	"gopkg.in/yaml.v3"
)

// Docs is borrowed description text, by module and DocKey (ResolveDocs).
type Docs map[string]map[string]string

// SupportedOn is the version sentence every resource's description ends
// with (docs/design/public-surface.md §5.2).
func SupportedOn(network string) string { return "Supported on UniFi Network " + network + "." }

// Emit is schema.json: a function of the contract alone (C1), plus, in step
// 1, the borrowed text docs names. A nil docs leaves those locations
// without a description.
func (p *Package) Emit(docs Docs) ([]byte, error) {
	pkg, err := p.Schema(docs)
	if err != nil {
		return nil, err
	}
	return MarshalSchema(pkg)
}

// MarshalSchema is the one serialization of the schema: no version (it is
// injected at build time), four-space indent.
func MarshalSchema(pkg pschema.PackageSpec) ([]byte, error) {
	pkg.Version = ""
	return json.MarshalIndent(pkg, "", "    ")
}

type emitter struct {
	p    *Package
	docs Docs
	errs []string
}

// Schema is the Pulumi package the contract describes.
func (p *Package) Schema(docs Docs) (pschema.PackageSpec, error) {
	e := &emitter{p: p, docs: docs}
	pv := p.Provider
	pkg := pschema.PackageSpec{
		Name: pv.Name, DisplayName: pv.DisplayName, Description: pv.Description, Keywords: pv.Keywords,
		Homepage: pv.Homepage, License: pv.License, Repository: pv.Repository,
		PluginDownloadURL: pv.PluginDownloadURL, Publisher: pv.Publisher,
		Types:     map[string]pschema.ComplexTypeSpec{},
		Resources: map[string]pschema.ResourceSpec{},
		Functions: map[string]pschema.FunctionSpec{},
	}
	if pv.Language.Kind != 0 {
		pkg.Language = map[string]pschema.RawMessage{}
		if pv.Language.Kind != yaml.MappingNode {
			return pkg, fmt.Errorf("provider.yaml: language must be a mapping")
		}
		for i := 0; i+1 < len(pv.Language.Content); i += 2 {
			b, err := nodeJSON(pv.Language.Content[i+1])
			if err != nil {
				return pkg, err
			}
			pkg.Language[pv.Language.Content[i].Value] = b
		}
	}
	pkg.Config.Variables = map[string]pschema.PropertySpec{}
	pkg.Provider = &pschema.ResourceSpec{ObjectTypeSpec: pschema.ObjectTypeSpec{Description: pv.ProviderDescription, Type: "object"},
		InputProperties: map[string]pschema.PropertySpec{}}
	for _, k := range sortedKeys(pv.Config) {
		c := pv.Config[k]
		ps := pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: c.Type}, Description: c.Description, Secret: c.Secret}
		pkg.Config.Variables[k] = ps
		if len(c.Env) > 0 {
			ps.DefaultInfo = &pschema.DefaultSpec{Environment: c.Env}
		}
		pkg.Provider.InputProperties[k] = ps
	}
	for _, mn := range sortedKeys(p.Modules) {
		m := p.Modules[mn]
		for _, tn := range sortedKeys(m.Types) {
			pkg.Types[p.Token(mn, tn)] = e.typ(mn, tn, m.Types[tn])
		}
		for _, rn := range sortedKeys(m.Resources) {
			pkg.Resources[p.Token(mn, rn)] = e.resource(mn, rn, m.Resources[rn])
		}
		for _, fn := range sortedKeys(m.Functions) {
			pkg.Functions[p.Token(mn, fn)] = e.function(mn, fn, m.Functions[fn])
		}
	}
	if len(e.errs) > 0 {
		return pkg, fmt.Errorf("emit: %s", strings.Join(e.errs, "; "))
	}
	return pkg, nil
}

// text is a location's description: the contract's own, else the borrowed.
func (e *emitter) text(mod, own string, key ...string) string {
	if own != "" {
		return own
	}
	return e.docs[mod][DocKey(key...)]
}

func (e *emitter) ref(mod, name string) string {
	m, short, _ := e.p.typeRef(mod, name)
	return "#/types/" + e.p.Token(m, short)
}

func (e *emitter) typeSpec(mod string, f *Field) pschema.TypeSpec {
	switch {
	case len(f.OneOf) > 0:
		ts := pschema.TypeSpec{Discriminator: &pschema.DiscriminatorSpec{PropertyName: f.Discriminator, Mapping: map[string]string{}}}
		for _, o := range f.OneOf {
			r := e.ref(mod, o)
			ts.OneOf = append(ts.OneOf, pschema.TypeSpec{Ref: r})
			// The mapping is the members' own: each member's discriminator
			// is a constant, or an enum whose every value selects it.
			tm, _, t := e.p.typeRef(mod, o)
			d := t.Fields.Get(f.Discriminator)
			switch {
			case d.Const != nil:
				ts.Discriminator.Mapping[fmt.Sprint(d.Const)] = r
			default:
				_, _, et := e.p.typeRef(tm, d.Type)
				if et == nil || et.Enum == "" {
					e.errs = append(e.errs, fmt.Sprintf("%s: union member %s: discriminator %s is neither a constant nor an enum", mod, o, f.Discriminator))
					continue
				}
				for _, v := range et.Values {
					ts.Discriminator.Mapping[fmt.Sprint(v.Value)] = r
				}
			}
		}
		return ts
	case f.Type == "list":
		items := e.typeSpec(mod, f.Items)
		return pschema.TypeSpec{Type: "array", Items: &items}
	case f.Type == "any":
		return pschema.TypeSpec{Ref: "pulumi.json#/Any"}
	case primitives[f.Type]:
		return pschema.TypeSpec{Type: f.Type}
	default:
		return pschema.TypeSpec{Ref: e.ref(mod, f.Type)}
	}
}

// prop is a field's property; inputSide keeps the input-only facts.
func (e *emitter) prop(mod string, f *Field, inputSide bool, key ...string) pschema.PropertySpec {
	ps := pschema.PropertySpec{TypeSpec: e.typeSpec(mod, f), Description: e.text(mod, f.Description, key...), Secret: f.Secret}
	if inputSide {
		ps.Const, ps.Default, ps.ReplaceOnChanges = f.Const, f.Default, f.ReplaceOnChange
	}
	return ps
}

func (e *emitter) typ(mod, name string, t *Type) pschema.ComplexTypeSpec {
	ct := pschema.ComplexTypeSpec{ObjectTypeSpec: pschema.ObjectTypeSpec{Description: e.text(mod, t.Description, "types", name)}}
	if t.Enum != "" {
		ct.Type = t.Enum
		for _, v := range t.Values {
			ct.Enum = append(ct.Enum, pschema.EnumValueSpec{Name: v.Name, Description: v.Description, Value: v.Value})
		}
		return ct
	}
	ct.Type = "object"
	// A fieldsOf type's fields keep their source's text (DocLocations).
	at := name
	if t.FieldsOf != "" {
		at = t.FieldsOf
	}
	for _, fn := range t.Fields.Names() {
		f := t.Fields.Get(fn)
		if ct.Properties == nil {
			ct.Properties = map[string]pschema.PropertySpec{}
		}
		ct.Properties[fn] = e.prop(mod, f, true, "types", at, fn)
		if f.Required {
			ct.Required = append(ct.Required, fn)
		}
	}
	sort.Strings(ct.Required)
	return ct
}

func (e *emitter) resource(mod, name string, r *Resource) pschema.ResourceSpec {
	desc := strings.TrimRight(e.text(mod, r.Description, "resources", name), "\n") + "\n\n" + SupportedOn(e.p.Provider.Versions.Network)
	rs := pschema.ResourceSpec{
		ObjectTypeSpec:  pschema.ObjectTypeSpec{Description: desc, Type: "object", Properties: map[string]pschema.PropertySpec{}},
		InputProperties: map[string]pschema.PropertySpec{},
	}
	for _, fn := range r.Fields.Names() {
		f := r.Fields.Get(fn)
		if !f.OutputOnly {
			rs.InputProperties[fn] = e.prop(mod, f, true, "resources", name, fn)
			if f.Required {
				rs.RequiredInputs = append(rs.RequiredInputs, fn)
			}
		}
		if f.Output != nil {
			rs.Properties[fn] = e.prop(mod, f.Output, true, "resources", name, fn, "output")
		} else {
			rs.Properties[fn] = e.prop(mod, f, false, "resources", name, fn)
		}
		req := f.Required
		if f.OutputRequired != nil {
			req = *f.OutputRequired
		}
		if req {
			rs.Required = append(rs.Required, fn)
		}
	}
	sort.Strings(rs.Required)
	if r.SiteScoped {
		rs.InputProperties["siteId"] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "string"},
			Description: e.p.Provider.SiteInput.Resource, ReplaceOnChanges: true}
	}
	for _, a := range r.Aliases {
		rs.Aliases = append(rs.Aliases, pschema.AliasSpec{Type: a})
	}
	return rs
}

func (e *emitter) function(mod, name string, f *Function) pschema.FunctionSpec {
	in := &pschema.ObjectTypeSpec{}
	if f.TypedInputs {
		in.Type = "object"
	}
	for _, n := range f.Inputs.Names() {
		fl := f.Inputs.Get(n)
		if in.Properties == nil {
			in.Properties = map[string]pschema.PropertySpec{}
		}
		in.Properties[n] = e.prop(mod, fl, true, "functions", name, n)
		if fl.Required {
			in.Required = append(in.Required, n)
		}
	}
	if f.SiteScoped {
		if in.Properties == nil {
			in.Properties = map[string]pschema.PropertySpec{}
		}
		in.Properties["siteId"] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "string"}, Description: e.p.Provider.SiteInput.Function}
	}
	sort.Strings(in.Required)
	// The result is a reference to a type: the serialized form is the one
	// pschema reads back, so build it through that form.
	raw, err := json.Marshal(struct {
		Description string                  `json:"description,omitempty"`
		Inputs      *pschema.ObjectTypeSpec `json:"inputs"`
		Outputs     map[string]string       `json:"outputs"`
	}{e.text(mod, f.Description, "functions", name), in, map[string]string{"$ref": e.ref(mod, f.Returns)}})
	var fs pschema.FunctionSpec
	if err == nil {
		err = json.Unmarshal(raw, &fs)
	}
	if err != nil {
		e.errs = append(e.errs, fmt.Sprintf("%s.%s: %v", mod, name, err))
	}
	return fs
}

// nodeJSON is a YAML node as JSON, mappings in their written key order.
func nodeJSON(n *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	var w func(n *yaml.Node) error
	w = func(n *yaml.Node) error {
		switch n.Kind {
		case yaml.DocumentNode:
			return w(n.Content[0])
		case yaml.MappingNode:
			buf.WriteByte('{')
			for i := 0; i+1 < len(n.Content); i += 2 {
				if i > 0 {
					buf.WriteByte(',')
				}
				k, _ := json.Marshal(n.Content[i].Value)
				buf.Write(k)
				buf.WriteByte(':')
				if err := w(n.Content[i+1]); err != nil {
					return err
				}
			}
			buf.WriteByte('}')
		case yaml.SequenceNode:
			buf.WriteByte('[')
			for i, c := range n.Content {
				if i > 0 {
					buf.WriteByte(',')
				}
				if err := w(c); err != nil {
					return err
				}
			}
			buf.WriteByte(']')
		default:
			var v any
			if err := n.Decode(&v); err != nil {
				return err
			}
			b, err := json.Marshal(v)
			if err != nil {
				return err
			}
			buf.Write(b)
		}
		return nil
	}
	err := w(n)
	return buf.Bytes(), err
}
