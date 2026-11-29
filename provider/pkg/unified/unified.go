// Package unified is the one generate path (docs/design/public-surface.md §7):
// the pinned spec and the pinned UniFi OS Server model, both codegen inputs,
// become ONE schema, one CRUD map, one fixed OpenAPI doc and one engine surface.
//
//	spec ─▶ gen.PulumiSchema (the spec stage, legacy names)
//	model ─▶ privategen.Generate (the model kinds merged into the stage)
//	        ─▶ gen.ApplyPublicSurface (every kind named unifi:<module>:<Name>)
//
// Which backend serves a kind is kept only in surface.json (Kind.API), for
// dispatch and the engine; the schema never says.
package unified

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
	"gopkg.in/yaml.v3"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/gen"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/private"
	privategen "github.com/mcurcio/pulumi-unifi/provider/pkg/private/gen"
)

// ErrNoModel is Generate's error without a model: there is no build without
// the model kinds.
var ErrNoModel = errors.New("the pinned UniFi OS Server model is required (make fetch)")

// Artifacts are the generated files: every one is gitignored except
// metadata.json, which holds no model-derived name.
type Artifacts struct {
	Schema   []byte // schema.json: the one schema GetSchema serves
	Metadata []byte // metadata.json: the framework's CRUD map
	OpenAPI  []byte // openapi_generated.yml: the framework's fixed spec
	Surface  []byte // surface.json: the engine's kinds and their backend
	Renames  *gen.PublicRenames
	// NotServed lists the model kinds built and checked but not served, by
	// public token ("unifi:acl:Ipv6Rule: NOT SERVED (servedFrom unset)").
	NotServed []string
}

// Generate builds the artifacts from the raw spec bytes, the model and the
// overrides (kinds.yaml).
func Generate(specBytes []byte, m *kind.Model, o *private.Overrides) (*Artifacts, error) {
	if m == nil {
		return nil, ErrNoModel
	}
	stage, meta, fixed, err := gen.Stage(specBytes)
	if err != nil {
		return nil, err
	}
	stageBytes, err := gen.MarshalSchemaJSON(stage)
	if err != nil {
		return nil, err
	}
	merged, err := privategen.Generate(m, o, stageBytes)
	if err != nil {
		return nil, err
	}
	var pkg pschema.PackageSpec
	if err := json.Unmarshal(merged.Schema, &pkg); err != nil {
		return nil, fmt.Errorf("parsing the merged stage: %w", err)
	}
	known := map[string]bool{}
	for _, e := range o.Expose {
		known[privategen.StageToken(e.Token)] = true
	}
	renames, err := gen.ApplyPublicSurface(&gen.GenState{Pkg: &pkg, Meta: &meta, Doc: &fixed}, func(t string) bool { return known[t] })
	if err != nil {
		return nil, err
	}
	surface, err := renameSurface(merged.Surface, renames.Resources)
	if err != nil {
		return nil, err
	}
	if err := addGetters(&pkg, surface); err != nil {
		return nil, err
	}
	if err := addSupportedOn(&pkg, surface.Source.NetworkVersion); err != nil {
		return nil, err
	}
	surf, err := privategen.MarshalSurface(surface)
	if err != nil {
		return nil, err
	}
	a := &Artifacts{Surface: surf, Renames: renames}
	for _, n := range merged.NotServed {
		tok, ok := gen.PublicName(n.Stage)
		if !ok {
			return nil, fmt.Errorf("%s is not served and has no publicSurface.names entry", n.Stage)
		}
		a.NotServed = append(a.NotServed, tok+": NOT SERVED ("+n.Why+")")
	}
	if a.Schema, err = gen.MarshalSchemaJSON(pkg); err != nil {
		return nil, err
	}
	if a.Metadata, err = gen.MarshalMetadataJSON(meta); err != nil {
		return nil, err
	}
	if a.OpenAPI, err = yaml.Marshal(fixed); err != nil {
		return nil, err
	}
	return a, nil
}

// addGetters gives every engine-served kind its getter (docs/design/
// public-surface.md §6.3): the function and its result type in the schema,
// from the kind's data, and the function's token in the kind, which dispatch
// routes to the engine.
func addGetters(pkg *pschema.PackageSpec, s *engine.Surface) error {
	var gs []gen.EngineGetter
	for _, k := range s.Kinds {
		g := gen.EngineGetter{Resource: k.Token, KeyedBySite: k.KeyedBySite}
		for _, w := range k.NaturalKey {
			f := engine.FieldAt(k, strings.Split(w, "."))
			if f == nil || strings.Contains(w, ".") {
				return fmt.Errorf("surface.json: %s: natural key %q is not a top-level field", k.Token, w)
			}
			g.NaturalKey = append(g.NaturalKey, f.Property)
		}
		gs = append(gs, g)
	}
	fns, err := gen.AddEngineGetters(pkg, gs)
	if err != nil {
		return err
	}
	for _, k := range s.Kinds {
		k.Getter = fns[k.Token]
	}
	return nil
}

// supportedOn is the version sentence every resource's description ends
// with (docs/design/public-surface.md §5.2).
func supportedOn(version string) string { return "Supported on UniFi Network " + version + "." }

// addSupportedOn ends every resource's description, whichever API serves it,
// with the Network version this release is built and tested for: the pin,
// which the spec and the model share (TestPrivateModelPinnedAndCanonical). The kinds the version
// guard checks fail on another version; the others warn (dispatch).
func addSupportedOn(pkg *pschema.PackageSpec, version string) error {
	if version == "" {
		return errors.New("surface.json names no Network version (the model's source)")
	}
	for _, tok := range sortedKeys(pkg.Resources) {
		r := pkg.Resources[tok]
		r.Description = strings.TrimRight(r.Description, "\n") + "\n\n" + supportedOn(version)
		pkg.Resources[tok] = r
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

// renameSurface gives every engine kind its public token.
func renameSurface(b []byte, renames map[string]string) (*engine.Surface, error) {
	s, err := engine.ParseSurface(b)
	if err != nil {
		return nil, err
	}
	pub := func(t string) (string, error) {
		if nt, ok := renames[t]; ok {
			return nt, nil
		}
		return "", fmt.Errorf("surface.json: kind %s has no public token", t)
	}
	for _, k := range s.Kinds {
		if k.Token, err = pub(k.Token); err != nil {
			return nil, err
		}
		for i, t := range k.OfficialTokens {
			if nt, ok := renames[t]; ok {
				k.OfficialTokens[i] = nt
			}
		}
	}
	return s, nil
}
