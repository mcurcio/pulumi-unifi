package gen

import (
	"fmt"
	"sort"
	"strings"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

// EngineGetter is one engine-served resource, as the getter rule needs it:
// its public token and how its getter's id names an object. It is the Kind
// data of surface.json (the caller reads it; this package does not know the
// engine's types).
type EngineGetter struct {
	// Resource is the resource's public token (unifi:<module>:<Name>).
	Resource string
	// NaturalKey lists the public property names of the kind's natural key
	// (rule 3): an id may name the object by them instead of its id.
	NaturalKey []string
	// KeyedBySite marks a singleton named by its site: the id is the site's
	// name or id.
	KeyedBySite bool
}

// AddEngineGetters is R5 for the engine-served resources (docs/design/
// public-surface.md §2.4, §6.3): every one gets the getter a framework
// resource has, get<Name>, keyed by `id` (required) plus the common optional
// `siteId`, returning <Name>Result: the resource's outputs, with their types
// and secret marks, and its `id`. The names are the ones the getter-result
// and getter-id lint rules hold every getter to. It runs on the public
// schema, after ApplyPublicSurface; it returns each resource token's getter
// token (for surface.json, which dispatch routes the getter by).
//
// Deterministic: a pure function of the schema and the getters, over sorted
// keys. A getter or result token that already exists, or a resource that is
// not in the schema, is a build error.
func AddEngineGetters(pkg *pschema.PackageSpec, getters []EngineGetter) (map[string]string, error) {
	gs := append([]EngineGetter(nil), getters...)
	sort.Slice(gs, func(i, j int) bool { return gs[i].Resource < gs[j].Resource })
	siteDesc := loadMappings().Descriptions.FunctionInputs[siteIDInput]
	if siteDesc == "" {
		return nil, fmt.Errorf("engine getters: mappings.yaml descriptions.functionInputs has no %s", siteIDInput)
	}
	out := map[string]string{}
	for _, g := range gs {
		r, ok := pkg.Resources[g.Resource]
		if !ok {
			return nil, fmt.Errorf("engine getters: %s is not a resource of the schema", g.Resource)
		}
		parts := strings.Split(g.Resource, ":")
		if len(parts) != 3 || parts[0] != packageName {
			return nil, fmt.Errorf("engine getters: %s is not a public token", g.Resource)
		}
		module, name := parts[1], parts[2]
		fn := GetterToken(g.Resource)
		result := packageName + ":" + module + ":" + name + "Result"
		if _, clash := pkg.Functions[fn]; clash {
			return nil, fmt.Errorf("engine getters: %s already exists", fn)
		}
		if _, clash := pkg.Types[result]; clash {
			return nil, fmt.Errorf("engine getters: the result type %s of %s already exists", result, fn)
		}
		if _, clash := r.Properties["id"]; clash {
			return nil, fmt.Errorf("engine getters: %s has an output named id", g.Resource)
		}
		words := humanize(name)
		props := map[string]pschema.PropertySpec{"id": {TypeSpec: pschema.TypeSpec{Type: "string"},
			Description: getterIDOutput(words, g.KeyedBySite)}}
		for p, ps := range r.Properties {
			props[p] = ps
		}
		required := append([]string{"id"}, r.Required...)
		sort.Strings(required)
		if pkg.Types == nil {
			pkg.Types = map[string]pschema.ComplexTypeSpec{}
		}
		pkg.Types[result] = pschema.ComplexTypeSpec{ObjectTypeSpec: pschema.ObjectTypeSpec{
			Type: "object", Properties: props, Required: required}}

		desc := functionDescription(fn, true)
		if g.KeyedBySite {
			desc = "Reads a site's " + inDomain(fn, words) + "."
		}
		if pkg.Functions == nil {
			pkg.Functions = map[string]pschema.FunctionSpec{}
		}
		pkg.Functions[fn] = pschema.FunctionSpec{
			Description: desc,
			Inputs: &pschema.ObjectTypeSpec{Type: "object", Required: []string{"id"}, Properties: map[string]pschema.PropertySpec{
				"id":        {TypeSpec: pschema.TypeSpec{Type: "string"}, Description: getterIDInput(words, g)},
				siteIDInput: {TypeSpec: pschema.TypeSpec{Type: "string"}, Description: getterSiteInput(siteDesc, g.KeyedBySite)},
			}},
			ReturnType: &pschema.ReturnTypeSpec{TypeSpec: &pschema.TypeSpec{Ref: "#/types/" + result}},
		}
		out[g.Resource] = fn
	}
	return out, nil
}

// GetterToken is R5's getter token for a resource token: unifi:<module>:
// get<Name>.
func GetterToken(resource string) string {
	i := strings.LastIndex(resource, ":")
	return resource[:i+1] + "get" + resource[i+1:]
}

// getterIDInput describes a getter's id: what import takes (docs/design/
// public-surface.md §3.4): the id or the natural key; a singleton's site.
func getterIDInput(words string, g EngineGetter) string {
	switch {
	case g.KeyedBySite:
		return "The site (its name or id) whose " + words + " to read."
	case len(g.NaturalKey) == 1:
		return "The id or " + humanize(pascalWord(g.NaturalKey[0])) + " of the " + words + " to read."
	case len(g.NaturalKey) > 1:
		var parts []string
		for _, p := range g.NaturalKey {
			parts = append(parts, p+"=<value>")
		}
		return "The id of the " + words + " to read, or its natural key (" + strings.Join(parts, ";") + ")."
	}
	return "The id of the " + words + " to read."
}

// getterSiteInput describes a getter's siteId: for a singleton keyed by its
// site, id already names the site, so siteId may only repeat it.
func getterSiteInput(common string, keyedBySite bool) string {
	if keyedBySite {
		return "Optional, as for every function: id names the site; a siteId must name the same site."
	}
	return common
}

// getterIDOutput describes a getter result's id.
func getterIDOutput(words string, keyedBySite bool) string {
	if keyedBySite {
		return "The id of the site."
	}
	return "The id of the " + words + "."
}
