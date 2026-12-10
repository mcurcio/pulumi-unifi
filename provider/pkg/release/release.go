// Package release holds the release rule (docs/RELEASING.md): semantic-release
// cuts a release on every merge to main, and the Conventional Commits of the
// merged range decide its step. This package reads a commit message the way
// semantic-release's parser does (.releaserc.json: the conventionalcommits
// preset) and says whether what a range declares covers what its contract
// changes need (docs/design/contract-first.md §7.3, classified by
// contract.Delta and contract.Bump): a breaking change needs a breaking
// marker, an additive one at least a feat, a compatible one at least a fix.
//
// The rule is on the declaration, not on the version number: how
// semantic-release maps a breaking marker to a version (a major, or a minor
// if the owner keeps the 0.x line, docs/RELEASING.md) does not change what
// the commits must declare.
//
// It knows commit messages and steps, never git, a generator, the contract
// or a runtime layer (TestLayerBoundaries); its gate test (make
// contract-delta) hands it the contract's bump and the range's messages.
package release

import (
	"fmt"
	"regexp"
	"strings"
)

// The steps, smallest first: the strings contract.Bump returns and
// semantic-release's release types.
const (
	None  = "none"
	Patch = "patch"
	Minor = "minor"
	Major = "major"
)

var rank = map[string]int{None: 0, Patch: 1, Minor: 2, Major: 3}

// Max is the larger of two steps.
func Max(a, b string) string {
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// Commit is a commit message as the conventionalcommits preset parses it.
type Commit struct {
	// Type and Scope are the header's (`type(scope)!: subject`); empty when
	// the header is not a Conventional Commit.
	Type, Scope string
	// Breaking: the header's `!`, or a `BREAKING CHANGE` / `BREAKING-CHANGE`
	// note in the body or footer (counted even under a header that is not a
	// Conventional Commit, as the parser does).
	Breaking bool
	// Revert: git's `Revert "<header>"` ... `This reverts commit <sha>.`
	Revert bool
}

var (
	// The preset's headerPattern and breakingHeaderPattern, its note
	// keywords and its revertPattern (conventional-changelog-
	// conventionalcommits 9, conventional-commits-parser 6).
	headerRe   = regexp.MustCompile(`^(\w*)(?:\((.*)\))?(!?): (.*)$`)
	noteRe     = regexp.MustCompile(`^[\s|*]*(BREAKING CHANGE|BREAKING-CHANGE)[:\s]+`)
	revertRe   = regexp.MustCompile(`(?i)^(?:Revert|revert:)\s"?([\s\S]+?)"?\s*This reverts commit (\w*)\.`)
	newlinesRe = regexp.MustCompile(`\r\n?`)
)

// ParseCommit reads one commit message (header, then an optional body and
// footer), or a squash-merge's pull request title alone.
func ParseCommit(msg string) Commit {
	msg = strings.TrimSpace(newlinesRe.ReplaceAllString(msg, "\n"))
	header, body, _ := strings.Cut(msg, "\n")
	var c Commit
	if m := headerRe.FindStringSubmatch(header); m != nil {
		c.Type, c.Scope, c.Breaking = m[1], m[2], m[3] == "!"
	}
	for _, line := range strings.Split(body, "\n") {
		if noteRe.MatchString(line) {
			c.Breaking = true
		}
	}
	c.Revert = revertRe.MatchString(msg)
	return c
}

// Declares is the step one commit declares, as the commit analyzer reads it
// (its default rules, and .releaserc.json's `build(deps)`, a dependency or
// pin bump, as a patch; TestReleaseRulesMatchReleaserc ties the two): a
// breaking marker a major, a feat a minor, a fix, a perf, a revert or a
// build(deps) a patch. `chore`, `docs`, `ci`, `test`, `refactor`, `build`
// and any message that is not a Conventional Commit (a merge commit's
// "Merge pull request ...") declare nothing.
func (c Commit) Declares() string {
	switch {
	case c.Breaking:
		return Major
	case c.Type == "feat":
		return Minor
	case c.Type == "fix", c.Type == "perf", c.Revert, c.Type == "build" && c.Scope == "deps":
		return Patch
	}
	return None
}

// Declared is the step a range of commit messages declares: the largest any
// one does. (semantic-release also drops a commit reverted inside the same
// range; Declared counts both, which only matters when the revert undoes
// the contract change too.)
func Declared(msgs []string) string {
	step := None
	for _, m := range msgs {
		step = Max(step, ParseCommit(m).Declares())
	}
	return step
}

// What a step's marker is, for the messages.
var marker = map[string]string{
	Major: "a breaking marker (`type!:` or a `BREAKING CHANGE:` footer)",
	Minor: "a `feat` (or a breaking marker)",
	Patch: "a `fix` or `perf` (or a `feat`, or a breaking marker)",
}

// Check fails when what declares the release (the range's commits, or a
// squash-merge's title) declares a smaller step than need, the step the
// contract changes in that range need (contract.Bump).
func Check(need string, what string, msgs []string) error {
	if rank[need] <= rank[None] {
		return nil
	}
	if got := Declared(msgs); rank[got] < rank[need] {
		return fmt.Errorf("%s: %s, but the contract changes need %s: add %s, or revert the change",
			what, describe(got), describe(need), marker[need])
	}
	return nil
}

func describe(step string) string {
	if step == None {
		return "no release"
	}
	return "a " + step + " release"
}
