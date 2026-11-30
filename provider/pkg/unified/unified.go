// Package unified is the one generate path (docs/design/contract-first.md
// §8 step 2): the contract is the only author of the public API.
//
//	contract/ + bindings/ ─▶ contract.Emit    ─▶ schema.json  (the one schema)
//	                     ─▶ contract.Surface ─▶ surface.json (the engine's kinds and functions)
//	pinned spec + model  ─▶ conform.Run (every binding resolves; a failure stops the build)
//	pinned spec          ─▶ the borrowed descriptions
//
// Which backend serves a kind is kept only in surface.json (Kind.API) and
// the bindings, for dispatch and the engine; the schema never says.
package unified

import (
	"errors"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/conform"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/contract"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/gen"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
)

// ErrNoModel is Generate's error without a model: there is no build without
// the model kinds, whose bindings conformance checks against it.
var ErrNoModel = errors.New("the pinned UniFi OS Server model is required (make fetch)")

// Artifacts are the generated files the plugin embeds, both gitignored
// (they carry model-derived names).
type Artifacts struct {
	Schema  []byte // schema.json: the one schema GetSchema serves
	Surface []byte // surface.json: the engine's kinds and functions, and their backend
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

// ConformCandidate is Conform against a spec other than the pin (the
// scheduled spec-bump report, contract-first.md §6.1): a spec of another
// version loads, and the version it differs by is one of the report's
// failures. It builds nothing.
func ConformCandidate(p *contract.Package, specBytes []byte, m *kind.Model) (*conform.Report, error) {
	if m == nil {
		return nil, ErrNoModel
	}
	doc, err := gen.LoadSpec(specBytes)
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
	s, err := p.Surface(m)
	if err != nil {
		return nil, err
	}
	if a.Surface, err = contract.MarshalSurface(s); err != nil {
		return nil, err
	}
	return a, nil
}
