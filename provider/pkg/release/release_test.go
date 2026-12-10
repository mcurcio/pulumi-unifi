package release

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/contract"
)

func TestParseCommit(t *testing.T) {
	for _, tc := range []struct {
		msg  string
		want Commit
	}{
		{"feat: a new kind", Commit{Type: "feat"}},
		{"fix(dns): a record's ttl", Commit{Type: "fix", Scope: "dns"}},
		{"feat(acl)!: rules move to the acl module", Commit{Type: "feat", Scope: "acl", Breaking: true}},
		{"refactor!: drop the PRIVATE switch", Commit{Type: "refactor", Breaking: true}},
		{"feat: x\n\nbody\n\nBREAKING CHANGE: the token moved", Commit{Type: "feat", Breaking: true}},
		{"fix: x\n\nBREAKING-CHANGE: ids lose their prefix", Commit{Type: "fix", Breaking: true}},
		{"fix: x\r\n\r\nBREAKING CHANGE: CRLF line ends", Commit{Type: "fix", Breaking: true}},
		// A squash-merge's commit is its pull request title, (#n) appended.
		{"feat(qos)!: one provider, one API (#6)", Commit{Type: "feat", Scope: "qos", Breaking: true}},
		{"build(deps): bump the pinned spec to 10.5.67", Commit{Type: "build", Scope: "deps"}},
		// Not a Conventional Commit header: no type; a breaking note still counts.
		{"Merge pull request #4 from mcurcio/contract/api-stability", Commit{}},
		{"Merge pull request #6\n\nBREAKING CHANGE: tokens moved", Commit{Breaking: true}},
		{"feat:no space after the colon", Commit{}},
		{"Feat: capitalised", Commit{Type: "Feat"}},
		// The header only: a `!` in the body is no marker, nor is the word in the subject.
		{"docs: say BREAKING CHANGE: in a subject", Commit{Type: "docs"}},
		{"Revert \"feat: a new kind\"\n\nThis reverts commit 1f0f1a1.", Commit{Revert: true}},
	} {
		if got := ParseCommit(tc.msg); got != tc.want {
			t.Errorf("ParseCommit(%q) = %+v, want %+v", tc.msg, got, tc.want)
		}
	}
}

// TestCommitDeclares: the step each kind of commit declares, as
// semantic-release's analyzer reads it with .releaserc.json's rules.
func TestCommitDeclares(t *testing.T) {
	for msg, want := range map[string]string{
		"feat: a new kind":                             Minor,
		"feat(dns): a new record type":                 Minor,
		"fix: a crash":                                 Patch,
		"perf: fewer reads":                            Patch,
		"build(deps): bump the pinned installer":       Patch,
		"build: a Makefile target":                     None,
		"chore: tidy":                                  None,
		"docs: the migration page":                     None,
		"ci: semantic-release":                         None,
		"test: a gate":                                 None,
		"refactor: one runtime":                        None,
		"style: gofmt":                                 None,
		"feat!: tokens move to domain modules":         Major,
		"chore!: drop a config key":                    Major,
		"docs: x\n\nBREAKING CHANGE: a footer counts":  Major,
		"feat(dns)!: rename ARecord (#12)":             Major,
		"Revert \"fix: x\"\n\nThis reverts commit ab.": Patch,
		"Merge pull request #1 from mcurcio/docs":      None,
		"Feat: capitalised types are no type":          None,
		"chore(release): 1.0.0 [skip ci]\n\nnotes":     None,
		"build(deps)!: drop a pinned input":            Major,
	} {
		if got := ParseCommit(msg).Declares(); got != want {
			t.Errorf("%q releases %s, want %s", msg, got, want)
		}
	}
}

// TestCheck: the range's declared step must cover the contract's bump for
// every class (contract.Bump: major for breaking, minor for additive, patch
// for compatible, none for no change).
func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		need string
		msgs []string
		ok   bool
	}{
		{None, nil, true},
		{None, []string{"chore: x"}, true},
		{Patch, []string{"chore: x"}, false},
		{Patch, []string{"docs: x", "fix: y"}, true},
		{Patch, []string{"feat: y"}, true},
		{Minor, []string{"fix: y"}, false},
		{Minor, []string{"chore: a", "feat(dns): b"}, true},
		{Minor, []string{"refactor!: c"}, true},
		{Major, []string{"feat: a", "fix: b"}, false},
		{Major, []string{"feat: a", "fix!: b"}, true},
		{Major, []string{"feat: a\n\nBREAKING CHANGE: b"}, true},
		{Major, nil, false},
		// A squash-merge: the title alone.
		{Major, []string{"feat(acl)!: one API (#6)"}, true},
		{Major, []string{"feat(acl): one API (#6)"}, false},
		{Minor, []string{"Merge pull request #6 from mcurcio/x"}, false},
	} {
		err := Check(tc.need, "the commits", tc.msgs)
		if (err == nil) != tc.ok {
			t.Errorf("Check(%s, %q) = %v, want ok=%v", tc.need, tc.msgs, err, tc.ok)
		}
	}
}

// TestContractBumpsAreSteps: contract.Bump speaks this package's steps, so
// its answer can be compared with a range's.
func TestContractBumpsAreSteps(t *testing.T) {
	for class, want := range map[string]string{"": None, contract.Compatible: Patch, contract.Additive: Minor, contract.Breaking: Major} {
		var cs []contract.Change
		if class != "" {
			cs = []contract.Change{{Class: class}}
		}
		if got := contract.Bump(cs); got != want {
			t.Errorf("contract.Bump(%s) = %q, want %q", class, got, want)
		}
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, f, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Join(filepath.Dir(f), "..", "..", "..")
}

// TestReleaseRulesMatchReleaserc: what Declares reads is what
// semantic-release runs with: .releaserc.json's analyzer takes the
// conventionalcommits preset, and each of its releaseRules for a commit type
// releases what Declares says that type declares (a rule with no type, such
// as a 0.x line's `{breaking: true, release: minor}`, maps a declaration to
// a version and is not compared: docs/RELEASING.md).
func TestReleaseRulesMatchReleaserc(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot(t), ".releaserc.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rc struct {
		Branches []string          `json:"branches"`
		Plugins  []json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(b, &rc); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rc.Branches, []string{"main"}) {
		t.Errorf("branches = %v, want [main]", rc.Branches)
	}
	var found bool
	for _, raw := range rc.Plugins {
		var entry []json.RawMessage
		if json.Unmarshal(raw, &entry) != nil || len(entry) != 2 {
			continue
		}
		var name string
		_ = json.Unmarshal(entry[0], &name)
		if name != "@semantic-release/commit-analyzer" {
			continue
		}
		found = true
		var cfg struct {
			Preset       string `json:"preset"`
			ReleaseRules []struct {
				Type, Scope, Release string
				Breaking, Revert     bool
			} `json:"releaseRules"`
		}
		if err := json.Unmarshal(entry[1], &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.Preset != "conventionalcommits" {
			t.Errorf("the analyzer's preset is %q, want conventionalcommits (the patterns ParseCommit uses)", cfg.Preset)
		}
		deps := false
		for _, r := range cfg.ReleaseRules {
			if r.Type == "" {
				t.Logf("releaseRules %+v maps a declaration to a version: not compared", r)
				continue
			}
			c := Commit{Type: r.Type, Scope: r.Scope, Breaking: r.Breaking, Revert: r.Revert}
			if got := c.Declares(); got != r.Release {
				t.Errorf(".releaserc.json releases %+v as %s, but Declares says %s: change both", r, r.Release, got)
			}
			deps = deps || r.Type == "build" && r.Scope == "deps" && r.Release == Patch
		}
		if !deps {
			t.Error(".releaserc.json has no `build(deps)` patch rule, but Declares counts one as a patch")
		}
	}
	if !found {
		t.Error(".releaserc.json configures no @semantic-release/commit-analyzer")
	}
}

// TestContractDelta is make contract-delta (docs/design/contract-first.md
// §7.2): the contract at the base (CONTRACT_BASE, a directory holding the
// base's contract/ and bindings/; CONTRACT_BASE_SCHEMA, the schema the
// base's own emitter emitted, compared with this tree's under the borrowed
// descriptions of CONTRACT_SPEC) against the working tree's, every change
// logged by class. It fails on a rename without an alias (always), and when
// the Conventional Commits of the range (CONTRACT_COMMITS, a file of
// NUL-separated messages, base..HEAD) declare a smaller release than the
// changes need; with CONTRACT_PR_TITLE (a pull request), when its title
// does, since a squash-merge releases by its title alone. Skips without a
// base (local dev) or when the base has no contract (first introduction).
// The release job runs it against the previous release tag before
// semantic-release does (docs/RELEASING.md).
func TestContractDelta(t *testing.T) {
	dir := os.Getenv("CONTRACT_BASE")
	if dir == "" {
		t.Skip("CONTRACT_BASE unset: make contract-delta CONTRACT_BASE_REF=<ref> supplies the base")
	}
	if _, err := os.Stat(filepath.Join(dir, contract.ContractDir, contract.ProviderFile)); err != nil {
		t.Skipf("the base has no contract (first introduction): %v", err)
	}
	base, err := contract.Load(dir)
	if err != nil {
		t.Fatalf("the base contract: %v", err)
	}
	head, err := contract.Load(repoRoot(t))
	if err != nil {
		t.Fatalf("the contract: %v", err)
	}
	cs := contract.Delta(base, head)
	// The schema the base's own emitter emitted, against this tree's: an
	// emitter change moves the schema with no contract edit.
	if sp := os.Getenv("CONTRACT_BASE_SCHEMA"); sp != "" {
		bs, err := os.ReadFile(sp)
		if err != nil {
			t.Fatalf("the base schema: %v", err)
		}
		var docs contract.Docs
		if spec := os.Getenv("CONTRACT_SPEC"); spec != "" {
			sb, err := os.ReadFile(spec)
			if err != nil {
				t.Fatal(err)
			}
			if docs, err = head.ResolveDocs(sb); err != nil {
				t.Fatal(err)
			}
		}
		sc, err := contract.EmittedDelta(bs, head, docs)
		if err != nil {
			t.Fatal(err)
		}
		cs = append(cs, sc...)
	} else {
		t.Log("CONTRACT_BASE_SCHEMA unset: the emitted schemas are not compared")
	}
	count := map[string]int{}
	for _, c := range cs {
		count[c.Class]++
		t.Log(c)
		if c.Unacknowledgeable {
			t.Errorf("%s (no commit makes this pass)", c)
		}
	}
	need := contract.Bump(cs)
	t.Logf("contract delta: %d breaking, %d additive, %d compatible: needs %s", count[contract.Breaking], count[contract.Additive], count[contract.Compatible], describe(need))

	path := os.Getenv("CONTRACT_COMMITS")
	if path == "" {
		t.Fatal("CONTRACT_COMMITS unset: make contract-delta writes the range's commit messages")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var msgs []string
	for _, m := range strings.Split(string(raw), "\x00") {
		if m = strings.TrimSpace(m); m != "" {
			msgs = append(msgs, m)
		}
	}
	rng := os.Getenv("CONTRACT_RANGE")
	t.Logf("the %d commits of %s declare %s", len(msgs), rng, describe(Declared(msgs)))
	if err := Check(need, "the commits of "+rng, msgs); err != nil {
		t.Error(err)
	}
	if title, ok := os.LookupEnv("CONTRACT_PR_TITLE"); ok {
		t.Logf("the pull request title %q declares %s", title, describe(Declared([]string{title})))
		if err := Check(need, "the pull request title (a squash-merge releases by it alone)", []string{title}); err != nil {
			t.Error(err)
		}
	}
}
