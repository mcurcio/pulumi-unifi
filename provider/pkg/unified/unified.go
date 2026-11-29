// Package unified is the one generate path (docs/design/contract-first.md
// §8 step 2): the contract is the only author of the public API.
//
//	contract/ + bindings/ ─▶ contract.Emit     ─▶ schema.json   (the one schema)
//	                     ─▶ contract.Surface  ─▶ surface.json  (the engine's kinds)
//	                     ─▶ contract.Metadata ─▶ metadata.json (the framework's map)
//	pinned spec + model  ─▶ conform.Run (every binding resolves; a failure stops the build)
//	pinned spec          ─▶ the borrowed descriptions, and openapi_generated.yml
//	                        (the framework's runtime doc, until step 5 removes it)
//
// Which backend serves a kind is kept only in surface.json (Kind.API) and
// the bindings, for dispatch and the engine; the schema never says.
package unified

import (
	"errors"
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/conform"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/contract"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/gen"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
)

// ErrNoModel is Generate's error without a model: there is no build without
// the model kinds, whose bindings conformance checks against it.
var ErrNoModel = errors.New("the pinned UniFi OS Server model is required (make fetch)")

// Artifacts are the generated files: every one is gitignored except
// metadata.json, which holds no model-derived name.
type Artifacts struct {
	Schema   []byte // schema.json: the one schema GetSchema serves
	Metadata []byte // metadata.json: the framework's CRUD and name maps
	OpenAPI  []byte // openapi_generated.yml: the framework's fixed spec
	Surface  []byte // surface.json: the engine's kinds and their backend
	// Conformance is the run that gated the build: no failures, and the
	// proposals make propose writes.
	Conformance *conform.Report
}

// Conform checks the contract's bindings against the pinned spec (raw
// bytes) and model, and collects the proposals.
func Conform(p *contract.Package, specBytes []byte, m *kind.Model) (*conform.Report, error) {
	if m == nil {
		return nil, ErrNoModel
	}
	doc, err := gen.ConformanceSpec(specBytes)
	if err != nil {
		return nil, err
	}
	return conform.Run(p, conform.Inputs{Spec: doc, Model: m, Excluded: gen.ExcludedPaths()}), nil
}

// Generate builds the artifacts from the contract, after conformance
// passes against the pinned spec and model.
func Generate(p *contract.Package, specBytes []byte, m *kind.Model) (*Artifacts, error) {
	if m == nil {
		return nil, ErrNoModel
	}
	r, err := Conform(p, specBytes, m)
	if err != nil {
		return nil, err
	}
	if err := r.Err(); err != nil {
		return nil, err
	}
	docs, err := p.ResolveDocs(specBytes)
	if err != nil {
		return nil, err
	}
	a := &Artifacts{Conformance: r}
	if a.Schema, err = p.Emit(docs); err != nil {
		return nil, err
	}
	s, err := p.Surface()
	if err != nil {
		return nil, err
	}
	if a.Surface, err = contract.MarshalSurface(s); err != nil {
		return nil, err
	}
	md, err := p.Metadata()
	if err != nil {
		return nil, err
	}
	if a.Metadata, err = contract.MarshalMetadata(md); err != nil {
		return nil, err
	}
	_, _, fixed, err := gen.Stage(specBytes)
	if err != nil {
		return nil, fmt.Errorf("the framework's runtime doc: %w", err)
	}
	if a.OpenAPI, err = yaml.Marshal(fixed); err != nil {
		return nil, err
	}
	return a, nil
}
