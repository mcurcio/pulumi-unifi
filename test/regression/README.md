# Live regression suite

Every API of the provider, exercised through the pinned Pulumi CLI and the one
Python SDK against a real UniFi OS Server, booted fresh and set up headlessly
once per run (`test/live`).

```
make test-regression UOS_INSTALLER=<pinned installer> PULUMI=<the pinned 3.278.0 CLI>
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

- a token of the schema (the committed contract, `contract/`, and the
  generated `schema.json` when a build has run) has no entry, or an entry names
  no token; a config variable has no behaviour, or a behaviour no variable;
- a class does not fit its kind, a blocked entry gives no reason, a read entry
  lists no checks;
- an entry names a suite that is not registered or does not cover it, or a
  registered suite covers an entry that does not name it.

The crud steps: `typed-inputs` (the create and update inputs, every nested
object built with the SDK's typed `Args` class, preview: what a typed program
can declare; the other steps pass nested objects as plain dicts, which reach
the provider whatever the SDK types say), `create` (a raw GET shows the declared values), `read`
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
| `crud` | typed-inputs, create, read, no-op, update, drift, import, destroy, gone |
| `singleton` | adopt, update, drift, release |
| `takeOver` | refuse-unheld: a create on a key the controller does not hold fails with the take-over refusal, makes nothing, and leaks no wire detail (a fresh controller holds no adopted device, so this is the one step it allows) |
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
  (`Remove`) and a sweep of leftovers. An official kind (engine-served, as every kind since contract-first.md §8 step 4) is
  data: `officialSuite(name, OfficialKind{...})` derives its fixture from the
  collection path, the variant's discriminator and the inputs, since the
  official API's wire names are the schema's. A model kind (private v2 or
  classic, engine-served) is data too: `modelSuite(name, ModelKind{...})`
  takes its `Store` (`V2Store` or `ClassicStore`: the raw collection, item
  path and id field) and the expected wire values separately from the inputs,
  since the model's wire names are its own (snake_case), so the check never
  relies on the provider's name mapping;
- `singletonSuite(name, SingletonFixture{...})`: the same, plus `Restore`,
  which always puts the object back as it was before the run;
- `readSuite(name, ReadFixture{...})`: fixtures declared through the provider
  (or made raw, `Raw`, where no resource makes one: a hotspot voucher) and
  one check per function and step. Every check has its independent half,
  `Wire`, the raw path that answers the same read: a `get` must equal the raw
  object field by field (in the SDK's names; a field the result drops is a
  failure), a `list` must hold exactly the raw list's items, every page of
  it, in order and field by field, and nothing beside them (a list result is
  its `items` alone: no count or total), an `empty` list must be empty there too,
  and a `not-found` read must fail saying so. An engine-served kind's getter
  (whose wire names are the model's own) is checked by `engineGets` /
  `siteGets`: a get by id and by name must equal the fixture resource's own
  outputs field by field (`Same`, which exports them from the program) and
  the raw object (`Raw`); a singleton's get reads the run's site by its name
  and its id against the raw document.

The `config` suite exercises every provider config behaviour, each in its own
stack, over three probes that take every path a call can take: a
function (`index:getApplicationInfo`), an official resource (`dns:TxtRecord`) and
a model resource with an exact version policy (`qos:BandwidthProfile`). A
behaviour either works (every probe succeeds and its object is read back raw
on the site, then destroyed) or fails each probe alone with the expected
message, never a crash, and creates nothing. The key, where a behaviour sets
it in stack config, reaches `pulumi config set --secret` on stdin, never a
command line; the suite then checks that neither the stack config nor the
state nor `stack export` holds it in plaintext. The version guard is
exercised against the same console through a local TLS proxy that answers
its Network version (`stat/sysinfo`) as another release (`proxy.go`).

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

## Known defects the suite measures

- **Polymorphic nested and list types (fixed).** The spec models 77
  objects as a base with a `discriminator.mapping` to variants; every use of
  one that is not a whole resource body (a nested property, a list item, a
  read result) was typed as the base alone, which dropped every variant
  field (measured on 10.4.57: `dns:listRecords` items, `acl:listRules`
  filters, matching list `items`, a broadcast's `securityConfiguration`, a
  network's `ipv4Configuration` DHCP details, `metadata.configurable`) and
  failed 15 items (5 `typed-inputs` crud steps, 10 reads). Those uses are
  now unions of the variant types (CLAUDE.md "Variant families are
  unions"): the read checks compare each item field by field in the SDK's
  names (the wire keys through the provider's name map), and `typed-inputs`
  builds the variant Args class the value's discriminator selects. The
  matching list's read is one getter per variant (`firewall:get*MatchingList`,
  each read over a list of its own variant).
