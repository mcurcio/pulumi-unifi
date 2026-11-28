package uos

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// keyInArgv matches an X-API-Key header whose value is expanded from a shell
// variable on the command line (curl -H "X-API-KEY: $KEY"). Such a key sits
// in the process list (ps, /proc/<pid>/cmdline) for as long as the command
// runs. Feed the header on stdin instead (printf ... | curl -H @-).
var keyInArgv = regexp.MustCompile(`(?i)x-api-key:\s*\$`)

// secretFlagInArgv matches a key or password handed to a command as a flag
// from a shell variable (uosboot -password "$P", --api-key=$KEY). The headless
// bootstrap generates the throwaway owner's password inside test/live/uosboot
// and returns the key on stdout, so neither is ever a flag.
var secretFlagInArgv = regexp.MustCompile(`(?i)\s--?(api-?key|password|passwd|pass)[ =]+["']?\$`)

// liveScripts are the scripts that hold the live key or the owner's password:
// the gate fails if any of them is no longer scanned (renamed, untracked).
var liveScripts = []string{"test/live/lib.sh", "test/e2e/run.sh", "test/e2e-private/run.sh"}

// TestNoKeyOnCommandLine fails if a tracked shell script or Makefile passes the
// API key in a command's arguments. The live harness mints a throwaway key at
// boot (test/live/uosboot) and keeps it in the environment or on stdin only
// (docs/design/private-binding.md §S2.10).
func TestNoKeyOnCommandLine(t *testing.T) {
	pin, err := FindRepoFile("uos/pin.env")
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(filepath.Dir(pin))
	out, err := exec.Command("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v (this gate needs git)", err)
	}
	scanned := map[string]bool{}
	for _, f := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		base := filepath.Base(f)
		if !strings.HasSuffix(f, ".sh") && base != "Makefile" && !strings.HasSuffix(f, ".mk") {
			continue
		}
		fh, err := os.Open(filepath.Join(root, f))
		if err != nil {
			continue // deleted in the worktree
		}
		scanned[f] = true
		sc := bufio.NewScanner(fh)
		for n := 1; sc.Scan(); n++ {
			line := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(line, "#") {
				continue
			}
			if keyInArgv.MatchString(line) {
				t.Errorf("%s:%d passes the API key on a command line; feed the header on stdin (curl -H @-)", f, n)
			}
			if secretFlagInArgv.MatchString(line) {
				t.Errorf("%s:%d passes a key or password as a command-line flag; keep it in the environment or on stdin", f, n)
			}
		}
		fh.Close()
	}
	for _, f := range liveScripts {
		if !scanned[f] {
			t.Errorf("%s holds the live key but was not scanned (renamed or untracked?)", f)
		}
	}
}

// TestSecretPatterns pins what the two argv patterns catch and allow.
func TestSecretPatterns(t *testing.T) {
	for _, bad := range []string{
		`curl -H "X-API-KEY: $UNIFI_APIKEY" "$url"`,
		`"$bin" -password "$PASS"`,
		`uosboot --api-key=$KEY`,
	} {
		if !keyInArgv.MatchString(bad) && !secretFlagInArgv.MatchString(bad) {
			t.Errorf("not caught: %s", bad)
		}
	}
	for _, ok := range []string{
		`printf 'X-API-KEY: %s\n' "$UNIFI_APIKEY" | curl -sk -H @- "$url"`,
		`UNIFI_APIKEY=$("$bin" -host "$LIVE_ADDR")`,
		`go test -count=1 -v -timeout 15m -run TestPrivateE2E .`,
	} {
		if keyInArgv.MatchString(ok) || secretFlagInArgv.MatchString(ok) {
			t.Errorf("false positive: %s", ok)
		}
	}
}
