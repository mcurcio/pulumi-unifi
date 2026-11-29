package provider

import (
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
)

// A request body schema is the one statement of what a framework kind's
// inputs can hold: the create body for a fresh read (import), the update body
// for an update. The framework reads it for three things (which inputs a read
// keeps, which changes update in place, what a PUT sends) and, for a
// oneOf+discriminator body, looks only at the shared base: every
// variant-only field (DnsARecord's ipv4Address, AclRuleIpv4's protocolFilter,
// ...) counts as unknown. Every official resource is such a body. body.go
// resolves the variant once, for the hooks in diff.go, read.go and update.go.

// bodyFields returns the properties (API names, with their schemas) the body
// schema s accepts for the object whose discriminator value disc returns: s's
// own, its allOf members', and the named variant's (with its allOf). disc is
// asked for the discriminator's API property name; a body without a
// discriminator, or a variant it does not name, yields s's own fields.
func bodyFields(doc *openapi3.T, s *openapi3.Schema, disc func(apiProp string) (string, bool)) map[string]*openapi3.Schema {
	out := map[string]*openapi3.Schema{}
	var add func(s *openapi3.Schema, depth int)
	add = func(s *openapi3.Schema, depth int) {
		if s == nil || depth > 8 {
			return
		}
		for name, ref := range s.Properties {
			if ref != nil && ref.Value != nil && !ref.Value.ReadOnly {
				out[name] = ref.Value
			}
		}
		for _, m := range s.AllOf {
			if m != nil {
				add(m.Value, depth+1)
			}
		}
	}
	add(s, 0)
	if v := variantSchema(doc, s, disc); v != nil {
		add(v, 0)
	}
	return out
}

// variantSchema is the variant of a discriminated schema s that disc names,
// or nil.
func variantSchema(doc *openapi3.T, s *openapi3.Schema, disc func(apiProp string) (string, bool)) *openapi3.Schema {
	d := s.Discriminator
	if d == nil || d.PropertyName == "" || len(d.Mapping) == 0 || disc == nil {
		return nil
	}
	val, ok := disc(d.PropertyName)
	if !ok {
		return nil
	}
	ref, ok := d.Mapping[val]
	if !ok {
		return nil
	}
	// The mapping names a component; a body that also lists the variants
	// under oneOf carries the same schema there.
	if ref.Value != nil {
		return ref.Value
	}
	for _, m := range s.OneOf {
		if m != nil && m.Ref == ref.Ref && m.Value != nil {
			return m.Value
		}
	}
	if doc != nil && doc.Components != nil {
		if sr := doc.Components.Schemas[strings.TrimPrefix(ref.Ref, "#/components/schemas/")]; sr != nil {
			return sr.Value
		}
	}
	return nil
}

// names translates between the API's property names and the SDK's (the
// framework's name maps; a name in neither map is the same in both).
type names struct{ toSDK, toAPI map[string]string }

func (n names) sdk(api string) string {
	if s, ok := n.toSDK[api]; ok {
		return s
	}
	return api
}

func (n names) api(sdk string) string {
	if a, ok := n.toAPI[sdk]; ok {
		return a
	}
	return sdk
}

// sdkDisc reads a discriminator value from properties in n's naming.
func (n names) sdkDisc(pm resource.PropertyMap) func(string) (string, bool) {
	return func(api string) (string, bool) {
		v, ok := pm[resource.PropertyKey(n.sdk(api))]
		if ok && v.IsSecret() {
			v = v.SecretValue().Element
		}
		if !ok || !v.IsString() {
			return "", false
		}
		return v.StringValue(), true
	}
}

// fields is bodyFields keyed in n's naming, for the properties pm (in the
// same naming).
func (n names) fields(doc *openapi3.T, s *openapi3.Schema, pm resource.PropertyMap) map[resource.PropertyKey]*openapi3.Schema {
	out := map[resource.PropertyKey]*openapi3.Schema{}
	for api, fs := range bodyFields(doc, s, n.sdkDisc(pm)) {
		out[resource.PropertyKey(n.sdk(api))] = fs
	}
	return out
}

func (p *unifiProvider) names() names {
	return names{toSDK: p.metadata.APIToSDKNameMap, toAPI: p.metadata.SDKToAPINameMap}
}

// wire is the identity naming: the API's own names (a request or response
// body).
var wire = names{}

// project keeps of v (in n's naming) only what the body schema s accepts, at
// every level: an object keeps the fields its schema (variant included)
// declares, an array projects its items. A schema that declares no fields
// (free-form) keeps v whole. Secrets stay secret.
func (n names) project(doc *openapi3.T, s *openapi3.Schema, v resource.PropertyValue) resource.PropertyValue {
	switch {
	case s == nil:
		return v
	case v.IsSecret():
		return resource.MakeSecret(n.project(doc, s, v.SecretValue().Element))
	case v.IsArray():
		if s.Items == nil || s.Items.Value == nil {
			return v
		}
		out := make([]resource.PropertyValue, 0, len(v.ArrayValue()))
		for _, e := range v.ArrayValue() {
			out = append(out, n.project(doc, s.Items.Value, e))
		}
		return resource.NewArrayProperty(out)
	case v.IsObject():
		fields := n.fields(doc, s, v.ObjectValue())
		if len(fields) == 0 {
			return v
		}
		out := resource.PropertyMap{}
		for k, e := range v.ObjectValue() {
			if fs, ok := fields[k]; ok {
				out[k] = n.project(doc, fs, e)
			}
		}
		return resource.NewObjectProperty(out)
	}
	return v
}
