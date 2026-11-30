package engine

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The layer boundaries of docs/design/private-binding.md §S2.2, checked on the
// non-test sources: the engine knows Kinds and lifecycles, not HTTP or which
// API; a binding knows wire formats, not Pulumi; the controller layer knows no
// kinds; codegen never imports the runtime layers beyond the surface format.
func TestLayerBoundaries(t *testing.T) {
	const mod = "github.com/mcurcio/pulumi-unifi/provider/pkg/"
	rules := []struct {
		dir       string
		forbidden []string
	}{
		{".", []string{"net/http", mod + "binding", mod + "controller", mod + "dispatch", mod + "gen", mod + "uosmodel", "github.com/pulumi/pulumi/sdk/v3/proto"}},
		{"../binding/official", []string{"github.com/pulumi/", mod + "dispatch", mod + "uosmodel"}},
		{"../binding/v2", []string{"github.com/pulumi/", mod + "dispatch", mod + "uosmodel", mod + "binding/classic"}},
		{"../binding/classic", []string{"github.com/pulumi/", mod + "dispatch", mod + "uosmodel", mod + "binding/v2"}},
		{"../binding/internal/netapp", []string{"github.com/pulumi/", mod + "engine", mod + "dispatch"}},
		{"../controller", []string{"github.com/pulumi/", mod + "engine", mod + "binding", mod + "dispatch"}},
		{"../dispatch", []string{"net/http", mod + "gen", mod + "uosmodel"}},
		// The spec reader knows the pinned spec only (contract-first.md §8
		// step 5): no runtime layer, no contract.
		{"../gen", []string{mod + "engine", mod + "binding", mod + "controller", mod + "dispatch", mod + "contract", mod + "unified", mod + "provider"}},
		{"../uosmodel/gen", []string{mod + "binding", mod + "controller", mod + "dispatch"}},
		{"../unified", []string{mod + "binding", mod + "controller", mod + "dispatch", mod + "provider"}},
		// The contract outlives the generator (contract-first.md §8 step 5):
		// it knows the surface format, never the generator or a runtime layer.
		{"../contract", []string{"net/http", mod + "binding", mod + "controller", mod + "dispatch", mod + "gen", mod + "uosmodel", mod + "unified", mod + "provider"}},
		// Conformance reads the contract and the pinned inputs, handed to it
		// already loaded: no generator, no runtime layer (contract-first.md §6).
		{"../conform", []string{"net/http", mod + "binding", mod + "controller", mod + "dispatch", mod + "engine", mod + "gen", mod + "uosmodel", mod + "unified", mod + "provider"}},
		// The release rules (docs/BUILD-PLAN.md Phase 5) read versions, the
		// changelog and, in their gate, the contract's delta: nothing else.
		{"../release", []string{"net/http", "github.com/pulumi/", mod + "binding", mod + "controller", mod + "dispatch", mod + "engine", mod + "gen", mod + "uosmodel", mod + "unified", mod + "provider", mod + "conform", mod + "contract"}},
	}
	for _, r := range rules {
		files, err := filepath.Glob(filepath.Join(r.dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: no sources (%v)", r.dir, err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			af, err := parser.ParseFile(token.NewFileSet(), f, src, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range af.Imports {
				p := strings.Trim(imp.Path.Value, `"`)
				for _, bad := range r.forbidden {
					if p == bad || strings.HasPrefix(p, bad+"/") || strings.HasPrefix(bad, "github.com/pulumi/") && strings.HasPrefix(p, bad) {
						t.Errorf("%s imports %s: crosses a layer boundary (private-binding.md §S2.2)", f, p)
					}
				}
			}
		}
	}
}

// secondRuntime is the import prefix of the runtime and the stage generator
// the engine replaced (pulumi-provider-framework, pulschema).
const secondRuntime = "github.com/cloudy-sky-software/"

// TestOneRuntime (docs/design/contract-first.md §8 step 5): nothing in the
// provider module, tests included, imports a second runtime or the stage
// generator it ran on, and go.mod requires neither. The engine is the only
// lifecycle and the contract the only author of the schema.
func TestOneRuntime(t *testing.T) {
	root := filepath.Join("..", "..")
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(gomod), secondRuntime) {
		t.Errorf("go.mod requires a module under %s", secondRuntime)
	}
	n := 0
	err = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
			return err
		}
		af, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		n++
		for _, imp := range af.Imports {
			if strings.HasPrefix(strings.Trim(imp.Path.Value, `"`), secondRuntime) {
				t.Errorf("%s imports %s: there is one runtime", p, imp.Path.Value)
			}
		}
		return nil
	})
	if err != nil || n < 100 {
		t.Fatalf("walked %d sources: %v", n, err)
	}
}

// TestNoBackendInMessages (docs/design/public-surface.md §5, §9.2, I2): no
// message the runtime layers hand back (an fmt.Errorf, errors.New or
// diagnostic string literal) names a backend, a build flag, a removed config
// key, an API path or a request line (a method and its URL). logging.V(...)
// detail is exempt. dispatch's TestNoWirePathInErrors checks the values.
func TestNoBackendInMessages(t *testing.T) {
	words := regexp.MustCompile(`\b(private|official|PRIVATE|classic|binding|Dto|networkBaseUrl)\b|Integration API|private:|official:` +
		`|/proxy/|/v2/|/api/s/|/integration/|\b(GET|POST|PUT|PATCH|DELETE) %|%s %s: HTTP`)
	calls := map[string]bool{"Errorf": true, "New": true, "Warnf": true, "warn": true, "missingf": true}
	for _, dir := range []string{".", "../dispatch", "../binding/official", "../binding/v2", "../binding/classic", "../binding/internal/netapp", "../controller", "../provider"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			fset := token.NewFileSet()
			af, err := parser.ParseFile(fset, f, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(af, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				name := ""
				switch fn := call.Fun.(type) {
				case *ast.SelectorExpr:
					name = fn.Sel.Name
					if x, ok := fn.X.(*ast.CallExpr); ok {
						if s, ok := x.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "V" {
							return false // logging.V(n).Infof: internal detail
						}
					}
				case *ast.Ident:
					name = fn.Name
				}
				if !calls[name] {
					return true
				}
				for _, a := range call.Args {
					if lit, ok := a.(*ast.BasicLit); ok && lit.Kind == token.STRING && words.MatchString(lit.Value) {
						t.Errorf("%s: a message names a backend: %s", fset.Position(lit.Pos()), lit.Value)
					}
				}
				return true
			})
		}
	}
}
