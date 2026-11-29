# Live regression suite

Every API of the provider, exercised through the pinned Pulumi CLI and the one
Python SDK against a real UniFi OS Server, booted fresh and set up headlessly
once per run (`test/live`).

```
make test-regression UOS_INSTALLER=<pinned installer> PULUMI=<3.230.0 CLI>
```

It is an OFFLINE / local tier like the other live tiers (privileged Docker,
the 875 MB installer). The run ends with a coverage summary, one line per
manifest entry: `passed`, `failed` (with the failing step), `blocked` (with the
measured reason) or `pending` (no suite yet). The same report is written to
`build/regression/coverage.json` (gitignored).

## The manifest: `coverage.yaml`

Every resource token and every function token of the one schema, and every
provider config variable, has an entry. `make test` runs
`TestCoverageManifest` (Tier-1, no Docker), which fails when:

- a token of the schema (`provider/pkg/gen/testdata/tokens.txt`, and the
  generated `schema.json` when a build has run) has no entry, or an entry names
  no token; a config variable has no behaviour, or a behaviour no variable;
- a class does not fit its kind, a blocked entry gives no reason, a read entry
  lists no checks;
- an entry names a suite that is not registered or does not cover it, or a
  registered suite covers an entry that does not name it.

The crud steps: `create` (a raw GET shows the declared values), `read`
(refresh keeps the id, then no changes), `no-op`, `update` (in place, the
unmanaged field kept, a dropped field reset), `drift` (an out-of-band change of
a managed field shows as exactly that property, and `up --refresh` puts it
back), `import` (into a second stack by the documented import id: the name for
a kind with a required name, else the id; then no changes), `destroy` (gone on
the controller) and `gone` (an object deleted out of band: a refresh finds it
gone, a destroy that does not refresh still succeeds).

Classes and the steps each promises (a run passes an entry only when every
promised step passed):

| class | steps |
|---|---|
| `crud` | create, read, no-op, update, drift, import, destroy, gone |
| `singleton` | adopt, update, drift, release |
| `read` | its own `checks`: get, list, empty, not-found |
| `config` | the behaviour itself |
| `blocked` | none; `reason` says why, as measured against the server |

A `blocked` reason must be a measurement (the request and the answer), not a
guess. A read entry that cannot promise every check says why in `limit` (a
device-less controller lists no devices, so `listDevices` is checked for the
empty list and `getDevice` for not-found).

## The suites

A suite is Go, registered in a `suites_<group>.go` file, built from one of
three generic lifecycles (`lifecycle.go`) and a fixture:

- `crudSuite(name, CRUDFixture{...})`: the inputs to create and update, the
  independent wire read (`Get`), the expected wire values, an out-of-band
  change of a managed field (`Drift`), an out-of-band change of inputs the
  program never declares (`Unmanaged`, which the update must keep; a kind
  whose inputs are all required says so in `NoUnmanaged`), the raw delete
  (`Remove`) and a sweep of leftovers. An official (framework-served) kind is
  data: `officialSuite(name, OfficialKind{...})` derives its fixture from the
  collection path, the variant's discriminator and the inputs, since the
  official API's wire names are the schema's;
- `singletonSuite(name, SingletonFixture{...})`: the same, plus `Restore`,
  which always puts the object back as it was before the run;
- `readSuite(name, ReadFixture{...})`: fixtures declared through the provider
  and one check per function and step.

Every suite drives the one data-driven program in `program/`: the harness
writes the resources and invokes to declare as the stack config value `spec`
(public tokens and schema property names; the SDK's Python names are derived
by `PyName`). Fixtures are created through the provider or the API, never
baked in. Every name carries the run's unique prefix; every stack is
destroyed and removed, every leftover swept and every singleton restored by
test cleanups, which run when a step fails too.

The Pulumi CLI runner, the raw controller client and the check helpers are
the shared live harness (`test/live/harness`), the same the CLI driver
(`test/e2e/cli`) and the engine-kind driver (`test/e2e-private`) use.

`REGRESSION_SUITES=dns-a-record,dns-read` runs only those suites (the others
report `not-run`); `REGRESSION_STRICT=1` fails the run while any entry is
pending.
