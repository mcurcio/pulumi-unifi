package unified

// Gates of the one build (docs/design/public-surface.md §9). The model-backed
// ones need the extracted model: UNIFI_UOS_MODEL, else the repo's
// build/uos/model.json (make fetch). Without it they log NOT RUN and skip;
// with UNIFI_REQUIRE_UOS_MODEL=1 (make model-check) a skip is a failure.
// Nothing here writes model-derived text into the repo: digests.txt holds
// hashes only.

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

	"github.com/mcurcio/pulumi-unifi/provider/pkg/conform"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/contract"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/gen"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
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

func load(t *testing.T) *contract.Package {
	t.Helper()
	root := filepath.Dir(filepath.Dir(repoFile(t, "contract/provider.yaml")))
	p, err := contract.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func generate(t *testing.T) *Artifacts {
	t.Helper()
	m := model(t)
	a, err := Generate(load(t), spec(t), m)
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
	if _, err := Generate(load(t), nil, nil); !errors.Is(err, ErrNoModel) || !strings.Contains(err.Error(), "make fetch") {
		t.Fatalf("Generate without a model: %v, want %v", err, ErrNoModel)
	}
}

// TestConformsToThePinnedInputs: every binding resolves against the pinned
// spec and model (docs/design/contract-first.md §6; the build runs the same
// check and stops on a failure).
func TestConformsToThePinnedInputs(t *testing.T) {
	r, err := Conform(load(t), spec(t), model(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Err(); err != nil {
		t.Error(err)
	}
}

// TestEveryPagedReadHasList: every collection read the pinned spec serves
// (a GET answering a page of rows, on a path not excluded) is a list
// function's, and each list returns its items alone: a collection is never
// left out of the API (firewall zones and client vouchers were, until their
// lists were bound), and no list says how the console pages it. Model-free.
func TestEveryPagedReadHasList(t *testing.T) {
	doc, err := gen.ConformanceSpec(spec(t))
	if err != nil {
		t.Fatal(err)
	}
	p := load(t)
	listed := map[string]string{}
	for mn, b := range p.Bindings {
		for fn, fb := range b.Functions {
			if !strings.HasPrefix(fn, "list") {
				continue
			}
			listed[fb.Path] = p.Token(mn, fn)
			_, t2 := p.TypeOf(mn, p.Modules[mn].Functions[fn].Returns)
			if !contract.IsItemsPage(t2) {
				t.Errorf("%s returns %s, not its items alone", p.Token(mn, fn), p.Modules[mn].Functions[fn].Returns)
			}
		}
	}
	paged := conform.PagedReads(doc, gen.ExcludedPaths())
	if len(paged) == 0 {
		t.Fatal("the pinned spec has no paged read")
	}
	for _, path := range paged {
		if listed[path] == "" {
			t.Errorf("the spec pages GET %s, which no list function reads", path)
		}
	}
}

// TestGenerateStopsOnConformance: a binding that does not resolve stops
// the build, and the error names it.
func TestGenerateStopsOnConformance(t *testing.T) {
	m := model(t)
	p := load(t)
	p.Bindings["dns"].Functions["getARecord"].Path = "/v1/sites/{siteId}/dns/gone/{dnsPolicyId}"
	_, err := Generate(p, spec(t), m)
	if err == nil || !strings.Contains(err.Error(), "the spec has no path /v1/sites/{siteId}/dns/gone/{dnsPolicyId}") {
		t.Fatalf("Generate with a binding to no path: %v", err)
	}
}

// TestUnifiedSurface is the one build's golden gate: deterministic, the
// digests match (the bytes the plugin serves move only with a reviewed
// contract change), the schema binds, and the surface and the schema agree.
// The token census is the contract itself (contract/, make contract-delta).
func TestUnifiedSurface(t *testing.T) {
	a := generate(t)
	again := generate(t)
	if !bytes.Equal(a.Schema, again.Schema) || !bytes.Equal(a.Surface, again.Surface) {
		t.Fatal("two generations from the same pins differ")
	}
	pkg := schemaOf(t, a.Schema)
	dp := repoFile(t, "provider/pkg/uosmodel/testdata/digests.txt")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		writeDigest(t, dp, "schema.json", sum(a.Schema))
		writeDigest(t, dp, "surface.json", sum(a.Surface))
		return
	}
	d := readDigests(t, dp)
	for name, b := range map[string][]byte{"schema.json": a.Schema, "surface.json": a.Surface} {
		if got := sum(b); got != d[name] {
			t.Errorf("%s sha256 %s, digests.txt says %s (review, then UPDATE_GOLDEN=1 make model-check)", name, got, d[name])
		}
	}
	if _, diags, err := pschema.BindSpec(pkg, contract.SelfContainedLoader(), pschema.ValidationOptions{}); err != nil || diags.HasErrors() {
		t.Errorf("the unified schema does not bind: %v %v", err, diags)
	}
	s, err := engine.ParseSurface(a.Surface)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range s.Kinds {
		if _, ok := pkg.Resources[k.Token]; !ok {
			t.Errorf("surface kind %s is not a schema resource", k.Token)
		}
	}
	// One runtime (contract-first.md §8 step 5): the engine serves every
	// resource and every function.
	for tok := range pkg.Resources {
		if s.Find(tok) == nil {
			t.Errorf("resource %s is not served by the engine", tok)
		}
	}
	for tok := range pkg.Functions {
		if s.FindFunction(tok) == nil && s.FindGetter(tok) == nil {
			t.Errorf("function %s is not served by the engine", tok)
		}
	}
}

// TestPublicSurfaceNoLeak is §9.1 over the unified schema (the model-free
// twin in provider/pkg/gen runs over the spec stage alone).
func TestPublicSurfaceNoLeak(t *testing.T) {
	a := generate(t)
	allow, err := os.ReadFile(repoFile(t, "provider/pkg/contract/testdata/leak-allowlist.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range contract.LeakAllowlistErrors(schemaOf(t, a.Schema), allow, true) {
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
	// Every resource keeps its former token as an alias: state moves in
	// place (removing one is a breaking contract delta, make contract-delta).
	// A resource added after the stage tokens were retired (contract-first.md
	// §8 step 5) never had one.
	bornPublic := map[string]bool{"unifi:device:Device": true}
	for _, tok := range sortedTokens(pkg.Resources) {
		if len(pkg.Resources[tok].Aliases) == 0 && !bornPublic[tok] {
			t.Errorf("%s has no alias: its former token is gone", tok)
		}
	}
}

// TestOneBuildOutput: no build flag, and the plugin embeds exactly the two
// files of the one build (the schema it serves and the engine's surface;
// contract-first.md §8 step 5), and serves them through the one engine.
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
	if strings.Join(embeds, " ") != "schema.json surface.json" {
		t.Errorf("the plugin embeds %v, want the two files of the one build", embeds)
	}
	if !strings.Contains(string(src), "provider.Serve(providerName, version.Version, pulumiSchema, surface)") {
		t.Error("the plugin must serve the embedded schema.json and surface.json")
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

// TestEveryResourceHasGetter is R5 for every resource of the one schema
// (docs/design/public-surface.md §2.4, §6.3): get<Name> in its module, keyed
// by id (required) plus the optional siteId, returning <Name>Result, whose
// properties are the resource's outputs (the same names, types and secret
// marks) and its id. An engine-served kind's result is its outputs exactly
// (descriptions and required list included), and the surface routes the
// getter to the engine. A future kind without a getter fails here.
func TestEveryResourceHasGetter(t *testing.T) {
	a := generate(t)
	pkg := schemaOf(t, a.Schema)
	s, err := engine.ParseSurface(a.Surface)
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range sortedTokens(pkg.Resources) {
		r := pkg.Resources[tok]
		parts := strings.Split(tok, ":")
		fn := parts[0] + ":" + parts[1] + ":get" + parts[2]
		f, ok := pkg.Functions[fn]
		if !ok {
			t.Errorf("%s has no getter %s", tok, fn)
			continue
		}
		if f.Inputs == nil || len(f.Inputs.Properties) != 2 || f.Inputs.Properties["id"].Type != "string" ||
			f.Inputs.Properties["siteId"].Type != "string" || strings.Join(f.Inputs.Required, ",") != "id" {
			t.Errorf("%s: inputs %+v, want id (required) and the optional siteId", fn, f.Inputs)
		}
		want := parts[0] + ":" + parts[1] + ":" + parts[2] + "Result"
		if f.ReturnType == nil || f.ReturnType.TypeSpec == nil || f.ReturnType.TypeSpec.Ref != "#/types/"+want {
			t.Errorf("%s does not return %s", fn, want)
			continue
		}
		res, ok := pkg.Types[want]
		if !ok {
			t.Errorf("%s: no type %s", fn, want)
			continue
		}
		if res.Properties["id"].Type != "string" || !contains(res.Required, "id") {
			t.Errorf("%s: %s has no required string id", fn, want)
		}
		for _, p := range sortedTokens(res.Properties) {
			if _, out := r.Properties[p]; !out && p != "id" {
				t.Errorf("%s.%s is not an output of %s", want, p, tok)
			}
		}
		k := s.Find(tok)
		// An official collection (a replace kind, or one read here and
		// written through its writer): its getter is a read on its path.
		pathRead := k != nil && k.API == engine.APIOfficial && !k.IsSingleton()
		for _, p := range sortedTokens(r.Properties) {
			got, ok := res.Properties[p]
			out := r.Properties[p]
			switch {
			case !ok:
				t.Errorf("%s lacks the output %s.%s", want, tok, p)
			case got.Secret != out.Secret:
				t.Errorf("%s.%s: secret %v, the output's %v", want, p, got.Secret, out.Secret)
			case k != nil && !pathRead && !jsonEqual(t, got, out):
				t.Errorf("%s.%s differs from the output %s.%s", want, p, tok, p)
			case !sameShape(&got.TypeSpec, &out.TypeSpec):
				t.Errorf("%s.%s has another type than the output %s.%s", want, p, tok, p)
			}
		}
		if pathRead {
			// An official collection: its getter is a read on its path,
			// as it was under the framework.
			if s.FindFunction(fn) == nil {
				t.Errorf("surface kind %s: its getter %s is not a surface function", tok, fn)
			}
			continue
		}
		if k == nil {
			continue
		}
		// An engine-served kind: its getter is routed to the engine.
		if k.Getter != fn || s.FindGetter(fn) != k {
			t.Errorf("surface kind %s: getter %q, want %s", tok, k.Getter, fn)
		}
		if wantReq := append([]string{"id"}, r.Required...); !sameSet(res.Required, wantReq) {
			t.Errorf("%s required %v, want %v", want, res.Required, wantReq)
		}
	}
	for _, k := range s.Kinds {
		if _, ok := pkg.Functions[k.Getter]; !ok && !(k.API == engine.APIOfficial && !k.IsSingleton()) {
			t.Errorf("surface kind %s routes getter %q, which is not a function", k.Token, k.Getter)
		}
	}
}

func sortedTokens[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func sameSet(a, b []string) bool {
	x, y := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	return strings.Join(x, ",") == strings.Join(y, ",")
}

func jsonEqual(t *testing.T, a, b any) bool {
	t.Helper()
	x, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Equal(x, y)
}

// sameShape compares two types by what an SDK types: the type, the
// reference, the items, the map values and the union members (a getter's
// discriminator may carry its const where the output does not).
func sameShape(a, b *pschema.TypeSpec) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if a.Type != b.Type || a.Ref != b.Ref || len(a.OneOf) != len(b.OneOf) ||
		!sameShape(a.Items, b.Items) || !sameShape(a.AdditionalProperties, b.AdditionalProperties) {
		return false
	}
	for i := range a.OneOf {
		if !sameShape(&a.OneOf[i], &b.OneOf[i]) {
			return false
		}
	}
	return true
}

// TestEveryResourceNamesItsVersion (docs/design/public-surface.md §5.2):
// every resource's description ends with the one version sentence, the
// pin's Network version, whichever API serves it.
func TestEveryResourceNamesItsVersion(t *testing.T) {
	a := generate(t)
	pkg := schemaOf(t, a.Schema)
	want := "\n\nSupported on UniFi Network " + model(t).Source.NetworkVersion + "."
	for _, tok := range sortedTokens(pkg.Resources) {
		d := pkg.Resources[tok].Description
		if !strings.HasSuffix(d, want) || strings.Count(d, "Supported on") != 1 {
			t.Errorf("%s: the description does not end with %q once: %q", tok, strings.TrimSpace(want), d)
		}
	}
}
