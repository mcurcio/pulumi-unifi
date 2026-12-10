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
	"errors"
	"fmt"
	"strings"
)

// ErrNoTakeOverTarget is what a take-over-only Create's error Is when the
// controller holds no object with the natural key.
var ErrNoTakeOverTarget = errors.New("no object to take over")

// NoTakeOverTarget is a take-over-only Create's refusal: the site holds no
// object of the kind with the declared natural key, and the kind never
// makes one. Its message names the kind, the site, the key and the keys the
// site does hold, and never a path, an API or a backend.
type NoTakeOverTarget struct {
	// Token is the kind's public token ("unifi:device:Device").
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
