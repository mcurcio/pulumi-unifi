//go:build regression

package regression

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mcurcio/pulumi-unifi/test/live/harness"
)

// TestRegression is the live entry point (`make test-regression`, through
// test/e2e/run.sh with E2E_DRIVERS=regression). It needs:
//
//	E2E_PULUMI    the Pulumi CLI binary
//	E2E_API_HOST  the console edge, e.g. 127.0.0.1:11443
//	E2E_WORK      a scratch directory
//	UNIFI_APIKEY  the throwaway key run.sh minted at boot (environment only)
//	PATH          with the plugin directory and the SDK venv's bin first
//
// Optional: REGRESSION_SUITES (comma-separated suite names) runs only those;
// REGRESSION_STRICT=1 fails the run while any item is pending;
// REGRESSION_REPORT=<path> writes the JSON report there as well.
func TestRegression(t *testing.T) {
	const hint = "`make test-regression` (test/e2e/run.sh)"
	work := harness.Env(t, "E2E_WORK", hint)
	ctl := harness.NewController(t, harness.Env(t, "E2E_API_HOST", hint), harness.Env(t, "UNIFI_APIKEY", hint))
	l := &Live{
		Pulumi: harness.Env(t, "E2E_PULUMI", hint),
		Work:   work,
		Host:   ctl.Host,
		Ctl:    ctl,
		Site:   ctl.FirstSite(),
		Prefix: fmt.Sprintf("reg%d", time.Now().Unix()),
	}
	m, err := LoadManifest("coverage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if errs := m.Validate(mustInventory(t), Suites()); len(errs) > 0 {
		for _, e := range errs {
			t.Error(e)
		}
		t.FailNow()
	}
	l.LoadDefaultNetwork(t) // on the top-level test, before any suite runs
	t.Logf("site %s (%s), prefix %s, work %s", l.Site.ID, l.Site.Name, l.Prefix, work)

	only := map[string]bool{}
	for _, n := range strings.Split(os.Getenv("REGRESSION_SUITES"), ",") {
		if n = strings.TrimSpace(n); n != "" {
			only[n] = true
		}
	}
	var names []string
	for n := range Suites() {
		if len(only) == 0 || only[n] {
			names = append(names, n)
		}
	}
	sort.Strings(names)

	rec := &Recorder{}
	ran := map[string]bool{}
	for _, n := range names {
		s := Suites()[n]
		ran[n] = true
		t.Run(n, func(t *testing.T) { s.Run(NewRun(t, l, rec)) })
	}

	rep := BuildReport(m, rec.Results(), ran)
	var b strings.Builder
	rep.Print(&b)
	t.Log("\n" + b.String())
	fmt.Println(b.String())
	for _, p := range []string{filepath.Join(work, "coverage.json"), os.Getenv("REGRESSION_REPORT")} {
		if p == "" {
			continue
		}
		if err := rep.Write(p); err != nil {
			t.Errorf("writing the report: %v", err)
		}
	}
	if rep.Totals[Failed] > 0 {
		t.Errorf("%d items failed", rep.Totals[Failed])
	}
	if os.Getenv("REGRESSION_STRICT") == "1" && rep.Totals[Pending] > 0 {
		t.Errorf("%d items pending (REGRESSION_STRICT=1)", rep.Totals[Pending])
	}
}
