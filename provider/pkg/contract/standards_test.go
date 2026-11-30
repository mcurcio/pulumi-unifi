package contract

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
	"gopkg.in/yaml.v3"
)

// standardsInventoryPath is the committed machine-checked contract inventory,
// repo-root-relative (findGolden walks up to the repo root, so a docs/-rooted
// path resolves the same way as a provider/-rooted golden).
const standardsInventoryPath = "docs/api-standards.yaml"

// standardsInventory is the parsed shape of docs/api-standards.yaml — the SINGLE
// DECLARED SOURCE for the allowed module set and the secret/immutable guarantee
// lists. Both TestContractLint (the convention linter) and
// TestStandardsInventoryMatchesGolden (the doc-truth bijection) read their
// expected sets from here, so there is one declared source consumed by both, not
// two hand-maintained copies.
type standardsInventory struct {
	Version      int                 `yaml:"version"`
	Modules      []string            `yaml:"modules"`
	TokenGrammar string              `yaml:"tokenGrammar"`
	Guarantees   standardsGuarantees `yaml:"guarantees"`
}

// standardsGuarantees carries the machine-checkable claim lists. Each is bound to
// the frozen golden by the predicate helpers below (shared with the linter).
type standardsGuarantees struct {
	// ImmutableInputs: every resource that HAS an input of this name must mark it
	// replaceOnChanges in the golden.
	ImmutableInputs []string `yaml:"immutableInputs"`
	// SecretConfig: every named config variable must be secret:true in the golden.
	SecretConfig []string `yaml:"secretConfig"`
	// SecretProperties: every <typeToken>.<prop> must be secret:true on that
	// #/types entry in the golden; cross-checked against the pipeline source
	// (pass_secret_fields.secretTypeProperties).
	SecretProperties map[string][]string `yaml:"secretProperties"`
}

// loadStandardsInventory reads and parses the committed docs/api-standards.yaml.
// Like the golden it is a committed artifact and must be present; a parse error or
// an empty inventory is a hard failure.
func loadStandardsInventory(t *testing.T) standardsInventory {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), standardsInventoryPath))
	if err != nil {
		t.Fatalf("read standards inventory %s: %v", standardsInventoryPath, err)
	}
	var inv standardsInventory
	if err := yaml.Unmarshal(b, &inv); err != nil {
		t.Fatalf("unmarshal standards inventory %s: %v", standardsInventoryPath, err)
	}
	if inv.Version == 0 {
		t.Fatalf("%s: version is unset (0) — the inventory did not load", standardsInventoryPath)
	}
	if len(inv.Modules) == 0 {
		t.Fatalf("%s: modules: is empty — the inventory did not load", standardsInventoryPath)
	}
	return inv
}

// moduleSet returns the declared <module>/<version> set.
func (inv standardsInventory) moduleSet() map[string]bool {
	set := make(map[string]bool, len(inv.Modules))
	for _, m := range inv.Modules {
		set[m] = true
	}
	return set
}

// modulesInGolden returns the set of <module>/<version> segments used by every
// resource and function token in the golden.
func modulesInGolden(pkg pschema.PackageSpec) map[string]bool {
	set := map[string]bool{}
	for tok := range pkg.Resources {
		if mv := tokenModuleVersion(tok); mv != "" {
			set[mv] = true
		}
	}
	for tok := range pkg.Functions {
		if mv := tokenModuleVersion(tok); mv != "" {
			set[mv] = true
		}
	}
	return set
}

// --- Shared claim predicates (ONE implementation, used by BOTH the linter and the
// bijection) ---------------------------------------------------------------------

// secretConfigViolations returns, for each config name claimed secret, a message
// if it is missing from the golden config or is not secret:true there.
func secretConfigViolations(pkg pschema.PackageSpec, names []string) []string {
	var out []string
	for _, name := range names {
		cfg, ok := pkg.Config.Variables[name]
		if !ok {
			out = append(out, fmt.Sprintf("config %q is claimed secret but is missing from the golden config", name))
			continue
		}
		if !cfg.Secret {
			out = append(out, fmt.Sprintf("config %q must be secret:true in the golden (security regression if unflagged)", name))
		}
	}
	sort.Strings(out)
	return out
}

// secretTypePropertyViolations returns, for each claimed <typeToken>.<prop>, a
// message if the type is absent, the property is absent, or the property is not
// secret:true on that #/types entry in the golden.
func secretTypePropertyViolations(pkg pschema.PackageSpec, claims map[string][]string) []string {
	var out []string
	for _, typeTok := range sortedKeys(claims) {
		ct, ok := pkg.Types[typeTok]
		if !ok {
			out = append(out, fmt.Sprintf("secret type %q not present in golden #/types", typeTok))
			continue
		}
		for _, prop := range claims[typeTok] {
			ps, ok := ct.Properties[prop]
			if !ok {
				out = append(out, fmt.Sprintf("secret property %q missing on golden type %q", prop, typeTok))
				continue
			}
			if !ps.Secret {
				out = append(out, fmt.Sprintf("property %q on type %q must be secret:true in the golden (leaks a credential otherwise)", prop, typeTok))
			}
		}
	}
	sort.Strings(out)
	return out
}

// immutableInputViolations returns, for each claimed immutable input name, a
// message per resource that carries that input but does NOT mark it
// replaceOnChanges in the golden.
func immutableInputViolations(pkg pschema.PackageSpec, names []string) []string {
	var out []string
	for _, name := range names {
		for _, tok := range sortedKeys(pkg.Resources) {
			res := pkg.Resources[tok]
			ps, has := res.InputProperties[name]
			if !has {
				continue
			}
			if !ps.ReplaceOnChanges {
				out = append(out, fmt.Sprintf("immutable input %q on resource %q must be replaceOnChanges (in-place update would be rejected/dropped)", name, tok))
			}
		}
	}
	return out
}

// secretPropertiesPipelineMismatch cross-checks the yaml-declared secretProperties
// against the pipeline source (pass_secret_fields.secretTypeProperties) in BOTH
// directions, so the declared flag, the shipped flag, and the pipeline agree. A
// declaration the pipeline does not set, or a pipeline secret the declaration
// omits, is reported.
func secretPropertiesPipelineMismatch(declared, pipeline map[string][]string) []string {
	d := propsToSet(declared)
	p := propsToSet(pipeline)
	var out []string
	for tok, dprops := range d {
		pprops, ok := p[tok]
		if !ok {
			out = append(out, fmt.Sprintf("%s declares secret type %q which pass_secret_fields.secretTypeProperties does not carry", standardsInventoryPath, tok))
			continue
		}
		for prop := range dprops {
			if !pprops[prop] {
				out = append(out, fmt.Sprintf("%s declares %q.%q secret which the pipeline (secretTypeProperties) does not", standardsInventoryPath, tok, prop))
			}
		}
	}
	for tok, pprops := range p {
		dprops, ok := d[tok]
		if !ok {
			out = append(out, fmt.Sprintf("pipeline (secretTypeProperties) marks type %q secret but %s does not declare it", tok, standardsInventoryPath))
			continue
		}
		for prop := range pprops {
			if !dprops[prop] {
				out = append(out, fmt.Sprintf("pipeline marks %q.%q secret but %s does not declare it", tok, prop, standardsInventoryPath))
			}
		}
	}
	sort.Strings(out)
	return out
}

// secretConfigMismatch cross-checks the yaml-declared guarantees.secretConfig
// against the schema the contract emits (its secret config variables) in
// BOTH directions. Without this reverse binding, DELETING a config name from
// guarantees.secretConfig would make the check vacuously pass while the
// schema still ships it secret.
func secretConfigMismatch(inv standardsInventory, pkg pschema.PackageSpec) []string {
	declared := namesSet(inv.Guarantees.SecretConfig)
	emitted := map[string]bool{}
	for name, v := range pkg.Config.Variables {
		if v.Secret {
			emitted[name] = true
		}
	}
	var out []string
	for name := range declared {
		if !emitted[name] {
			out = append(out, fmt.Sprintf("%s declares config %q secret which the contract does not mark secret", standardsInventoryPath, name))
		}
	}
	for name := range emitted {
		if !declared[name] {
			out = append(out, fmt.Sprintf("the contract marks config %q secret but %s does not declare it in guarantees.secretConfig", name, standardsInventoryPath))
		}
	}
	sort.Strings(out)
	return out
}

// immutableInputsMismatch cross-checks the yaml-declared
// guarantees.immutableInputs against the schema the contract emits in BOTH
// directions: the names declared are exactly the inputs that every resource
// carrying one marks replaceOnChanges, among the inputs more than one
// resource carries and that are not a variant's constant (a resource's own
// identity field and a variant's discriminator are their own facts, not a
// guarantee across the API). Without the reverse binding, DELETING a name
// from guarantees.immutableInputs would stop checking it with no signal.
func immutableInputsMismatch(inv standardsInventory, pkg pschema.PackageSpec) []string {
	declared := namesSet(inv.Guarantees.ImmutableInputs)
	carriers, replaced, consts := map[string]int{}, map[string]int{}, map[string]int{}
	for _, r := range pkg.Resources {
		for name, p := range r.InputProperties {
			carriers[name]++
			if p.ReplaceOnChanges {
				replaced[name]++
			}
			if p.Const != nil {
				consts[name]++
			}
		}
	}
	emitted := map[string]bool{}
	for name, n := range carriers {
		if n > 1 && replaced[name] == n && consts[name] < n {
			emitted[name] = true
		}
	}
	var out []string
	for name := range declared {
		if !emitted[name] {
			out = append(out, fmt.Sprintf("%s declares immutable input %q which not every resource carrying it marks replaceOnChanges", standardsInventoryPath, name))
		}
	}
	for name := range emitted {
		if !declared[name] {
			out = append(out, fmt.Sprintf("every resource carrying input %q marks it replaceOnChanges, but %s does not declare it in guarantees.immutableInputs", name, standardsInventoryPath))
		}
	}
	sort.Strings(out)
	return out
}

// propsToSet turns a type->props map into type->set-of-props.
func propsToSet(m map[string][]string) map[string]map[string]bool {
	out := make(map[string]map[string]bool, len(m))
	for tok, props := range m {
		set := make(map[string]bool, len(props))
		for _, p := range props {
			set[p] = true
		}
		out[tok] = set
	}
	return out
}

// TestStandardsInventoryMatchesGolden binds docs/api-standards.yaml to the
// schema the contract emits (doc-truth, design §3.6):
//
//	(1) MODULE BIJECTION — the set of modules used by the contract's tokens equals
//	    EXACTLY the inventory's modules: list. An undeclared module (in the golden,
//	    not the yaml) AND a dead declaration (in the yaml, not the golden) both fail.
//	    This is MODULE granularity, deliberately (§4.3); the per-token census truth
//	    rests on the byte golden, not this yaml.
//	(2) CLAIM ASSERTIONS — every guarantees.immutableInputs / secretConfig /
//	    secretProperties entry is realized in the golden, delegating the
//	    per-property predicate to the SAME helpers the linter uses (one
//	    implementation). secretProperties is additionally a bijection with
//	    the contract's secret type properties.
func TestStandardsInventoryMatchesGolden(t *testing.T) {
	pkg := loadGoldenSchema(t)
	inv := loadStandardsInventory(t)

	// (1) Module bijection.
	t.Run("ModuleBijection", func(t *testing.T) {
		declared := inv.moduleSet()
		golden := modulesInGolden(pkg)
		// The schema is the contract's: every kind, the model kinds' too. The
		// lint's closed module list (ModuleWords) is the inventory's.
		closed := map[string]bool{}
		for m := range ModuleWords {
			closed[m] = true
			if !declared[m] {
				t.Errorf("the lint's closed module list (ModuleWords) has %q, which %s does not", m, standardsInventoryPath)
			}
		}
		for m := range declared {
			if !closed[m] {
				t.Errorf("%s lists module %q, which the lint's closed module list (ModuleWords) does not", standardsInventoryPath, m)
			}
		}
		for mv := range golden {
			if !declared[mv] {
				t.Errorf("module %q appears in the golden's tokens but is not declared in %s modules: (an undeclared module is a reviewed event)", mv, standardsInventoryPath)
			}
		}
		for mv := range declared {
			if !golden[mv] {
				t.Errorf("module %q is declared in %s but NO golden token uses it (a dead declaration — remove it or the surface regressed)", mv, standardsInventoryPath)
			}
		}
	})

	// (2) Claim assertions — realized in the golden.
	t.Run("ImmutableInputsRealized", func(t *testing.T) {
		for _, v := range immutableInputViolations(pkg, inv.Guarantees.ImmutableInputs) {
			t.Error(v)
		}
	})
	t.Run("SecretConfigRealized", func(t *testing.T) {
		for _, v := range secretConfigViolations(pkg, inv.Guarantees.SecretConfig) {
			t.Error(v)
		}
	})
	t.Run("SecretPropertiesRealized", func(t *testing.T) {
		for _, v := range secretTypePropertyViolations(pkg, inv.Guarantees.SecretProperties) {
			t.Error(v)
		}
	})

	// (2b) secretProperties BIJECTION against the contract (the author of
	// the schema): every secret type property it marks is declared, and every
	// declared one is marked.
	t.Run("SecretPropertiesMatchContract", func(t *testing.T) {
		marked := map[string][]string{}
		for _, tok := range sortedKeys(pkg.Types) {
			for _, p := range sortedKeys(pkg.Types[tok].Properties) {
				if pkg.Types[tok].Properties[p].Secret {
					marked[tok] = append(marked[tok], p)
				}
			}
		}
		for _, v := range secretPropertiesPipelineMismatch(inv.Guarantees.SecretProperties, marked) {
			t.Error(v)
		}
	})

	// (2c) secretConfig BIJECTION against the contract, so deleting a
	// guarantees.secretConfig entry cannot vacuously pass while the schema
	// still marks the config secret.
	t.Run("SecretConfigMatchesContract", func(t *testing.T) {
		for _, v := range secretConfigMismatch(inv, pkg) {
			t.Error(v)
		}
	})

	// (2d) immutableInputs BIJECTION against the contract, so deleting a
	// guarantees.immutableInputs entry cannot vacuously pass while the schema
	// still marks it replaceOnChanges.
	t.Run("ImmutableInputsMatchContract", func(t *testing.T) {
		for _, v := range immutableInputsMismatch(inv, pkg) {
			t.Error(v)
		}
	})
}

// namesSet turns a slice of names into a set.
func namesSet(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	return set
}
