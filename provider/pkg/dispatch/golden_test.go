package dispatch

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
)

// The wire transcripts the engine sends, frozen (docs/design/contract-first.md
// §8 step 5). They were recorded while the framework that served the
// official kinds before the engine still ran as the reference, and each one
// was equal to the framework's then (but for the engine's own deviations,
// contract-first.md §14-§16). With the framework removed, they are the
// reference: a change to what the engine sends or answers is a diff here, a
// reviewer sees it, and UPDATE_GOLDEN=1 go test ./pkg/dispatch/ rebases it.
//
// They hold our own test values and the official kinds' tokens, paths and
// field names (the bindings' facts) only: no model kind, no spec text.
const goldenDir = "testdata/transcripts"

// checkGolden compares got (one entry per token) with the golden file name,
// or writes it under UPDATE_GOLDEN=1.
func checkGolden(t *testing.T, name string, got map[string]any) {
	t.Helper()
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	path := filepath.Join(goldenDir, name)
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(goldenDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (review, then UPDATE_GOLDEN=1 go test ./pkg/dispatch/)", err)
	}
	if bytes.Equal(want, b) {
		return
	}
	var w map[string]any
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	for _, tok := range keysOf(got) {
		gb, _ := json.Marshal(got[tok])
		wb, _ := json.Marshal(w[tok])
		if !bytes.Equal(gb, wb) {
			t.Errorf("%s: %s differs from the frozen transcript:\n got  %s\n want %s", path, tok, gb, wb)
		}
	}
	for _, tok := range keysOf(w) {
		if _, ok := got[tok]; !ok {
			t.Errorf("%s: %s is frozen but no longer run", path, tok)
		}
	}
}

// goldenValue is a result as the frozen transcript holds it: plain JSON, a
// secret as {"secret": value}.
func goldenValue(v resource.PropertyValue) any {
	switch {
	case v.IsSecret():
		return map[string]any{"secret": goldenValue(v.SecretValue().Element)}
	case v.IsObject():
		o := map[string]any{}
		for k, e := range v.ObjectValue() {
			o[string(k)] = goldenValue(e)
		}
		return o
	case v.IsArray():
		a := []any{}
		for _, e := range v.ArrayValue() {
			a = append(a, goldenValue(e))
		}
		return a
	case v.IsNull():
		return nil
	default:
		return v.V
	}
}
