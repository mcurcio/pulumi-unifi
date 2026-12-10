# Design: contract-first, one lifecycle

**Status:** BUILT, steps 1-6 (§12-§17 record each as built and its deviations; step 4 in two halves, §15 and §16; steps 5 and 6 in §17: the engine is the only runtime, and CI governs the contract). D1 decided 2026-11-29 (§10, Q1).

**Basis:** branch `research/private-api-model-source` at `f657f86`. At that commit:
- one build and one public surface ([public-surface.md](public-surface.md), built);
- a live regression suite (`make test-regression`: 67 passed, 15 failed, 7 blocked of 89);
- 26 resources, 50 functions, 169 types.

**Relation to earlier designs:**
- **[api-contract.md](api-contract.md)** froze the generated `schema.json` as a golden and gated breaking deltas. The unified build had to stop committing that schema, because it carries model-derived names. So today the byte freeze covers only the model-free spec stage (`spec-stage.golden.json`). The model kinds are covered by `tokens.txt` and digests alone. This design restores the guarantee over the **whole** surface and strengthens it: the contract stops being a golden copy of what generation emitted and becomes the **author** of the public surface.
- **[public-surface.md](public-surface.md):** its invariants I1-I6 and naming rules R1-R7 are unchanged; this design moves where they are held.
- **[private-binding.md](private-binding.md):** its layering (dispatch, engine, bindings, controller) is unchanged, and it becomes the only runtime.

---

## 0. Decision summary

The public API becomes a **committed, hand-reviewed contract**: one file per domain module. The pinned inputs (the beezly spec and the UniFi OS model) stop authoring the public surface. They are demoted to:
- a **conformance check**: does the contract still bind to the wire?
- a **proposal source**: what did Ubiquiti add, change or remove?

The runtime becomes **one lifecycle**: the engine serves every kind, and pulumi-provider-framework and pulschema are removed.

| Option | Public shape authored by | Breaking change visible as | Tracks Ubiquiti | Runtime | Verdict |
|---|---|---|---|---|---|
| A. Keep codegen, commit the generated schema as a golden | spec + model, through 42 gen files | a golden diff after a regen | automatically, including unwanted changes | framework + engine | Rejected. The surface is still derived, and a bump can reshape it; review sees the effect, never the intent. |
| **B. Contract-first, generated conformance and proposals** | **the contract** | **a contract diff, classified by a gate** | **by proposal, accepted by a person** | **engine only** | **Chosen.** |
| C. Fully hand-written, drop the pinned inputs | the contract | a contract diff | by hand, from live probes | engine only | Rejected. It loses the only machine check that the wire still matches: 77 variant objects and a version-pinned private model are exactly where hand maintenance drifts. |

---

## 1. Problem

1. **Generation authors the public API.** A spec bump can rename an operation, reorder an enum, add a required field, or promote a data source to a resource, and the public surface changes with it. The gates catch the effect after the fact (golden, tokens, delta), but the **intent** is never written down anywhere. The design lives in three editorial files plus 42 pass files:
   - `mappings.yaml`: 390 lines;
   - `kinds.yaml`: 243 lines;
   - `docs/api-standards.yaml`.
2. **The full surface has no committed form.** Since the unified build, `schema.json` and `surface.json` are gitignored. A reviewer cannot read the public API in the repo. They read `tokens.txt` (names only) and trust the gates.
3. **Two lifecycles.** The 19 framework-served kinds run on a generic HTTP runtime that needed six corrections to behave like the engine (`provider/pkg/provider`: body, read, update, diff, import, set semantics), so the corrections now carry the semantics. The engine already implements those semantics as rules (G-Q1, 404 = gone, natural-key import, unmanaged fields kept).
4. **One known shape defect is structural to the pipeline.** Variant objects used anywhere but as a whole resource body collapse to their base type. That causes all 15 live regression failures. It is a pulschema translation limit, repaired in our passes, not something the design chose.

## 2. Goals and non-goals

**Goals**
- The contract is the only author of the public surface. It is readable in the repo, one module per file.
- Every public change is a contract diff, classified as additive, compatible or breaking by a required gate.
- The pinned inputs keep the wire honest:
  - **conformance** fails loudly when a binding no longer resolves;
  - **proposals** list what Ubiquiti added.
- One lifecycle for every kind: Check, Diff, Create, Read, Update, Delete, Import and Invoke.
- Byte-identical continuity at the switch-over. Users see no change when authority moves.

**Non-goals**
- No change to the public surface itself in the switch-over step: tokens, types, ids and config stay the same.
- No new languages, release pipeline or publishing. Those are Phase 5 and owner decision D1.
- No hand-written SDKs. SDKs are still emitted by `pulumi package gen-sdk`, from the emitted schema.

## 3. Invariants

I1-I6 of public-surface.md hold. Added:

- **C1 Contract authority.** `schema.json` is a pure function of `contract/`. No pinned input, generator pass or binding can change a byte of it.
- **C2 Separation.** A contract file names no wire fact: no path, wire field name, backend, envelope or discriminator wire value. A binding file names no public fact except the public name it binds. Both are lints.
- **C3 Every change is classified.** A contract diff is classified by a required gate (§7). A breaking change needs a breaking marker in its Conventional Commits (a `!` or a `BREAKING CHANGE:` footer; until 2026-11-30 a CHANGELOG `### Breaking` bullet) and an alias or migration where one is possible.
- **C4 Conformance.** Every binding resolves against every supported pinned input (§6). A failure names the kind, the field and the input version. An unbound wire endpoint or field is a proposal, not a failure.
- **C5 One lifecycle.** Every resource and function is served by `provider/pkg/engine` through a binding. No second runtime.
- **C6 Deterministic emission.** `contract/` + `bindings/` give byte-identical `schema.json`, the compiled surface and the SDK.

## 4. Layout

```
contract/                      # the public API: committed, hand-reviewed (C1, C2)
  contract.schema.json         #   JSON Schema of the contract format itself
  provider.yaml                #   package name, config (apiKey, apiHost, siteId, allowInsecure), versions
  dns.yaml  firewall.yaml  acl.yaml  wifi.yaml  network.yaml  qos.yaml
  client.yaml  device.yaml  system.yaml  vpn.yaml  dpi.yaml  index.yaml
bindings/                      # the wire mapping: committed, reviewed (C2, C4)
  dns.yaml  ...                #   one per module, keyed by the contract's public names
provider/pkg/contract/         # load, validate, lint, emit schema.json, compile + classify deltas
provider/pkg/conform/          # conformance + proposals against the pinned spec and model
provider/pkg/engine/           # unchanged role; gains Invoke and variant families (§5)
provider/pkg/binding/{official,v2,classic}  # unchanged role; official gains pagination
```

These are removed at the end (§8 step 5):
- `provider/pkg/gen`'s pulschema passes;
- `pass_public_surface.go` and `coalesceDiscriminatedCRUD`;
- `metadata.json`, `openapi_generated.yml`;
- the framework glue in `provider/pkg/provider`;
- the pulschema and pulumi-provider-framework dependencies.

`mappings.yaml`, `kinds.yaml` and `api-standards.yaml` fold into `contract/` and `bindings/`. Their rules become lints over the contract (§7.1).

### 4.1 The contract format

One file per module. It holds **public meaning only**, in the vocabulary a network engineer uses. An excerpt:

```yaml
# contract/dns.yaml
module: dns
description: Local DNS records and forward domains of a site.
resources:
  ARecord:
    description: An A record that resolves a domain to an IPv4 address.
    family: Record                 # one of the variants of the Record family (§5.2)
    identity: {id: uuid, naturalKey: [domain]}
    siteScoped: true               # takes the common optional siteId (one site concept)
    aliases: [unifi:sites/v1:DnsARecord]
    inputs:
      domain:      {type: string, required: true, description: The domain the record answers for.}
      ipv4Address: {type: ipv4,   required: true}
      ttlSeconds:  {type: integer, default: 14400}
      enabled:     {type: boolean, default: true}
    outputs:
      id: {type: uuid}
    getter: getARecord              # every resource has one (TestEveryResourceHasGetter)
functions:
  listRecords:
    description: Lists the site's DNS records, every variant.
    returns: {list: Record}         # a family type: each item is its own variant (§5.2)
families:
  Record:
    variants: [ARecord, AaaaRecord, CnameRecord, MxRecord, SrvRecord, TxtRecord]
types: {}
```

Vocabulary:
- **Types:** `string`, `integer`, `number`, `boolean`, `uuid`, `ipv4`, `ipv6`, `cidr`, `mac`, `duration`, `enum`, `list`, `map`, `object`, a named type, or a family.
- **Field flags:** `required`, `default` (the value a dropped input resets to), `secret`, `replaceOnChange`, `outputOnly`, `deprecated` with a reason, `set: true` (order-free list).
- **Kind shapes:**
  - `shape: collection | singleton`;
  - `keyedBySite`;
  - an ordering field (`ordering: leadingBlock` with `unlisted: LAST | REJECT`).

Every fact the engine needs to be correct is a contract fact or a binding fact, never code.

### 4.2 The binding format

One file per module, keyed by public names. It holds **wire facts only**:

```yaml
# bindings/dns.yaml
ARecord:
  api: official                     # official | v2 | classic: routing only (I3)
  collection: /v1/sites/{siteId}/dns/policies
  item: /v1/sites/{siteId}/dns/policies/{id}
  variant: {field: type, value: A_RECORD}
  fields: {}                        # public name = wire name unless listed
  versionPolicy: none               # exact for model-sourced kinds (public-surface.md §5.2)
```

What else a binding carries:
- **Field mappings:** a wire name that differs from the public name, a `hidden:` internal field (kept at its live value on PUT, never public), and `legacy:` names that state is still read through.
- **Defaults:** `createDefaults`.
- **The delete's query:** `deleteQuery`, the wire delete's own query parameters at the values the framework sent (a broadcast's and a network's `force=false`; §16). Conformance checks each is a parameter of the delete and its value one the parameter admits.
- **Per-version deltas:** under `since:`/`until:` keys, for wire differences between supported Network versions (§6.2).

A binding moving to another backend (I3) edits only `api`, the paths and the fields here. C1 makes that provable: the emitted schema bytes do not change.

## 5. Runtime: one lifecycle

`dispatch` routes every token to `engine`, and `engine` uses `Binding` (`provider/pkg/engine/engine.go:40`). The compiled form of `contract/` + `bindings/` replaces `surface.json`. It is still a deterministic build output, embedded in the plugin, but generated from committed sources only.

### 5.1 What the engine gains

| Capability | Today | After |
|---|---|---|
| Functions (`get*`, `list*`) | the framework's Invoke + `OnPostInvoke` page aggregation | `Engine.Invoke`. A getter is Read by id or natural key; a list is a binding List with the official binding paging `offset`/`limit` (limit 200), as `pagination.go` does now. Read-only kinds (devices, clients, WANs) are contract kinds with `verbs: [read]`. |
| Variant families | the framework sees the base; `provider/pkg/provider/body.go` resolves the variant | a family is a contract fact: one wire collection, a discriminator in the binding, one kind per variant. The engine already pins a variant (`Kind.Variant`). Family-typed results emit each item as its own variant, which **fixes the 15 regression failures by construction**. |
| Unmanaged fields kept on PUT, 404 = gone, natural-key import, set diff, detailed diff | six corrections over the framework | engine rules, already implemented for engine kinds (`engine.go`, `values.go`), now applied to every kind |
| Site handling | framework path parameter + dispatch canonicalization | one rule. `siteScoped` kinds take the optional `siteId`, resolved by `controller.SiteResolver`. |

### 5.2 Variant families in the emitted schema

A family emits as:
- one resource per variant, as today;
- a family output type whose items are a Pulumi union of the variant types, with the discriminator as its `discriminator`.

Inputs that hold a family (a matching list's items, a broadcast's security configuration) take the variant types as a `oneOf` union input. Pulumi schema supports both, and pulschema's translation was the limit, not Pulumi.

Two things must be checked before the contract format is frozen:
- **Union rendering:** the SDK must render these unions with typed `Args` classes. `make test-sdk` and the `typed-inputs` regression step must cover it.
- **State compatibility:** the union shape is a public type change. It belongs to the precondition in §9, so it lands before the baseline, not after it.

## 6. Conformance and proposals

`make conform` reads the pinned inputs exactly as the build does today: fetched, digest-verified, never committed. It checks every binding:

- **The endpoint exists.** Each path and verb exists in the spec, or in the model for v2 and classic kinds.
- **Fields resolve.** Each bound field exists on the wire with a type compatible with its contract type, for example `ipv4` against a string with a dotted-quad pattern.
- **Required wire fields are covered.** Each one is a required input, a binding default, a create default or `hidden`.
- **Enums agree.** Contract enum values are a subset of the wire's closed set; a new wire value is a proposal.
- **The variant matches.** The discriminator value exists in the wire's mapping.

A failure blocks the build (C4).

`make propose` writes a report, `build/conform/proposals.md`, plus a machine-readable twin. It lists:
- new endpoints and verbs: for example "the official API now serves `PUT /firewall/policies`, so `firewall:Policy` could gain writes";
- new fields, enum values and variants;
- deprecations.

A person accepts a proposal by editing the contract and binding. The report never edits them.

### 6.1 The spec-bump workflow

1. **Bump the pin:** `openapi/SOURCE`, or `uos/` for the model.
2. **Run `make conform`.** On green, the bump is wire-compatible and ships with no public change.
3. **Read `make propose`.** Accept the additions worth having, as contract and binding edits; the §7 gate classifies them.
4. **Run `make test-regression`.** A live server proves it.

A CI job can do steps 1-3 on a schedule and open a PR. That is the BUILD-PLAN Phase 5 item, now with an intent-level diff to review instead of a regenerated schema.

### 6.2 Supported versions

`provider.yaml` lists the supported Network versions. Conformance runs per listed version, against each version's pinned inputs, and the binding's `since:`/`until:` deltas absorb wire differences.

This is where the open **version policy** decision (§10, Q2) lands. Today every model kind is `versionPolicy: exact`, so a console update breaks them until the pin moves. A supported range would need:
- conformance over each version in the range;
- a live regression run per version;
- a warning, not an error, outside the range.

## 7. Change governance

### 7.1 Lints over the contract (required, in `make test`)

These replace the generator passes that enforce the rules today:
- **Naming rules R1-R7:** module per file, no repeated module word, `<Variant><Concept>`, `get<Resource>`/`list<Plural>`, acronyms.
- **Leak lint C2/I2:** the current `TestPublicSurfaceNoLeak` rules, mutation-tested, run on `contract/` and on the emitted schema.
- **Coverage:**
  - every resource has a getter;
  - every `uuid` field that holds another object's id is marked `ref: <Kind>` or `opaque`;
  - every kind has a description and every field a description.
- **Binding hygiene:** a binding names only public names that exist; every contract kind has a binding.
- **Regression coverage:** `test/regression/coverage.yaml` is checked against the contract (`TestCoverageManifest`), not against `tokens.txt`.

### 7.2 The delta gate

`make contract-delta` compares the contract at the PR's base with its head and classifies each change:

| Class | Examples | Gate |
|---|---|---|
| Additive | new kind, function, optional input, output, enum value on an output | passes when the commits declare at least a `feat` |
| Compatible | description, new alias, a default made explicit at its current value, an input relaxed from required to optional | passes when the commits declare at least a `fix` |
| Breaking | removed or renamed kind (no alias), removed field, new required input, narrowed type, enum value removed from an input, `replaceOnChange` added, id or identity change | fails unless the commits declare it (a `!` or a `BREAKING CHANGE:` footer; until 2026-11-30, a CHANGELOG `### Breaking` bullet naming it); a rename without an alias always fails |

The current `TestNoUnacknowledgedBreakingDelta` logic carries over, applied to the contract, which is now readable in the diff itself. `tokens.txt` and the spec-stage golden are retired: the contract is the census.

The schema can also move with no contract edit: a change to the emitter (`contract.Emit`) or to the spec text a `docs:` pointer borrows. So the gate also compares the schema the base's **own** emitter emits (`tools/contract/base.sh`: the base's `provider/` archived, `provider/cmd/contract-emit` copied in, run on the base's contract and its pinned spec) with the schema the head emits. `contract.SchemaDelta` flags the schema-level breaking classes (a removed resource, function or type, compared through an alias; a removed input or output; a new required input; a changed property type; an enum value removed; a secret lost; `replaceOnChanges` added), and they need the same acknowledgement. The release job runs the same comparison against the previous release tag (as built, after the review of steps 5 and 6, then `make release-check`; since 2026-11-30 `make contract-delta CONTRACT_BASE_REF=<previous tag>` before semantic-release).

### 7.3 Versioning

The baseline (§9) is contract **v1**:
- a breaking class requires a major version;
- additive requires a minor;
- compatible and binding-only changes require a patch.

The release-time check that the version matches the delta classes, deferred in api-contract.md §4.2, reads the classifier's output. Since 2026-11-30 the version is semantic-release's, computed from the Conventional Commits on a merge to `main` (docs/RELEASING.md), so the check is on the commits: the range's commits must declare at least what its classes need (breaking → a breaking marker, additive → `feat`, compatible → `fix`; `provider/pkg/release`), on every PR and push (`make contract-delta`) and, in the release job, since the previous release tag. The marker, not the version number, is checked: whether a breaking marker makes a major or (an owner option while on 0.x) a minor is semantic-release's configuration.

## 8. Migration (each step builds, gates and ships on its own)

**Step 0, preconditions (§9).**

**Step 1, import (no behaviour change). BUILT (§12).** A one-shot `pulumi-gen-unifi contract import` writes `contract/` and `bindings/` from today's unified pipeline. Then it is deleted.

Gates:
- **C1 continuity:** `emit(contract)` is byte-identical to the generated `schema.json` at the same commit.
- `compile(contract, bindings)` equals `surface.json` for the engine kinds.
- For framework kinds, it equals `metadata.json`'s CRUD map: paths, verbs, variant.

Lints pass. The importer is reviewed, its output is reviewed, and the output is committed.

**Step 2, flip authority. BUILT (§13).**
- **Emission:** `make generate` emits `schema.json` from `contract/`.
- **Spec and model:** they feed only `make conform` and `make propose`.
- **Framework input:** the framework still runs, fed a `metadata.json` compiled from `bindings/`.
- **Retired:** `pass_public_surface.go`, the naming tables in `mappings.yaml`, `tokens.txt` and the spec-stage golden. `make contract-delta` replaces `make schema-delta`.
- **Gate:** the live regression results are unchanged (67/15/7).

**Step 3, `Engine.Invoke`. BUILT (§14).** Move every function to the engine, read-only kinds first (`device`, `client`, `vpn`, `dpi`, `index`).

Gates:
- the regression read suites;
- a **wire transcript equivalence** test: each function's requests (method, path, query) recorded under the framework and under the engine are equal on the fake controller (`provider/pkg/internal/fakectl`).

**Step 4, resources to the engine, one module per PR. BUILT** (first half §15: `dns`, `acl`, the `firewall` matching lists; second half §16: `wifi`, `network`, the `firewall` zones and policies), in this order: `dns` → `acl` → `firewall` (matching lists) → `wifi` → `network` → `firewall` (zones, policies).

Gates per module:
- the regression crud suites;
- wire transcript equivalence;
- the CLI migration proof, so existing stacks see no change.

The variant-family union types (§5.2) land with the module that owns the family. If §9 adopted them before the baseline, the module only switches its serving path.

**Step 5, remove the second runtime. BUILT (§17).** Delete:
- the framework, pulschema, the framework glue in `provider/pkg/provider`;
- `metadata.json`, `openapi_generated.yml`;
- `coalesceDiscriminatedCRUD`, `FixOpenAPIDoc` beyond what conformance needs to read the spec, and the 42 gen files they leave unused.

Gates:
- `TestLayerBoundaries` gains "nothing imports a second runtime";
- the plugin embeds the emitted schema and the compiled surface only (`TestOneBuildOutput`, updated).

**Step 6, governance in CI. BUILT (§17).** `contract-delta`, `conform` and the scheduled spec-bump proposal job.

## 9. Preconditions (before step 1)

1. **Owner decision D1 must also cover committing `contract/` and `bindings/`.** They contain names derived from the unlicensed spec and model:
   - kind and field names, wire paths, enum values;
   - never Ubiquiti files or text: descriptions are written by us.

   Publishing the SDK exposes the same names, so the two decisions are one. If D1 is "do not publish", a committed contract is not possible in a public repo. This design then waits, or the contract lives in a private repo.
2. **Fix the variant-family typing before the baseline:**
   - **Why first:** freezing first would make v1 carry the defect behind the 15 regression failures, and fixing it after is a v2.
   - **How:** do it once in the generator, as a pass producing §5.2's union types, where it is a data change over 77 objects rather than 77 hand edits.
   - **Gate:** the 15 failures pass.
   - **Done:** `openapi_variant_unions.go` + `pass_variant_unions.go`; deviations in
     public-surface.md §14.1 ("Variant families as unions").
3. **Settle the API-shape items, or schedule them as the first contract edits.** The choice is the owner's (Q4):
   - getters for the 7 engine-served kinds;
   - one `id` input on getters (**done**);
   - `<Resource>Result` getter types (**done**);
   - `dns:listPolicies` → `dns:listRecords` (**done**);
   - `qos:RuleOrdering`;
   - D2 names (**decided 2026-11-29: keep `qos:BandwidthProfile` and `client:MemberGroup`**).

   The three done items landed with the API naming review (public-surface.md §14.1, "API naming
   review"), which also named every type, enum and property by rule and added the naming lints.

   As contract edits they are the first real use of §7, and a good test of it.

## 10. Open questions for the owner

- **Q1 (= D1):** publish and commit the model-derived surface? **Decided 2026-11-29: the owner is fine
  publishing the SDK.** Under §9.1 that also covers committing `contract/` and `bindings/` (names only,
  never Ubiquiti files or text). Redistributing Ubiquiti's binaries (the installer, the controller
  image) is a separate question: they stay unpublished.
- **Q2, version policy:** exact pin (today) or a supported range with per-version conformance (§6.2)? It decides how much of `provider.yaml` and the bindings' `since:`/`until:` is built in step 1. **Decided 2026-11-29: an exact pin** (every model kind `versionPolicy: exact`; no `since:`/`until:`).
- **Q3, the contract format:** YAML per module (proposed) or the Pulumi schema JSON committed as is.
  - **Against JSON as the contract:** it would save the emitter. But it carries what the schema cannot express, in `x-` extensions: identity, ordering, families, refs, version policy. It also mixes public and wire facts.
  - **Recommended:** YAML, with `contract.schema.json` validating it.
  - **Decided 2026-11-29: YAML per module** (built).
- **Q4:** the API-shape items of §9.3 before v1 or as the first contract edits.
- **Q5:** keep pulumi-provider-framework through step 4 (proposed) or move straight to step 5 on one branch. **Decided 2026-11-29: keep it until every module moves. Done as proposed:** the framework stayed as the transcript gates' reference through step 4 and was removed in step 5, after the last module moved (§17).

## 11. Risks

| Risk | Mitigation |
|---|---|
| Hand maintenance of about 170 types | Imported once, not written. Afterwards the contract only changes when the API changes, and proposals list what to add. |
| The engine regresses a framework kind | One module per step; regression crud suites; wire transcript equivalence; CLI migration proof. |
| Conformance too weak, wire drift reaches users | Conformance covers presence, type, required coverage, enums and variants. The live regression suite is the final check, and is run on every pin bump (§6.1). |
| Union types render badly in an SDK | Measured before §5.2 is frozen (`make test-sdk`, `typed-inputs`); a precondition, not a surprise. |
| Licence | §9.1: no step lands before D1 covers it; `TestNoUbiquitiArtifacts` stays. |
| A second editorial format drifts from the old ones | They are folded, not kept alongside: `mappings.yaml`, `kinds.yaml` and `api-standards.yaml` are deleted in step 2, and their rules become contract lints. |

## 12. As built: step 1

Landed on `research/private-api-model-source` as four commits: the format and `provider/pkg/contract`; the one-shot importer (`pulumi-gen-unifi contract-import`); its reviewed output (`contract/`, `bindings/`, the gates); the importer's deletion.

**What exists.**
- `contract/contract.schema.json` (`$defs/provider`, `$defs/module`) and `bindings/bindings.schema.json`: JSON Schema 2020-12, unknown keys fail.
- `contract/provider.yaml` and 12 module files: 26 resources, 59 functions, 302 types. `bindings/`: 12 files; 19 framework kinds and 52 framework reads, 7 engine kinds and their 7 getters.
- `provider/pkg/contract`: `Load` (validate, decode, `Check`: every name resolves, every kind and function has one binding, a binding names only contract names, an engine field is a contract field or `hidden`, a variant is the contract's constant), `LintSeparation` (C2), `Emit`/`Schema` (C1), `Surface` + `MarshalSurface`, `CRUDMap`, `ResolveDocs`. It imports no generator or runtime layer (`TestLayerBoundaries`).
- Gates, in `make test`, `make schema-check` (model-free ones) and `make model-check` (all): `TestContractMatchesGenerated` (emit is byte-identical to the generated `schema.json`; the compiled surface equals `surface.json`; the compiled CRUD map equals `metadata.json`'s `crudMap`), `TestContractNoLeak` (the leak and naming lints of public-surface.md §9.1 over the emitted schema, with the same shrink-only allowlist), `TestContractTokensMatchInventory`, `TestContractLoads`, `TestContractFormatRejects`, `TestContractDocsResolve`, and mutation tests of the C2 lint and of `Check`.

**Deviations from §4.**
1. **Descriptions borrowed by pointer.** 353 description locations hold the pinned spec's own text. Committing it would commit Ubiquiti text (§9.1), so the contract leaves those locations empty and the module's binding names each one's JSON pointer into the pinned spec (`docs:`). `Emit` takes the resolved text, so C1 holds today only together with the fetched spec. The count is a shrink-only ratchet (`borrowedDocs` in `contract_test.go`): writing a location in our own words is a compatible contract edit that drops its `docs:` entry. C1 holds fully at zero.
2. **Variant constants are public.** A variant resource's discriminator input (`type: {const: A_RECORD, ...}`) and each union member's constant stay in the contract: they are values an SDK user writes. The union mapping is not written: `Emit` derives it from the members' constants (or the enum a member's discriminator takes). The wire discriminator a binding pins is `variant:`; `Check` fails when it is not the contract's constant.
3. **Engine wire facts stay in the binding.** For an engine kind, the wire's closed enum set, constraints, pattern, nullability, read-only/create-only, the reset value of a dropped field (`default`) and the legacy names are binding facts; the contract gives the public name, requiredness, secrecy, `outputOnly` and `ordering`. A validation pattern is the exception (after review, D1: committed files carry names, paths, types and our own descriptions, and a pattern is the text of the controller's field files): the binding marks the field `modelPattern: true` and `contract.Surface` takes the pattern from the pinned model at generate; a model that states none stops the build. The three patterns `qos:BandwidthProfile` carried moved this way, and `surface.json` is byte-identical. The reset values are not schema defaults today: making them contract `default`s would add schema defaults, a contract edit for later.
4. **Byte continuity facts.** The contract carries what the generated schema does, including what a hand-written contract would not choose: `typedInputs` (the engine getters' inputs are a typed object), `outputRequired` where the output side's requiredness differs, `output:` where the output side's shape differs (the `acl:Ipv4Rule`/`MacRule` filters are `any` as outputs, the known shape defect; one output description), and the declaration order of a resource's fields, whose required inputs come first in their order (it is the order `requiredInputs` is emitted in).
5. **One format file per directory.** The binding format is `bindings/bindings.schema.json`, beside the files it validates.
6. **Not yet in the contract:** `acl:Ipv6Rule` (built and tested, not served, so not in the schema; it stays in `kinds.yaml`), the framework's property name maps (`sdkToApiNameMap`; in the bindings since step 2, §13), versions beyond the exact pin (Q2: exact, so no `since:`/`until:`), and the folding of `mappings.yaml`, `kinds.yaml` and `api-standards.yaml` (step 2).

**Until step 2.** The generator still authors the surface. A change to what it emits needs the same edit in `contract/` or `bindings/`; `TestContractMatchesGenerated` names the first differing line.

## 13. As built: step 2

Landed on `research/private-api-model-source` as five commits: `metadata.json` compiled from the bindings; `provider/pkg/conform`; the flip of `make generate`; `make contract-delta`; the retirement of the generator's naming.

**What exists.**
- **One author.** `pulumi-gen-unifi schema` loads `contract/` + `bindings/`, runs conformance (a failure stops the build), then writes `schema.json` (`contract.Emit`, with the borrowed descriptions), `surface.json` (`contract.Surface`) and `metadata.json` (`contract.Metadata`: the CRUD map and the property name maps, from `bindings/<module>.yaml propertyNames:`). `provider/pkg/unified` is that path. The four artifacts and the SDK were byte-identical across the flip: the `schema.json`/`surface.json` digests in `digests.txt` did not move.
- **Conformance** (`provider/pkg/conform`, `make conform`): every binding against the pinned spec (read sanitized but not rewritten, `gen.ConformanceSpec`) and the pinned model. Checked: the version pins (`provider.yaml versions` = the spec's and the model's); each framework verb's path and method; the variant in the body's discriminator mapping; each input a wire field of a compatible type (through the name map), into named object types and across a wire family's variants; each required wire field a required input, a constant or a default; a contract enum a subset of the wire's; each function's path; an official engine kind's GET/PUT and bound fields; a model kind's existence, collection, item path and id field, each bound field's existence, wire type and enum, and the model's required fields covered. Mutation tests cover each rule (`TestConformCatches`); `TestConformsToThePinnedInputs` and `TestGenerateStopsOnConformance` run on the real inputs (`make model-check`).
- **Proposals** (`make propose`): `build/conform/proposals.md` and `proposals.json` list new endpoints, verbs, fields, enum values, variants and deprecations (on the pin today: 9, the 3 voucher operations, 4 verbs on bound paths and the deprecated ACL rule `index` of both rule kinds).
- **The delta gate** (`make contract-delta CONTRACT_BASE_REF=<ref>`, CI's `contract` job on a PR): `contract.Delta` classifies every change (§7.2), the test logs the version bump the classes need (§7.3), and the change fails unless the Conventional Commits of the range (and a PR's title, which a squash-merge releases by) declare the step it needs, a breaking one by a `!` or a `BREAKING CHANGE:` footer (until 2026-11-30: a `### Breaking` bullet under `## [Unreleased]` naming its token); a rename without an alias always fails. A rename with an alias is compared through it. `make schema-delta` is its former name. It also compares the base's emitted schema with the head's (`contract.SchemaDelta`, §7.2), added after review: the YAML comparison alone missed an emitter change.
- **Lints over the contract** (§7.1): the leak and naming lint, its mutation test and the shrink-only allowlist moved to `provider/pkg/contract` (`lint_surface.go`, `testdata/leak-allowlist.txt`), with the closed module list and the module words (`ModuleWords`).

**Retired, and what keeps each guarantee.**

| Retired | Replaced by |
|---|---|
| `TestSpecStageMatchesGolden` + `spec-stage.golden.json` (the spec kinds' public naming, byte-frozen) | the committed contract is the public API; `make contract-delta` gates every change to it; the `schema.json` digest (`TestUnifiedSurface`) freezes the emitted bytes |
| `TestTokenSetMatchesGolden`, `TestContractTokensMatchInventory`, the tokens part of `TestUnifiedSurface` + `tokens.txt` (the census) | the contract is the census; a removed or renamed token is a breaking `contract-delta` |
| `TestMetadataMatchesGolden` (stage metadata = committed `metadata.json`) | `TestContractCompilesMetadata` (compiled from the bindings, byte-identical) and conformance (every bound path and verb is served) |
| `TestContractMatchesGenerated` (step 1 continuity) | no second author is left; the unchanged digests proved continuity at the flip |
| `TestNoUnacknowledgedBreakingDelta`, `TestBreakingDeltaFollowsAliases`, `TestBreakingDeltaFlagsRemovedInput` | `TestContractDelta`, `TestContractDeltaClasses` (incl. a rename compared through its alias, a field no longer an input, a removed function input), `TestContractRenameWithoutAliasAlwaysFails`, `TestContractAcknowledgement` (since 2026-11-30 the commits acknowledge: `TestContractDelta`, `TestCheck` and `TestCommitDeclares` in `provider/pkg/release`) |
| `TestPublicSurfaceNoLeak` over the spec stage (`provider/pkg/gen`) | `TestContractNoLeak` over the whole emitted schema (model kinds included); the unified twin stays |
| `TestAddEngineGetters`, the getter rule of `ApplyPublicSurface` | the getters are contract functions; `TestEveryResourceHasGetter` and the lint's getter rules |
| `TestFunctionDescriptionsNameTheirDomain` (the generator's description rule) | `TestContractFunctionDescriptionsNameTheirDomain` over the contract, and the lint's `domain` rule |
| `TestOfficialTwinsNameGoldenTokens` against `tokens.txt` | the same test against the contract: each twin is a contract resource's alias |
| the stage-type bijection of the secret properties (`SecretPropertiesMatchPipeline`) | `SecretPropertiesMatchContract`: the declaration is a bijection with the contract's secret type properties |
| the alias half of `TestAliasesNeverShadow` (from the generator's rename map) | every resource keeps an alias; removing one is a breaking delta |
| `TestNotServedNamesThePublicToken` | `acl:Ipv6Rule` is not in the contract; `TestServedFromGatesTheVariantKind` keeps the not-served gate |
| the schema-tools advisory CI job (`schema-contract`) | the classification `make contract-delta` logs, over the contract and over the two emitted schemas (`contract.SchemaDelta`) |

The tests that read the spec-stage golden or a generator run (the convention linter, the docs-truth bijection, the property names, the variant unions, the lint's mutation test) now read the schema the contract emits.

**Deviations.**
1. **Borrowed descriptions still read the spec.** The 353 locations of §12 deviation 1 resolve from the pinned spec at generate time, so the spec feeds the emitted text as well as conformance; a pointer that stops resolving fails the build. The ratchet is unchanged.
2. **The framework's runtime doc is still the spec's.** `openapi_generated.yml` comes from the spec stage (`gen.Stage`: sanitize, fix, pulschema and the stage passes); the framework looks operations up in it until step 5. The stage schema and metadata it also produces are discarded. Its `property-names` pass and the three tables it reads (`publicSurface: propertyNames, formerPropertyNames, units`) stay with it; every other naming table of `mappings.yaml` is gone.
3. **`kinds.yaml` keeps its stage tokens.** Its naming (`token:`, `rename:`) still drives `uosmodel/gen`, the model-side generator that builds `acl:Ipv6Rule` and runs the model checks; it no longer feeds the served schema. Conformance checks the served model kinds' bindings against the model directly. Folding the rest of `kinds.yaml` into `bindings/` waits for `acl:Ipv6Rule` to join the contract.
4. **Excluded paths.** The spec paths left unbound on purpose (`mappings.yaml excludedPaths`) are never proposed. The voucher endpoints, `POST`/`DELETE` on devices (adopt, remove) and `GET /firewall/zones` are proposed, since the contract does not take them; `excludeResources` (the voucher and device-adoption resources) is a resource-level exclusion conformance does not read.
5. **The ack names the token.** The old gate passed on any non-empty `### Breaking` bullet; the contract gate needed one that names the token, a stricter reading of §7.2. Superseded 2026-11-30: semantic-release writes CHANGELOG.md, and the acknowledgement is the commits' breaking marker (docs/RELEASING.md).
6. **Two docs-truth bijections still read gen tables.** `SecretConfigMatchesPipeline` and `ImmutableInputsMatchPipeline` compare `docs/api-standards.yaml` with `mappings.yaml`/gen tables that no longer feed the schema; their `...Realized` twins check the declarations against the contract's schema. Rebinding them to the contract is left for step 5.

**Gates at this step.** `make test`, `make schema-check`, `make model-check`, determinism (two `make generate` runs: the four artifacts and `sdk/` identical, and identical to the step's start), `make test-sdk`, `make test-mock`, `make contract-delta` against step 1's commit (3 compatible binding changes: a patch), `make docs` (strict), `make test-regression` (98 entries: 91 passed, 0 failed, 7 blocked, unchanged) and `make test-live` (gRPC, CLI with the migration proof, edge: passed).

## 14. As built: step 3

Landed on `research/private-api-model-source` as five code commits: `Engine.Invoke` and its gates; the read-only modules' functions (`device`, `client`, `vpn`, `dpi`, `index`: 25); the getters and lists of the framework-served resources (`acl`, `dns`, `firewall`, `network`, `system`, `wifi`: 27); the dispatcher's end of function routing to the framework; a fix keeping a refused id the console's answer.

**What exists.**
- **Engine-served functions.** A function binding with `runtime: engine` and a `path` is a read (`bindings/<module>.yaml`; an engine kind's getter keeps no path). `contract.Surface` compiles each into a surface `Function`: its path, whether it lists (`list<Plural>`), its site scope, a getter's pinned variant (its result type's one constant field), a getter's natural key (its resource's `naturalKey`, else a required `name` input, public-surface.md §3.4) with the collection it is matched in, and its **result shape**: the contract's result type compiled to wire names (through the `propertyNames` map), public names, secrecy and unions (by discriminator, the members' constants or enum values, as `Emit` maps them). All 52 framework functions are engine-served; `metadata.json`'s CRUD map holds resources only; the emitted schema did not change.
- **`Engine.Invoke`** (`provider/pkg/engine/function.go`): a getter reads its object by id (a legacy prefixed id is stripped); not found, an id the console refuses, or another variant's object falls back to the natural key in the collection when the getter has one, else is a not-found error naming the id (a refusal stays the console's answer); a document read (`index:getApplicationInfo`) takes no id; a list reads the collection whole. Every result is read through its shape: the declared fields only, each controller-sent secret marked secret, each union item the variant its discriminator selects.
- **The official binding reads** (`provider/pkg/binding/official/read.go`, `engine.Reader`): an object by its path (404 is no such object; a 400 on a read by id is an error that Is `engine.ErrRefusedID`, with the console's message, so a getter with a natural key looks the id up as the key); a collection's first page in the console's default window (`offset=0&limit=25`), then `offset`/`limit` pages of 200 until `totalCount` (bounded, as `pagination.go` was).
- **Dispatch:** every function goes to the engine (`Engine.Get` for an engine kind's getter, `Engine.Invoke` for the rest); one the surface does not list is `unknown function`. None reaches the framework.
- **Gates:** `TestFunctionWireTranscripts` (dispatch, on `fakectl.Reads`): for each of the 52 functions, the requests (method, path, query, in order) under the engine equal those under the framework as it served functions before the step (`metadata.json` with each read path given back), with a list of 30 rows read in two pages, and the engine's answer equals the framework's on every field the result declares (a secret one marked secret, nothing undeclared). Unit tests of `Engine.Invoke`, the binding's paging and the compile; the `Check` mutations for an engine read without a path or an api.

**Deviations.**
1. **Read-only kinds are functions, not kinds with `verbs: [read]`** (§5.1). A read-only "kind" (a device, a client, a WAN) has no resource token, and its getter and its list return different types (`Device`, `DeviceSummary`), so the contract keeps them as functions and the binding gives each its path. Making them contract kinds would add public kinds, a contract change for later if it pays.
2. **The first page asks for 25, not 200.** The framework sent the spec's parameter defaults (`offset=0&limit=25`, the default of every paged read the pin declares) on the first page, and the transcript gate requires the same wire. Asking for 200 first saves one request on a list of 26 to 200 rows; it is a wire change for after step 5.
3. **Results are typed.** The framework returned the wire answer whole (renamed by the global name map), so undeclared fields (a page's `offset` and `limit`, fields the spec does not describe) reached the SDK, which drops them; the engine answers the declared fields only. The two getters with controller-sent secrets (`wifi:get*Broadcast` passphrases, `client:getVoucher` code) now mark them secret, as the schema declares.
4. **Variant getters check their variant.** The framework answered `dns:getARecord` with a CNAME record's id with that record; the engine answers not found, as an engine kind's getter does.
5. **Getters of framework-served resources take the natural key** (the name), as their import does; the framework took the id only.
6. **A site name is resolved, not sent.** When the configured site's name could not be resolved at Configure, the framework put the name in the path; the engine resolves it on the call (the one resolver), so the console's own refusal of a name becomes the resolver's site-not-found.
7. **`OnPostInvoke` stays** as the framework's reference that the transcript test compares with (built with `referenceMetadata`), until the framework is removed in step 5. The framework-level tests of paging and TLS run on that reference; `TestWirePath`, the mock read test and the live gRPC driver go through the plugin's stack.
8. **The regression gate ran per group, not per module:** a full `make test-regression` with the read-only modules moved, then with every function moved, then once more after the refused-id fix.

**Gates at this step.** `make test` (the transcript gate: 52 functions), `make schema-check`, `make model-check`, determinism (two `make generate` runs: the four artifacts and `sdk/` identical; `schema.json`'s digest unchanged from the step's start, `surface.json`'s rebased for the functions), `make test-sdk`, `make test-mock`, `make contract-delta` against step 2's last commit (11 compatible binding changes, no public change: a patch), `make docs` (strict), `make test-regression` (98 entries: 91 passed, 0 failed, 7 blocked, unchanged, on each of the three runs) and `make test-live` (gRPC, CLI with the migration proof, edge: passed).


## 15. As built: step 4, first half

Landed on `research/private-api-model-source` as one engine commit (`c1b1b03`), one commit per module (`dns` 7 resources, `1fd84f3`; `acl` `Ipv4Rule` and `MacRule`, `abe81e0`; `firewall` `Ipv4MatchingList`, `Ipv6MatchingList` and `PortMatchingList`, `0ae8884`), two engine fixes the gates found (a diff reads the declared outputs only, `2855d8e`; a replace kind's old inputs are read without undeclared properties, the framework callers' `id`, `69ee243`), and two test commits (the regression suites' wording, the Prism ACL test through the plugin's stack). 12 of the 19 framework resources are engine-served; `wifi`, `network` and the firewall zones and policies are the second half.

**What exists.**
- **Moving a kind edits its runtime only.** A binding with `runtime: engine` that keeps the framework's facts (collection, item path, verbs, variant) and no `fields:` is an official collection the engine serves with its contract's fields (`KindBinding.ContractTyped`). `contract.Surface` compiles it into a Kind (`collectionKind`): every field is the contract's resource field, wire-named through `propertyNames` (with their `legacy:` names, so state written under a former name reads as the current one), typed as the getter results are (a variant family is a union by its discriminator, a string enum a closed set), with its requiredness (nested too), secrecy, set-ness, an output-only field never sent, and the variant's discriminator a constant input. Its natural key is the one its getter and import resolve (`naturalKey`, else a required `name`). Its getter stays a read on its path (a surface function, step 3), so the kind names none. `Check` requires its verbs to be the four CRUD verbs, its API official and no fields; conformance checks it as a framework kind (paths, verbs, variant mapping, every input a wire field, required coverage, enums), and a contract `set` must be a wire `uniqueItems` list.
- **`engine.Kind.Replace`:** the official API's PUT replaces the object, so the engine keeps the framework's wire for these kinds. Its old inputs are read without a top-level property it does not declare (state a former runtime wrote), and a diff compares the declared outputs only. An update reads the object and PUTs the inputs only: the managed ones as declared, every other input at its live value read through its declared shape (no response-only subfield), a dropped one left out (the console resets it, so G-Q1 needs no recorded default), output-only fields never (`ReplaceBody`). A create's answer is the new object (no read-back); the natural key is a lookup key, not unique on the console, so a create never refuses a duplicate. An import lists the collection to resolve its id (by id, then by key, within the variant) and then reads the item. A refresh keeps a managed input the console leaves out or answers null. Everything else is the engine's rules: 404 is gone on a read and a delete, a detailed diff by path, an input added at its live value is no change, a constant input must be the variant's value.
- **The contract gains `set: true`** (an order-free list, §4.1's vocabulary): `acl:Ipv4Rule.protocolFilter` and `acl:RuleDevicesFilter.deviceIds`. The engine compares a set leaf as a multiset; `contract.Delta` classifies a new set as compatible, a removed one as breaking.
- **The official binding** (`binding/official/collection.go`) lists a collection in pages of 200 from offset 0 (as the framework's import did), and gets, posts, replaces and deletes on the kind's paths with the call's site; 404 is gone.
- **Gates.** `TestResourceWireTranscripts` (dispatch, on `fakectl.Objects`, an in-memory official API with paging, POST, replacing PUT, DELETE and 404): every engine-served official collection runs one lifecycle (check, create, refresh, a UI change to every optional input the program does not manage, an update, a refresh, import by id and by natural key, the diffs of no change, a change, inputs added at their live value and inputs dropped, delete, a refresh and a delete of the gone object) on the framework reference (`metadata.json` with the kind's CRUD entry given back) and on the plugin's stack; the requests (method, path, query, body, in order) and the answers are equal, but for deviation 1. The framework correction tests of `provider/pkg/provider` (lifecycle, diff, former names, nested unions) run on both runtimes (`eachRuntime`). Engine unit tests of a replace kind (`replace_test.go`) and the binding's paging and 404s.

**Deviations.**
1. **Delete reads first.** As for every variant kind, Delete reads the object and checks its variant before the DELETE (an object whose discriminator changed outside Pulumi is never deleted through another variant's token); a gone object is that GET alone. The framework sent the DELETE only. One request more per delete.
2. **Outputs are typed.** The framework's outputs were the console's whole answer; the engine's are the declared fields (as step 3's results). The ACL rules' `sourceFilter`/`destinationFilter` outputs (`any` in the schema) hold their variant's declared fields only. The SDK never saw the undeclared ones.
3. **Check validates.** The framework's Check passed the inputs through (its request validation refused a bad value at create or update); the engine's refuses an unknown property, a missing required input, a string enum value the contract does not list, a union value no variant claims and a constant other than the variant's, at preview.
4. **Sets nest.** The framework compared a set only at the top level; a nested set leaf (`enforcingDeviceFilter.deviceIds`) is order-free too.
5. **A nested object is managed by path.** The framework refreshed and diffed a top-level object input whole; the engine by its leaf paths (rule 2), so a subfield the program does not declare is neither adopted by a refresh nor a diff. The PUT still carries a declared object as declared (the console replaces it).
6. **The live gates ran per module for the regression suite, and once for the CLI migration proof**, after the last module. The migration stack (`E2E_MIGRATE_FROM`) holds a DNS record and an ACL rule, so the proof covers `dns` and `acl`; no matching list is in it, and the matching lists' state continuity rests on their regression crud suites (no-op, refresh, import) and the transcript gate.
7. **The Prism mock test of the ACL rules posts only** (through the plugin's stack): an update and a delete read the object first, and Prism answers a placeholder example, not the posted rule.

**Gates at this step.** `make test` (the resource transcript gate: 12 kinds; the correction tests on both runtimes), `make schema-check`, `make model-check`, determinism (two `make generate` runs: the four artifacts and `sdk/` identical; `schema.json`'s digest unchanged, `surface.json`'s rebased per module), `make test-sdk`, `make test-mock`, `make contract-delta` per module (each a patch: one compatible binding change; `acl` also its two new sets), `make docs` (strict), `make test-regression` after each module (98 entries: 91 passed, 0 failed, 7 blocked, unchanged, three runs, and once more on the last commit) and `make test-live` after the last module (gRPC, CLI with the migration proof, edge: passed; the first run found the gRPC driver's `id` among the old inputs, fixed in `69ee243`).

## 16. As built: step 4, second half

Landed on `research/private-api-model-source` as two engine and conformance commits (an official collection's delete query, `bed1e9d`; an engine-served collection declares its wire sets, `443c34a`), one commit per module (`wifi` `StandardBroadcast` and `IotOptimizedBroadcast`, `dc833f7`; `network` `GatewayNetwork`, `SwitchNetwork` and `UnmanagedNetwork`, `0b4cb9a`; `firewall` `Zone` and `Policy`, `81b23a1`), and four test commits (the gate that the engine serves everything, `4752d30`; an unmanaged network in the CLI migration stack, `e12ef3e`; the regression suites' wording, `9f002a6`; the transcript gate's engine-alone check, `90741e6`). All 19 official resources are engine-served: no resource or function reaches the framework, whose CRUD map (`metadata.json`) is empty (`TestEngineServesEverything`). The framework stays, as the transcript gates' reference, until step 5 removes it; dispatch still forwards a resource the surface does not list to it (none is left).

**What exists.**
- **`deleteQuery`** (§4.2): an official collection's binding names the wire delete's own query parameters at the values the framework sent (it filled them from their spec defaults: a broadcast's and a network's `force=false`). The official binding's DELETE carries it. Conformance fails a named parameter the wire's delete does not have or a value its schema does not admit, fails a required parameter left out, and proposes one with a default left out.
- **Wire sets are declared.** Conformance fails an engine-served collection whose top-level input is a wire `uniqueItems` list the contract does not mark `set: true`: the framework compared those as sets, so moving a kind cannot turn the console's own order into a diff. It found two: `wifi:StandardBroadcast.broadcastingFrequenciesGhz` and `firewall:Policy.connectionStateFilter`, now sets (contract-delta: compatible).
- **Gates.** `TestResourceWireTranscripts` runs all 19 kinds, blocked ones included (the firewall zones and policies, the gateway and switch networks), and gains a diff with every list reordered; a sampled object with no required subfield holds its first settable one (a declared `{}` manages no path, so it tested nothing). The framework correction tests that drove a broadcast on the framework alone (`TestDiffSetIsUnordered`) run on both runtimes, with every required input. The site-override wire test and the Prism write test (`firewall:Zone`: create, update, delete) run through the plugin's stack.

**Deviations.**
1. **The framework crashes refreshing some kinds, so their reference is partial.** Its read filter (`FilterReadOnlyProperties`) reads a nested union's discriminator from the resource itself: a broadcast whose mDNS proxy (`mode`) or multicast filtering policy (`action`) is set, and every firewall policy (its `action`'s `type`, its `ipProtocolScope`'s `ipVersion`), panic the provider on refresh and import. The gate tries each optional input the UI may set alone on the framework; one it crashes on is left out of the compared lifecycle and checked on the engine alone (the update's PUT keeps its UI value, no refresh adopts it). A kind it crashes on with no UI change (the policy) compares the steps the framework completed (check, create), and the engine's whole lifecycle is checked alone. The engine reads each union by its own discriminator: the crash is fixed (CHANGELOG ### Fixed), measured on the in-process console only (a policy needs a gateway).
2. **A firewall policy updates in place with the PUT.** The framework preferred the policy's PATCH, whose body takes `loggingEnabled` only: an update sent the changed top-level inputs in a PATCH, and a change of any other input was a replace (verified on the framework's Diff: a new `name` replaces). The engine updates every official collection with the spec's PUT, so a policy updates in place, as its PUT allows; the binding drops the `patch` verb (`make propose` lists the PATCH as an operation the contract does not take). The transcript reference is the framework's PUT path. Not measured live (blocked).
3. **A kind without a variant deletes without reading first** (`firewall:Zone`, `firewall:Policy`): §15 deviation 1 is the variant check's, so these send the framework's DELETE alone, and a gone object's delete is its DELETE answered 404.
4. **The live gates.** The regression suite ran after the `wifi` commit and after the last commit; the CLI migration proof once, after the last module. Its stack now holds an unmanaged network next to the DNS record, the ACL rule and two broadcasts, so it covers `dns`, `acl`, `wifi` and `network`; the firewall zones and policies and the gateway and switch networks cannot be created on the gateway-less test console (coverage.yaml `blocked`), so their continuity rests on the transcript gate alone.

**Gates at this step.** `make test` on the delete-query commit, each module commit and the last (the resource transcript gate: 19 kinds; `TestEngineServesEverything`), `make schema-check`, `make model-check`, determinism (two `make generate` runs: the four artifacts and `sdk/` identical; `schema.json`'s digest unchanged, `surface.json`'s rebased per module), `make test-sdk`, `make test-mock` (the zone's create, update and delete and the ACL rules' posts, through the plugin's stack), `make contract-delta` per module (each a patch: one compatible binding change; `wifi` and `firewall` also a new set each), `make docs` (strict), `make test-regression` after `wifi` and on the last commit (98 entries: 91 passed, 0 failed, 7 blocked, unchanged) and `make test-live` on the last commit (gRPC, CLI with the migration proof, its stack holding the unmanaged network, edge: passed).

## 17. As built: steps 5 and 6

Landed on `research/private-api-model-source` as seven commits: the frozen wire transcripts, recorded while the framework still ran as the reference (`e2f3ab6`); the plugin served by the engine alone (`3ae6043`); the stage generator's removal (`4f2a392`); the CI governance (`213bda6`); the last framework glue in the controller (`50cfd5a`); a URL `apiHost` refused at Configure again, as the framework glue did (`c99b9e5`); and these docs.

**What exists.**
- **One runtime.** `provider/pkg/dispatch.Dispatcher` is the plugin's `ResourceProviderServer` (its own plugin info, config check and diff, cancel, attach and mappings); a token the surface does not list is an `unknown resource type` (there is nothing to forward it to). `provider/pkg/provider` is the plugin's assembly (`New`, `Serve`: the dispatcher, the engine host's log for the warnings). The plugin embeds `schema.json` and `surface.json` only (`TestOneBuildOutput`). `apiHost` is validated by `controller.ValidateHost` at Configure, as the framework glue did.
- **Removed.** pulumi-provider-framework and pulschema (go.mod), the framework glue in `provider/pkg/provider` (auth, config, body, read, update, diff, import, legacy names, pagination, transport, errors), `metadata.json` and its compiler (`contract.Metadata`, `CRUDMap`), `openapi_generated.yml`, `coalesceDiscriminatedCRUD`, `FixOpenAPIDoc`, the variant-union rewrite, `mappings.yaml` and the 15 stage passes, with their tests (`provider/pkg/gen`: 45 files to 10), and `controller.RetryTransport` (the 429 policy the framework's client lost under `allowInsecure`; the controller client retries itself).
- **The spec reader conformance needs** (`provider/pkg/gen`): `SanitizeSpecBytes` (kept as verified, with its own type-name casing, equal to pulschema's on all 379 component keys), `ConformanceSpec` (pinned version), `LoadSpec` (any version: the spec-bump report), `ExcludedPaths` (`excluded.yaml`) and `MockSpec` (the Prism mock's doc, `build/mock/openapi.yml`, written by `pulumi-gen-unifi mock-spec`).
- **The bindings' `runtime:` key is gone** (one runtime; the schema refuses it in a new binding). `KindBinding.Runtime` and `FunctionBinding.Runtime` are read and ignored, so a contract from before step 5 still loads as `make contract-delta`'s base. An official collection is a binding with verbs and no `fields:` (`ContractTyped`), a model kind or singleton getter a function binding with no path.
- **The frozen transcripts** (`provider/pkg/dispatch/testdata/transcripts/`: `functions.json`, 52 functions; `resources.json`, 19 kinds, the compared lifecycle and the engine-alone lifecycle of the inputs the framework crashed on). `TestFunctionWireTranscripts` and `TestResourceWireTranscripts` compare the engine's requests and answers with them; `UPDATE_GOLDEN=1` rebases them after a reviewed change. They hold official tokens, paths, field names and our own sampled values only (`TestNoUbiquitiArtifacts` passes).
- **Tests moved.** The convention lint, the standards bijection, the property-name and variant-union checks run in `provider/pkg/contract` over the schema the contract emits (`make schema-check`, `make lint-schema`); the standards bijections bind `docs/api-standards.yaml` to the contract (its secret config, and the inputs every carrier marks `replaceOnChanges`) instead of the deleted pipeline tables. The framework correction tests run on the plugin's stack (`provider/pkg/provider`). `TestLayerBoundaries` keeps `provider/pkg/gen` off the contract and every runtime layer, and **`TestOneRuntime`** fails on any import of, or go.mod requirement on, a module under `github.com/cloudy-sky-software/` in the provider module, tests included.
- **The model-side generator** (`uosmodel/gen`) builds the model kinds onto the schema the contract emits (its base), takes their descriptions from `kinds.yaml` (`descriptions:`, moved from `mappings.yaml`), and no longer emits the official singleton (the contract compiles it). `CheckTwinVariants` checks the G-Q4 variant exception against the pinned spec: the ACL rule collection's create body offers exactly `IPV4` and `MAC` (`TestTwinVariantsMatchTheSpec`, with a mutation that adds `IPV6`).
- **CI** (`.github/workflows/ci.yml`): `contract-delta` (on a pull request against its base, on a push against the commit before it) and `conform` (every binding against the pinned spec and model, the proposals in the job summary) are their own jobs, to be marked required. **`spec-bump.yml`**: weekly and on dispatch (a version may be given), it fetches the newest `unifi-network/<version>.json` of `beezly/unifi-apis` at its head commit, runs `pulumi-gen-unifi -candidate conform` and `-candidate propose` against it with the pinned model, and uploads the report (`proposals.md`, `proposals.json`, the conformance output, the candidate's repo, commit, version and SHA-256); read-only permissions, it never bumps, commits or opens a pull request.

**Deviations.**
1. **No CI job opens the bump PR.** §6.1 allowed a scheduled job to do the bump and open a PR; the job built reports only, and a person makes the bump PR (pin, contract, bindings), which the required jobs then check. The report's conformance always fails on another version (the version pins, `provider.yaml versions.network`); that failure is the report's news, never the job's.
2. **The reference is frozen, not removed.** Step 5 removed the framework the transcript gates compared with; the gates now compare with its transcripts, recorded at `e2f3ab6` while the comparison with the framework still passed. A change to the engine's wire is a transcript diff to review.
3. **The sanitizer keeps its stage-generator repairs.** Dropping a non-string enum or renaming a colliding family base would change what conformance reads, so they stay until a change of their own diffs conformance (`make propose`).
4. **The live gates ran once each, at the end of the step:** the regression suite on the build of `4f2a392` (the two code commits after it remove dead code and restore a Configure error, covered by `make test`), `make test-live` on the last commit. The transcript gates and `make test` ran on each commit.

**Gates at this step.** `make test`, `make schema-check` and `make model-check` (with the installer: extract-twice determinism) on the last commit; determinism (two `make generate` runs: `schema.json`, `surface.json` and `sdk/` identical; the digests unchanged, so no rebase); `make test-sdk`; `make test-mock` (on `4f2a392` and on the last code commit; all four mock tests pass); `make contract-delta` against `d74c246` (12 compatible binding changes, the `runtime:` key: a patch) and against `acd1337` (a base with framework bindings still loads); `make docs` (strict); `make test-regression` (98 entries: 91 passed, 0 failed, 7 blocked, unchanged); `make test-live` (gRPC, CLI with the migration proof from `9993876`, edge: passed). The spec-bump job's commands ran locally (`-candidate` conform and propose against the pinned spec and against a copy with another version: the report is written, the version pin is its one failure); the workflow itself has not run on GitHub.

## 18. As built: a list returns its items (owner decision P1)

Owner decision P1 (option a, 2026-12-01): a list function reads its whole collection, so the page envelope's `count` and `totalCount` only repeated the length of `data`, and `offset`/`limit` described no page; they were the wire's paging in the public API (the leak lint's `page-envelope` class, 21 allowlist lines). Every list now returns its items alone. Breaking (0.2.0; docs/site/migration.md).

**What exists.**
- **The contract says it once, as a shape rule.** A list's result stays an explicit `<Singular>Page` type in its module (the naming rule and C1 unchanged: the schema is still emitted from the contract as written, no type is synthesized), and its one field is `items`, a required list of the item type (`<X>Summary`, a variant union, or the getter's type): `contract.IsItemsPage`, `contract.ItemsField`. The contract carries no `data`, `count`, `totalCount`, `offset` or `limit` (they were envelope words, C2). The rule is enforced where each layer reads the contract: the compile refuses a list whose result is not items alone; the leak lint's `page-envelope` rule fails it on the emitted schema and is no longer allowlistable (`AllowlistableRules` holds `const-discriminator-input` only; `discriminator-only`, already empty, left with it), mutation-tested (`TestLeakLintCatchesMutations` page cases, `TestPageEnvelopeNeverAllowlisted`). It is deliberately not a `Check` of `Load`, so `make contract-delta` still loads a base with envelopes.
- **The paging is the binding's.** `engine.Reader.ReadAll` answers the rows, every page's (`[]any`), not an envelope; the official binding keeps the envelope to itself (`official.Aggregate` returns rows; an answer that holds no list is an error naming the function). `Engine.Invoke` puts the rows in the list's one result field (`engine.Function.Items`, checked by `ParseSurface`: a list's result is exactly one list field), an empty collection as an empty list. The wire is unchanged: the frozen transcripts keep every request; their results lost `count`/`totalCount`/`offset`/`limit` and moved `data` to `items` (rebased with `UPDATE_GOLDEN=1`; the sample ids, numbered by function, moved with the two new functions).
- **The two missing lists.** `firewall:listZones` (`ZonePage` of `ZoneSummary`, `fieldsOf: ZoneResult`) and `client:listVouchers` (`VoucherPage` of `Voucher`, the getter's type, as `device:listMcLagDomains` lists `McLagDomain`; the voucher `code` stays secret). Conformance now fails a list bound to a read that answers no page of rows (`conform.IsPage`), and `TestEveryPagedReadHasList` (`provider/pkg/unified`, model-free) fails on a collection read the pinned spec pages (not excluded) that no list reads, and on a list that does not return its items alone.
