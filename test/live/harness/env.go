package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Env returns the environment variable name or fails the test, naming the
// make target that sets it (hint).
func Env(t testing.TB, name, hint string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Fatalf("%s is not set; run this through %s", name, hint)
	}
	return v
}

// ChildEnv is os.Environ() without the provider variables other than the
// key (UNIFI_API_HOST, UNIFI_SITEID, UNIFI_ALLOW_INSECURE), so a developer's
// own controller settings never reach the throwaway controller: every stack
// sets them in its config.
func ChildEnv() []string {
	drop := map[string]bool{"UNIFI_API_HOST": true, "UNIFI_SITEID": true, "UNIFI_ALLOW_INSECURE": true}
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !drop[name] {
			out = append(out, kv)
		}
	}
	return out
}

// WithPath returns env with dirs prepended to its PATH.
func WithPath(env []string, dirs ...string) []string {
	out := make([]string, 0, len(env)+1)
	path := ""
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			path = strings.TrimPrefix(kv, "PATH=")
			continue
		}
		out = append(out, kv)
	}
	return append(out, "PATH="+strings.Join(append(dirs, path), string(os.PathListSeparator)))
}

// ScrubKey replaces every occurrence of key in s; an empty key leaves s as
// it is.
func ScrubKey(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "[redacted]")
}

// CopyDir copies the regular files of src (not its subdirectories) into dst.
func CopyDir(t testing.TB, src, dst string) {
	t.Helper()
	ents, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
