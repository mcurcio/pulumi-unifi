# Device take-over: the frozen page

**Status:** frozen (interfaces committed, no behaviour). One slice: a `device:Device` resource
with a take-over-only lifecycle. Bodies, the contract rows below and the tests' bodies land in
the implementation commit on the same branch; an implementer who hits a wall appends to
`.claude/errata.md` and stops, never edits this page locally.

## 1. What the slice delivers

A program declares an adopted device by its MAC address and sets its name. Nothing here
creates, adopts, forgets or restarts a device:

| Step | What happens | Requests |
|---|---|---|
| create | finds the adopted device with the MAC on the site; writes the name if it differs | device list; at most one write |
| update | writes the name; done when the controller stores it | the writer's list, one PUT, at most one read |
| delete | releases: the device leaves the stack, stays adopted, keeps its name | none |
| refresh, import | reads the device by its id; import also by MAC | one read |

The one promise that motivates the slice: **a write is done when the controller stores it**.
The provider never waits for a device to come online; an offline device takes its new name
when it reconnects.

## 2. Shape

The pinned Integration API reads devices (`getDevice`, `listDevices`, by the device's UUID)
and writes none (its device verbs are adopt and remove). The Network app's own API writes the
device's settings by its own id. So the kind is **read through the official collection and
written through a writer**:

```
Device (engine.Kind, api official)  -- id: the device's UUID, natural key macAddress
  reads:  the official device collection and item (getDevice is its getter, unchanged path)
  Writer (engine.Kind, the Network app's device collection) -- found by mac, never by the UUID
  writes: PUT of the managed paths only ({"name": ...})
```

Why not a classic-only kind: `getDevice` already exists keyed by the UUID, and every resource's
getter is `get<Resource>` keyed by the resource's id (`TestEveryResourceHasGetter`, lint R5).
A classic-only `Device` would need another name or a getter that contradicts `listDevices`.
One write still goes to one API (one call, nothing half-written), and no binding ever receives
the other API's id (the frame's rule 3).

### Lifecycle vocabulary

`engine.Kind` gains (`provider/pkg/engine/surface.go`, committed):

```go
Create string `json:"create,omitempty"` // CreateMake ("") | CreateTakeOverOnly ("takeOverOnly")
Delete string `json:"delete,omitempty"` // DeleteDelete ("") | DeleteRelease ("release")
Writer *Kind  `json:"writer,omitempty"` // the kind on the API that writes it; nil: its own API
func (k *Kind) TakesOverOnly() bool
func (k *Kind) Releases() bool // a singleton, or Delete == DeleteRelease
```

`takeOverOrMake` (a create that makes when nothing has the key) is not in this slice; it joins
the vocabulary with the first kind that needs it.

The contract (`provider/pkg/contract/model.go`, committed) gains `Resource.Create`,
`Resource.Delete`, `KindBinding.Write *WriteBinding` and:

```go
type WriteBinding struct {
	KindBinding `yaml:",inline"`
	Key map[string]string `yaml:"key"` // naturalKey property -> wire path on the writing API
}
```

The engine's behaviour per flag is frozen in the comment heading
`provider/pkg/engine/takeover.go`. The compile (`contract.collectionKind`) takes an official
binding with `verbs: [read]` and a `write:` into a Kind with `Replace: false`, `Create`,
`Delete`, the contract's fields, and a `Writer` built as a model kind is (paths, idField,
envelope, versionPolicy, fields with their model patterns), with `NaturalKey` from `key` in
the resource's `naturalKey` order. The kind's `VersionPolicy` is the writer's.

## 3. Errors

| # | When | Error |
|---|---|---|
| E1 | create: no adopted object has the key | `*engine.NoTakeOverTarget` (Is `engine.ErrNoTakeOverTarget`): `no unifi:device:Device on site "default" has macAddress="00:00:5e:00:53:01" (the site has: <keys or none>); unifi:device:Device never creates one, it takes over one the controller already holds: add it on the controller first, or correct the key` |
| E2 | create or import: several objects have the key | the existing ambiguous-key error (`lookupByKey`), naming every id |
| E3 | update: the writer's list has no object with the key | `unifi:device:Device <id> is gone from the controller; run pulumi refresh` (the existing update-gone message) |
| E4 | the controller refuses the PUT | the binding's refusal, unchanged |
| E5 | another Network version than the pin | the existing version guard (the kind is `exact`) |

No message names a path, an API or a backend (`TestNoBackendInMessages`, `TestNoWirePathInErrors`).

## 4. The rows the implementation commits

`contract/device.yaml` (and the type `Device` renamed `DeviceResult`, which `getDevice`
returns; the `docs:` keys `types.Device.*` follow it):

```yaml
resources:
  Device:
    description: |-
      The settings of a device the site has adopted. The controller adopts devices; this resource never creates one. Creating it takes over the adopted device with the given MAC address and sets the declared settings; it fails, changing nothing, when the site has no adopted device with that address. Destroying it releases the device: it leaves the stack and stays adopted, with its current settings.

      A change is done when the controller stores it: the provider never waits for the device, and an offline device takes the change when it reconnects.

      Its id is the device's id; import it by the id or the MAC address.
    siteScoped: true
    create: takeOverOnly
    delete: release
    naturalKey: [macAddress]
    getter: getDevice
    fields:
      macAddress:
        type: string
        required: true
        replaceOnChange: true
        description: The device's MAC address, as the controller reports it (lowercase, colon-separated). Changing it takes over another device.
      name: {type: string, required: true, description: The device's name.}
      # then every other DeviceResult field, outputOnly: true, typed and
      # required as DeviceResult has it (adoptedAt ... uplink)
```

`bindings/device.yaml`:

```yaml
resources:
  Device:
    api: official
    collection: /v1/sites/{siteId}/devices
    itemPath: /v1/sites/{siteId}/devices/{deviceId}
    verbs: [read]
    write:
      api: classic
      kind: Device
      collection: rest/device
      listPath: stat/device
      itemPath: rest/device/{id}
      listGet: true
      idField: _id
      envelope: meta-data
      versionPolicy: exact
      key: {macAddress: mac}
      fields:
        name: {type: string, modelPattern: true}
```

`provider/pkg/uosmodel/kinds.yaml`: a `notSecret` entry for `Device.name` (the model marks it
secret by the support dump's redaction list; it is the device's display name) and a `listPath`
entry `stat/device`, each with its `source:`. `mac` is a `key`, not a field: the model's field
files list settings, not the identity the controller sets at adoption.

The JSON schemas (`contract.schema.json`: `create`, `delete`; `bindings.schema.json`: `write`)
and `contract.Delta` grow with them. Only `name` is writable: it is the one setting this slice
proves; every other setting of the model's `Device` waits for its own measured slice.

## 5. Acceptance criteria

Tier 1 (`make test`, no Docker; unit and golden):

- **AC1-AC9** engine, on a synthetic take-over kind served by the fake controller: the tests
  named in `provider/pkg/engine/takeover_test.go`, each stated in its comment.
- **AC10** no `t.Skip(frozen...)` survives the slice.
- **AC11-AC13** compile, refusals and delta: `provider/pkg/contract/takeover_test.go`.
- **AC14** `make conform`, `make schema-check`, `make model-check` (digests rebased by
  `make schema` after review), `TestEveryResourceHasGetter` and the lints pass with `Device`
  served; the resource count is 27.
- **AC15** `resources.json` transcript gains `unifi:device:Device`: take over (no write), take
  over with a rename, rename, release; rebased with `UPDATE_GOLDEN=1` after review.
- **AC16** `test/regression/coverage.yaml` gains `unifi:device:Device`, and its suite checks the
  one step a fresh controller allows: a create on an unheld MAC fails with E1, and
  `listDevices` is still empty after it.

Tier 1 mock (`make test-mock`, Docker): **AC17** the plugin takes over the spec example's
device when the declared name equals the example's (no write is sent; the mock serves only the
official API), reads it, and releases it.

Docs: **AC18** CLAUDE.md and README counts and the `device` module text say what the resource
does and does not do.

## 6. Mutation probes

| # | Mutation | Fails |
|---|---|---|
| P1 | after the PUT, poll the device until it is `ONLINE` | `TestTakeOverUpdateReturnsWhenTheControllerStores` |
| P2 | a create on an unheld MAC falls through to a POST | `TestTakeOverCreateRefusesAMissingKey`, AC16 live |
| P3 | the PUT body is the writer's live object merged (`MergeBody`) | `TestTakeOverUpdateSendsTheManagedPathsOnly` |
| P4 | the PUT goes to the writer's item path with the UUID | `TestTakeOverUpdateSendsTheManagedPathsOnly` |
| P5 | a release kind's Delete calls the binding's Delete | `TestReleaseDeleteSendsNothing` |
| P6 | the compile drops the `Writer` | `TestCompileTakeOverOnlyKind` |

## 7. What the live tier cannot prove, and what does

A fresh UniFi OS Server has no adopted device (measured: `listDevices` and `listPendingDevices`
are empty), and nothing in the pinned image can adopt one. Live proves only E1 and the empty
read. It cannot prove: a take-over of a held device, the writer list's row shape, the PUT
landing and merging, the official read showing a name written through the writer, an offline
rename, or a release leaving the device adopted. Tier 1 freezes the exchanges (AC15); a user's
first `pulumi import` of adopted devices and a previewed update against them is the first proof
against a real device, so a move to this resource imports and previews before it applies.

## 8. Risks

- **Unmeasured wire.** The writer's list path, row shape and the PUT's merge are from the
  model and prior art, not measured here. The PUT carries only `name`; if the controller
  replaced rather than merged, a rename would reset the device's other settings. The classic
  PUT merges on every classic kind measured so far; the first real rename is the proof (§7).
- **Version coupling on reads.** The kind is `exact` for its writer, so a refresh also refuses
  on another Network version, though the read itself is version-neutral.
- **Two APIs per kind.** The first kind read and written through two APIs. Each write is still
  one call to one API.
