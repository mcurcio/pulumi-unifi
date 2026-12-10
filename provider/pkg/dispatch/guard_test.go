package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

// looseURN names a kind whose versionPolicy is not exact (as every official
// kind's): looseDispatcher's surface has it next to fakectl's.
const looseURN = "urn:pulumi:dev::proj::unifi-native:fake:Loose::l1"

// looseDispatcher serves fakectl's surface plus Loose, a copy of Thing that
// the version guard does not check.
func looseDispatcher(t *testing.T) (*Dispatcher, *fakectl.Server) {
	t.Helper()
	srv := fakectl.StartEdge("default")
	t.Cleanup(srv.Close)
	s := fakectl.Surface()
	loose := *s.Find(fakectl.ThingToken)
	loose.Token, loose.Getter, loose.VersionPolicy = "unifi-native:fake:Loose", "unifi-native:fake:getLoose", ""
	s.Kinds = append(s.Kinds, &loose)
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewDispatcher("unifi-native", "0.0.0-test", []byte(`{"name":"unifi-native"}`), b)
	if err != nil {
		t.Fatal(err)
	}
	return d, srv
}

// The version guard (docs/design/private-binding.md §S2.6): the first call
// of a version-coupled kind reads stat/sysinfo once; a controller on another
// Network version fails every version-coupled kind with both versions named,
// and leaves the other kinds alone.
func TestVersionGuard(t *testing.T) {
	ctx := context.Background()
	d, srv := looseDispatcher(t)
	t.Setenv("UNIFI_APIKEY", "")
	t.Setenv("UNIFI_API_HOST", "")
	cfg := edgeConfig(srv, "default")
	if _, err := d.Configure(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	in := mustStruct(t, map[string]any{"name": "t1"})

	// Matching version: one sysinfo read, then the calls go through.
	for i := 0; i < 2; i++ {
		if _, err := d.Read(ctx, &pulumirpc.ReadRequest{Urn: thingURN, Id: "t1"}); err == nil {
			t.Fatal("import of a missing object must fail")
		} else if strings.Contains(err.Error(), "UniFi Network") {
			t.Fatalf("guard tripped on the matching version: %v", err)
		}
	}
	n := 0
	for _, r := range srv.Requests() {
		if strings.HasSuffix(r.Path, "/stat/sysinfo") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("stat/sysinfo read %d times, want once", n)
	}

	// Another version: refused, with both versions; nothing written.
	srv.NetworkVersion = "10.9.1"
	if _, err := d.Configure(ctx, cfg); err != nil { // a new Configure re-arms the guard
		t.Fatal(err)
	}
	_, err := d.Create(ctx, &pulumirpc.CreateRequest{Urn: thingURN, Properties: in})
	if err == nil || !strings.Contains(err.Error(), "0.0.0-test") || !strings.Contains(err.Error(), "10.9.1") {
		t.Fatalf("create on another version: %v", err)
	}
	if srv.Count("things") != 0 {
		t.Error("the guard must stop the write")
	}
	if cr, err := d.Create(ctx, &pulumirpc.CreateRequest{Urn: looseURN, Properties: in}); err != nil || cr.Id == "" {
		t.Errorf("a kind that is not version-coupled is not guarded: %v %v", cr, err)
	}
}

func TestVersionGuardRetriesAReadFailure(t *testing.T) {
	calls := 0
	g := &versionGuard{want: "1.2.3", read: func(context.Context) (string, error) {
		calls++
		if calls == 1 {
			return "", errors.New("connection refused")
		}
		return "1.2.3", nil
	}}
	if err := g.check(context.Background()); err == nil {
		t.Fatal("a read failure must fail the call")
	}
	if err := g.check(context.Background()); err != nil || calls != 2 {
		t.Fatalf("second check: %v after %d reads", err, calls)
	}
	if err := g.check(context.Background()); err != nil || calls != 2 {
		t.Fatalf("a success is cached: %v after %d reads", err, calls)
	}
	for got, want := range map[string]bool{"1.2.3": true, "1.2.3-beta": true, "1.2.30": false, "1.2": false} {
		if sameVersion(got, "1.2.3") != want {
			t.Errorf("sameVersion(%q, 1.2.3) != %v", got, want)
		}
	}
}

// TestVersionWarning (docs/design/public-surface.md §5.2): the kinds the
// guard does not check get the first sentence of its message as a warning
// diagnostic when the console runs another Network version, once per
// Configure; the exact kinds do not (they get the guard's error), and a
// matching version warns nothing.
func TestVersionWarning(t *testing.T) {
	ctx := context.Background()
	d, srv := looseDispatcher(t)
	type warning struct{ urn, msg string }
	var got []warning
	d.Warning = func(_ context.Context, urn, msg string) { got = append(got, warning{urn, msg}) }
	cfg := edgeConfig(srv, "default")
	check := func(urn string) {
		t.Helper()
		if _, err := d.Check(ctx, &pulumirpc.CheckRequest{Urn: urn, News: mustStruct(t, map[string]any{"name": "t1"})}); err != nil {
			t.Fatal(err)
		}
	}

	// The matching version: no warning.
	if _, err := d.Configure(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	check(looseURN)
	if len(got) != 0 {
		t.Fatalf("a matching version warned: %v", got)
	}

	srv.NetworkVersion = "10.9.1"
	if _, err := d.Configure(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	check(thingURN) // an exact kind: the guard's error is its message, not a warning
	if len(got) != 0 {
		t.Fatalf("an exact kind warned: %v", got)
	}
	check(looseURN)
	check(looseURN)
	if _, err := d.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: fakectl.InfoToken, Args: mustStruct(t, map[string]any{})}); err != nil {
		t.Fatal(err)
	}
	want := "This provider release supports UniFi Network 0.0.0-test; the console runs 10.9.1."
	if len(got) != 1 || got[0].urn != looseURN || got[0].msg != want {
		t.Fatalf("warnings %v, want one %q on %s", got, want, looseURN)
	}

	// A new Configure warns again, here for a function (no urn).
	if _, err := d.Configure(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: fakectl.InfoToken, Args: mustStruct(t, map[string]any{})}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].urn != "" || got[1].msg != want {
		t.Fatalf("warnings %v after a new Configure", got)
	}
}

func TestVersionWarningAsksOnce(t *testing.T) {
	calls := 0
	g := &versionGuard{want: "1.2.3", read: func(context.Context) (string, error) {
		calls++
		return "", errors.New("connection refused")
	}}
	if g.warning(context.Background()) != "" || g.warning(context.Background()) != "" || calls != 1 {
		t.Errorf("a console that cannot be asked: %d reads, want 1 and no warning", calls)
	}
}
