package contract

// The take-over-only lifecycle in the contract and its compile
// (docs/design/device-take-over.md §5): frozen with the slice's interfaces.
// The implementer replaces each t.Skip with the test the comment states; no
// skip survives the slice (AC10).

import "testing"

const frozenTakeOver = "device take-over slice: frozen interface, not implemented yet"

// AC11. A resource with create: takeOverOnly and delete: release whose
// official binding has verbs [read] and a write: compiles to an engine.Kind
// with Create CreateTakeOverOnly, Delete DeleteRelease, Replace false, the
// official read paths, the contract's fields (macAddress and name inputs,
// every other field output-only), and a Writer of the write binding's api,
// paths, idField, envelope and versionPolicy, whose NaturalKey is the
// write's key in the resource's naturalKey order and whose Fields are the
// write's fields only (name -> name). The kind's VersionPolicy is the
// writer's (exact). Probe P6: compile the read-only official binding
// without its Writer -> this test fails.
func TestCompileTakeOverOnlyKind(t *testing.T) { t.Skip(frozenTakeOver) }

// AC12. The compile refuses, each with its own message: takeOverOnly with
// no naturalKey; a write: on a binding whose verbs include a write (create,
// update, patch or delete); verbs [read] with no write:; a write: whose key
// lacks a naturalKey property; a write: field that is not a contract input
// of the resource; a write: nested in a write:; delete: release without
// takeOverOnly on a collection (a kind the provider makes is deleted).
func TestCompileTakeOverOnlyRefusals(t *testing.T) { t.Skip(frozenTakeOver) }

// AC13. contract.Delta classifies adding create: takeOverOnly or delete:
// release to an existing resource as breaking, and a new resource that has
// them as additive.
func TestDeltaTakeOverLifecycle(t *testing.T) { t.Skip(frozenTakeOver) }
