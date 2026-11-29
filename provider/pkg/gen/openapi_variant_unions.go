package gen

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// Variant families (docs/design/contract-first.md §5.2). The spec models a
// polymorphic object as a family: a base component carrying a
// discriminator whose mapping names the variants, each variant `allOf` the
// base plus its own fields. pulschema splits such a schema into one resource
// per variant when it is a whole request body, but wherever else the base is
// used (a nested property, a list item, a read result) it reads the base
// alone, so every variant field is lost. unionFamilyRefs repairs the spec
// before pulschema: every use of a family base that is not a request or
// response root becomes the family itself, a oneOf of its variants with the
// base's discriminator, which pulschema turns into a Pulumi union over the
// variant types (it generates each variant type, so a family pulschema never
// visited before gets its types). variantUnionsPass then gives each variant
// its discriminator (a const, or a closed enum for a variant several values
// share) so the members are told apart on the wire, and repairs the mapping.
//
// A read whose result is a family root is split into one getter per variant
// by pulschema already (wifi broadcasts, networks, DNS records, ACL rules),
// except where its operationId says "list" and pulschema takes it for a list
// (the matching list's getTrafficMatchingList): splitSharedGetters marks that
// read as the get-one it is, so it is split like the others. A Pulumi
// function result must be an object to be typed in an SDK, so a getter
// shared by the variants (one function returning the union) cannot be typed.
//
// Deterministic: components, properties and paths are visited in sorted
// order; the doc is the only input.

// familyBases returns the family bases of the doc by component ref
// ("#/components/schemas/<key>"): every component with a discriminator
// mapping and no oneOf of its own.
func familyBases(doc *openapi3.T) map[string]*openapi3.Schema {
	out := map[string]*openapi3.Schema{}
	if doc.Components == nil {
		return out
	}
	for key, sr := range doc.Components.Schemas {
		v := sr.Value
		if v == nil || v.Discriminator == nil || v.Discriminator.PropertyName == "" || len(v.Discriminator.Mapping) == 0 || len(v.OneOf) > 0 {
			continue
		}
		out[componentRef(key)] = v
	}
	return out
}

func componentRef(key string) string { return "#/components/schemas/" + key }

// familyUnion is the family of base as a schema: a oneOf of its variants
// (each once, in ref order) with the base's discriminator and description.
func familyUnion(doc *openapi3.T, base *openapi3.Schema) (*openapi3.SchemaRef, error) {
	d := base.Discriminator
	refs := map[string]bool{}
	mapping := map[string]openapi3.MappingRef{}
	for val, m := range d.Mapping {
		key := strings.TrimPrefix(m.Ref, "#/components/schemas/")
		if doc.Components.Schemas[key] == nil {
			return nil, fmt.Errorf("discriminator %q value %q maps to %q, which is not a component", d.PropertyName, val, m.Ref)
		}
		refs[m.Ref] = true
		mapping[val] = openapi3.MappingRef{Ref: m.Ref}
	}
	if len(refs) == 1 {
		// A family of one variant is that variant (a Pulumi union needs two
		// members); variantUnionsPass still fixes its discriminator.
		r := sortedKeys(refs)[0]
		return &openapi3.SchemaRef{Ref: r, Value: doc.Components.Schemas[strings.TrimPrefix(r, "#/components/schemas/")].Value}, nil
	}
	var oneOf openapi3.SchemaRefs
	for _, r := range sortedKeys(refs) {
		oneOf = append(oneOf, &openapi3.SchemaRef{Ref: r, Value: doc.Components.Schemas[strings.TrimPrefix(r, "#/components/schemas/")].Value})
	}
	return &openapi3.SchemaRef{Value: &openapi3.Schema{
		Description:   base.Description,
		OneOf:         oneOf,
		Discriminator: &openapi3.Discriminator{PropertyName: d.PropertyName, Mapping: mapping},
	}}, nil
}

// unionFamilyRefs replaces every non-root use of a family base (a property,
// an array's items, at any depth, in components and inline bodies) by the
// family union. It returns how many uses it replaced. An allOf member is
// never replaced (it is how a variant extends its base), and neither is a
// request or response root.
func unionFamilyRefs(doc *openapi3.T) (int, error) {
	bases := familyBases(doc)
	if len(bases) == 0 {
		return 0, nil
	}
	n := 0
	var err error
	seen := map[*openapi3.Schema]bool{}
	var walk func(s *openapi3.Schema)
	fix := func(r *openapi3.SchemaRef) *openapi3.SchemaRef {
		if r == nil {
			return r
		}
		if base, ok := bases[r.Ref]; ok {
			u, e := familyUnion(doc, base)
			if e != nil && err == nil {
				err = fmt.Errorf("family %s: %w", r.Ref, e)
			}
			if u != nil {
				n++
				return u
			}
			return r
		}
		if r.Ref == "" {
			walk(r.Value)
		}
		return r
	}
	walk = func(s *openapi3.Schema) {
		if s == nil || seen[s] {
			return
		}
		seen[s] = true
		for _, name := range sortedKeys(s.Properties) {
			s.Properties[name] = fix(s.Properties[name])
		}
		if s.Items != nil {
			s.Items = fix(s.Items)
		}
		for _, members := range []openapi3.SchemaRefs{s.AllOf, s.OneOf, s.AnyOf} {
			for _, m := range members {
				if m != nil && m.Ref == "" {
					walk(m.Value)
				}
			}
		}
		if ap := s.AdditionalProperties.Schema; ap != nil {
			s.AdditionalProperties.Schema = fix(ap)
		}
	}
	for _, key := range sortedKeys(doc.Components.Schemas) {
		if sr := doc.Components.Schemas[key]; sr != nil {
			walk(sr.Value)
		}
	}
	// Inline request and response bodies (a $ref root is a component,
	// walked above; the root itself is never replaced).
	for _, path := range doc.Paths.InMatchingOrder() {
		item := doc.Paths.Find(path)
		for _, op := range []*openapi3.Operation{item.Get, item.Post, item.Put, item.Patch, item.Delete} {
			if op == nil {
				continue
			}
			var roots []*openapi3.SchemaRef
			if op.RequestBody != nil && op.RequestBody.Value != nil {
				for _, mt := range op.RequestBody.Value.Content {
					roots = append(roots, mt.Schema)
				}
			}
			if op.Responses != nil {
				for _, code := range sortedKeys(op.Responses.Map()) {
					if r := op.Responses.Value(code); r != nil && r.Value != nil {
						for _, mt := range r.Value.Content {
							roots = append(roots, mt.Schema)
						}
					}
				}
			}
			for _, r := range roots {
				if r != nil && r.Ref == "" {
					walk(r.Value)
				}
			}
		}
	}
	return n, err
}

// listWord is pulschema's test for a list read: an operationId containing
// "list" (openapi.go genResourcesFromAPI).
const listWord = "list"

// splitSharedGetters marks a get-one read of a family root whose operationId
// contains "list" (pulschema would take it for a list and emit one shared
// function over the base) by removing the word from its operationId, so
// pulschema splits it into one getter per variant like every other family
// root read. The operationId is not public: a variant getter is named by
// its variant's title, then by mappings.yaml publicSurface.names. Returns
// the paths it marked.
func splitSharedGetters(doc *openapi3.T) []string {
	bases := familyBases(doc)
	var out []string
	for _, path := range doc.Paths.InMatchingOrder() {
		item := doc.Paths.Find(path)
		op := item.Get
		if op == nil || !strings.Contains(strings.ToLower(op.OperationID), listWord) {
			continue
		}
		r := op.Responses.Value(fmt.Sprint(http.StatusOK))
		if r == nil || r.Value == nil {
			continue
		}
		for _, mt := range r.Value.Content {
			if mt.Schema == nil || bases[mt.Schema.Ref] == nil {
				continue
			}
			i := strings.Index(strings.ToLower(op.OperationID), listWord)
			op.OperationID = op.OperationID[:i] + op.OperationID[i+len(listWord):]
			out = append(out, path)
			break
		}
	}
	sort.Strings(out)
	return out
}
