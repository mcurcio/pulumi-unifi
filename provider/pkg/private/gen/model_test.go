package gen

// Model-backed gates of the generated private surface (make private-check).
// They need the extracted model (UNIFI_UOS_MODEL, from `make uos-model`).
// Without it each test logs "NOT RUN (no model)" and skips; with
// UNIFI_REQUIRE_UOS_MODEL=1 (set by private-check) a skip is a failure. The
// committed goldens hold hashes and token names only (design §9).

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/private"
)

func notRun(t *testing.T, why string) {
	t.Helper()
	if os.Getenv("UNIFI_REQUIRE_UOS_MODEL") == "1" {
		t.Fatalf("NOT RUN (%s) but UNIFI_REQUIRE_UOS_MODEL=1", why)
	}
	t.Skipf("NOT RUN (%s)", why)
}

func realModel(t *testing.T) *kind.Model {
	t.Helper()
	p := os.Getenv("UNIFI_UOS_MODEL")
	if p == "" {
		notRun(t, "no model: UNIFI_UOS_MODEL unset; run make private-check")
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

func generateReal(t *testing.T) *Output {
	t.Helper()
	m := realModel(t)
	o, err := private.Load()
	if err != nil {
		t.Fatal(err)
	}
	out, err := Generate(m, o, golden(t))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const testdata = "../testdata"

// The generated private surface matches the committed digests and token
// golden, passes the private surface lint, and is deterministic.
func TestPrivateSurfaceGolden(t *testing.T) {
	out := generateReal(t)
	again := generateReal(t)
	if !bytes.Equal(out.Schema, again.Schema) || !bytes.Equal(out.Surface, again.Surface) {
		t.Fatal("two generations from the same model differ")
	}
	if err := Lint(golden(t), out.Schema, out.Surface); err != nil {
		t.Fatal(err)
	}
	// The IPv6 ACL rule variant is built and checked against the model but not
	// served on this pin: Network 10.4.57 refuses IPv6 ACL rules (slice 2
	// probe c1; private-binding.md §S2.7).
	if len(out.NotServed) != 1 || out.NotServed[0] != (NotServed{Stage: "unifi:network:AclRuleIpv6", Why: "servedFrom unset"}) {
		t.Errorf("not served: %v", out.NotServed)
	}
	// The token inventory and the digests of the one build's artifacts are
	// gated on the unified output (provider/pkg/unified TestUnifiedSurface);
	// this stage keeps the model kinds' own facts.
	want := []string{"resource:unifi:network:ApGroup", "resource:unifi:network:FirewallAppBlock", "resource:unifi:network:NetworkMembersGroup",
		"resource:unifi:network:QosRule", "resource:unifi:network:SettingNtp", "resource:unifi:network:UserGroup"}
	if strings.Join(out.Tokens, " ") != strings.Join(want, " ") {
		t.Errorf("stage tokens of the served model kinds: %v, want %v", out.Tokens, want)
	}
}
