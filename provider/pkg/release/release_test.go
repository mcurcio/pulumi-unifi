package release

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/contract"
)

func mustParse(t *testing.T, tag string) Version {
	t.Helper()
	v, err := Parse(tag)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestParse(t *testing.T) {
	if v := mustParse(t, "v1.20.3"); v != (Version{1, 20, 3}) || v.Tag() != "v1.20.3" {
		t.Errorf("Parse(v1.20.3) = %v", v)
	}
	for _, bad := range []string{"1.2.3", "v1.2", "v01.2.3", "v1.2.3-rc.1", "v1.2.3+b", "v1.2.3 ", ""} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) accepted", bad)
		}
	}
}

func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		prev, next, bump string
		ok               bool
	}{
		// From 1.0.0: breaking needs a major, additive a minor, any release a patch.
		{"v1.2.3", "v2.0.0", Major, true},
		{"v1.2.3", "v1.3.0", Major, false},
		{"v1.2.3", "v1.3.0", Minor, true},
		{"v1.2.3", "v1.2.4", Minor, false},
		{"v1.2.3", "v1.2.4", Patch, true},
		{"v1.2.3", "v1.2.4", None, true},
		{"v1.2.3", "v2.0.0", None, true}, // a larger step than needed is allowed
		// Before 1.0.0 the minor number is the compatibility boundary.
		{"v0.1.0", "v0.2.0", Major, true},
		{"v0.1.0", "v0.1.1", Major, false},
		{"v0.1.0", "v0.1.1", Minor, true},
		{"v0.1.0", "v1.0.0", Major, true},
		// The next release must follow the previous one.
		{"v1.2.3", "v1.2.3", None, false},
		{"v1.2.3", "v1.2.2", None, false},
	} {
		err := Check(mustParse(t, tc.prev), mustParse(t, tc.next), tc.bump)
		if (err == nil) != tc.ok {
			t.Errorf("Check(%s → %s, %s) = %v, want ok=%v", tc.prev, tc.next, tc.bump, err, tc.ok)
		}
	}
}

func TestPrevious(t *testing.T) {
	tags := []string{"v0.0.1", "v0.2.0", "v0.10.0", "v1.0.0-rc.1", "latest", "v0.3.0"}
	if p, ok := Previous(tags, mustParse(t, "v0.3.0")); !ok || p.Tag() != "v0.2.0" {
		t.Errorf("Previous(v0.3.0) = %v %v, want v0.2.0", p, ok)
	}
	if p, ok := Previous(tags, mustParse(t, "v1.0.0")); !ok || p.Tag() != "v0.10.0" {
		t.Errorf("Previous(v1.0.0) = %v %v, want v0.10.0", p, ok)
	}
	if _, ok := Previous(tags, mustParse(t, "v0.0.1")); ok {
		t.Error("Previous(v0.0.1): want none")
	}
}

func TestNotes(t *testing.T) {
	cl := []byte("# Changelog\n\n## [Unreleased]\n\n- next\n\n## [0.2.0] - 2026-12-01\n\n### Added\n\n- a\n\n## [0.1.0]\n\n- b\n")
	if n, ok := Notes(cl, Version{0, 2, 0}); !ok || n != "### Added\n\n- a" {
		t.Errorf("Notes(0.2.0) = %q %v", n, ok)
	}
	if n, ok := Notes(cl, Version{0, 1, 0}); !ok || n != "- b" {
		t.Errorf("Notes(0.1.0) = %q %v", n, ok)
	}
	if _, ok := Notes(cl, Version{0, 3, 0}); ok {
		t.Error("Notes(0.3.0): want no section")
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

// TestReleaseTag is make release-check: RELEASE_TAG (vX.Y.Z) against the
// previous release tag RELEASE_PREV (unset: the first release) and the
// contract at it (RELEASE_BASE, a directory holding its contract/ and
// bindings/, and RELEASE_BASE_SCHEMA, the schema its own emitter emitted,
// compared with this tree's under the borrowed descriptions of RELEASE_SPEC;
// RELEASE_TAGS, the merged tags, checks RELEASE_PREV is Previous's; a base with no contract is the contract's first introduction,
// which needs no particular step). It fails when the tag steps less than the
// contract changes since the previous release need, or when CHANGELOG.md has
// no section for the version (the release's notes). Skips without
// RELEASE_TAG.
func TestReleaseTag(t *testing.T) {
	tag := os.Getenv("RELEASE_TAG")
	if tag == "" {
		t.Skip("RELEASE_TAG unset: make release-check RELEASE_TAG=vX.Y.Z supplies it")
	}
	next, err := Parse(tag)
	if err != nil {
		t.Fatal(err)
	}
	root := repoRoot(t)
	cl, err := os.ReadFile(filepath.Join(root, "CHANGELOG.md"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := Notes(cl, next); !ok {
		t.Errorf("CHANGELOG.md has no `## [%s]` section: move the `## [Unreleased]` entries under it before tagging", next)
	}
	prevTag := os.Getenv("RELEASE_PREV")
	// The tested selection decides: the previous release is the greatest
	// merged release tag below this one (Previous); the Makefile's pick,
	// which chose the base it extracted, must agree.
	if tags, set := os.LookupEnv("RELEASE_TAGS"); set {
		want := ""
		if p, ok := Previous(strings.Fields(tags), next); ok {
			want = p.Tag()
		}
		if prevTag != want {
			t.Fatalf("the previous release is %q (the greatest merged release tag below %s), but the base was taken at %q", want, next.Tag(), prevTag)
		}
	}
	if prevTag == "" {
		t.Logf("%s is the first release", next.Tag())
		return
	}
	prev, err := Parse(prevTag)
	if err != nil {
		t.Fatal(err)
	}
	bump := None
	base := os.Getenv("RELEASE_BASE")
	if _, err := os.Stat(filepath.Join(base, contract.ContractDir, contract.ProviderFile)); base == "" || err != nil {
		t.Logf("%s has no contract (its first introduction): no contract step needed", prev.Tag())
	} else {
		b, err := contract.Load(base)
		if err != nil {
			t.Fatalf("the contract at %s: %v", prev.Tag(), err)
		}
		h, err := contract.Load(root)
		if err != nil {
			t.Fatalf("the contract: %v", err)
		}
		cs := contract.Delta(b, h)
		// The schema the previous release's own emitter emitted, against
		// this tree's: an emitter change moves the schema with no
		// contract edit (contract-first.md §7.2).
		if sp := os.Getenv("RELEASE_BASE_SCHEMA"); sp != "" {
			bs, err := os.ReadFile(sp)
			if err != nil {
				t.Fatalf("the schema at %s: %v", prev.Tag(), err)
			}
			var docs contract.Docs
			if spec := os.Getenv("RELEASE_SPEC"); spec != "" {
				sb, err := os.ReadFile(spec)
				if err != nil {
					t.Fatal(err)
				}
				if docs, err = h.ResolveDocs(sb); err != nil {
					t.Fatal(err)
				}
			}
			sc, err := contract.EmittedDelta(bs, h, docs)
			if err != nil {
				t.Fatal(err)
			}
			cs = append(cs, sc...)
		}
		var lines []string
		for _, c := range cs {
			lines = append(lines, c.String())
		}
		bump = contract.Bump(cs)
		t.Logf("contract changes since %s (%d):\n%s", prev.Tag(), len(cs), strings.Join(lines, "\n"))
	}
	if err := Check(prev, next, bump); err != nil {
		t.Error(err)
		return
	}
	t.Logf("%s: a %s step from %s, the contract changes need %s", next.Tag(), Step(prev, next), prev.Tag(), Needed(prev, bump))
}
