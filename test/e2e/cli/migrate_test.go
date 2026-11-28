//go:build e2e_cli

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// migration is the live proof of docs/design/public-surface.md §3.3 and §8
// step 7: a stack created by the provider built BEFORE the one public surface
// (its plugin and SDK: E2E_OLD_BIN, E2E_OLD_VENV; test/e2e/run.sh builds them
// from E2E_MIGRATE_FROM) holds the old tokens and the old ids
// (official:<site>, private:<id>). The one plugin and SDK then run over the
// same stack: `pulumi up` must create, replace, delete and update nothing
// (the aliases move every resource to its new token in place); `pulumi
// refresh` rewrites the ids to their canonical form; a preview after that
// finds no change; and an import works from a legacy id, an id and a natural
// key.
func migration(t *testing.T, p *cli, a *api, base map[string]string, work, prefix string, destroyed map[string]bool) {
	oldBin, oldVenv := os.Getenv("E2E_OLD_BIN"), os.Getenv("E2E_OLD_VENV")
	if oldBin == "" || oldVenv == "" {
		if os.Getenv("E2E_REQUIRE_MIGRATION") == "1" {
			t.Fatal("NOT RUN (E2E_OLD_BIN/E2E_OLD_VENV unset) but E2E_REQUIRE_MIGRATION=1")
		}
		t.Skip("NOT RUN: no pre-change provider (set E2E_MIGRATE_FROM for test/e2e/run.sh)")
	}
	prog := filepath.Join(work, "migrate")
	copyDir(t, "migrate", prog)
	// The old phase: the pre-change plugin and SDK first on PATH.
	oldEnv := withPath(p.env, oldBin, filepath.Join(oldVenv, "bin"))
	oldP := &cli{t: t, bin: p.bin, dir: prog, logs: p.logs, env: oldEnv}
	newP := &cli{t: t, bin: p.bin, dir: prog, logs: p.logs, env: p.env}

	cfg := map[string]string{"unifi-e2e-migrate:prefix": prefix}
	for k, v := range base {
		if strings.HasPrefix(k, "unifi:") {
			cfg[k] = v
		}
	}
	oldP.must("stack", "init", "migrate")
	keys := make([]string, 0, len(cfg))
	for k := range cfg {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		oldP.must("config", "set", "-s", "migrate", k, cfg[k])
	}

	// 1. The pre-change provider creates the stack.
	oldP.must("up", "--yes", "--skip-preview", "-s", "migrate")
	ids := stackIDs(t, oldP, "migrate")
	st := oldP.must("stack", "export", "-s", "migrate")
	for _, tok := range []string{"unifi:sites/v1:AclRuleIpv4", "unifi:sites/v1:AclRuleOrdering", "unifi:sites/v1:DnsARecord",
		"unifi:network:QosRule", "unifi:network:UserGroup"} {
		if !strings.Contains(st, "::"+tok+"::") {
			t.Fatalf("the pre-change state holds no %s (is E2E_OLD_BIN the pre-change plugin?)", tok)
		}
	}
	if ids["order"] != "official:"+a.site || !strings.HasPrefix(ids["qos"], "private:") || !strings.HasPrefix(ids["profile"], "private:") {
		t.Fatalf("pre-change ids %v: want official:<site> and private:<id>", ids)
	}
	t.Logf("pre-change stack: %v", ids)

	// 2. The one provider over the same stack: no create, replace, delete or
	// update, only the alias moves.
	for _, s := range steps(t, newP.must("preview", "--json", "-s", "migrate")) {
		if s.Op != "same" {
			t.Errorf("preview with the new SDK: %s %s; want same (an alias move)", s.Op, s.URN)
		}
	}
	newP.must("preview", "--expect-no-changes", "-s", "migrate")
	out := newP.must("up", "--yes", "--skip-preview", "--expect-no-changes", "-s", "migrate")
	if m := regexp.MustCompile(`[1-9]\d* (created|replaced|deleted|updated)`).FindString(out); m != "" {
		t.Errorf("up with the new SDK: %s\n%s", m, tail(out, 20))
	}
	st = newP.must("stack", "export", "-s", "migrate")
	for _, tok := range []string{"unifi:acl:Ipv4Rule", "unifi:acl:RuleOrdering", "unifi:dns:ARecord", "unifi:qos:Rule", "unifi:qos:BandwidthProfile"} {
		if !strings.Contains(st, "::"+tok+"::") {
			t.Errorf("after up the state holds no %s", tok)
		}
	}
	for _, tok := range []string{"unifi:sites/v1:", "unifi:network:QosRule", "unifi:network:UserGroup"} {
		if strings.Contains(st, "::"+tok) {
			t.Errorf("after up the state still holds a %s URN", tok)
		}
	}
	if got := stackIDs(t, newP, "migrate"); !equalIDs(got, ids) {
		t.Errorf("ids changed by the up: %v -> %v (the same objects, ids normalized only by refresh)", ids, got)
	}

	// 3. refresh normalizes the ids; then nothing to change.
	newP.must("refresh", "--yes", "--skip-preview", "-s", "migrate")
	norm := resourceIDs(t, newP, "migrate")
	want := map[string]string{"order": a.site, "qos": strings.TrimPrefix(ids["qos"], "private:"),
		"profile": strings.TrimPrefix(ids["profile"], "private:"), "rule": ids["rule"], "rec": ids["rec"]}
	for k, v := range want {
		if norm[k] != v {
			t.Errorf("after refresh %s has id %q, want the canonical %q", k, norm[k], v)
		}
	}
	newP.must("preview", "--expect-no-changes", "-s", "migrate")
	newP.must("up", "--yes", "--skip-preview", "--expect-no-changes", "-s", "migrate")

	// 4. Import a QoS rule from a legacy id, an id and its natural key (a
	// throwaway stack, released, never destroyed).
	newP.must("stack", "init", "migimp")
	defer newP.run("stack", "rm", "migimp", "--force", "--yes")
	for _, k := range keys {
		newP.must("config", "set", "-s", "migimp", k, cfg[k])
	}
	for i, id := range []string{"private:" + want["qos"], want["qos"], prefix + "-mig-qos"} {
		name := []string{"by-legacy-id", "by-id", "by-name"}[i]
		newP.must("import", "unifi:qos:Rule", name, id, "--yes", "--protect=false", "--generate-code=false", "--skip-preview", "-s", "migimp")
		if got := resourceIDs(t, newP, "migimp")[name]; got != want["qos"] {
			t.Errorf("import %s from %q: id %q, want %q", name, id, got, want["qos"])
		}
	}

	// 5. The one provider destroys what the pre-change one created.
	newP.must("destroy", "--yes", "--skip-preview", "-s", "migrate")
	destroyed["migrate"] = true
	if _, ok := a.rule(ids["rule"]); ok {
		t.Errorf("rule %s still on the controller after destroy", ids["rule"])
	}
	newP.must("stack", "rm", "migrate", "--yes")
}

func withPath(env []string, dirs ...string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			kv = "PATH=" + strings.Join(dirs, string(os.PathListSeparator)) + string(os.PathListSeparator) + v
		}
		out = append(out, kv)
	}
	return out
}

func stackIDs(t *testing.T, p *cli, stack string) map[string]string {
	t.Helper()
	var o struct {
		IDs map[string]string `json:"ids"`
	}
	if err := json.Unmarshal([]byte(p.must("stack", "output", "--json", "-s", stack)), &o); err != nil {
		t.Fatal(err)
	}
	return o.IDs
}

// resourceIDs returns the stored id of every resource in the stack's state,
// by its logical name.
func resourceIDs(t *testing.T, p *cli, stack string) map[string]string {
	t.Helper()
	var st struct {
		Deployment struct {
			Resources []struct {
				URN, ID string
			} `json:"resources"`
		} `json:"deployment"`
	}
	if err := json.Unmarshal([]byte(p.must("stack", "export", "-s", stack)), &st); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range st.Deployment.Resources {
		if i := strings.LastIndex(r.URN, "::"); i >= 0 {
			out[r.URN[i+2:]] = r.ID
		}
	}
	return out
}

func equalIDs(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
