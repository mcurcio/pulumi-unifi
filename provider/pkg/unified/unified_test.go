package unified

// Gates of the one build (docs/design/public-surface.md §9). The model-backed
// ones need the extracted model: UNIFI_UOS_MODEL, else the repo's
// build/uos/model.json (make fetch). Without it they log NOT RUN and skip;
// with UNIFI_REQUIRE_UOS_MODEL=1 (make model-check) a skip is a failure.
// Nothing here writes model-derived text into the repo: tokens.txt holds our
// editorial names, digests.txt hashes only.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/gen"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/private"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/uos"
)

func repoFile(t *testing.T, rel string) string {
	t.Helper()
	p, err := uos.FindRepoFile(rel)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func notRun(t *testing.T, why string) {
	t.Helper()
	if os.Getenv("UNIFI_REQUIRE_UOS_MODEL") == "1" {
		t.Fatalf("NOT RUN (%s) but UNIFI_REQUIRE_UOS_MODEL=1", why)
	}
	t.Skipf("NOT RUN (%s)", why)
}

func spec(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(repoFile(t, filepath.Join("openapi", gen.SpecFileName())))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func model(t *testing.T) *kind.Model {
	t.Helper()
	p := os.Getenv("UNIFI_UOS_MODEL")
	if p == "" {
		var err error
		if p, err = uos.FindRepoFile("build/uos/model.json"); err != nil {
			notRun(t, "no model: run make fetch")
		}
	}
	b, err := os.ReadFile(p)
	if err != nil {
		notRun(t, "no model: "+err.Error())
	}
	m, err := kind.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func generate(t *testing.T) *Artifacts {
	t.Helper()
	m := model(t)
	o, err := private.Load()
	if err != nil {
		t.Fatal(err)
	}
	a, err := Generate(spec(t), m, o)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func schemaOf(t *testing.T, b []byte) pschema.PackageSpec {
	t.Helper()
	var pkg pschema.PackageSpec
	if err := json.Unmarshal(b, &pkg); err != nil {
		t.Fatal(err)
	}
	return pkg
}

// TestGenerateRequiresModel: there is no build without the model kinds.
func TestGenerateRequiresModel(t *testing.T) {
	o, err := private.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(nil, nil, o); !errors.Is(err, ErrNoModel) || !strings.Contains(err.Error(), "make fetch") {
		t.Fatalf("Generate without a model: %v, want %v", err, ErrNoModel)
	}
}

// Tokens is the inventory tokens.txt holds: every resource, function and type
// token of a schema, prefixed by its kind.
func Tokens(pkg pschema.PackageSpec) []string {
	var out []string
	for t := range pkg.Resources {
		out = append(out, "resource:"+t)
	}
	for t := range pkg.Functions {
		out = append(out, "function:"+t)
	}
	for t := range pkg.Types {
		out = append(out, "type:"+t)
	}
	sort.Strings(out)
	return out
}

// TestUnifiedSurface is the one build's golden gate: deterministic, the token
// inventory equals tokens.txt, the digests match, the schema binds, and the
// surface and the schema agree.
func TestUnifiedSurface(t *testing.T) {
	a := generate(t)
	again := generate(t)
	if !bytes.Equal(a.Schema, again.Schema) || !bytes.Equal(a.Surface, again.Surface) || !bytes.Equal(a.Metadata, again.Metadata) {
		t.Fatal("two generations from the same pins differ")
	}
	pkg := schemaOf(t, a.Schema)
	tokens := strings.Join(Tokens(pkg), "\n") + "\n"
	tp := repoFile(t, "provider/pkg/gen/testdata/tokens.txt")
	dp := repoFile(t, "provider/pkg/private/testdata/digests.txt")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(tp, []byte(tokens), 0o644); err != nil {
			t.Fatal(err)
		}
		writeDigest(t, dp, "schema.json", sum(a.Schema))
		writeDigest(t, dp, "surface.json", sum(a.Surface))
		return
	}
	want, err := os.ReadFile(tp)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != tokens {
		t.Errorf("the unified token inventory differs from tokens.txt; review, then UPDATE_GOLDEN=1 make model-check\n%s", lineDiff(string(want), tokens))
	}
	d := readDigests(t, dp)
	for name, b := range map[string][]byte{"schema.json": a.Schema, "surface.json": a.Surface} {
		if got := sum(b); got != d[name] {
			t.Errorf("%s sha256 %s, digests.txt says %s (review, then UPDATE_GOLDEN=1 make model-check)", name, got, d[name])
		}
	}
	if _, diags, err := pschema.BindSpec(pkg, gen.SelfContainedLoader(), pschema.ValidationOptions{}); err != nil || diags.HasErrors() {
		t.Errorf("the unified schema does not bind: %v %v", err, diags)
	}
	s, err := engine.ParseSurface(a.Surface)
	if err != nil {
		t.Fatal(err)
	}
	meta := map[string]json.RawMessage{}
	if err := json.Unmarshal(a.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	crud := map[string]json.RawMessage{}
	if err := json.Unmarshal(meta["crudMap"], &crud); err != nil {
		t.Fatal(err)
	}
	for _, k := range s.Kinds {
		if _, ok := pkg.Resources[k.Token]; !ok {
			t.Errorf("surface kind %s is not a schema resource", k.Token)
		}
		if _, ok := crud[k.Token]; ok {
			t.Errorf("engine kind %s is also in the framework crudMap", k.Token)
		}
	}
	for tok := range pkg.Resources {
		if _, ok := crud[tok]; !ok && s.Find(tok) == nil {
			t.Errorf("resource %s is served by neither the framework nor the engine", tok)
		}
	}
}

// TestPublicSurfaceNoLeak is §9.1 over the unified schema (the model-free
// twin in provider/pkg/gen runs over the spec stage alone).
func TestPublicSurfaceNoLeak(t *testing.T) {
	a := generate(t)
	allow, err := os.ReadFile(repoFile(t, "provider/pkg/gen/testdata/leak-allowlist.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range gen.LeakAllowlistErrors(schemaOf(t, a.Schema), allow, true) {
		t.Error(e)
	}
}

// TestAliasesNeverShadow: no live token equals any alias (the old module
// `network` is reused for networks, so unifi:network:ApGroup can never come
// back as a live token), and every alias has one owner.
func TestAliasesNeverShadow(t *testing.T) {
	pkg := schemaOf(t, generate(t).Schema)
	owner := map[string]string{}
	for tok, r := range pkg.Resources {
		for _, al := range r.Aliases {
			if _, live := pkg.Resources[al.Type]; live {
				t.Errorf("alias %s of %s is a live resource", al.Type, tok)
			}
			if _, live := pkg.Functions[al.Type]; live {
				t.Errorf("alias %s of %s is a live function", al.Type, tok)
			}
			if prev, dup := owner[al.Type]; dup {
				t.Errorf("alias %s belongs to %s and %s", al.Type, prev, tok)
			}
			owner[al.Type] = tok
		}
	}
	// Every resource keeps its stage token as an alias: state moves in place.
	for old, nt := range generate(t).Renames.Resources {
		if old != nt && owner[old] != nt {
			t.Errorf("%s: its former token %s is not its alias", nt, old)
		}
	}
}

// TestOneBuildOutput: no build flag, and the plugin embeds exactly the four
// files of the one build, serving the schema it embeds.
func TestOneBuildOutput(t *testing.T) {
	mk, err := os.ReadFile(repoFile(t, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`(?m)\bPRIVATE\b`).Match(mk) {
		t.Error("the Makefile still defines or reads PRIVATE: there is one build")
	}
	src, err := os.ReadFile(repoFile(t, "provider/cmd/pulumi-resource-unifi/main.go"))
	if err != nil {
		t.Fatal(err)
	}
	var embeds []string
	for _, m := range regexp.MustCompile(`//go:embed (\S+)`).FindAllSubmatch(src, -1) {
		embeds = append(embeds, string(m[1]))
	}
	sort.Strings(embeds)
	if strings.Join(embeds, " ") != "metadata.json openapi_generated.yml schema.json surface.json" {
		t.Errorf("the plugin embeds %v, want the four files of the one build", embeds)
	}
	if !strings.Contains(string(src), "dispatch.NewDispatcher(fw, providerName, pulumiSchema, surface)") {
		t.Error("GetSchema must serve the embedded schema.json the framework is built from")
	}
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func readDigests(t *testing.T, p string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) == 2 && !strings.HasPrefix(l, "#") {
			out[f[0]] = f[1]
		}
	}
	return out
}

func writeDigest(t *testing.T, p, name, s string) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	done := false
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[0] == name {
			l, done = name+" "+s, true
		}
		out = append(out, l)
	}
	if !done {
		out = append(out, name+" "+s)
	}
	if err := os.WriteFile(p, []byte(strings.Join(out, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func lineDiff(want, got string) string {
	w, g := map[string]bool{}, map[string]bool{}
	for _, l := range strings.Split(want, "\n") {
		w[l] = true
	}
	for _, l := range strings.Split(got, "\n") {
		g[l] = true
	}
	var out []string
	for l := range g {
		if !w[l] {
			out = append(out, "+ "+l)
		}
	}
	for l := range w {
		if !g[l] {
			out = append(out, "- "+l)
		}
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

// TestNotServedNamesThePublicToken: the generator's NOT SERVED line names the
// kind by its public token, never by its stage (legacy) token.
func TestNotServedNamesThePublicToken(t *testing.T) {
	got := strings.Join(generate(t).NotServed, "|")
	if got != "unifi:acl:Ipv6Rule: NOT SERVED (servedFrom unset)" {
		t.Errorf("NotServed %q", got)
	}
}

// TestOnePublishedReference (docs/design/public-surface.md I1): the published
// API reference is rendered from the one schema and nothing else. docs.yml
// builds the site with `make docs`, whose reference step renders
// $(SCHEMA_FILE), the schema the plugin embeds and serves; it never names the
// model-free spec-stage golden (a second, smaller surface) or a schema path
// of its own.
func TestOnePublishedReference(t *testing.T) {
	wf, err := os.ReadFile(repoFile(t, ".github/workflows/docs.yml"))
	if err != nil {
		t.Fatal(err)
	}
	w := string(wf)
	if !regexp.MustCompile(`(?m)^\s*run: make docs\b`).MatchString(w) {
		t.Error("docs.yml must build the site with `make docs` (the one schema's reference)")
	}
	for _, bad := range []string{"spec-stage.golden.json", "gen_reference.py", "--schema"} {
		if strings.Contains(w, bad) {
			t.Errorf("docs.yml names %q: the reference must come from `make docs` alone", bad)
		}
	}
	mk, err := os.ReadFile(repoFile(t, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`docs/gen_reference\.py --schema \$\(SCHEMA_FILE\)`).Match(mk) {
		t.Error("make docs-gen must render the reference from $(SCHEMA_FILE), the one schema")
	}
}

// TestNoFreeFormMaps: no property of the one schema is a free-form map
// (additionalProperties). Every object is typed, so every key in state is a
// property name of a known type. That is what keeps the framework glue's
// former-name rewrite (provider/pkg/provider/legacy.go), which renames a
// former key at every depth of old state as the framework's own name map
// does, from ever touching a user's map key. A spec bump that adds a map
// fails here first; scope the rewrite by path before allowing it.
func TestNoFreeFormMaps(t *testing.T) {
	pkg := schemaOf(t, generate(t).Schema)
	var found []string
	var walk func(where string, p *pschema.TypeSpec)
	walk = func(where string, p *pschema.TypeSpec) {
		if p == nil {
			return
		}
		if p.AdditionalProperties != nil {
			found = append(found, where)
		}
		walk(where+"[]", p.Items)
		for i := range p.OneOf {
			walk(where, &p.OneOf[i])
		}
	}
	props := func(owner string, ps map[string]pschema.PropertySpec) {
		for n := range ps {
			p := ps[n].TypeSpec
			walk(owner+"."+n, &p)
		}
	}
	for tok, r := range pkg.Resources {
		props(tok, r.InputProperties)
		props(tok, r.Properties)
	}
	for tok, ty := range pkg.Types {
		props(tok, ty.Properties)
	}
	for tok, f := range pkg.Functions {
		if f.Inputs != nil {
			props(tok, f.Inputs.Properties)
		}
		if f.Outputs != nil {
			props(tok, f.Outputs.Properties)
		}
	}
	sort.Strings(found)
	for _, w := range found {
		t.Errorf("%s is a free-form map", w)
	}
}
