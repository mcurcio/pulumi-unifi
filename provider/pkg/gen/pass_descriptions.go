package gen

import (
	"fmt"

	"github.com/getkin/kin-openapi/openapi3"
)

// descriptionsPass (D-M2.4) backfills a one-line top-level Description on every
// resource and every function. pulschema leaves these empty, so the Pulumi
// Registry page and every IDE hover for all 21 resources + 50 data sources is
// blank or filler (01-H3 / 03-F6).
//
// Derive-by-default, pin-by-exception:
//
//   - Default: the OpenAPI operation summary for the token's primary verb — the
//     create (POST) operation on a resource's collection path, the read (GET)
//     operation on a function's read path. The pinned spec has a summary on every
//     such operation, so the default is always available (asserted: a token with
//     no resolvable summary AND no override is a loud error).
//   - Override: mappings.yaml `descriptions.{resources,functions}` keyed by the
//     final token short name, for the cases where the shared collection summary
//     cannot distinguish a discriminated variant ("Create DNS Policy" describes
//     all 7 DNS variants identically). (The Voucher/AdoptDevice action/batch RPCs
//     are excluded from the resource set upstream by exclude-resources, D-M3.3, so
//     this pass never sees them.)
//
// It also annotates the per-resource siteId input (D-M3.2): a property synthesized
// from the {siteId} path parameter, so it carries no spec description of its own.
// The text comes from mappings.yaml `descriptions.inputs.siteId` and documents
// that a resource-level siteId overrides the provider-global site (and is a
// replacement — siteId is also marked replaceOnChanges, pass_replace_on_changes).
//
// Runs late in the pipeline — after the token-rename and de-page passes — so the
// override keys match the final, consumer-facing token names and every token is
// annotated exactly once on the shipped set.
//
// Deterministic: each token's description is a pure function of its own crudMap
// path + the spec summary (or its override), independent of map iteration order.
// Keys are iterated sorted regardless.
func descriptionsPass(s *GenState) error {
	crudMap := s.Meta.ResourceCRUDMap
	doc := s.Doc

	siteIDDesc, haveSiteIDDesc := inputDescription(siteIDInput)

	for _, tok := range sortedKeys(s.Pkg.Resources) {
		short := tokenShortName(tok)
		desc, override := resourceDescriptionOverride(short)
		if !override {
			// A resource's primary verb is create (POST on its collection path).
			summary := ""
			if m := crudMap[tok]; m != nil && m.C != nil {
				summary = operationSummary(doc, *m.C, "post")
			}
			if summary == "" {
				return fmt.Errorf("descriptions: resource %q has no create-operation summary and no override in mappings.yaml; add a descriptions.resources entry", tok)
			}
			desc = summary
		}
		r := s.Pkg.Resources[tok]
		r.Description = desc
		// Annotate the per-resource siteId input, if this resource carries one and
		// a description is pinned (D-M3.2). Done in-place on the resolved spec so
		// the per-property description ships in schema.json/the SDK.
		if haveSiteIDDesc {
			if ps, ok := r.InputProperties[siteIDInput]; ok {
				ps.Description = siteIDDesc
				r.InputProperties[siteIDInput] = ps
			}
		}
		s.Pkg.Resources[tok] = r
	}

	for _, tok := range sortedKeys(s.Pkg.Functions) {
		short := tokenShortName(tok)
		desc, override := functionDescriptionOverride(short)
		if !override {
			// A function's verb is read (GET on its read path).
			summary := ""
			if m := crudMap[tok]; m != nil && m.R != nil {
				summary = operationSummary(doc, *m.R, "get")
			}
			if summary == "" {
				return fmt.Errorf("descriptions: function %q has no read-operation summary and no override in mappings.yaml; add a descriptions.functions entry", tok)
			}
			desc = summary
		}
		f := s.Pkg.Functions[tok]
		f.Description = desc
		// A function's siteId is optional, like every resource's: the
		// provider's site when it is not given (one site concept, docs/design/
		// public-surface.md §4, I6; the framework falls back to the global
		// {siteId} path parameter, dispatch resolves a given name).
		if f.Inputs != nil {
			if ps, ok := f.Inputs.Properties[siteIDInput]; ok {
				if d, ok := loadMappings().Descriptions.FunctionInputs[siteIDInput]; ok {
					ps.Description = d
				}
				f.Inputs.Properties[siteIDInput] = ps
				var req []string
				for _, r := range f.Inputs.Required {
					if r != siteIDInput {
						req = append(req, r)
					}
				}
				f.Inputs.Required = req
			}
		}
		s.Pkg.Functions[tok] = f
	}

	return nil
}

// operationSummary returns the OpenAPI operation summary for (path, verb), or ""
// if the path/operation/summary is absent. verb is lowercase ("post"/"get").
func operationSummary(doc *openapi3.T, path, verb string) string {
	item := doc.Paths.Find(path)
	if item == nil {
		return ""
	}
	var op *openapi3.Operation
	switch verb {
	case "post":
		op = item.Post
	case "get":
		op = item.Get
	case "put":
		op = item.Put
	case "patch":
		op = item.Patch
	case "delete":
		op = item.Delete
	}
	if op == nil {
		return ""
	}
	return op.Summary
}
