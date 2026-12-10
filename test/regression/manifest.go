// Package regression is the live regression suite: coverage.yaml classifies
// every resource and function token of the one schema and every provider
// config behaviour, the suites registered here drive them through the Pulumi
// CLI and the one Python SDK, and the report says, per entry, passed, failed,
// blocked (with the measured reason) or pending (no suite yet).
//
// Layers: this package knows the public surface (tokens, SDK names) and the
// wire only as an independent check (test/live/harness.Controller); it never
// imports provider code.
package regression

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Class is how an entry is exercised.
type Class string

const (
	// CRUD: a resource the provider creates, reads, updates and deletes.
	CRUD Class = "crud"
	// Singleton: a resource over an object that always exists (adopted on
	// create, released on destroy).
	Singleton Class = "singleton"
	// TakeOver: a resource over objects the controller makes on its own (an
	// adopted device): taken over by its key on create, never made, and
	// released on destroy (docs/design/device-take-over.md). A fresh
	// controller holds none, so its steps are the ones it allows.
	TakeOver Class = "takeOver"
	// Read: a function (invoke).
	Read Class = "read"
	// Config: one provider configuration behaviour.
	Config Class = "config"
	// Blocked: cannot be exercised against the live server; Reason says why,
	// as measured against it.
	Blocked Class = "blocked"
)

// The lifecycle steps each class promises. A read entry lists its own checks
// (a subset of ReadChecks); a config behaviour is one step, its id.
var (
	CRUDSteps      = []string{"typed-inputs", "create", "read", "no-op", "update", "drift", "import", "destroy", "gone"}
	SingletonSteps = []string{"adopt", "update", "drift", "release"}
	// TakeOverSteps: a create on a key the controller does not hold fails,
	// naming the keys it does, and makes nothing.
	TakeOverSteps = []string{"refuse-unheld"}
	ReadChecks    = []string{"get", "list", "empty", "not-found"}
)

// Entry is one token's classification.
type Entry struct {
	Class Class `yaml:"class"`
	// Suite names the registered suite that exercises the entry; empty while
	// the entry is pending.
	Suite string `yaml:"suite,omitempty"`
	// Checks (read only): which of ReadChecks the entry promises.
	Checks []string `yaml:"checks,omitempty"`
	// Reason (blocked only): why, as measured against the server.
	Reason string `yaml:"reason,omitempty"`
	// Limit (read only, optional): why a check of ReadChecks is not promised.
	Limit string `yaml:"limit,omitempty"`
}

// Behaviour is one provider config behaviour.
type Behaviour struct {
	ID     string `yaml:"id"`
	Class  Class  `yaml:"class"`
	What   string `yaml:"what"`
	Suite  string `yaml:"suite,omitempty"`
	Reason string `yaml:"reason,omitempty"`
}

// Manifest is coverage.yaml.
type Manifest struct {
	Version   int                    `yaml:"version"`
	Server    string                 `yaml:"server"`
	Resources map[string]Entry       `yaml:"resources"`
	Functions map[string]Entry       `yaml:"functions"`
	Config    map[string][]Behaviour `yaml:"config"`
}

// Item is one manifest entry, flattened: a resource, a function or a config
// behaviour.
type Item struct {
	Key    string // the token, or config:<variable>/<behaviour id>
	Kind   string // resource, function or config
	Group  string // the token's module, or "config"
	Class  Class
	Suite  string
	Steps  []string // what a passing run must have exercised
	Reason string   // blocked: why
	Limit  string
}

// LoadManifest reads and decodes coverage.yaml (unknown fields refused).
func LoadManifest(path string) (*Manifest, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &m, nil
}

// Group is a token's module (unifi-native:<module>:<Name>).
func Group(token string) string {
	parts := strings.Split(token, ":")
	if len(parts) != 3 {
		return ""
	}
	return parts[1]
}

// Items flattens the manifest, sorted by group, then key.
func (m *Manifest) Items() []Item {
	var out []Item
	add := func(kind string, entries map[string]Entry) {
		for tok, e := range entries {
			it := Item{Key: tok, Kind: kind, Group: Group(tok), Class: e.Class, Suite: e.Suite, Reason: e.Reason, Limit: e.Limit}
			switch e.Class {
			case CRUD:
				it.Steps = CRUDSteps
			case Singleton:
				it.Steps = SingletonSteps
			case TakeOver:
				it.Steps = TakeOverSteps
			case Read:
				it.Steps = e.Checks
			}
			out = append(out, it)
		}
	}
	add("resource", m.Resources)
	add("function", m.Functions)
	for v, bs := range m.Config {
		for _, b := range bs {
			it := Item{Key: "config:" + v + "/" + b.ID, Kind: "config", Group: "config", Class: b.Class, Suite: b.Suite, Reason: b.Reason}
			if b.Class == Config {
				it.Steps = []string{b.ID}
			}
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// Inventory is what the one schema holds: its resource and function tokens
// and its config variables.
type Inventory struct {
	Resources, Functions, Config map[string]bool
}

// Validate checks the manifest against the schema's inventory and the
// registered suites: every token and config variable has an entry and every
// entry names one; every class fits its kind; a blocked entry says why; a
// suite named by an entry exists and covers it, and every suite's coverage is
// claimed by the entries it lists.
func (m *Manifest) Validate(inv Inventory, suites map[string]*Suite) []error {
	var errs []error
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	if m.Version != 1 {
		bad("version %d, want 1", m.Version)
	}
	bijection := func(what string, have map[string]bool, entries map[string]Entry) {
		for tok := range have {
			if _, ok := entries[tok]; !ok {
				bad("%s %s is in the schema but has no manifest entry", what, tok)
			}
		}
		for tok := range entries {
			if !have[tok] {
				bad("manifest %s entry %s names no token of the schema", what, tok)
			}
		}
	}
	bijection("resource", inv.Resources, m.Resources)
	bijection("function", inv.Functions, m.Functions)
	for v := range inv.Config {
		if len(m.Config[v]) == 0 {
			bad("config variable %s has no manifest behaviour", v)
		}
	}
	for v := range m.Config {
		if !inv.Config[v] {
			bad("manifest config %s names no config variable of the schema", v)
		}
	}

	allowed := map[string][]Class{"resource": {CRUD, Singleton, TakeOver, Blocked}, "function": {Read, Blocked}, "config": {Config, Blocked}}
	seenID := map[string]bool{}
	for _, it := range m.Items() {
		if !contains(allowed[it.Kind], it.Class) {
			bad("%s: class %q is not one of %v for a %s", it.Key, it.Class, allowed[it.Kind], it.Kind)
		}
		if seenID[it.Key] {
			bad("%s: listed twice", it.Key)
		}
		seenID[it.Key] = true
		if it.Class == Blocked {
			if strings.TrimSpace(it.Reason) == "" {
				bad("%s: blocked without a reason", it.Key)
			}
			if it.Suite != "" {
				bad("%s: blocked but names suite %s", it.Key, it.Suite)
			}
		} else if it.Reason != "" {
			bad("%s: a reason is for blocked entries only", it.Key)
		}
		if it.Class == Read {
			if len(it.Steps) == 0 {
				bad("%s: a read entry lists no checks (of %v)", it.Key, ReadChecks)
			}
			for _, c := range it.Steps {
				if !contains(ReadChecks, c) {
					bad("%s: unknown read check %q (of %v)", it.Key, c, ReadChecks)
				}
			}
		}
		if it.Suite != "" {
			s, ok := suites[it.Suite]
			if !ok {
				bad("%s: suite %s is not registered", it.Key, it.Suite)
			} else if !contains(s.Covers, it.Key) {
				bad("%s: suite %s does not cover it", it.Key, it.Suite)
			}
		}
	}
	for name, s := range suites {
		for _, key := range s.Covers {
			var it *Item
			for _, x := range m.Items() {
				if x.Key == key {
					x := x
					it = &x
					break
				}
			}
			switch {
			case it == nil:
				bad("suite %s covers %s, which the manifest does not list", name, key)
			case it.Suite != name:
				bad("suite %s covers %s, but the manifest names suite %q for it", name, key, it.Suite)
			}
		}
	}
	return errs
}

func contains[T comparable](xs []T, x T) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
