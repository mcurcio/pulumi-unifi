// Package release holds the release rules (docs/BUILD-PLAN.md Phase 5): a
// release tag is vX.Y.Z, and its step from the previous release tag must be
// at least the step the contract changes since then need
// (docs/design/contract-first.md §7.3, classified by contract.Delta).
//
// It knows versions and the changelog's layout, never a generator or a
// runtime layer (TestLayerBoundaries).
package release

import (
	"bufio"
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Version is a release version, major.minor.patch.
type Version struct{ Major, Minor, Patch int }

var tagRe = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// Parse reads a release tag, vX.Y.Z (tools/release/version.sh accepts the
// same form): no leading zeros, no pre-release or build suffix.
func Parse(tag string) (Version, error) {
	m := tagRe.FindStringSubmatch(tag)
	if m == nil {
		return Version{}, fmt.Errorf("%q is not a release tag (vX.Y.Z, e.g. v0.1.0)", tag)
	}
	var n [3]int
	for i := range n {
		v, err := strconv.Atoi(m[i+1])
		if err != nil {
			return Version{}, fmt.Errorf("%q: %w", tag, err)
		}
		n[i] = v
	}
	return Version{n[0], n[1], n[2]}, nil
}

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

// Tag is the version's release tag.
func (v Version) Tag() string { return "v" + v.String() }

// Less orders versions.
func (v Version) Less(w Version) bool {
	if v.Major != w.Major {
		return v.Major < w.Major
	}
	if v.Minor != w.Minor {
		return v.Minor < w.Minor
	}
	return v.Patch < w.Patch
}

// The steps, smallest first.
const (
	None  = "none"
	Patch = "patch"
	Minor = "minor"
	Major = "major"
)

var rank = map[string]int{None: 0, Patch: 1, Minor: 2, Major: 3}

// Step is the step from prev to next: Major, Minor or Patch; None when next
// is not greater than prev.
func Step(prev, next Version) string {
	switch {
	case !prev.Less(next):
		return None
	case next.Major != prev.Major:
		return Major
	case next.Minor != prev.Minor:
		return Minor
	default:
		return Patch
	}
}

// Needed is the step a release after prev needs for changes of the given
// bump (contract.Bump: major, minor, patch, none). Every release steps by at
// least a patch. Before 1.0.0 (SemVer §4) the minor number is the
// compatibility boundary: a breaking change needs a minor step, an additive
// one a patch; from 1.0.0, breaking needs a major and additive a minor.
func Needed(prev Version, bump string) string {
	need := bump
	if prev.Major == 0 {
		switch bump {
		case Major:
			need = Minor
		case Minor:
			need = Patch
		}
	}
	if rank[need] < rank[Patch] {
		need = Patch
	}
	return need
}

// Check fails when next is not greater than prev, or steps less than the
// changes since prev need.
func Check(prev, next Version, bump string) error {
	step := Step(prev, next)
	if step == None {
		return fmt.Errorf("%s does not follow the previous release %s", next.Tag(), prev.Tag())
	}
	if need := Needed(prev, bump); rank[step] < rank[need] {
		return fmt.Errorf("%s is a %s step from %s, but the contract changes since then are %s and need a %s step at least",
			next.Tag(), step, prev.Tag(), bump, need)
	}
	return nil
}

// Previous is the greatest release tag in tags below next; ok is false when
// there is none (the first release). Tags that are not release tags are
// ignored.
func Previous(tags []string, next Version) (prev Version, ok bool) {
	for _, t := range tags {
		v, err := Parse(strings.TrimSpace(t))
		if err != nil || !v.Less(next) {
			continue
		}
		if !ok || prev.Less(v) {
			prev, ok = v, true
		}
	}
	return prev, ok
}

// Notes is the body of the changelog's section for v (the lines under its
// `## [X.Y.Z]` heading, up to the next `## ` heading); ok is false when the
// changelog has no such section.
func Notes(changelog []byte, v Version) (notes string, ok bool) {
	head := "## [" + v.String() + "]"
	var b strings.Builder
	in := false
	sc := bufio.NewScanner(bytes.NewReader(changelog))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "## ") {
			if in {
				break
			}
			if line == head || strings.HasPrefix(line, head+" ") {
				in, ok = true, true
			}
			continue
		}
		if in {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return strings.TrimSpace(b.String()), ok
}
