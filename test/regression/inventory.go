package regression

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"
)

// The schema's inventory, from the committed contract (contract/: every
// module's resources and functions, provider.yaml's config keys), which is
// the only author of the one schema. When the generated schema is present
// (a build has run), it is read too and must agree.
const (
	contractDir = "../../contract"
	schemaFile  = "../../provider/cmd/pulumi-resource-unifi-native/schema.json"
	// bindingsDir holds the committed wire facts, the official wire's name
	// map among them (each module's propertyNames:).
	bindingsDir = "../../bindings"
)

var (
	apiToSDK     map[string]string
	apiToSDKOnce sync.Once
)

// schemaName is the schema's property name of a wire name: the official
// wire's name map (bindings/<module>.yaml propertyNames:), else the wire
// name itself.
func schemaName(wire string) string {
	apiToSDKOnce.Do(func() {
		apiToSDK = map[string]string{}
		files, _ := filepath.Glob(filepath.Join(bindingsDir, "*.yaml"))
		for _, f := range files {
			var b struct {
				PropertyNames map[string]struct {
					Wire string `yaml:"wire"`
				} `yaml:"propertyNames"`
			}
			if raw, err := os.ReadFile(f); err == nil && yaml.Unmarshal(raw, &b) == nil {
				for pub, n := range b.PropertyNames {
					apiToSDK[n.Wire] = pub
				}
			}
		}
	})
	if s, ok := apiToSDK[wire]; ok {
		return s
	}
	return wire
}

// wireName is the wire name of a schema property name: the inverse of
// schemaName (the provider's current names only), else the name itself.
func wireName(schema string) string {
	schemaName("") // load the map
	for w, s := range apiToSDK {
		if s == schema {
			return w
		}
	}
	return schema
}

// wireNames is v (schema names, as a program's inputs) with every object
// key in its wire name.
func wireNames(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[wireName(k)] = wireNames(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = wireNames(e)
		}
		return out
	}
	return v
}

// LoadInventory reads the contract's tokens and config keys.
func LoadInventory() (Inventory, error) {
	inv := Inventory{Resources: map[string]bool{}, Functions: map[string]bool{}, Config: map[string]bool{}}
	files, err := filepath.Glob(filepath.Join(contractDir, "*.yaml"))
	if err != nil {
		return inv, err
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return inv, err
		}
		if filepath.Base(f) == "provider.yaml" {
			var pv struct {
				Name   string               `yaml:"name"`
				Config map[string]yaml.Node `yaml:"config"`
			}
			if err := yaml.Unmarshal(b, &pv); err != nil {
				return inv, fmt.Errorf("%s: %w", f, err)
			}
			for k := range pv.Config {
				inv.Config[k] = true
			}
			continue
		}
		var m struct {
			Module    string               `yaml:"module"`
			Resources map[string]yaml.Node `yaml:"resources"`
			Functions map[string]yaml.Node `yaml:"functions"`
		}
		if err := yaml.Unmarshal(b, &m); err != nil {
			return inv, fmt.Errorf("%s: %w", f, err)
		}
		for n := range m.Resources {
			inv.Resources["unifi-native:"+m.Module+":"+n] = true
		}
		for n := range m.Functions {
			inv.Functions["unifi-native:"+m.Module+":"+n] = true
		}
	}
	if len(inv.Resources) == 0 || len(inv.Functions) == 0 || len(inv.Config) == 0 {
		return inv, errors.New("empty inventory: " + contractDir)
	}
	return inv, nil
}

// SchemaInventory reads a generated schema; ok=false when it is absent.
func SchemaInventory(path string) (inv Inventory, ok bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return inv, false, nil
	}
	if err != nil {
		return inv, false, err
	}
	var s struct {
		Resources map[string]json.RawMessage `json:"resources"`
		Functions map[string]json.RawMessage `json:"functions"`
		Config    struct {
			Variables map[string]json.RawMessage `json:"variables"`
		} `json:"config"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return inv, false, err
	}
	inv = Inventory{Resources: keys(s.Resources), Functions: keys(s.Functions), Config: keys(s.Config.Variables)}
	return inv, true, nil
}

func keys(m map[string]json.RawMessage) map[string]bool {
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out
}

// mustInventory is LoadInventory, cross-checked against the generated schema
// when present, or the test fails.
func mustInventory(t testing.TB) Inventory {
	t.Helper()
	inv, err := LoadInventory()
	if err != nil {
		t.Fatal(err)
	}
	gen, ok, err := SchemaInventory(filepath.Clean(schemaFile))
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		for what, pair := range map[string][2]map[string]bool{
			"resource": {inv.Resources, gen.Resources}, "function": {inv.Functions, gen.Functions}, "config variable": {inv.Config, gen.Config},
		} {
			for k := range pair[1] {
				if !pair[0][k] {
					t.Errorf("%s %s is in the generated schema but not in the committed inventory", what, k)
				}
			}
			for k := range pair[0] {
				if !pair[1][k] {
					t.Errorf("%s %s is in the committed inventory but not in the generated schema", what, k)
				}
			}
		}
	}
	return inv
}
