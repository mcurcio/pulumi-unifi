package engine

// The take-over-only lifecycle (docs/design/device-take-over.md, frozen):
// a kind whose objects the controller makes on its own (an adopted device)
// is taken over on Create, written through its Writer when the API that
// reads it has no write, and released on Delete.
//
// Create (Kind.TakesOverOnly):
//   - lists the kind on the API that reads it and matches the natural key
//     (exact string equality, as byKey does);
//   - no match: a *NoTakeOverTarget, which Is ErrNoTakeOverTarget; nothing
//     is posted, nothing is written;
//   - several: the ambiguous-key error lookupByKey already gives;
//   - one: its id is the stored id; every declared writable input that
//     differs from the live value is written as Update writes it; the
//     outputs are that object's, with the declared inputs.
//
// Update (Kind.Writer != nil): finds the writer's object by the natural
// key's value (Writer.NaturalKey) on the writer's API, PUTs a body of the
// managed paths only (the declared writable inputs on the writer's wire
// names), and returns once that PUT answers 2xx, after at most one read of
// the object on the reading API for the outputs. It never reads the object
// again, whatever its state: a device that is offline takes the change
// when it reconnects (design rule 3: a write is done when the controller
// stores it).
//
// Delete (Kind.Releases): no request; a warning says the object stays on
// the controller as it is.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
)

// ErrNoTakeOverTarget is what a take-over-only Create's error Is when the
// controller holds no object with the natural key.
var ErrNoTakeOverTarget = errors.New("no object to take over")

// NoTakeOverTarget is a take-over-only Create's refusal: the site holds no
// object of the kind with the declared natural key, and the kind never
// makes one. Its message names the kind, the site, the key and the keys the
// site does hold, and never a path, an API or a backend.
type NoTakeOverTarget struct {
	// Token is the kind's public token ("unifi-native:device:Device").
	Token string
	// Site is the site the lookup ran on, as configured (a name or an id).
	Site string
	// Key is the declared natural key, as describeKey renders it
	// (`macAddress="00:00:5e:00:53:01"`).
	Key string
	// Held lists the natural keys of the kind's objects on the site, sorted
	// (empty: the site holds none).
	Held []string
}

// Error is the frozen message (docs/design/device-take-over.md §3, E1).
func (e *NoTakeOverTarget) Error() string {
	held := "none"
	if len(e.Held) > 0 {
		held = strings.Join(e.Held, ", ")
	}
	return fmt.Sprintf("no %s on site %q has %s (the site has: %s); %s never creates one, it takes over one the controller already holds: add it on the controller first, or correct the key",
		e.Token, e.Site, e.Key, held, e.Token)
}

// Is makes a NoTakeOverTarget match ErrNoTakeOverTarget.
func (e *NoTakeOverTarget) Is(target error) bool { return target == ErrNoTakeOverTarget }

// takeOver is a take-over-only kind's Create: it finds the one object the
// controller holds with the declared natural key, writes the declared
// writable inputs that differ from it, and stores its id. It never posts.
func (e *Engine) takeOver(ctx context.Context, k *Kind, inputs resource.PropertyMap, body map[string]any) (string, resource.PropertyMap, error) {
	hits, held, err := e.byKey(ctx, k, body)
	if err != nil {
		return "", nil, err
	}
	desc := describeKey(k, keyValues(k, body))
	switch len(hits) {
	case 0:
		sort.Strings(held)
		return "", nil, &NoTakeOverTarget{Token: k.Token, Site: e.siteOf(inputs), Key: desc, Held: held}
	case 1:
	default:
		return "", nil, e.ambiguousKey(k, desc, hits)
	}
	id := idOf(k, hits[0])
	// The list answers a summary of each object; the outputs are the
	// object's own, read on its item.
	live, err := e.fetch(ctx, k, id)
	if err != nil {
		return "", nil, err
	}
	if writes(k, live, body) {
		if err := e.write(ctx, k, id, body); err != nil {
			return "", nil, err
		}
	}
	return e.StoredID(k, id), e.withSite(ctx, e.outputs(k, overlay(k, live, body), body), inputs), nil
}

// updateThroughWriter is the Update of a kind written through its Writer: one
// write of the managed paths, then at most one read of the object on the
// reading API for the outputs. It never waits for the object to change
// state (design rule 3: a write is done when the controller stores it).
func (e *Engine) updateThroughWriter(ctx context.Context, k *Kind, id string, newInputs resource.PropertyMap) (resource.PropertyMap, error) {
	raw, err := e.ParseID(k, id)
	if err != nil {
		return nil, err
	}
	nw, err := ToWire(k, newInputs)
	if err != nil {
		return nil, err
	}
	if hasUnknown(nw) {
		return nil, errors.New("update: inputs hold unknown values")
	}
	if err := e.write(ctx, k, raw, nw); err != nil {
		return nil, err
	}
	obj := DeepCopy(nw).(map[string]any)
	if live, err := e.fetch(ctx, k, raw); err == nil {
		obj = overlay(k, live, nw)
	}
	return e.withSite(ctx, e.outputs(k, obj, nw), newInputs), nil
}

// writes says whether a declared writable input differs from the live
// object's value.
func writes(k *Kind, live, declared map[string]any) bool {
	for _, w := range sortedKeys(writable(k)) {
		v, ok := declared[w]
		if ok && !Equal(live[w], v) {
			return true
		}
	}
	return false
}

// writable maps the wire name of each of k's fields its Writer writes to the
// Writer's wire name for it (both by the field's property name). k takes
// over only, so it has a Writer (checkLifecycle).
func writable(k *Kind) map[string]string {
	out := map[string]string{}
	props := byProperty(k.Fields)
	for _, ww := range sortedKeys(k.Writer.Fields) {
		if f := props[k.Writer.Fields[ww].Property]; f != nil {
			out[f.Wire] = ww
		}
	}
	return out
}

// write sends the declared writable inputs through k's Writer: it lists the
// writer's objects, finds the one with the natural key's value (never by
// k's id: no binding receives another API's id), and PUTs a body of the
// managed paths only, on the writer's wire names. It returns when the PUT
// answers.
func (e *Engine) write(ctx context.Context, k *Kind, id string, declared map[string]any) error {
	w := k.Writer
	key := map[string]any{}
	for i, p := range w.NaturalKey {
		v, _ := Get(declared, strings.Split(k.NaturalKey[i], "."))
		Set(key, strings.Split(p, "."), v)
	}
	hits, _, err := e.byKey(ctx, w, key)
	if err != nil {
		return err
	}
	switch len(hits) {
	case 0:
		return fmt.Errorf("%s %s is gone from the controller; run `pulumi refresh` (none has %s)",
			k.Token, id, describeKey(k, keyValues(k, declared)))
	case 1:
	default:
		return fmt.Errorf("%s %s: %d objects on the controller have %s; it writes none of them", k.Token, id, len(hits),
			describeKey(k, keyValues(k, declared)))
	}
	body := map[string]any{}
	for rw, ww := range writable(k) {
		if v, ok := declared[rw]; ok {
			body[ww] = DeepCopy(v)
		}
	}
	_, err = e.bind(w).Update(ctx, w, idOf(w, hits[0]), body)
	return err
}

// overlay is the live object with the declared inputs on top: the outputs
// of a write the controller has stored.
func overlay(k *Kind, live, declared map[string]any) map[string]any {
	out := DeepCopy(live).(map[string]any)
	for _, p := range LeafPaths(k, declared) {
		v, _ := Get(declared, p)
		Set(out, p, DeepCopy(v))
	}
	return out
}

// checkLifecycle checks a kind's create and delete behaviours and its
// Writer (docs/design/device-take-over.md §2).
func checkLifecycle(k *Kind) error {
	switch k.Create {
	case CreateMake, CreateTakeOverOnly:
	default:
		return fmt.Errorf("%s has create %q", k.Token, k.Create)
	}
	switch k.Delete {
	case DeleteDelete, DeleteRelease:
	default:
		return fmt.Errorf("%s has delete %q", k.Token, k.Delete)
	}
	if k.Delete == DeleteRelease && !k.TakesOverOnly() && !k.IsSingleton() {
		return fmt.Errorf("%s: only a kind the provider never makes is released on delete", k.Token)
	}
	if k.TakesOverOnly() && (len(k.NaturalKey) == 0 || !k.ListGet || k.IsSingleton() || k.Replace || k.Writer == nil) {
		return fmt.Errorf("%s: a take-over-only kind is a listed collection with a natural key, written through its writer", k.Token)
	}
	w := k.Writer
	if w == nil {
		return nil
	}
	switch {
	case !k.TakesOverOnly():
		return fmt.Errorf("%s: only a take-over-only kind has a writer", k.Token)
	case w.Writer != nil || w.Token != "" || w.Getter != "":
		return fmt.Errorf("%s: its writer has a writer, a token or a getter", k.Token)
	case w.API != APIV2 && w.API != APIClassic && w.API != APIOfficial:
		return fmt.Errorf("%s: its writer has api %q", k.Token, w.API)
	case w.IDField == "" || w.IDParam() == "" || !w.ListGet || w.IsSingleton() || w.Replace:
		return fmt.Errorf("%s: its writer is a listed collection with an id field and an item path", k.Token)
	case len(w.NaturalKey) != len(k.NaturalKey):
		return fmt.Errorf("%s: its writer's natural key has %d paths, the kind's %d", k.Token, len(w.NaturalKey), len(k.NaturalKey))
	}
	props := byProperty(k.Fields)
	for _, ww := range sortedKeys(w.Fields) {
		f := props[w.Fields[ww].Property]
		if f == nil || f.ReadOnly || f.OutputOnly {
			return fmt.Errorf("%s: its writer writes %s, which is not an input of the kind", k.Token, w.Fields[ww].Property)
		}
	}
	return nil
}
