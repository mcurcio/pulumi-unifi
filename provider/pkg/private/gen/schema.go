package gen

import (
	"fmt"
	"sort"
	"strings"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	officialgen "github.com/mcurcio/pulumi-unifi/provider/pkg/gen"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/private"
)

// describeResource is the domain-terms description of a model kind, by its
// stage name (mappings.yaml descriptions.resources). Tests of synthetic kinds
// replace it.
var describeResource = officialgen.ResourceDescription

// resource builds the Pulumi resource spec of one kind.
func (g *generator) resource(e private.Expose, k *engine.Kind) (pschema.ResourceSpec, error) {
	keys := make([]string, 0, len(k.NaturalKey))
	for _, p := range k.NaturalKey {
		keys = append(keys, "`"+propPath(k, p)+"`")
	}
	// The description is in domain terms (mappings.yaml descriptions.resources,
	// keyed by the stage name); gen adds the shared paragraphs
	// (docs/design/public-surface.md §6.6). Nothing names the backend.
	what, ok := describeResource(e.Token)
	if !ok {
		return pschema.ResourceSpec{}, fmt.Errorf("%s: no descriptions.resources entry for %s in mappings.yaml (every resource is described in domain terms)", e.Ref, e.Token)
	}
	desc := what + "\n\nImport it by its id or by its natural key (" + strings.Join(keys, ", ") + "). " +
		"A managed property removed from the program is reset to its default on the next update."
	switch {
	case k.IsSingleton():
		desc = what + " There is one per site: creating it adopts the site's existing settings and sets the declared " +
			"properties; destroying it leaves them as they are.\n\nIts id is the site's id; import it by the site's name or id. " +
			"A managed property removed from the program is reset to its default on the next update."
	case k.Variant != nil:
		desc += fmt.Sprintf("\n\nOnly objects with `%s` = `%s` belong to this resource; the other values are separate resources.",
			k.Variant.Field, k.Variant.Value)
	}
	if v := g.m.Source.NetworkVersion; v != "" {
		desc += "\n\nSupported on UniFi Network " + v + "."
	}
	res := pschema.ResourceSpec{
		ObjectTypeSpec:  pschema.ObjectTypeSpec{Type: "object", Description: desc, Properties: map[string]pschema.PropertySpec{}},
		InputProperties: map[string]pschema.PropertySpec{},
	}
	for _, w := range sortedKeys(k.Fields) {
		f := k.Fields[w]
		if f.Hidden {
			continue // controller-internal: never a property
		}
		ps, err := g.prop(e.Token, f, f.Property)
		if err != nil {
			return res, err
		}
		res.Properties[f.Property] = ps
		if f.ReadOnly || f.OutputOnly {
			continue
		}
		in := ps
		if f.CreateOnly {
			in.ReplaceOnChanges = true
		}
		res.InputProperties[f.Property] = in
		if f.Required {
			res.RequiredInputs = append(res.RequiredInputs, f.Property)
		}
	}
	// The resource's site, like every resource's (one site concept,
	// docs/design/public-surface.md §4, I6): optional, the provider's site by
	// default, resolved by the one site resolver; a change is a replacement.
	site := pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "string"}, ReplaceOnChanges: true}
	if d, ok := officialgen.InputDescription(engine.PropSiteID); ok {
		site.Description = d
	}
	res.InputProperties[engine.PropSiteID] = site
	sort.Strings(res.RequiredInputs)
	return res, nil
}

func propPath(k *engine.Kind, wirePath string) string {
	fs := k.Fields
	var out []string
	for _, s := range strings.Split(wirePath, ".") {
		f := fs[s]
		if f == nil {
			return wirePath
		}
		out = append(out, f.Property)
		fs = f.Fields
	}
	return strings.Join(out, ".")
}

// prop builds one property spec (path is its property path); object fields
// become named types unifi:network:<Token><PathPascal>.
func (g *generator) prop(tok string, f *engine.Field, path string) (pschema.PropertySpec, error) {
	ts, err := g.typeSpec(tok, f, path)
	if err != nil {
		return pschema.PropertySpec{}, err
	}
	d := describe(f)
	if what, ok := officialgen.PropertyDescription(tok, f.Property); ok {
		d = strings.TrimSpace(what + " " + d)
	}
	ps := pschema.PropertySpec{TypeSpec: ts, Description: d, Secret: f.Secret}
	return ps, nil
}

func (g *generator) typeSpec(tok string, f *engine.Field, path string) (pschema.TypeSpec, error) {
	switch f.Type {
	case kind.TypeEnum:
		if len(f.Enum) == 0 {
			return pschema.TypeSpec{Type: "string"}, nil
		}
		// A closed value set is an enum type (docs/design/public-surface.md
		// §6.2), named like an object type and placed by its user.
		name := StageToken(tok + typeSuffix(path))
		if _, done := g.types[name]; done {
			return pschema.TypeSpec{}, fmt.Errorf("type %s is generated twice (rename a field)", name)
		}
		et := pschema.ComplexTypeSpec{ObjectTypeSpec: pschema.ObjectTypeSpec{Type: "string"}}
		for _, v := range f.Enum {
			et.Enum = append(et.Enum, pschema.EnumValueSpec{Value: v})
		}
		g.types[name] = et
		return pschema.TypeSpec{Ref: "#/types/" + name}, nil
	case kind.TypeString, kind.TypeUUID, kind.TypeDate, kind.TypeDateTime:
		return pschema.TypeSpec{Type: "string"}, nil
	case kind.TypeInt:
		return pschema.TypeSpec{Type: "integer"}, nil
	case kind.TypeNumber:
		return pschema.TypeSpec{Type: "number"}, nil
	case kind.TypeBool:
		return pschema.TypeSpec{Type: "boolean"}, nil
	case kind.TypeArray:
		it := f.Items
		if it == nil {
			it = &engine.Field{Type: kind.TypeAny}
		}
		its, err := g.typeSpec(tok, it, path)
		if err != nil {
			return pschema.TypeSpec{}, err
		}
		return pschema.TypeSpec{Type: "array", Items: &its}, nil
	case kind.TypeMap:
		vf := f.Values
		if vf == nil {
			vf = &engine.Field{Type: kind.TypeAny}
		}
		vs, err := g.typeSpec(tok, vf, path)
		if err != nil {
			return pschema.TypeSpec{}, err
		}
		return pschema.TypeSpec{Type: "object", AdditionalProperties: &vs}, nil
	case kind.TypeObject:
		name := StageToken(tok + typeSuffix(path))
		if _, done := g.types[name]; done {
			return pschema.TypeSpec{}, fmt.Errorf("type %s is generated twice (rename a field)", name)
		}
		ot := pschema.ObjectTypeSpec{Type: "object", Properties: map[string]pschema.PropertySpec{}}
		for _, w := range sortedKeys(f.Fields) {
			sub := f.Fields[w]
			if sub.Hidden {
				continue
			}
			ps, err := g.prop(tok, sub, path+"."+sub.Property)
			if err != nil {
				return pschema.TypeSpec{}, err
			}
			ot.Properties[sub.Property] = ps
			if sub.Required {
				ot.Required = append(ot.Required, sub.Property)
			}
		}
		sort.Strings(ot.Required)
		g.types[name] = pschema.ComplexTypeSpec{ObjectTypeSpec: ot}
		return pschema.TypeSpec{Ref: "#/types/" + name}, nil
	default: // any
		return pschema.TypeSpec{Ref: "pulumi.json#/Any"}, nil
	}
}

// typeSuffix is the Pascal form of a property path ("source.ports" ->
// SourcePorts): a type is named for the properties that reach it, so a
// renamed field's type follows its public name.
func typeSuffix(path string) string {
	var b strings.Builder
	for _, s := range strings.Split(path, ".") {
		b.WriteString(pascal(s))
	}
	return b.String()
}

func describe(f *engine.Field) string {
	// A closed value set is typed (an enum type), so it is not restated here.
	var parts []string
	switch f.Type {
	case kind.TypeDate:
		parts = append(parts, "A date (YYYY-MM-DD).")
	case kind.TypeDateTime:
		parts = append(parts, "A date and time.")
	}
	if len(f.Default) > 0 {
		parts = append(parts, fmt.Sprintf("Removing it resets it to `%s`.", string(f.Default)))
	} else if f.Nullable {
		parts = append(parts, "Removing it clears it.")
	}
	if f.ReadOnly || f.OutputOnly {
		parts = append(parts, "Set by the controller.")
	}
	if f.CreateOnly {
		parts = append(parts, "Changing it replaces the object.")
	}
	return strings.Join(parts, " ")
}
