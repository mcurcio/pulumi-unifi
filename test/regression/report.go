package regression

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// Status is an item's outcome in a run.
type Status string

const (
	Passed        Status = "passed"
	Failed        Status = "failed"
	StatusBlocked Status = "blocked" // blocked: the manifest says why
	Pending       Status = "pending" // no suite yet
	NotRun        Status = "not-run" // a suite exists but was not selected
)

// ItemReport is one manifest item's outcome.
type ItemReport struct {
	Key    string   `json:"key"`
	Kind   string   `json:"kind"`
	Group  string   `json:"group"`
	Class  Class    `json:"class"`
	Status Status   `json:"status"`
	Steps  []Result `json:"steps,omitempty"`
	Detail string   `json:"detail,omitempty"` // the blocked reason, or what failed
}

// Report is the coverage summary of one run.
type Report struct {
	Server string         `json:"server"`
	Items  []ItemReport   `json:"items"`
	Totals map[Status]int `json:"totals"`
}

// BuildReport joins the manifest with a run's results. ran says which suites
// ran. An item passes only when every step its class promises passed.
func BuildReport(m *Manifest, results []Result, ran map[string]bool) Report {
	byItem := map[string][]Result{}
	for _, r := range results {
		byItem[r.Item] = append(byItem[r.Item], r)
	}
	rep := Report{Server: m.Server, Totals: map[Status]int{}}
	for _, it := range m.Items() {
		ir := ItemReport{Key: it.Key, Kind: it.Kind, Group: it.Group, Class: it.Class, Steps: byItem[it.Key]}
		switch {
		case it.Class == Blocked:
			ir.Status, ir.Detail = StatusBlocked, it.Reason
		case it.Suite == "":
			ir.Status = Pending
		case !ran[it.Suite]:
			ir.Status = NotRun
		default:
			ir.Status = Passed
			done := map[string]Status{}
			for _, r := range ir.Steps {
				done[r.Step] = Status(r.Status)
			}
			var bad []string
			for _, step := range it.Steps {
				switch st, ok := done[step]; {
				case !ok:
					bad = append(bad, step+" not exercised")
				case st != Passed:
					bad = append(bad, step+" "+string(st))
				}
			}
			if len(bad) > 0 {
				ir.Status, ir.Detail = Failed, strings.Join(bad, ", ")
			}
		}
		rep.Totals[ir.Status]++
		rep.Items = append(rep.Items, ir)
	}
	return rep
}

// Print writes the summary: one line per item, by group, then the totals
// and the groups that still have pending items.
func (rep Report) Print(w io.Writer) {
	fmt.Fprintf(w, "regression coverage (%s)\n", rep.Server)
	group := ""
	for _, it := range rep.Items {
		if it.Group != group {
			group = it.Group
			fmt.Fprintf(w, "\n[%s]\n", group)
		}
		line := fmt.Sprintf("  %-8s %-10s %s", it.Status, it.Class, it.Key)
		if it.Detail != "" {
			line += "  -- " + it.Detail
		}
		fmt.Fprintln(w, line)
	}
	var totals []string
	for _, s := range []Status{Passed, Failed, StatusBlocked, Pending, NotRun} {
		totals = append(totals, fmt.Sprintf("%d %s", rep.Totals[s], s))
	}
	fmt.Fprintf(w, "\ntotal %d: %s\n", len(rep.Items), strings.Join(totals, ", "))
	if p := rep.PendingGroups(); len(p) > 0 {
		fmt.Fprintf(w, "groups with pending items: %s\n", strings.Join(p, ", "))
	}
}

// PendingGroups lists the groups that hold a pending item.
func (rep Report) PendingGroups() []string {
	seen := map[string]bool{}
	for _, it := range rep.Items {
		if it.Status == Pending {
			seen[it.Group] = true
		}
	}
	var out []string
	for g := range seen {
		out = append(out, g)
	}
	sort.Strings(out)
	return out
}

// Write saves the report as JSON.
func (rep Report) Write(path string) error {
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
