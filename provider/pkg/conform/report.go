package conform

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Err is the report's failures as one error, nil when every binding
// resolves.
func (r *Report) Err() error {
	if len(r.Failures) == 0 {
		return nil
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "conformance: %d binding(s) do not resolve against the pinned inputs:", len(r.Failures))
	for _, f := range r.Failures {
		b.WriteString("\n  " + f)
	}
	return fmt.Errorf("%s", b.String())
}

// JSON is the machine-readable twin of the proposals report
// (build/conform/proposals.json).
func (r *Report) JSON() ([]byte, error) {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// The order and the headings of the report's sections.
var sections = []struct{ class, heading, hint string }{
	{ClassEndpoint, "New endpoints", "a path no binding uses: a new kind or function"},
	{ClassVerb, "New verbs", "a verb on a bound path that no binding uses: a kind could gain it"},
	{ClassField, "New fields", "a wire field the contract does not take"},
	{ClassEnumValue, "New enum values", "a wire value the contract's enum lacks"},
	{ClassVariant, "New variants", "a variant of a bound family that no resource binds"},
	{ClassDeprecation, "Deprecations", "a bound operation or field the pinned input marks deprecated"},
}

// Markdown is the proposals report (build/conform/proposals.md). A person
// accepts a proposal by editing contract/ and bindings/; the report never
// edits them.
func (r *Report) Markdown() []byte {
	var b bytes.Buffer
	b.WriteString("# Conformance proposals\n\n")
	b.WriteString("What the pinned spec and model offer that the contract does not take yet (docs/design/contract-first.md §6).\n")
	b.WriteString("Accept one by editing `contract/` and `bindings/`; `make contract-delta` classifies the edit.\n\n")
	if len(r.Failures) > 0 {
		fmt.Fprintf(&b, "## Failures (%d): the build stops\n\n", len(r.Failures))
		for _, f := range r.Failures {
			b.WriteString("- " + f + "\n")
		}
		b.WriteString("\n")
	}
	byClass := map[string][]Proposal{}
	for _, p := range r.Proposals {
		byClass[p.Class] = append(byClass[p.Class], p)
	}
	for _, s := range sections {
		ps := byClass[s.class]
		fmt.Fprintf(&b, "## %s (%d)\n\n_%s._\n\n", s.heading, len(ps), s.hint)
		for _, p := range ps {
			if p.Token != "" {
				fmt.Fprintf(&b, "- `%s`: %s\n", p.Token, p.Detail)
			} else {
				fmt.Fprintf(&b, "- %s\n", p.Detail)
			}
		}
		if len(ps) > 0 {
			b.WriteString("\n")
		}
	}
	return b.Bytes()
}
