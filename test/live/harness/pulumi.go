package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// CLI runs the Pulumi CLI in one program directory with one isolated Pulumi
// home and file backend.
type CLI struct {
	T   testing.TB
	Bin string   // the Pulumi CLI binary
	Dir string   // the program copy the CLI runs in
	Env []string // the child environment (ChildEnv plus the Pulumi variables)
	Log string   // the transcript file (appended, key-scrubbed)
	// Secret is scrubbed from every transcript (the minted key).
	Secret string
}

// NewCLI copies the program in progSrc to <work>/<name>, gives it a Pulumi
// home and file backend under work and returns a CLI over it. The child
// environment is ChildEnv plus extraEnv; the transcript is <work>/pulumi.log.
func NewCLI(t testing.TB, bin, work, progSrc, name string, extraEnv ...string) *CLI {
	t.Helper()
	prog := filepath.Join(work, name)
	CopyDir(t, progSrc, prog)
	home, state := filepath.Join(work, "pulumi-home"), filepath.Join(work, "state")
	for _, d := range []string{home, state} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	env := append(ChildEnv(),
		"PULUMI_HOME="+home,
		"PULUMI_BACKEND_URL=file://"+state,
		"PULUMI_SKIP_UPDATE_CHECK=1",
		"PULUMI_CONFIG_PASSPHRASE=live-throwaway",
		"PULUMI_DIY_BACKEND_NO_LEGACY_WARNING=1",
	)
	return &CLI{T: t, Bin: bin, Dir: prog, Env: append(env, extraEnv...), Log: filepath.Join(work, "pulumi.log"), Secret: os.Getenv("UNIFI_APIKEY")}
}

// Run runs one CLI command (non-interactive) and returns its stdout; on
// failure the error carries the tails of stdout and stderr, and the returned
// text both.
func (p *CLI) Run(args ...string) (string, error) {
	p.T.Helper()
	return p.RunInput("", args...)
}

// RunInput is Run with input on the command's stdin (how a secret reaches
// `pulumi config set --secret` without ever being on a command line).
func (p *CLI) RunInput(input string, args ...string) (string, error) {
	p.T.Helper()
	args = append(args, "--non-interactive")
	cmd := exec.Command(p.Bin, args...)
	cmd.Dir = p.Dir
	cmd.Env = p.Env
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	start := time.Now()
	err := cmd.Run()
	p.T.Logf("$ pulumi %s (%s)", strings.Join(args, " "), time.Since(start).Round(time.Second))
	// Every transcript is kept for diagnosis. The key sits in the child
	// environment only, so a transcript should never hold it; it is scrubbed
	// all the same, in case a later change dumps the environment or config.
	if f, ferr := os.OpenFile(p.Log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); ferr == nil {
		fmt.Fprint(f, ScrubKey(fmt.Sprintf("\n$ pulumi %s\n%s%s", strings.Join(args, " "), out.String(), errb.String()), p.Secret))
		f.Close()
	}
	if err != nil {
		return ScrubKey(out.String()+errb.String(), p.Secret), fmt.Errorf("pulumi %s: %v\n%s%s", strings.Join(args, " "), err,
			ScrubKey(Tail(out.String(), 60), p.Secret), ScrubKey(Tail(errb.String(), 30), p.Secret))
	}
	return out.String(), nil
}

// Must is Run that fails the test on error.
func (p *CLI) Must(args ...string) string {
	p.T.Helper()
	out, err := p.Run(args...)
	if err != nil {
		p.T.Fatal(err)
	}
	return out
}

// StackInit creates a stack and sets its config, in key order.
func (p *CLI) StackInit(stack string, cfg map[string]string) {
	p.T.Helper()
	p.Must("stack", "init", stack)
	p.SetConfig(stack, cfg)
}

// SetConfig sets stack config values, in key order.
func (p *CLI) SetConfig(stack string, cfg map[string]string) {
	p.T.Helper()
	keys := make([]string, 0, len(cfg))
	for k := range cfg {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p.Must("config", "set", "-s", stack, k, cfg[k])
	}
}

// Outputs decodes `pulumi stack output --json`.
func (p *CLI) Outputs(stack string) map[string]json.RawMessage {
	p.T.Helper()
	var o map[string]json.RawMessage
	if err := json.Unmarshal([]byte(p.Must("stack", "output", "--json", "--show-secrets", "-s", stack)), &o); err != nil {
		p.T.Fatal(err)
	}
	return o
}

// Tail returns the last n lines of s.
func Tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n") + "\n"
}

// Step is one step of `pulumi preview --json`.
type Step struct {
	Op           string                     `json:"op"`
	URN          string                     `json:"urn"`
	DiffReasons  []string                   `json:"diffReasons"`
	DetailedDiff map[string]json.RawMessage `json:"detailedDiff"`
}

// Steps decodes `pulumi preview --json` and returns every step.
func Steps(t testing.TB, out string) []Step {
	t.Helper()
	var doc struct {
		Steps []Step `json:"steps"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("preview --json: %v\n%s", err, Tail(out, 40))
	}
	return doc.Steps
}

// Changes keeps the steps that change something (not same, read, refresh).
func Changes(ss []Step) []Step {
	var ch []Step
	for _, s := range ss {
		switch s.Op {
		case "same", "read", "refresh":
		default:
			ch = append(ch, s)
		}
	}
	return ch
}
