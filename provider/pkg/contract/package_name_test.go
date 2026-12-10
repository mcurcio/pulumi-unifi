package contract

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/version"
)

// TestContractPackageName: the package has one name, and everything that
// carries it agrees: the contract, the plugin (version.Package), every token
// of the emitted schema, the Python SDK's module and distribution, and the release pipeline's artifact
// names (the Makefile builds them, release-verify checks them, CI publishes
// them). A name that moved in one place only would release an SDK whose
// plugin `pulumi up` cannot find, or a wheel the pypi job cannot.
func TestContractPackageName(t *testing.T) {
	const name = version.Package
	module := "pulumi_" + strings.ReplaceAll(name, "-", "_")
	dist := "pulumi-" + name

	p := load(t)
	if p.Provider.Name != name {
		t.Errorf("%s: name %q, want %q", ProviderFile, p.Provider.Name, name)
	}
	spec := loadGoldenSchema(t)
	if spec.Name != name {
		t.Errorf("the schema's name is %q, want %q", spec.Name, name)
	}
	token := func(tok string) {
		if !strings.HasPrefix(tok, name+":") {
			t.Errorf("token %s is not in package %s", tok, name)
		}
	}
	for tok := range spec.Resources {
		token(tok)
	}
	for tok := range spec.Functions {
		token(tok)
	}
	for tok := range spec.Types {
		token(tok)
	}
	if inv := loadStandardsInventory(t); !strings.HasPrefix(inv.TokenGrammar, name+":") {
		t.Errorf("%s: tokenGrammar %q is not in package %s", standardsInventoryPath, inv.TokenGrammar, name)
	}

	has := func(what, text, re string) {
		t.Helper()
		if !regexp.MustCompile(re).MatchString(text) {
			t.Errorf("%s does not match %s", what, re)
		}
	}

	// The SDK: gen-sdk names the module by packageName and the distribution by
	// it with dashes (test/sdk/test_smoke.py checks the generated ones).
	var py struct {
		PackageName string `json:"packageName"`
		Readme      string `json:"readme"`
	}
	if err := json.Unmarshal(spec.Language["python"], &py); err != nil {
		t.Fatal(err)
	}
	if py.PackageName != module {
		t.Errorf("language.python.packageName is %q, want %q", py.PackageName, module)
	}
	has("the SDK's README", py.Readme, `(?m)^pip install `+dist+`$`)

	// The release artifacts.
	root := repoRoot(t)
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	mk := read("Makefile")
	has("Makefile", mk, `(?m)^PACK\s*:= `+name+`$`)
	has("Makefile", mk, `(?m)^PROVIDER\s*:= pulumi-resource-\$\(PACK\)$`)
	verify := read("test/release/verify.sh")
	has("test/release/verify.sh", verify, `(?m)^PLUGIN=pulumi-resource-`+name+`$`)
	has("test/release/verify.sh", verify, `"\$PY_DIR"/`+module+`-"\$VERSION"-py3-none-any\.whl`)
	has("test/release/verify.sh", verify, `"\$PY_DIR"/`+module+`-"\$VERSION"\.tar\.gz`)
	has("test/release/verify.sh", verify, `pulumi plugin install resource `+name+` `)
	ci := read(".github/workflows/ci.yml")
	has("ci.yml's pypi job", ci, `https://pypi\.org/project/`+dist+`/\$\{\{ needs\.release\.outputs\.version \}\}/`)
	has("ci.yml's pypi job", ci, `-p "`+module+`-\$VERSION\.tar\.gz" -p "`+module+`-\$VERSION-\*\.whl"`)
}
