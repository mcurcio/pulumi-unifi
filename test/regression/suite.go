package regression

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/mcurcio/pulumi-unifi/test/live/harness"
)

// Suite exercises one or more manifest items against the live controller.
type Suite struct {
	Name   string
	Covers []string // manifest item keys (tokens or config:<var>/<id>)
	Run    func(r *Run)
}

var registry = map[string]*Suite{}

// register adds a suite; called from the suites' init functions.
func register(s *Suite) {
	if _, dup := registry[s.Name]; dup {
		panic("regression: suite registered twice: " + s.Name)
	}
	registry[s.Name] = s
}

// Suites returns the registered suites.
func Suites() map[string]*Suite { return registry }

// Live is what every suite shares on one boot: the Pulumi CLI, the work
// directory, the raw controller and the site.
type Live struct {
	Pulumi string // the Pulumi CLI binary
	Work   string // scratch: Pulumi home, file backend, program copies
	Host   string // the console edge, e.g. 127.0.0.1:11443
	Ctl    *harness.Controller
	Site   harness.Site
	// Prefix makes every name this run creates unique and sweepable.
	Prefix string

	defaultNet string // the Default network's id, once read
}

// Provider is the stack config that points the provider at the controller
// (the one connection model; the key travels in the environment only).
func (l *Live) Provider() map[string]string {
	return map[string]string{"unifi-native:apiHost": l.Host, "unifi-native:allowInsecure": "true", "unifi-native:siteId": l.Site.Name}
}

// Result is one step's outcome.
type Result struct {
	Item, Step string
	Status     string // passed, failed, skipped
	Detail     string
}

// Recorder collects step results across suites.
type Recorder struct {
	mu      sync.Mutex
	results []Result
}

func (rec *Recorder) add(r Result) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.results = append(rec.results, r)
}

// Results returns every result, by item then step order of recording.
func (rec *Recorder) Results() []Result {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return append([]Result(nil), rec.results...)
}

// Run is one suite's run: its test, the shared Live and the recorder.
type Run struct {
	T    *testing.T
	Live *Live
	rec  *Recorder
	// broken is set once a step fails: the remaining steps of the item depend
	// on it and are recorded as skipped.
	broken map[string]string
	stacks []*Stack
	// cur is the running step's test (nil between steps): a stack made
	// inside a step reports to it.
	cur *testing.T
}

// NewRun is a run of suite s under t.
func NewRun(t *testing.T, l *Live, rec *Recorder) *Run {
	return &Run{T: t, Live: l, rec: rec, broken: map[string]string{}}
}

// Step runs one lifecycle step of item as a subtest and records it. After a
// failed step, the item's later steps are skipped (recorded, not run).
func (r *Run) Step(item, step string, fn func(t *testing.T)) bool {
	r.T.Helper()
	return r.step(item, step, fn, true)
}

// Soft is Step for a step the later ones do not depend on (it leaves the
// object as it found it, also when it fails): its failure is recorded, and
// the item's later steps still run.
func (r *Run) Soft(item, step string, fn func(t *testing.T)) bool {
	r.T.Helper()
	return r.step(item, step, fn, false)
}

func (r *Run) step(item, step string, fn func(t *testing.T), breaks bool) bool {
	r.T.Helper()
	if why, ok := r.broken[item]; ok {
		r.rec.add(Result{Item: item, Step: step, Status: "skipped", Detail: "after " + why})
		return false
	}
	var detail string
	ok := r.T.Run(subtestName(item, step), func(t *testing.T) {
		// The stacks report to the running step (FailNow must be called
		// from its own goroutine), then back to the suite.
		r.cur = t
		for _, s := range r.stacks {
			s.T = t
		}
		defer func() {
			r.cur = nil
			for _, s := range r.stacks {
				s.T = r.T
			}
		}()
		fn(t)
	})
	status := "passed"
	if !ok {
		status = "failed"
		detail = "see the test log"
		if breaks {
			r.broken[item] = step + " failed"
		}
	}
	r.rec.add(Result{Item: item, Step: step, Status: status, Detail: detail})
	return ok
}

func subtestName(item, step string) string {
	return strings.NewReplacer(":", "_", "/", "_").Replace(item) + "/" + step
}

// Stack is one Pulumi stack over the regression program.
type Stack struct {
	*harness.CLI
	Name string
}

// Stack creates a stack (its own program copy) with the provider config.
// Its cleanup destroys whatever the stack still holds and removes it.
func (r *Run) Stack(name string) *Stack {
	r.T.Helper()
	return r.StackWith(name, r.Live.Provider(), nil)
}

// StackWith is Stack with its own provider config and, when env is not nil,
// the child environment env makes of the default one (the config suite's
// variations: no key, a wrong key, the host from the environment).
func (r *Run) StackWith(name string, cfg map[string]string, env func([]string) []string) *Stack {
	r.T.Helper()
	stack := r.Live.Prefix + "-" + name
	var t testing.TB = r.T
	if r.cur != nil {
		t = r.cur
	}
	p := harness.NewCLI(t, r.Live.Pulumi, r.Live.Work, "program", "program-"+name)
	if env != nil {
		p.Env = env(p.Env)
	}
	p.StackInit(stack, cfg)
	s := &Stack{CLI: p, Name: stack}
	r.stacks = append(r.stacks, s)
	r.T.Cleanup(func() {
		p.T = r.T
		if _, err := p.Run("destroy", "--yes", "--skip-preview", "-s", stack); err != nil {
			r.T.Errorf("cleanup: destroy of stack %s failed: %v", stack, err)
		}
		_, _ = p.Run("stack", "rm", "--yes", "--force", "-s", stack)
	})
	return s
}

// Declare writes the program spec for the stack's next command.
func (s *Stack) Declare(spec Spec) {
	s.T.Helper()
	s.Must("config", "set", "-s", s.Name, "unifi-regression:spec", spec.JSON())
}

// Up runs `pulumi up` with extra flags and fails the test on error.
func (s *Stack) Up(flags ...string) string {
	s.T.Helper()
	return s.Must(append([]string{"up", "--yes", "--skip-preview", "-s", s.Name}, flags...)...)
}

// Preview runs `pulumi preview --json` with extra flags and returns the
// steps that change something.
func (s *Stack) Preview(flags ...string) []harness.Step {
	s.T.Helper()
	return harness.Changes(harness.Steps(s.T, s.Must(append([]string{"preview", "--json", "-s", s.Name}, flags...)...)))
}

// NoChanges asserts that a refreshing preview finds nothing to change.
func (s *Stack) NoChanges() {
	s.T.Helper()
	if ch := s.Preview("--refresh"); len(ch) != 0 {
		s.T.Fatalf("preview --refresh: %s; want no changes", describe(ch))
	}
}

// IDs are the program's exported resource ids.
func (s *Stack) IDs() map[string]string {
	s.T.Helper()
	var ids map[string]string
	decode(s.T, s.Outputs(s.Name)["ids"], &ids)
	return ids
}

// Invokes are the program's exported invoke results.
func (s *Stack) Invokes() map[string]any {
	s.T.Helper()
	var out map[string]any
	decode(s.T, s.Outputs(s.Name)["invokes"], &out)
	return out
}

// ResourceOutputs are the outputs the program exports for the resources
// declared with Outputs (SDK names), by resource name.
func (s *Stack) ResourceOutputs() map[string]map[string]any {
	s.T.Helper()
	out := map[string]map[string]any{}
	if raw, ok := s.Outputs(s.Name)["outputs"]; ok {
		decode(s.T, raw, &out)
	}
	return out
}

// URN returns the URN of the declared resource name in the stack's state.
func (s *Stack) URN(name string) string {
	s.T.Helper()
	urn, ok := s.urn(name)
	if !ok {
		s.T.Fatalf("stack %s holds no resource %s", s.Name, name)
	}
	return urn
}

func (s *Stack) urn(name string) (string, bool) {
	out, err := s.Run("stack", "export", "-s", s.Name)
	if err != nil {
		return "", false
	}
	var st struct {
		Deployment struct {
			Resources []struct{ URN string } `json:"resources"`
		} `json:"deployment"`
	}
	if json.Unmarshal([]byte(out), &st) != nil {
		return "", false
	}
	for _, r := range st.Deployment.Resources {
		if strings.HasSuffix(r.URN, "::"+name) {
			return r.URN, true
		}
	}
	return "", false
}

// Release removes the declared resource name from the stack's state, if it
// is there, leaving the object on the controller (never fails the test: a
// cleanup step).
func (s *Stack) Release(name string) {
	if urn, ok := s.urn(name); ok {
		if _, err := s.Run("state", "delete", urn, "--yes", "-s", s.Name); err != nil {
			s.T.Errorf("releasing %s from stack %s: %v", name, s.Name, err)
		}
	}
}

func describe(ch []harness.Step) string {
	var parts []string
	for _, c := range ch {
		var keys []string
		for k := range c.DetailedDiff {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts = append(parts, fmt.Sprintf("%s %s %v", c.Op, c.URN[strings.LastIndex(c.URN, "::")+2:], keys))
	}
	return strings.Join(parts, "; ")
}
