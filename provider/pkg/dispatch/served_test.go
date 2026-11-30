package dispatch

import (
	"encoding/json"
	"testing"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
)

// TestEngineServesEverything (docs/design/contract-first.md §8 steps 4 and
// 5): on the generated artifacts, every resource of the one schema is a
// surface kind and every function a surface function or an engine kind's
// getter: the engine is the only runtime.
func TestEngineServesEverything(t *testing.T) {
	s, err := engine.ParseSurface(artifact(t, "surface.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Resources map[string]any `json:"resources"`
		Functions map[string]any `json:"functions"`
	}
	if err := json.Unmarshal(artifact(t, "schema.json"), &schema); err != nil {
		t.Fatal(err)
	}
	for tok := range schema.Resources {
		if s.Find(tok) == nil {
			t.Errorf("resource %s is not engine-served", tok)
		}
	}
	for tok := range schema.Functions {
		if s.FindFunction(tok) == nil && s.FindGetter(tok) == nil {
			t.Errorf("function %s is not engine-served", tok)
		}
	}
}
