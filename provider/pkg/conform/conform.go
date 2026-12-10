// Package conform checks the bindings against the pinned inputs and lists
// what the pinned inputs offer that the contract does not take yet
// (docs/design/contract-first.md §6).
//
// The contract is the only author of the public API; the pinned spec and
// the pinned model feed only this package. Check fails on a binding that
// does not resolve against them (C4: the build stops); Propose lists new
// endpoints, verbs, fields, enum values and variants, and deprecations, for
// a person to accept as contract and binding edits. Neither edits anything.
package conform

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/contract"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
)

// Inputs are the pinned inputs, read exactly as the build reads them.
type Inputs struct {
	// Spec is the pinned OpenAPI spec of the official API, loaded with its
	// references resolved.
	Spec *openapi3.T
	// Model is the kind model extracted from the pinned installer.
	Model *kind.Model
	// Excluded are spec paths deliberately left unbound (actions, ordering
	// mutations, sub-resource lookups): never proposed.
	Excluded []string
}

// The proposal classes (§6).
const (
	ClassEndpoint    = "endpoint"
	ClassVerb        = "verb"
	ClassField       = "field"
	ClassEnumValue   = "enum-value"
	ClassVariant     = "variant"
	ClassDeprecation = "deprecation"
)

// Proposal is one thing the pinned inputs offer that the contract does not
// take, or no longer should.
type Proposal struct {
	Class string `json:"class"`
	// Token is the public token it concerns, when there is one.
	Token  string `json:"token,omitempty"`
	Detail string `json:"detail"`
}

// Report is the outcome of a conformance run.
type Report struct {
	// Failures are bindings that do not resolve: each blocks the build.
	Failures []string `json:"failures"`
	// Proposals are advisory.
	Proposals []Proposal `json:"proposals"`
}

type checker struct {
	p   *contract.Package
	in  Inputs
	r   *Report
	ops map[string]bool // "METHOD path" bound by some binding
	// seen guards the type walk against cycles, by "<type>|<schema ptr>".
	seen map[string]bool
}

// Run checks every binding and collects the proposals.
func Run(p *contract.Package, in Inputs) *Report {
	c := &checker{p: p, in: in, r: &Report{Failures: []string{}, Proposals: []Proposal{}}, ops: map[string]bool{}, seen: map[string]bool{}}
	if in.Spec == nil || in.Spec.Paths == nil {
		c.fail("the pinned spec is required")
		return c.r
	}
	if in.Model == nil {
		c.fail("the pinned model is required")
		return c.r
	}
	c.pins()
	for _, mn := range sortedKeys(p.Bindings) {
		b, m := p.Bindings[mn], p.Modules[mn]
		for _, rn := range sortedKeys(b.Resources) {
			kb, r := b.Resources[rn], m.Resources[rn]
			tok := p.Token(mn, rn)
			switch {
			case kb.ContractTyped():
				// An official collection, served with its contract's
				// fields.
				c.collectionKind(mn, tok, r, kb)
			case kb.API == "official":
				c.officialEngineKind(tok, kb)
			default:
				c.modelKind(tok, r, kb)
			}
		}
		for _, fn := range sortedKeys(b.Functions) {
			fb := b.Functions[fn]
			if fb.Path == "" {
				continue
			}
			op := c.operation(p.Token(mn, fn), "GET", fb.Path)
			if op != nil && strings.HasPrefix(fn, "list") && !IsPage(op) {
				// A list returns its items: the binding reads them from
				// the pages of a collection.
				c.fail("%s: a list reads a collection's pages, but GET %s answers no page of rows", p.Token(mn, fn), fb.Path)
			}
		}
	}
	c.unboundOperations()
	sort.Strings(c.r.Failures)
	sort.SliceStable(c.r.Proposals, func(i, j int) bool {
		a, b := c.r.Proposals[i], c.r.Proposals[j]
		if a.Class != b.Class {
			return a.Class < b.Class
		}
		if a.Token != b.Token {
			return a.Token < b.Token
		}
		return a.Detail < b.Detail
	})
	return c.r
}

// pins: the versions the contract is built for are the pinned inputs'
// (I5): provider.yaml's Network version is the spec's and the model's, and
// its UniFi OS version is the model's.
func (c *checker) pins() {
	v := c.p.Provider.Versions
	if c.in.Spec.Info == nil || c.in.Spec.Info.Version != v.Network {
		got := "none"
		if c.in.Spec.Info != nil {
			got = c.in.Spec.Info.Version
		}
		c.fail("provider.yaml: versions.network %s is not the pinned spec's version %s", v.Network, got)
	}
	if s := c.in.Model.Source; s.NetworkVersion != v.Network || s.UOSVersion != v.UOS {
		c.fail("provider.yaml: versions %s/%s are not the pinned model's (Network %s, UniFi OS %s)", v.Network, v.UOS, s.NetworkVersion, s.UOSVersion)
	}
}

func (c *checker) fail(f string, a ...any) { c.r.Failures = append(c.r.Failures, fmt.Sprintf(f, a...)) }

func (c *checker) propose(class, tok, f string, a ...any) {
	c.r.Proposals = append(c.r.Proposals, Proposal{Class: class, Token: tok, Detail: fmt.Sprintf(f, a...)})
}

// operation checks that the spec serves METHOD path and records it bound.
func (c *checker) operation(tok, method, path string) *openapi3.Operation {
	c.ops[method+" "+path] = true
	pi := c.in.Spec.Paths.Value(path)
	if pi == nil {
		c.fail("%s: the spec has no path %s", tok, path)
		return nil
	}
	op := pi.GetOperation(method)
	if op == nil {
		c.fail("%s: the spec does not serve %s %s", tok, method, path)
		return nil
	}
	if op.Deprecated {
		c.propose(ClassDeprecation, tok, "%s %s is deprecated", method, path)
	}
	return op
}

// An official collection's verbs and the method each one is.
var verbMethods = map[string]string{contract.VerbCreate: "POST", contract.VerbRead: "GET",
	contract.VerbUpdate: "PUT", contract.VerbPatch: "PATCH", contract.VerbDelete: "DELETE"}

// collectionKind: an official collection's every verb is served, the variant is in the body's
// mapping, every input resolves to a wire field of a compatible type, the
// body's required fields are covered, and the contract's enums are subsets
// of the wire's.
//
// A collection read here and written through its write: binding
// (docs/design/device-take-over.md §2) is read on its collection and its
// item: every input resolves to a field of the item's answer, and the
// write: binding resolves against the model as a model kind does.
func (c *checker) collectionKind(mod, tok string, r *contract.Resource, kb *contract.KindBinding) {
	var body *openapi3.SchemaRef
	if kb.Write != nil {
		if op := c.operation(tok, "GET", kb.Collection); op != nil && !IsPage(op) {
			c.fail("%s: GET %s answers no page of rows to find the object in", tok, kb.Collection)
		}
		body = responseBody(c.operation(tok, "GET", kb.ItemPath))
		c.modelKind(tok+" (write)", r, &kb.Write.KindBinding)
	}
	for _, v := range kb.Verbs {
		path := kb.ItemPath
		if v == contract.VerbCreate {
			path = kb.Collection
		}
		op := c.operation(tok, verbMethods[v], path)
		if op != nil && (v == contract.VerbCreate || (v == contract.VerbUpdate && body == nil)) {
			body = requestBody(op)
		}
		if op != nil && v == contract.VerbDelete && kb.ContractTyped() {
			c.deleteQuery(tok, op, kb.DeleteQuery)
		}
	}
	if len(kb.DeleteQuery) > 0 && !slices.Contains(kb.Verbs, contract.VerbDelete) {
		c.fail("%s: a delete query without the delete verb", tok)
	}
	if body == nil || body.Value == nil {
		c.fail("%s: no request body to bind its inputs to", tok)
		return
	}
	s := body.Value
	if kb.Variant != nil {
		vs, offered := c.variantOf(s, kb.Variant.Value)
		for _, o := range offered {
			if !c.variantBound(kb, o) {
				c.propose(ClassVariant, tok, "the body of %s offers the variant %s=%s, which no resource binds", kb.Collection, kb.Variant.Field, o)
			}
		}
		if vs == nil {
			c.fail("%s: the variant %s=%s is not in the body's mapping", tok, kb.Variant.Field, kb.Variant.Value)
			return
		}
		s = vs
	}
	props, required := flatten(s)
	inputs := map[string]bool{}
	for _, fn := range r.Fields.Names() {
		f := r.Fields.Get(fn)
		w := c.p.WireName(fn)
		inputs[w] = true // an output-only field is known: the contract chose not to take it
		if f.OutputOnly {
			continue
		}
		ws := props[w]
		if ws == nil || ws.Value == nil {
			c.fail("%s.%s: the wire body has no field %q", tok, fn, w)
			continue
		}
		c.compatible(tok+"."+fn, mod, f, ws.Value)
		if f.Set && !ws.Value.UniqueItems {
			c.fail("%s.%s: an order-free set, but the wire list %q is not uniqueItems", tok, fn, w)
		}
		if kb.ContractTyped() && ws.Value.UniqueItems && !f.Set {
			// A top-level uniqueItems list was compared as a set before the
			// engine; the engine compares order-free what the contract says is.
			c.fail("%s.%s: the wire list %q is uniqueItems, which the contract does not declare a set", tok, fn, w)
		}
	}
	if kb.Write != nil {
		return // a read's answer: what it requires or offers is output, not a body to write
	}
	for _, w := range sortedKeys(required) {
		fn := c.publicOf(r, w)
		f := r.Fields.Get(fn)
		if f == nil || f.OutputOnly || !(f.Required || f.Const != nil || f.Default != nil) {
			c.fail("%s: the wire requires %q, which is not a required input, a constant or a default", tok, w)
		}
	}
	for _, w := range sortedKeys(props) {
		if !inputs[w] {
			c.propose(ClassField, tok, "the wire body has a field %q the contract does not take", w)
		}
		if props[w].Value != nil && props[w].Value.Deprecated && inputs[w] {
			c.propose(ClassDeprecation, tok, "the wire field %q is deprecated", w)
		}
	}
}

// deleteQuery: the query an engine-served official collection's DELETE
// carries names parameters of the wire's delete, each at a value its schema
// admits; a required one is always named, and one with a default is
// proposed when the binding leaves it out.
func (c *checker) deleteQuery(tok string, op *openapi3.Operation, q map[string]string) {
	params := map[string]*openapi3.Parameter{}
	for _, pr := range op.Parameters {
		if pr == nil || pr.Value == nil || pr.Value.In != openapi3.ParameterInQuery {
			continue
		}
		params[pr.Value.Name] = pr.Value
		if _, named := q[pr.Value.Name]; named {
			continue
		}
		switch {
		case pr.Value.Required:
			c.fail("%s: the wire's delete requires the query parameter %q, which the binding's deleteQuery does not name", tok, pr.Value.Name)
		case pr.Value.Schema != nil && pr.Value.Schema.Value != nil && pr.Value.Schema.Value.Default != nil:
			c.propose(ClassField, tok, "the wire's delete takes the query parameter %q (default %v), which the binding's deleteQuery does not name", pr.Value.Name, pr.Value.Schema.Value.Default)
		}
	}
	for _, name := range sortedKeys(q) {
		pr := params[name]
		if pr == nil {
			c.fail("%s: the delete query parameter %q is not a parameter of the wire's delete", tok, name)
			continue
		}
		if pr.Schema == nil || pr.Schema.Value == nil {
			continue
		}
		s, v := pr.Schema.Value, q[name]
		ok := true
		switch {
		case s.Type.Is(openapi3.TypeBoolean):
			ok = v == "true" || v == "false"
		case s.Type.Is(openapi3.TypeInteger):
			_, err := strconv.Atoi(v)
			ok = err == nil
		}
		if len(s.Enum) > 0 {
			ok = false
			for _, e := range s.Enum {
				ok = ok || fmt.Sprint(e) == v
			}
		}
		if !ok {
			c.fail("%s: the delete query %s=%s is not a value the wire's parameter admits", tok, name, v)
		}
	}
}

// variantBound says whether some resource binds the variant value on the
// same collection.
func (c *checker) variantBound(kb *contract.KindBinding, value string) bool {
	for _, b := range c.p.Bindings {
		for _, o := range b.Resources {
			if o.Collection == kb.Collection && o.Variant != nil && o.Variant.Value == value {
				return true
			}
		}
	}
	return false
}

// publicOf is the public name of a resource's wire field.
func (c *checker) publicOf(r *contract.Resource, wire string) string {
	for _, fn := range r.Fields.Names() {
		if c.p.WireName(fn) == wire {
			return fn
		}
	}
	return wire
}

// compatible checks a contract field's type against a wire schema, walking
// into named object types (their fields must exist on the wire) and checking
// that a contract enum's values are offered by the wire.
func (c *checker) compatible(where, mod string, f *contract.Field, ws *openapi3.Schema) {
	switch {
	case len(f.OneOf) > 0:
		if len(ws.OneOf)+len(ws.AnyOf) == 0 && !isObject(ws) {
			c.fail("%s: a union, the wire is %s", where, typeName(ws))
		}
	case f.Type == "list":
		if !ws.Type.Is("array") {
			c.fail("%s: a list, the wire is %s", where, typeName(ws))
			return
		}
		if f.Items != nil && ws.Items != nil && ws.Items.Value != nil {
			c.compatible(where+"[]", mod, f.Items, ws.Items.Value)
		}
	case contract.IsPrimitive(f.Type):
		if !primitiveFits(f.Type, ws) {
			c.fail("%s: %s, the wire is %s", where, f.Type, typeName(ws))
		}
	default:
		tm, t := c.p.TypeOf(mod, f.Type)
		if t == nil {
			c.fail("%s: type %q does not resolve", where, f.Type)
			return
		}
		if t.Enum != "" {
			c.enum(where, f.Type, t, ws)
			return
		}
		if !isObject(ws) && len(ws.OneOf)+len(ws.AnyOf) == 0 {
			c.fail("%s: object %s, the wire is %s", where, f.Type, typeName(ws))
			return
		}
		key := fmt.Sprintf("%s:%s|%p", tm, f.Type, ws)
		if c.seen[key] {
			return
		}
		c.seen[key] = true
		if len(ws.OneOf)+len(ws.AnyOf) > 0 {
			return // a wire union holding a contract object: its members vary
		}
		props := c.familyProps(ws)
		for _, fn := range t.Fields.Names() {
			sf := t.Fields.Get(fn)
			w := c.p.WireName(fn)
			sp := props[w]
			if sp == nil || sp.Value == nil {
				if len(props) > 0 {
					c.fail("%s.%s: the wire object has no field %q", where, fn, w)
				}
				continue
			}
			c.compatible(where+"."+fn, tm, sf, sp.Value)
		}
	}
}

// enum checks a contract enum against the wire: every contract value is a
// wire value (else the wire dropped it: a failure); a wire value the
// contract lacks is a proposal.
func (c *checker) enum(where, name string, t *contract.Type, ws *openapi3.Schema) {
	if ws.Type.Is("array") && ws.Items != nil && ws.Items.Value != nil {
		ws = ws.Items.Value
	}
	wire := map[string]bool{}
	for _, v := range ws.Enum {
		wire[fmt.Sprint(v)] = true
	}
	if len(wire) == 0 {
		return // an open wire string: any contract value fits
	}
	have := map[string]bool{}
	for _, v := range t.Values {
		s := fmt.Sprint(v.Value)
		have[s] = true
		if !wire[s] {
			c.fail("%s: enum %s value %s is not a wire value", where, name, s)
		}
	}
	for _, v := range sortedKeys(wire) {
		if !have[v] {
			c.propose(ClassEnumValue, "", "%s: the wire offers %s value %s", where, name, v)
		}
	}
}

// officialEngineKind: an engine kind of the official API (the ACL rule
// ordering): its item path answers GET and PUT, and each bound field is a
// wire field of the PUT body.
func (c *checker) officialEngineKind(tok string, kb *contract.KindBinding) {
	c.operation(tok, "GET", kb.ItemPath)
	op := c.operation(tok, "PUT", kb.ItemPath)
	if op == nil {
		return
	}
	body := requestBody(op)
	if body == nil || body.Value == nil {
		c.fail("%s: PUT %s has no request body", tok, kb.ItemPath)
		return
	}
	props, _ := flatten(body.Value)
	for _, fn := range sortedKeys(kb.Fields) {
		w := wireOf(kb.Fields[fn], fn)
		if props[w] == nil {
			c.fail("%s.%s: the wire body has no field %q", tok, fn, w)
		}
	}
}

func wireOf(bf *contract.BindField, prop string) string {
	if bf.Wire != "" {
		return bf.Wire
	}
	return prop
}

// modelKind: a v2 or classic engine kind resolves against the model: the
// kind and its paths exist, every bound field is a model field of the same
// wire type, its enum is a subset of the model's, and the model's required
// fields are covered.
func (c *checker) modelKind(tok string, r *contract.Resource, kb *contract.KindBinding) {
	var mk *kind.Kind
	for _, k := range c.in.Model.Kinds {
		if k.API == kb.API && k.Name == kb.Kind {
			mk = k
		}
	}
	if mk == nil {
		c.fail("%s: the model has no %s kind %q", tok, kb.API, kb.Kind)
		return
	}
	if mk.Collection != "" && kb.Collection != "" && mk.Collection != kb.Collection {
		c.fail("%s: the collection is %s, the model's is %s", tok, kb.Collection, mk.Collection)
	}
	if mk.ItemPath != "" && kb.ItemPath != "" && mk.ItemPath != kb.ItemPath {
		c.fail("%s: the item path is %s, the model's is %s", tok, kb.ItemPath, mk.ItemPath)
	}
	if kb.IDField != "" && mk.IDField != "" && kb.IDField != mk.IDField {
		c.fail("%s: the id field is %s, the model's is %s", tok, kb.IDField, mk.IDField)
	}
	fields := mk.Fields
	if kb.Variant != nil && mk.Polymorph != nil {
		vf, ok := mk.Polymorph.Variants[kb.Variant.Value]
		if !ok {
			c.fail("%s: the variant %s=%s is not the model's", tok, kb.Variant.Field, kb.Variant.Value)
			return
		}
		fields = merge(mk.Fields, vf)
	}
	bound := map[string]bool{}
	for _, fn := range sortedKeys(kb.Fields) {
		bf := kb.Fields[fn]
		w := wireOf(bf, fn)
		bound[w] = true
		c.modelField(tok+"."+fn, bf, fields[w], w)
	}
	for _, w := range sortedKeys(fields) {
		mf := fields[w]
		if bound[w] || w == mk.IDField || w == kb.IDField {
			continue
		}
		if mf.Required && !c.createDefault(kb, w) {
			c.fail("%s: the model requires %q, which is not bound, hidden or a create default", tok, w)
		}
		c.propose(ClassField, tok, "the model has a field %q the contract does not take", w)
	}
	for _, fn := range sortedKeys(kb.Fields) {
		bf := kb.Fields[fn]
		mf := fields[wireOf(bf, fn)]
		if mf == nil || !mf.Required || bf.Hidden || bf.Default != nil || c.createDefault(kb, wireOf(bf, fn)) || bf.ReadOnly {
			continue
		}
		if f := r.Fields.Get(fn); f == nil || !f.Required {
			c.fail("%s.%s: the model requires it; it is not a required input, a default or a create default", tok, fn)
		}
	}
}

func (c *checker) createDefault(kb *contract.KindBinding, wire string) bool {
	_, ok := kb.CreateDefaults[wire]
	return ok
}

// modelField compares one bound field with the model's, recursively.
func (c *checker) modelField(where string, bf *contract.BindField, mf *kind.Field, wire string) {
	if mf == nil {
		c.fail("%s: the model has no field %q", where, wire)
		return
	}
	if bf.Type != mf.Type && !(bf.Type == "any") {
		c.fail("%s: the wire type is %s, the model's is %s", where, bf.Type, mf.Type)
	}
	if len(bf.Enum) > 0 {
		model := map[string]bool{}
		for _, v := range mf.Enum {
			model[v] = true
		}
		have := map[string]bool{}
		for _, v := range bf.Enum {
			have[v] = true
			if len(model) > 0 && !model[v] {
				c.fail("%s: enum value %s is not the model's", where, v)
			}
		}
		for _, v := range mf.Enum {
			if !have[v] {
				c.propose(ClassEnumValue, "", "%s: the model offers value %s", where, v)
			}
		}
	}
	if bf.Items != nil && mf.Items != nil {
		c.modelField(where+"[]", bf.Items, mf.Items, wire)
	}
	if len(bf.Fields) > 0 {
		sub := mf.Fields
		if mf.Polymorph != nil {
			sub = map[string]*kind.Field{}
			for k, v := range mf.Fields {
				sub[k] = v
			}
			for _, vf := range mf.Polymorph.Variants {
				for k, v := range vf {
					sub[k] = v
				}
			}
		}
		for _, fn := range sortedKeys(bf.Fields) {
			sb := bf.Fields[fn]
			c.modelField(where+"."+fn, sb, sub[wireOf(sb, fn)], wireOf(sb, fn))
		}
	}
}

func merge(a, b map[string]*kind.Field) map[string]*kind.Field {
	out := map[string]*kind.Field{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// unboundOperations proposes every spec operation no binding uses.
func (c *checker) unboundOperations() {
	excluded := map[string]bool{}
	for _, p := range c.in.Excluded {
		excluded[p] = true
	}
	for _, path := range c.in.Spec.Paths.InMatchingOrder() {
		if excluded[path] {
			continue
		}
		ops := c.in.Spec.Paths.Value(path).Operations()
		any := false
		for m := range ops {
			any = any || c.ops[m+" "+path]
		}
		for _, m := range sortedKeys(ops) {
			if c.ops[m+" "+path] {
				continue
			}
			if any {
				c.propose(ClassVerb, "", "the spec serves %s %s, which no binding uses", m, path)
			} else {
				c.propose(ClassEndpoint, "", "the spec serves %s %s, which no binding uses", m, path)
			}
		}
	}
}

// IsPage says whether a read answers a page of a collection: its 200 answer
// is an object whose data is a list (the envelope the official binding pages
// through: offset, limit, count, totalCount, data).
func IsPage(op *openapi3.Operation) bool {
	if op == nil || op.Responses == nil {
		return false
	}
	r := op.Responses.Status(200)
	if r == nil || r.Value == nil {
		return false
	}
	mt := r.Value.Content.Get("application/json")
	if mt == nil || mt.Schema == nil || mt.Schema.Value == nil {
		return false
	}
	props, _ := flatten(mt.Schema.Value)
	data := props["data"]
	return data != nil && data.Value != nil && data.Value.Type.Is("array")
}

// PagedReads are the paths of the spec's collection reads, the paths not
// excluded whose GET answers a page of rows, sorted: each is what a list
// function reads.
func PagedReads(spec *openapi3.T, excluded []string) []string {
	skip := map[string]bool{}
	for _, p := range excluded {
		skip[p] = true
	}
	var out []string
	for _, path := range spec.Paths.InMatchingOrder() {
		if pi := spec.Paths.Value(path); !skip[path] && pi != nil && IsPage(pi.Get) {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

// requestBody is an operation's JSON request body schema.
func requestBody(op *openapi3.Operation) *openapi3.SchemaRef {
	if op.RequestBody == nil || op.RequestBody.Value == nil {
		return nil
	}
	for _, ct := range []string{"application/json", "*/*"} {
		if mt := op.RequestBody.Value.Content.Get(ct); mt != nil && mt.Schema != nil {
			return mt.Schema
		}
	}
	for _, ct := range sortedKeys(op.RequestBody.Value.Content) {
		if mt := op.RequestBody.Value.Content[ct]; mt.Schema != nil {
			return mt.Schema
		}
	}
	return nil
}

// responseBody is the schema of a read's 200 answer, or nil.
func responseBody(op *openapi3.Operation) *openapi3.SchemaRef {
	if op == nil || op.Responses == nil {
		return nil
	}
	if r := op.Responses.Status(200); r != nil && r.Value != nil {
		if mt := r.Value.Content.Get("application/json"); mt != nil {
			return mt.Schema
		}
	}
	return nil
}

// variantOf picks a discriminated body's variant: by the mapping, else by
// a member whose discriminator allows the value. It also lists every value
// the body offers.
func (c *checker) variantOf(s *openapi3.Schema, value string) (*openapi3.Schema, []string) {
	d := s.Discriminator
	if d == nil {
		return nil, nil
	}
	var offered []string
	for v := range d.Mapping {
		offered = append(offered, v)
	}
	sort.Strings(offered)
	if mr, ok := d.Mapping[value]; ok {
		if mr.Value != nil {
			return mr.Value, offered
		}
		if name, ok := strings.CutPrefix(mr.Ref, "#/components/schemas/"); ok && c.in.Spec.Components != nil {
			if sr := c.in.Spec.Components.Schemas[name]; sr != nil && sr.Value != nil {
				return sr.Value, offered
			}
		}
		for _, o := range s.OneOf {
			if o.Ref == mr.Ref && o.Value != nil {
				return o.Value, offered
			}
		}
	}
	for _, o := range s.OneOf {
		if o.Value == nil {
			continue
		}
		props, _ := flatten(o.Value)
		if dp := props[d.PropertyName]; dp != nil && dp.Value != nil {
			for _, e := range dp.Value.Enum {
				if fmt.Sprint(e) == value {
					return o.Value, offered
				}
			}
		}
	}
	return nil, offered
}

// familyProps is an object schema's properties, and, for a discriminated
// base, every variant's: a contract type may be one member of the family.
func (c *checker) familyProps(s *openapi3.Schema) map[string]*openapi3.SchemaRef {
	props, _ := flatten(s)
	if s.Discriminator == nil {
		return props
	}
	for _, v := range sortedKeys(s.Discriminator.Mapping) {
		vs, _ := c.variantOf(s, v)
		if vs == nil {
			continue
		}
		vp, _ := flatten(vs)
		for k, p := range vp {
			if props[k] == nil {
				props[k] = p
			}
		}
	}
	return props
}

// flatten is an object schema's properties and required set, through allOf.
func flatten(s *openapi3.Schema) (map[string]*openapi3.SchemaRef, map[string]bool) {
	props, req := map[string]*openapi3.SchemaRef{}, map[string]bool{}
	var walk func(s *openapi3.Schema, depth int)
	walk = func(s *openapi3.Schema, depth int) {
		if s == nil || depth > 16 {
			return
		}
		for _, a := range s.AllOf {
			walk(a.Value, depth+1)
		}
		for k, v := range s.Properties {
			props[k] = v
		}
		for _, r := range s.Required {
			req[r] = true
		}
	}
	walk(s, 0)
	return props, req
}

func isObject(s *openapi3.Schema) bool {
	return s.Type.Is("object") || len(s.AllOf) > 0 || len(s.Properties) > 0 || s.Type.IsEmpty()
}

func primitiveFits(t string, s *openapi3.Schema) bool {
	switch t {
	case "any":
		return true
	case "number":
		return s.Type.Is("number") || s.Type.Is("integer")
	case "integer":
		return s.Type.Is("integer")
	case "boolean":
		return s.Type.Is("boolean")
	case "string":
		return s.Type.Is("string")
	}
	return false
}

func typeName(s *openapi3.Schema) string {
	if s.Type == nil || s.Type.IsEmpty() {
		return "untyped"
	}
	return strings.Join(s.Type.Slice(), "|")
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
