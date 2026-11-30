// Package gen turns the vendored UniFi OpenAPI spec into a Pulumi package
// schema + CRUD metadata via pulschema. Resource grouping/CRUD mapping is
// auto-derived by pulschema from the REST path shape and verbs; the editorial
// surface is the provider config and the data-driven mapping layer
// (mappings.yaml — exclusions, token renames; loaded by mappings.go).
//
// schema.go is orchestration only: it assembles the static package identity
// (packagespec.go), runs pulschema, and applies the post-process passes
// (genstate.go / pass_*.go). The static PackageSpec literal and the config block
// live in packagespec.go; all editorial api→pulumi mappings (exclusions, token
// naming) live in mappings.yaml (data, not code — see MAPPING-LAYER.md).
package gen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/getkin/kin-openapi/openapi3"
	"gopkg.in/yaml.v3"

	pythongen "github.com/pulumi/pulumi/pkg/v3/codegen/python"
	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"

	"github.com/pulumi/pulumi/sdk/v3/go/common/util/contract"

	openapigen "github.com/cloudy-sky-software/pulschema/pkg"
	"github.com/cloudy-sky-software/pulumi-provider-framework/openapi"
)

// PulumiSchema generates the Pulumi package schema, CRUD metadata, and the
// pulschema-updated OpenAPI doc for the given (already fixed) spec.
func PulumiSchema(openAPIDoc openapi3.T) (pschema.PackageSpec, openapigen.ProviderMetadata, openapi3.T) {
	pkg := packageSpec()

	csharpNamespaces := map[string]string{
		packageName: "Unifi",
		"":          "Provider",
	}

	openAPICtx := &openapigen.OpenAPIContext{
		Doc:           openAPIDoc,
		Pkg:           &pkg,
		ExcludedPaths: mappingExcludedPaths(),
	}

	providerMetadata, updatedOpenAPIDoc, err := openAPICtx.GatherResourcesFromAPI(csharpNamespaces)
	if err != nil {
		contract.Failf("generating resources from OpenAPI spec: %v", err)
	}

	// Run the ordered post-process passes over the shared GenState. pulschema's
	// output needs deterministic repair/polish (e.g. discriminated-variant CRUD
	// coalescing); each pass mutates the same Pkg/Meta/Doc in place. The order is
	// significant — see runPasses.
	state := &GenState{Pkg: &pkg, Meta: providerMetadata, Doc: &updatedOpenAPIDoc}
	runPasses(state)

	pkg.Language["python"] = rawMessage(pythongen.PackageInfo{
		PackageName: "pulumi_unifi",
		// The runtime of the CLI that generates the SDK (Makefile
		// PULUMI_VERSION): it reduces a variant union to the member a value's
		// discriminator selects, which the generated union types rely on.
		Requires: map[string]string{
			"pulumi": ">=3.278.0,<4.0.0",
		},
		PyProject: struct {
			Enabled bool `json:"enabled,omitempty"`
		}{Enabled: true},
	})

	metadata := openapigen.ProviderMetadata{
		ResourceCRUDMap:  providerMetadata.ResourceCRUDMap,
		AutoNameMap:      providerMetadata.AutoNameMap,
		SDKToAPINameMap:  providerMetadata.SDKToAPINameMap,
		APIToSDKNameMap:  providerMetadata.APIToSDKNameMap,
		PathParamNameMap: providerMetadata.PathParamNameMap,
	}
	return pkg, metadata, updatedOpenAPIDoc
}

func rawMessage(v interface{}) pschema.RawMessage {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(v)
	contract.Assert(err == nil)
	return out.Bytes()
}

// passes is the ordered list of post-pulschema transforms, run in sequence over
// a shared GenState. Order is significant: structural/CRUD repair runs first, so
// later naming/pruning/annotation passes (added by Track D) see a coalesced,
// fully-bound resource set. Each pass is named for logging + deterministic
// ordering and is independently testable. Document the rationale for any new
// pass's position when appending here.
var passes = []pass{
	// Structural/CRUD repair first, so later naming passes see a coalesced,
	// fully-bound resource set.
	{name: "coalesce-discriminated-crud", fn: coalesceDiscriminatedCRUDPass},
	// Complete the variant-family unions (openapi_variant_unions.go): the
	// mapping from the spec, each member's discriminator a const or a closed
	// enum, and each variant's own required fields. Touches types only.
	{name: "variant-unions", fn: variantUnionsPass},
	// Inject the discriminator const while tokens still carry their pulschema
	// names (ToPascalCase(discriminatorValue)) — discriminatorInjectPass inverts
	// that naming to recover each variant's value, so it must run BEFORE the token
	// rename re-prefixes the tokens. It reads the spec discriminator mapping, not
	// the token, but matches on the token short name, so order matters.
	{name: "discriminator-inject", fn: discriminatorInjectPass},
	// Restore the variant-level required inputs pulschema drops from an allOf
	// variant (AclRuleMac.networkIdFilter, probe a2). Reads the discriminator the
	// same way, so it runs while the token short names still invert pulschema's
	// naming (before token-rename), and after discriminator-inject so the pinned
	// discriminator is never lifted back into requiredInputs.
	{name: "variant-required", fn: variantRequiredPass},
	// Name the wire fields spelled with no letter (mappings.yaml
	// publicSurface.propertyNames) in lockstep with the name map, so every
	// schema built from the stage binds (Pulumi refuses such a name).
	{name: "property-names", fn: applyPropertyNames},
	// Naming polish: entity-prefix the context-free variant tokens and normalize
	// function names. Runs after the discriminator value is recovered.
	{name: "token-rename", fn: tokenRenamePass},
	// Former tokens of renamed resources become type aliases (state migrates in
	// place). Runs right after the rename, so keys and the live-token checks see
	// the final names.
	{name: "aliases", fn: aliasesPass},
	// Drop the action/batch RPC resources (Voucher/AdoptDevice) listed in
	// mappings.yaml's excludeResources, in lockstep with their crudMap/autoNameMap
	// entries — while preserving the data sources their shared endpoints serve
	// (D-M3.3). Runs after token-rename so it matches the final token names, and
	// before the annotation passes (descriptions / replace-on-changes) so they
	// never process the doomed resources.
	{name: "exclude-resources", fn: excludeResourcesPass},
	// De-page the auto-aggregated list data sources: rename get<Entity>Page →
	// list<Entities> and drop the now-meaningless limit/offset paging knobs. Runs
	// after token-rename (which deliberately leaves *Page tokens alone) so the
	// list tokens are settled before descriptions annotates them.
	{name: "depage", fn: depagePass},
	// Inputs that have no effect and are owned elsewhere become output-only
	// (the ACL rule index). Keyed by final token names.
	{name: "output-only", fn: outputOnlyPass},
	// Engine-served singletons (AclRuleOrdering) are built from their excluded
	// path's PUT body. Runs before enum-cleanup (it adds an enum type) and before
	// the annotation passes, so its siteId is described and marked replace like
	// every resource's.
	{name: "singletons", fn: singletonsPass},
	// Type cleanup: dedup structurally-identical enums to one canonical type
	// (rewriting refs in lockstep) and prune unreferenced empty types. Operates on
	// the final Types graph, so it runs after the structural/naming passes that may
	// add or rename type refs (depage trims page types; nothing after this adds
	// enums). Touches Pkg.Types + type refs only — orthogonal to descriptions
	// (top-level Description) and mark-secret-fields (property Secret).
	{name: "enum-cleanup", fn: enumCleanupPass},
	// Annotation: synthesize a top-level Description for every resource + function.
	// Runs after the renames so override keys match the final token names; keys off
	// the spec operation summary (or a mappings.yaml override), so it is robust to
	// later token changes.
	{name: "descriptions", fn: descriptionsPass},
	{name: "mark-secret-fields", fn: markSecretFieldsPass},
	// Annotation: mark immutable/identity inputs replaceOnChanges (spec-readOnly ∪
	// discriminator const ∪ mappings.yaml immutableFields pins, incl. siteId — its
	// per-resource site-scope override recreates the resource, D-M3.2). Runs last —
	// after naming/types are final and the discriminator const is pinned — because it
	// only annotates the shipped resource set (no token/type edits). Touches
	// PropertySpec.ReplaceOnChanges only — orthogonal to descriptions (Description)
	// and mark-secret-fields (Secret).
	{name: "replace-on-changes", fn: replaceOnChangesPass},
}

// runPasses applies every registered pass to state in order. A pass returning an
// error is a codegen-time defect (the spec or an upstream assumption changed), so
// it aborts the build loudly via contract.Failf — the correct idiom for the
// build-time codegen path.
func runPasses(state *GenState) {
	for _, p := range passes {
		if err := p.fn(state); err != nil {
			contract.Failf("gen pass %q: %v", p.name, err)
		}
	}
}

// sortedKeys returns a map's string keys in sorted order, for deterministic
// iteration (matching the sort.Strings idiom used elsewhere in this package).
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Stage runs the spec half of the one generate path (docs/design/public-
// surface.md §7): sanitize, assert the pinned version, fix, then pulschema and
// the stage passes. The result carries the stage (legacy) names; the model
// public API is the contract's (provider/pkg/unified); only the framework's
// runtime doc is taken from here.
func Stage(specBytes []byte) (pschema.PackageSpec, openapigen.ProviderMetadata, openapi3.T, error) {
	sanitized, err := SanitizeSpecBytes(specBytes)
	if err != nil {
		return pschema.PackageSpec{}, openapigen.ProviderMetadata{}, openapi3.T{}, fmt.Errorf("sanitizing the OpenAPI spec: %w", err)
	}
	doc := openapi.GetOpenAPISpec(sanitized)
	// fetch.sh verifies the sha256; info.version is the in-band tell that a
	// mis-edited pin did not resolve to another (self-consistent) spec.
	if doc.Info == nil || doc.Info.Version != PinnedSpecVersion {
		got := "<no info.version>"
		if doc.Info != nil {
			got = doc.Info.Version
		}
		return pschema.PackageSpec{}, openapigen.ProviderMetadata{}, openapi3.T{},
			fmt.Errorf("spec info.version %q does not match the pinned version %q (wrong spec fetched? bump openapi/pin.env)", got, PinnedSpecVersion)
	}
	if err := FixOpenAPIDoc(doc); err != nil {
		return pschema.PackageSpec{}, openapigen.ProviderMetadata{}, openapi3.T{}, fmt.Errorf("fixing the OpenAPI doc: %w", err)
	}
	pkg, meta, fixed := PulumiSchema(*doc)
	return pkg, meta, fixed, nil
}

// ConformanceSpec is the pinned spec as conformance reads it (LoadSpec),
// refused unless it is the pinned version.
func ConformanceSpec(specBytes []byte) (*openapi3.T, error) {
	doc, err := LoadSpec(specBytes)
	if err != nil {
		return nil, err
	}
	if doc.Info == nil || doc.Info.Version != PinnedSpecVersion {
		return nil, fmt.Errorf("spec info.version does not match the pinned version %q (bump openapi/pin.env)", PinnedSpecVersion)
	}
	return doc, nil
}

// LoadSpec is a spec as conformance reads it: sanitized (so it loads) and
// with its references resolved, but neither fixed nor rewritten, since
// conformance checks the bindings against the wire itself (docs/design/
// contract-first.md §6). Any version: the spec-bump report reads a spec
// other than the pin (§6.1).
func LoadSpec(specBytes []byte) (*openapi3.T, error) {
	sanitized, err := SanitizeSpecBytes(specBytes)
	if err != nil {
		return nil, fmt.Errorf("sanitizing the OpenAPI spec: %w", err)
	}
	doc, err := openapi3.NewLoader().LoadFromData(sanitized)
	if err != nil {
		return nil, fmt.Errorf("loading the OpenAPI spec: %w", err)
	}
	return doc, nil
}

// MockSpec is the pinned spec as the Prism mock (make test-mock) serves it:
// sanitized (so Prism loads it) and with its server at the path the
// controller serves the official API under (/proxy/network/integration).
func MockSpec(specBytes []byte) ([]byte, error) {
	doc, err := ConformanceSpec(specBytes)
	if err != nil {
		return nil, err
	}
	if err := rewriteServerURL(doc); err != nil {
		return nil, err
	}
	b, err := doc.MarshalJSON()
	if err != nil {
		return nil, err
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return yaml.Marshal(v)
}

// ExcludedPaths are the spec paths deliberately left unbound (mappings.yaml
// excludedPaths): conformance never proposes them.
func ExcludedPaths() []string { return append([]string(nil), mappingExcludedPaths()...) }
