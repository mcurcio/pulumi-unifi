package harness

import (
	"encoding/json"
	"sort"
	"strings"
)

// Field reads a dotted path out of a decoded JSON object.
func Field(o map[string]any, path string) (any, bool) {
	var cur any = o
	for _, p := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[p]; !ok {
			return nil, false
		}
	}
	return cur, true
}

// Reporter is what Expect reports to (a *testing.T, or a probe that only
// records whether anything differed).
type Reporter interface {
	Helper()
	Errorf(format string, args ...any)
}

// Expect checks o at dotted wire paths, comparing JSON encodings. A nil want
// means absent or null.
func Expect(t Reporter, what string, o map[string]any, want map[string]any) {
	t.Helper()
	paths := make([]string, 0, len(want))
	for p := range want {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		got, ok := Field(o, p)
		w := want[p]
		if w == nil {
			if ok && got != nil {
				t.Errorf("%s: %s = %v, want absent or null", what, p, got)
			}
			continue
		}
		wj, _ := json.Marshal(w)
		gj, _ := json.Marshal(got)
		if !ok || string(wj) != string(gj) {
			t.Errorf("%s: %s = %s (present %v), want %s", what, p, gj, ok, wj)
		}
	}
}
