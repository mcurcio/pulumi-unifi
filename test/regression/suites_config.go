package regression

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mcurcio/pulumi-unifi/test/live/harness"
)

// The config group: every provider config behaviour (coverage.yaml config),
// each through its own stack, over three probes that between them take every
// path a call can take: a function (index:getApplicationInfo), an official
// resource (dns:TxtRecord, engine-served since contract-first.md §8 step 4)
// and a model resource whose version policy is exact (qos:BandwidthProfile).

// probe is one of the three.
type probe struct {
	name string
	decl func(l *Live, tag string) Spec
}

var probes = []probe{
	{"function", func(*Live, string) Spec {
		return Spec{Invokes: []Invoke{{Name: "info", Token: "unifi-native:index:getApplicationInfo"}}}
	}},
	{"official resource", func(l *Live, tag string) Spec {
		return Spec{Resources: []Resource{{Name: "txt", Token: "unifi-native:dns:TxtRecord", Inputs: map[string]any{
			"domain": l.Prefix + "-cfg-" + tag + ".regression.test", "enabled": true, "text": "v=config"}}}}
	}},
	{"model resource", func(l *Live, tag string) Spec {
		return Spec{Resources: []Resource{{Name: "bwp", Token: "unifi-native:qos:BandwidthProfile", Inputs: map[string]any{
			"name": l.Prefix + "-cfg-" + tag}}}}
	}},
}

// all declares every probe.
func all(l *Live, tag string, only ...string) Spec {
	var spec Spec
	for _, p := range probes {
		if len(only) > 0 && !contains(only, p.name) {
			continue
		}
		d := p.decl(l, tag)
		spec.Resources = append(spec.Resources, d.Resources...)
		spec.Invokes = append(spec.Invokes, d.Invokes...)
	}
	return spec
}

// works: with the stack's config every probe succeeds and its object lands
// on the controller's site (read back raw), then destroy removes them.
func works(t *testing.T, l *Live, s *Stack, tag string) {
	t.Helper()
	s.Declare(all(l, tag))
	s.Up()
	info, _ := s.Invokes()["info"].(map[string]any)
	raw, _ := rawGet(l, t, harness.OfficialRoot+"/v1/info")
	if info == nil || fmt.Sprint(info["application_version"]) != fmt.Sprint(raw["applicationVersion"]) {
		t.Errorf("getInfo: %v; the API answers %v", info, raw)
	}
	ids := s.IDs()
	if o, ok := officialGet(l, t, "/dns/policies/"+ids["txt"]); !ok || o["domain"] != l.Prefix+"-cfg-"+tag+".regression.test" {
		t.Errorf("the TXT record %s is not on the site: %v", ids["txt"], o)
	}
	bwp := ClassicStore{Path: "rest/usergroup"}
	if o, ok := bwp.Get(l, t, ids["bwp"]); !ok || o["name"] != l.Prefix+"-cfg-"+tag {
		t.Errorf("the bandwidth profile %s is not on the site: %v", ids["bwp"], o)
	}
	s.Must("destroy", "--yes", "--skip-preview", "-s", s.Name)
	if _, ok := officialGet(l, t, "/dns/policies/"+ids["txt"]); ok {
		t.Errorf("destroy left the TXT record %s", ids["txt"])
	}
	if _, ok := bwp.Get(l, t, ids["bwp"]); ok {
		t.Errorf("destroy left the bandwidth profile %s", ids["bwp"])
	}
}

// crash is what a failure must never look like: a plugin panic.
var crash = regexp.MustCompile(`panic:|goroutine \d+ \[|SIGSEGV`)

// wireLeak is what no error the provider reports may name (docs/design/
// public-surface.md I2): a wire path, a URL version, the framework's request
// path or a backend.
var wireLeak = regexp.MustCompile(`/integration/|/v1/|/v2/|/api/s/|/proxy/network|requestPath|\b(classic|private|official)\b`)

// errorLines are the diagnostic lines of a Pulumi run's output (the
// provider's messages), not the program's or the CLI's own.
func errorLines(out string) string {
	var b strings.Builder
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "error") {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

// leaks reports the wire detail the provider's errors in out name ("" when
// none).
func leaks(out string) string { return wireLeak.FindString(errorLines(out)) }

// fails: with the stack's config each named probe fails, alone, with an
// error matching want (never a crash), and creates nothing.
func fails(t *testing.T, l *Live, s *Stack, tag string, want *regexp.Regexp, which ...string) {
	t.Helper()
	for _, name := range which {
		s.Declare(all(l, tag, name))
		out, err := s.Run("up", "--yes", "--skip-preview", "-s", s.Name)
		switch {
		case err == nil:
			t.Errorf("%s: up succeeded; want it to fail with %q", name, want)
		case crash.MatchString(out):
			t.Errorf("%s: the provider crashed:\n%s", name, harness.Tail(out, 30))
		case !want.MatchString(out):
			t.Errorf("%s: up failed without %q:\n%s", name, want, harness.Tail(out, 20))
		case leaks(out) != "":
			t.Errorf("%s: the error names wire detail (%q):\n%s", name, leaks(out), harness.Tail(out, 20))
		}
	}
	sweepConfig(l, t, tag)
}

// sweepConfig deletes what the probes of tag left, failing if any.
func sweepConfig(l *Live, t testing.TB, tag string) {
	t.Helper()
	for _, o := range officialList(l, t, "/dns/policies") {
		if o["domain"] == l.Prefix+"-cfg-"+tag+".regression.test" {
			code, _ := l.Ctl.With(t).Do("DELETE", l.official("/dns/policies/"+fmt.Sprint(o["id"])), nil)
			t.Errorf("a TXT record of %s was left on the controller (swept: %d)", tag, code)
		}
	}
	bwp := ClassicStore{Path: "rest/usergroup"}
	for _, o := range bwp.List(l, t) {
		if o["name"] == l.Prefix+"-cfg-"+tag {
			code := bwp.Delete(l, t, bwp.ID(o))
			t.Errorf("a bandwidth profile of %s was left on the controller (swept: %d)", tag, code)
		}
	}
}

// without is a config without the keys.
func without(cfg map[string]string, keys ...string) map[string]string {
	out := map[string]string{}
	for k, v := range cfg {
		if !contains(keys, k) {
			out[k] = v
		}
	}
	return out
}

// with is a config with the keys set.
func with(cfg map[string]string, kv ...string) map[string]string {
	out := without(cfg)
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}

// setEnv is an env edit: name set to value (value "" removes it).
func setEnv(name, value string) func([]string) []string {
	return func(env []string) []string {
		var out []string
		for _, kv := range env {
			if !strings.HasPrefix(kv, name+"=") {
				out = append(out, kv)
			}
		}
		if value != "" {
			out = append(out, name+"="+value)
		}
		return out
	}
}

const pin = "10.4.57" // the Network version of the pin (uos/pin.env)

func init() {
	type behaviour struct {
		v, id string
		run   func(r *Run, t *testing.T, tag string)
	}
	every := []string{"function", "official resource", "model resource"}
	resources := []string{"official resource", "model resource"}
	bs := []behaviour{
		{"apiKey", "required", func(r *Run, t *testing.T, tag string) {
			s := r.StackWith("cfg-"+tag, r.Live.Provider(), setEnv("UNIFI_APIKEY", ""))
			fails(t, r.Live, s, tag, regexp.MustCompile(regexp.QuoteMeta("unifi-native:apiKey (or UNIFI_APIKEY) is required")), every...)
		}},
		{"apiKey", "env", func(r *Run, t *testing.T, tag string) {
			s := r.Stack("cfg-" + tag)
			works(t, r.Live, s, tag)
			if b, _ := os.ReadFile(filepath.Join(s.Dir, "Pulumi."+s.Name+".yaml")); strings.Contains(string(b), "apiKey") {
				t.Errorf("the stack config holds an apiKey; the key came from the environment only")
			}
		}},
		{"apiKey", "rejected", func(r *Run, t *testing.T, tag string) {
			s := r.StackWith("cfg-"+tag, r.Live.Provider(), setEnv("UNIFI_APIKEY", "regression-not-a-key"))
			fails(t, r.Live, s, tag, regexp.MustCompile(`(?i)\b401\b|unauthori[sz]ed|forbidden|\b403\b`), every...)
		}},
		{"apiKey", "secret", func(r *Run, t *testing.T, tag string) {
			key := os.Getenv("UNIFI_APIKEY")
			s := r.StackWith("cfg-"+tag, r.Live.Provider(), setEnv("UNIFI_APIKEY", ""))
			// The key reaches the CLI on stdin, never on a command line.
			if _, err := s.RunInput(key, "config", "set", "--secret", "-s", s.Name, "unifi-native:apiKey"); err != nil {
				t.Fatal(err)
			}
			works(t, r.Live, s, tag)
			holds := map[string]string{"the stack config": filepath.Join(s.Dir, "Pulumi."+s.Name+".yaml")}
			_ = filepath.Walk(filepath.Join(r.Live.Work, "state"), func(p string, fi os.FileInfo, err error) error {
				if err == nil && !fi.IsDir() {
					holds["the state file "+filepath.Base(p)] = p
				}
				return nil
			})
			for what, p := range holds {
				if b, err := os.ReadFile(p); err == nil && strings.Contains(string(b), key) {
					t.Errorf("%s holds the key in plaintext", what)
				}
			}
			if out, err := s.Run("stack", "export", "-s", s.Name); err != nil || strings.Contains(out, key) {
				t.Errorf("stack export (without --show-secrets) holds the key or failed: %v", err)
			}
		}},
		{"apiHost", "host", func(r *Run, t *testing.T, tag string) {
			works(t, r.Live, r.Stack("cfg-"+tag), tag)
			// A host where no console listens: a connection error, per kind.
			s := r.StackWith("cfg-"+tag+"-wrong", with(r.Live.Provider(), "unifi-native:apiHost", "127.0.0.1:9"), nil)
			fails(t, r.Live, s, tag, regexp.MustCompile(`(?i)127\.0\.0\.1:9.*(refused|connect)|connection refused`), every...)
		}},
		{"apiHost", "env", func(r *Run, t *testing.T, tag string) {
			s := r.StackWith("cfg-"+tag, without(r.Live.Provider(), "unifi-native:apiHost"), setEnv("UNIFI_API_HOST", r.Live.Host))
			works(t, r.Live, s, tag)
		}},
		{"apiHost", "version-guard", func(r *Run, t *testing.T, tag string) {
			// The same console, answering another Network version.
			// The proxy lives as long as the suite: the stack's destroy (a
			// suite cleanup) still goes through it after a failed step.
			proxy := versionProxy(r.T, r.Live.Host, "10.0.0")
			s := r.StackWith("cfg-"+tag, with(r.Live.Provider(), "unifi-native:apiHost", proxy), nil)
			fails(t, r.Live, s, tag, regexp.MustCompile(regexp.QuoteMeta("supports UniFi Network "+pin+"; the console runs 10.0.0")), "model resource")
			// The official kinds are not version-coupled: they keep working.
			s.Declare(all(r.Live, tag, "function", "official resource"))
			s.Up()
			s.Must("destroy", "--yes", "--skip-preview", "-s", s.Name)
			sweepConfig(r.Live, t, tag)
		}},
		{"siteId", "default", func(r *Run, t *testing.T, tag string) {
			works(t, r.Live, r.StackWith("cfg-"+tag, without(r.Live.Provider(), "unifi-native:siteId"), nil), tag)
		}},
		{"siteId", "name", func(r *Run, t *testing.T, tag string) {
			works(t, r.Live, r.StackWith("cfg-"+tag, with(r.Live.Provider(), "unifi-native:siteId", r.Live.Site.Name), nil), tag)
		}},
		{"siteId", "id", func(r *Run, t *testing.T, tag string) {
			works(t, r.Live, r.StackWith("cfg-"+tag, with(r.Live.Provider(), "unifi-native:siteId", r.Live.Site.ID), nil), tag)
		}},
		{"siteId", "unknown", func(r *Run, t *testing.T, tag string) {
			// Functions take the site as an argument; the resources use the config.
			s := r.StackWith("cfg-"+tag, with(r.Live.Provider(), "unifi-native:siteId", "no-such-site"), nil)
			fails(t, r.Live, s, tag, regexp.MustCompile(regexp.QuoteMeta(`site "no-such-site" not found`)), resources...)
		}},
		{"allowInsecure", "on", func(r *Run, t *testing.T, tag string) {
			works(t, r.Live, r.StackWith("cfg-"+tag, with(r.Live.Provider(), "unifi-native:allowInsecure", "true"), nil), tag)
		}},
		{"allowInsecure", "off", func(r *Run, t *testing.T, tag string) {
			s := r.StackWith("cfg-"+tag, with(r.Live.Provider(), "unifi-native:allowInsecure", "false"), nil)
			fails(t, r.Live, s, tag, regexp.MustCompile(`(?i)x509|certificate|tls`), every...)
		}},
	}
	var covers []string
	for _, b := range bs {
		covers = append(covers, "config:"+b.v+"/"+b.id)
	}
	register(&Suite{Name: "config", Covers: covers, Run: func(r *Run) {
		for _, b := range bs {
			tag := strings.ToLower(b.v) + "-" + b.id
			r.Soft("config:"+b.v+"/"+b.id, b.id, func(t *testing.T) { b.run(r, t, tag) })
		}
	}})
}
