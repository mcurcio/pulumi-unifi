package regression

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The schema's inventory, from the committed contract: tokens.txt (every
// resource, function and type token of the one schema, gated by the
// provider's tests) and the spec-stage golden's config variables. When the
// generated schema is present (a build has run), it is read too and must
// agree.
const (
	tokensFile = "../../provider/pkg/gen/testdata/tokens.txt"
	goldenFile = "../../provider/pkg/gen/testdata/spec-stage.golden.json"
	schemaFile = "../../provider/cmd/pulumi-resource-unifi/schema.json"
	// metadataFile is the provider's committed name map (and crudMap).
	metadataFile = "../../provider/cmd/pulumi-resource-unifi/metadata.json"
)

var (
	apiToSDK     map[string]string
	apiToSDKOnce sync.Once
)

// schemaName is the schema's property name of a wire name: the provider's
// name map (metadata.json apiToSdkNameMap), else the wire name itself.
func schemaName(wire string) string {
	apiToSDKOnce.Do(func() {
		var m struct {
			A2S map[string]string `json:"apiToSdkNameMap"`
		}
		if b, err := os.ReadFile(metadataFile); err == nil {
			_ = json.Unmarshal(b, &m)
		}
		apiToSDK = m.A2S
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

// LoadInventory reads tokens.txt and the golden's config.
func LoadInventory() (Inventory, error) {
	inv := Inventory{Resources: map[string]bool{}, Functions: map[string]bool{}, Config: map[string]bool{}}
	f, err := os.Open(tokensFile)
	if err != nil {
		return inv, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		kind, tok, ok := strings.Cut(strings.TrimSpace(sc.Text()), ":")
		if !ok {
			continue
		}
		switch kind {
		case "resource":
			inv.Resources[tok] = true
		case "function":
			inv.Functions[tok] = true
		}
	}
	if err := sc.Err(); err != nil {
		return inv, err
	}
	cfg, err := schemaConfig(goldenFile)
	if err != nil {
		return inv, err
	}
	inv.Config = cfg
	if len(inv.Resources) == 0 || len(inv.Functions) == 0 || len(inv.Config) == 0 {
		return inv, errors.New("empty inventory: " + tokensFile)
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

func schemaConfig(path string) (map[string]bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s struct {
		Config struct {
			Variables map[string]json.RawMessage `json:"variables"`
		} `json:"config"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	return keys(s.Config.Variables), nil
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
