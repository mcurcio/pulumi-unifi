package engine_test

// The take-over-only lifecycle (docs/design/device-take-over.md §5): Tier-1
// tests on the engine, frozen with the slice's interfaces. Each runs on a
// synthetic kind the fake controller serves (no Ubiquiti names): "Gadget",
// read through an official-style collection keyed by a UUID id with a
// macAddress natural key, written through a classic-style collection
// (Writer) keyed by "_id" with the key at "mac". Gadgets are seeded with
// srv.Put; none can be created. A seeded gadget may be offline (state
// OFFLINE) forever.
//
// The implementer replaces each t.Skip with the test the comment states;
// no skip survives the slice (AC10).

import (
	"testing"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
)

// The refusal is an error (E1); its Is is ErrNoTakeOverTarget (AC2).
var _ interface {
	error
	Is(error) bool
} = (*engine.NoTakeOverTarget)(nil)

const frozen = "device take-over slice: frozen interface, not implemented yet"

// AC1. Create of a take-over-only kind with a seeded macAddress returns the
// seeded object's id (its UUID) and outputs holding every read field, and
// sends no POST. When the declared name equals the live one it sends no PUT.
func TestTakeOverCreateTakesTheHeldObject(t *testing.T) { t.Skip(frozen) }

// AC2. Create with a macAddress no seeded object has fails with an error
// that errors.Is ErrNoTakeOverTarget, whose message is E1 with the held
// keys listed; the request log holds reads only (no POST, no PUT).
// Probe P2: let Create fall through to the make path (post a new object)
// when nothing matches -> this test fails.
func TestTakeOverCreateRefusesAMissingKey(t *testing.T) { t.Skip(frozen) }

// AC3. Two seeded objects with one macAddress: Create fails naming both
// ids (the ambiguous-key error), and writes nothing.
func TestTakeOverCreateRefusesAnAmbiguousKey(t *testing.T) { t.Skip(frozen) }

// AC4. Create with a declared name that differs from the live one writes it
// through the Writer: one writer list (found by mac), one PUT on the
// writer's item path whose body is exactly {"name": <declared>}; the
// outputs carry the declared name.
func TestTakeOverCreateWritesTheDeclaredName(t *testing.T) { t.Skip(frozen) }

// AC5. Update of an OFFLINE gadget's name returns nil within a 2 s context
// deadline; after the PUT the log holds at most one read of the item on the
// reading API and no other request. Probe P1: after the PUT, poll the
// reading API until state is ONLINE (the bridged provider's 3-minute wait)
// -> this test fails (deadline, or a second read).
func TestTakeOverUpdateReturnsWhenTheControllerStores(t *testing.T) { t.Skip(frozen) }

// AC6. The Update PUT body holds the managed paths only, on the writer's
// wire names: no live field the writer read (state, stats, port tables) is
// sent back, and the writer's id is in the path, never this kind's UUID.
// Probe P3: build the body with MergeBody over the writer's live object
// -> this test fails. Probe P4: PUT on the writer's item path with this
// kind's id -> this test fails.
func TestTakeOverUpdateSendsTheManagedPathsOnly(t *testing.T) { t.Skip(frozen) }

// AC7. Delete of a release kind sends no request, returns nil, warns once
// (the object stays on the controller), and a later list still holds it.
// Probe P5: let Delete call the binding's Delete -> this test fails.
func TestReleaseDeleteSendsNothing(t *testing.T) { t.Skip(frozen) }

// AC8. Import (Read with importing) by the UUID or by the macAddress
// returns the UUID and inputs macAddress and name, and a following Diff of
// those inputs plans no change.
func TestTakeOverImportByIDOrKey(t *testing.T) { t.Skip(frozen) }

// AC9. Read of an id the reading API answers 404 for is gone (ErrNotFound),
// so a refresh drops it from state; a Writer lookup that finds no object
// for an Update is an error naming the key, never a create.
func TestTakeOverGoneObject(t *testing.T) { t.Skip(frozen) }
