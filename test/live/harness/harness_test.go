package harness

import (
	"strings"
	"testing"
)

func TestScrubKey(t *testing.T) {
	if got := ScrubKey("a k3y b k3y", "k3y"); got != "a [redacted] b [redacted]" {
		t.Errorf("ScrubKey = %q", got)
	}
	if got := ScrubKey("a b", ""); got != "a b" {
		t.Errorf("empty key changed the text: %q", got)
	}
}

func TestField(t *testing.T) {
	o := map[string]any{"a": map[string]any{"b": 1.0}, "c": nil}
	if v, ok := Field(o, "a.b"); !ok || v != 1.0 {
		t.Errorf("a.b = %v %v", v, ok)
	}
	if _, ok := Field(o, "a.x"); ok {
		t.Error("a.x found")
	}
}

func TestWithPath(t *testing.T) {
	env := WithPath([]string{"X=1", "PATH=/usr/bin"}, "/a", "/b")
	if got := env[len(env)-1]; got != "PATH=/a:/b:/usr/bin" {
		t.Errorf("PATH = %q", got)
	}
	if strings.Count(strings.Join(env, "\n"), "PATH=") != 1 {
		t.Errorf("PATH twice: %v", env)
	}
}

func TestChildEnvDropsControllerSettings(t *testing.T) {
	t.Setenv("UNIFI_API_HOST", "real.example")
	t.Setenv("UNIFI_SITEID", "real")
	t.Setenv("UNIFI_ALLOW_INSECURE", "true")
	for _, kv := range ChildEnv() {
		for _, bad := range []string{"UNIFI_API_HOST=", "UNIFI_SITEID=", "UNIFI_ALLOW_INSECURE="} {
			if strings.HasPrefix(kv, bad) {
				t.Errorf("ChildEnv kept %s", bad)
			}
		}
	}
}
