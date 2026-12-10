package gen

import (
	_ "embed"
	"fmt"
	"sync"

	"gopkg.in/yaml.v3"
)

// excludedYAML lists the spec paths the contract deliberately leaves
// unbound (excluded.yaml): data, embedded so the generator does not depend
// on its working directory.
//
//go:embed excluded.yaml
var excludedYAML []byte

var (
	excludedOnce sync.Once
	excluded     []string
	excludedErr  error
)

// ExcludedPaths are the spec paths deliberately left unbound (actions,
// ordering mutations, sub-resource lookups): conformance never proposes
// them. A malformed or empty excluded.yaml is a build defect and panics.
func ExcludedPaths() []string {
	excludedOnce.Do(func() {
		var f struct {
			ExcludedPaths []string `yaml:"excludedPaths"`
		}
		if err := yaml.Unmarshal(excludedYAML, &f); err != nil {
			excludedErr = fmt.Errorf("excluded.yaml: %w", err)
			return
		}
		seen := map[string]bool{}
		for _, p := range f.ExcludedPaths {
			if p == "" || seen[p] {
				excludedErr = fmt.Errorf("excluded.yaml: empty or duplicate path %q", p)
				return
			}
			seen[p] = true
		}
		if len(f.ExcludedPaths) == 0 {
			excludedErr = fmt.Errorf("excluded.yaml: no excludedPaths")
			return
		}
		excluded = f.ExcludedPaths
	})
	if excludedErr != nil {
		panic(excludedErr)
	}
	return append([]string(nil), excluded...)
}
