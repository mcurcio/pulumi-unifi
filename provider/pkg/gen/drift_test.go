package gen

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"

	"github.com/cloudy-sky-software/pulumi-provider-framework/openapi"
)

// goldenTokensPath is the committed token inventory of the ONE unified schema
// (docs/design/public-surface.md §7.2): every resource, function and type
// token, prefixed by its kind, one per line, sorted. It holds our editorial
// names only (no model text), so it is committed while the unified schema is
// not. provider/pkg/unified's TestUnifiedSurface owns it (it needs the model
// and rebases it with UPDATE_GOLDEN=1 make model-check); this model-free test
// checks the part the spec alone decides.
const goldenTokensPath = "testdata/tokens.txt"

// publicTokens returns the kind-prefixed tokens of the public spec stage.
func publicTokens(t *testing.T) map[string]bool {
	t.Helper()
	specBytes, err := os.ReadFile(findSpec(t))
	if err != nil {
		t.Fatalf("read spec: %v", err)
	}
	s, _, _ := runPublic(t, specBytes)
	var pkg pschema.PackageSpec
	if err := json.Unmarshal(s, &pkg); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for tok := range pkg.Resources {
		out["resource:"+tok] = true
	}
	for tok := range pkg.Functions {
		out["function:"+tok] = true
	}
	for tok := range pkg.Types {
		out["type:"+tok] = true
	}
	return out
}

// TestTokenSetMatchesGolden is the model-free half of the inventory gate:
// every token of the public spec stage is in tokens.txt, no function is
// missing from it, every resource tokens.txt adds is a model kind's public
// name (mappings.yaml publicSurface.names), and every function it adds is an
// engine-served kind's getter. The model kinds' own types and the getters
// are checked with the model (TestUnifiedSurface, TestEveryResourceHasGetter).
func TestTokenSetMatchesGolden(t *testing.T) {
	got := publicTokens(t)
	wantBytes, err := os.ReadFile(goldenTokensPath)
	if err != nil {
		t.Fatalf("read golden %s: %v (UPDATE_GOLDEN=1 make model-check writes it)", goldenTokensPath, err)
	}
	want := lineSet(strings.TrimRight(string(wantBytes), "\n"))
	if !sort.StringsAreSorted(strings.Split(strings.TrimRight(string(wantBytes), "\n"), "\n")) {
		t.Errorf("%s is not sorted", goldenTokensPath)
	}
	// The model kinds are checked with the model; so is every engine-served
	// kind's getter (unified.Generate adds them from surface.json): the model
	// kinds' and the spec singletons'.
	modelNames := map[string]bool{}
	for old, nt := range publicSurface().Names {
		if _, short := splitToken(old); strings.HasPrefix(old, "unifi:network:") && short != "" {
			modelNames["resource:"+nt] = true
			modelNames["function:"+GetterToken(nt)] = true
		}
	}
	for _, sg := range Singletons() {
		if nt, ok := publicSurface().Names[sg.Token]; ok {
			modelNames["function:"+GetterToken(nt)] = true
		}
	}
	var missing, extra []string
	for l := range got {
		if !want[l] {
			missing = append(missing, l)
		}
	}
	for l := range want {
		if got[l] {
			continue
		}
		switch {
		case strings.HasPrefix(l, "type:"):
			// a model kind's type: checked with the model
		case modelNames[l]:
		default:
			extra = append(extra, l)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing)+len(extra) > 0 {
		t.Errorf("token inventory drifted from %s (review, then UPDATE_GOLDEN=1 make model-check)\n  not in tokens.txt (%d):\n%s\n  in tokens.txt, not derivable (%d):\n%s",
			goldenTokensPath, len(missing), indent(missing), len(extra), indent(extra))
	}
}

// fixedDoc returns the sanitized + FixOpenAPIDoc'd spec — the exact document
// pulschema consumes, and the one ExcludedPaths is resolved against.
func fixedDoc(t *testing.T) *openapi3.T {
	t.Helper()
	specBytes, err := os.ReadFile(findSpec(t))
	if err != nil {
		t.Fatalf("read spec: %v", err)
	}
	sanitized, err := SanitizeSpecBytes(specBytes)
	if err != nil {
		t.Fatalf("SanitizeSpecBytes: %v", err)
	}
	doc := openapi.GetOpenAPISpec(sanitized)
	if err := FixOpenAPIDoc(doc); err != nil {
		t.Fatalf("FixOpenAPIDoc: %v", err)
	}
	return doc
}

// TestPinnedSpecVersionMatchesPinEnv asserts the Go-side PinnedSpecVersion
// constant equals SPEC_VERSION in openapi/pin.env (the single source of truth).
// A half-finished bump (one changed, the other not) fails here instead of
// silently generating from a mismatched spec filename/assertion. (A-M0.6)
func TestPinnedSpecVersionMatchesPinEnv(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	var pinEnv string
	for {
		candidate := filepath.Join(dir, "openapi", "pin.env")
		if _, err := os.Stat(candidate); err == nil {
			pinEnv = candidate
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("openapi/pin.env not found walking up from working dir")
		}
		dir = parent
	}

	b, err := os.ReadFile(pinEnv)
	if err != nil {
		t.Fatalf("read %s: %v", pinEnv, err)
	}
	var want string
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "SPEC_VERSION="); ok {
			want = strings.TrimSpace(v)
			break
		}
	}
	if want == "" {
		t.Fatalf("SPEC_VERSION not found in %s", pinEnv)
	}
	if PinnedSpecVersion != want {
		t.Errorf("PinnedSpecVersion = %q but pin.env SPEC_VERSION = %q — a version bump must update both", PinnedSpecVersion, want)
	}
}

// TestSpecInfoVersionMatchesPin asserts the fetched spec's info.version equals
// the pinned version — the same cross-check the codegen entrypoint panics on
// (A-M0.5), here as a default-gate test so it is exercised even without a build.
func TestSpecInfoVersionMatchesPin(t *testing.T) {
	doc := fixedDoc(t)
	if doc.Info == nil {
		t.Fatal("spec has no info block")
	}
	if doc.Info.Version != PinnedSpecVersion {
		t.Errorf("spec info.version = %q, want pinned %q (wrong spec fetched?)", doc.Info.Version, PinnedSpecVersion)
	}
}

// TestExcludedPathsResolve is the dead-entry guard (A-M0.3): every excludedPaths
// entry must still match a path in the spec pulschema sees. A removed or renamed
// path in a spec bump would otherwise leave a stale exclusion that silently
// stops dropping anything (re-leaking a junk resource).
func TestExcludedPathsResolve(t *testing.T) {
	doc := fixedDoc(t)
	for _, p := range mappingExcludedPaths() {
		if doc.Paths.Find(p) == nil {
			t.Errorf("excludedPaths entry %q no longer matches any spec path (dead exclusion — re-check on spec bump)", p)
		}
	}
}

// TestNoDuplicateShortTokenNames is the collision guard (A-M0.3): the resource
// and function token sets must have no duplicate short names (the segment after
// the last ":"). pulschema's per-variant split can collide bare names like
// Standard/Mac/Ipv4 across entities on a future bump; a collision means two
// different schema entries fight over one SDK class name.
func TestNoDuplicateShortTokenNames(t *testing.T) {
	pkg, _ := runPipelineTyped(t)

	check := func(kind string, toks map[string]bool) {
		seen := map[string]string{} // short name -> first full token
		for tok := range toks {
			short := tok
			if i := strings.LastIndex(tok, ":"); i >= 0 {
				short = tok[i+1:]
			}
			if prior, dup := seen[short]; dup {
				t.Errorf("duplicate %s short name %q: %q and %q", kind, short, prior, tok)
			} else {
				seen[short] = tok
			}
		}
	}

	resources := map[string]bool{}
	for tok := range pkg.Resources {
		resources[tok] = true
	}
	functions := map[string]bool{}
	for tok := range pkg.Functions {
		functions[tok] = true
	}
	check("resource", resources)
	check("function", functions)
}

func lineSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, l := range strings.Split(s, "\n") {
		if l != "" {
			out[l] = true
		}
	}
	return out
}

func indent(lines []string) string {
	if len(lines) == 0 {
		return "    (none)"
	}
	return "    " + strings.Join(lines, "\n    ")
}

// TestCompatibilityPageNamesThePin keeps the user docs' one supported-version
// line (docs/site/compatibility.md, docs/design/public-surface.md §5.2) on
// the pin: a version bump that leaves the page behind fails here.
func TestCompatibilityPageNamesThePin(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "..", "..", "..", "docs", "site", "compatibility.md"))
	if err != nil {
		t.Fatalf("read docs/site/compatibility.md: %v", err)
	}
	for _, want := range []string{
		"**Supported UniFi Network version: " + PinnedSpecVersion + ".**",
		`"Supported on UniFi Network ` + PinnedSpecVersion + `."`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("docs/site/compatibility.md does not say %s", want)
		}
	}
}
