// Package gen reads the pinned OpenAPI spec (docs/design/contract-first.md
// §6): it sanitizes the low-quality capture so it loads (spec_sanitize.go),
// hands conformance the spec as the wire describes it (ConformanceSpec,
// LoadSpec), lists the paths the contract deliberately leaves unbound
// (ExcludedPaths), and writes the Prism mock's doc (MockSpec). The contract
// (provider/pkg/contract) is the only author of the public API; nothing
// here emits a schema.
package gen

import (
	"encoding/json"
	"fmt"

	"github.com/getkin/kin-openapi/openapi3"
	"gopkg.in/yaml.v3"
)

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
