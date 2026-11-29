package dispatch

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
)

// versionGuard is the version guard of docs/design/private-binding.md §S2.6
// and docs/design/public-surface.md §5.2, put in front of every binding the
// dispatcher gives the engine (wrap). It checks only the kinds whose
// versionPolicy is exact (kind data from gen: a source with no compatibility
// guarantee): before the first call for one it reads the controller's Network
// version and compares it with the version the surface was built for (the
// pin). A mismatch fails those kinds, naming both versions; the other kinds
// are never checked. A success or a mismatch is cached until the next
// Configure (which builds a new guard); a failure to read the version (the
// controller not up yet) is not, so the next call retries.
type versionGuard struct {
	// want is the pin's Network version; empty disables the guard.
	want string
	// read returns the controller's Network version.
	read func(context.Context) (string, error)
	// tokens are the version-coupled resources, for the message.
	tokens []string

	mu     sync.Mutex
	done   bool
	result error
	// got is the console's version once read (shared by check and warning).
	got string
	// warned is set once warning has run (whatever it found): the warning
	// is given at most once per Configure, and a console that cannot be
	// asked is asked once.
	warned bool
}

// supports is the first sentence of the version messages (docs/design/
// public-surface.md §5.2), for an error (lower case) or a diagnostic.
func (g *versionGuard) supports(got string) string {
	return fmt.Sprintf("this provider release supports UniFi Network %s; the console runs %s", g.want, got)
}

// warning is the diagnostic for the kinds the guard does not check (those
// without versionPolicy exact): the first sentence of §5.2 when the console
// runs another Network version than the pin, once per Configure; "" when the
// versions match, the version cannot be read, or it was already given.
func (g *versionGuard) warning(ctx context.Context) string {
	if g.want == "" {
		return ""
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.warned {
		return ""
	}
	g.warned = true
	got := g.got
	if got == "" {
		v, err := g.read(ctx)
		if err != nil {
			return ""
		}
		got, g.got = v, v
	}
	if sameVersion(got, g.want) {
		return ""
	}
	msg := g.supports(got)
	return strings.ToUpper(msg[:1]) + msg[1:] + "."
}

func (g *versionGuard) check(ctx context.Context) error {
	if g.want == "" {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.done {
		return g.result
	}
	got := g.got
	if got == "" {
		v, err := g.read(ctx)
		if err != nil {
			return fmt.Errorf("reading the console's UniFi Network version: %w", err)
		}
		got, g.got = v, v
	}
	g.done = true
	if !sameVersion(got, g.want) {
		g.result = fmt.Errorf("%s. These resources are unavailable on it: %s. "+
			"Use a provider release that matches the console's Network version",
			g.supports(got), strings.Join(g.tokens, ", "))
	}
	return g.result
}

// sameVersion: the controller reports the bare version ("10.4.57"); a build
// suffix after a non-digit separator is accepted.
func sameVersion(got, want string) bool {
	if got == want {
		return true
	}
	if len(got) > len(want) && got[:len(want)] == want {
		c := got[len(want)]
		return c < '0' || c > '9'
	}
	return false
}

// wrap puts the guard in front of a binding.
func (g *versionGuard) wrap(b engine.Binding) engine.Binding { return &guarded{Binding: b, g: g} }

// guarded is a binding behind the guard; API and SiteID pass through, and a
// kind is checked only when its versionPolicy is exact.
type guarded struct {
	engine.Binding
	g *versionGuard
}

func (g *guarded) check(ctx context.Context, k *engine.Kind) error {
	if k.VersionPolicy != engine.VersionExact {
		return nil
	}
	return g.g.check(ctx)
}

func (g *guarded) List(ctx context.Context, k *engine.Kind) ([]map[string]any, error) {
	if err := g.check(ctx, k); err != nil {
		return nil, err
	}
	return g.Binding.List(ctx, k)
}

func (g *guarded) Get(ctx context.Context, k *engine.Kind, id string) (map[string]any, bool, error) {
	if err := g.check(ctx, k); err != nil {
		return nil, false, err
	}
	return g.Binding.Get(ctx, k, id)
}

func (g *guarded) Create(ctx context.Context, k *engine.Kind, body any) (any, error) {
	if err := g.check(ctx, k); err != nil {
		return nil, err
	}
	return g.Binding.Create(ctx, k, body)
}

func (g *guarded) Update(ctx context.Context, k *engine.Kind, id string, body map[string]any) (any, error) {
	if err := g.check(ctx, k); err != nil {
		return nil, err
	}
	return g.Binding.Update(ctx, k, id, body)
}

func (g *guarded) Delete(ctx context.Context, k *engine.Kind, id string) (bool, error) {
	if err := g.check(ctx, k); err != nil {
		return false, err
	}
	return g.Binding.Delete(ctx, k, id)
}

// Read passes a function's read through to a binding that serves reads
// (engine.Reader). The functions are not version-coupled: no check.
func (g *guarded) Read(ctx context.Context, fn *engine.Function, path, siteID, id string) (map[string]any, bool, error) {
	r, ok := g.Binding.(engine.Reader)
	if !ok {
		return nil, false, fmt.Errorf("internal error: %s cannot be served (no reader for it)", fn.Token)
	}
	return r.Read(ctx, fn, path, siteID, id)
}

// ReadAll is Read for a collection.
func (g *guarded) ReadAll(ctx context.Context, fn *engine.Function, path, siteID string) (map[string]any, error) {
	r, ok := g.Binding.(engine.Reader)
	if !ok {
		return nil, fmt.Errorf("internal error: %s cannot be served (no reader for it)", fn.Token)
	}
	return r.ReadAll(ctx, fn, path, siteID)
}
