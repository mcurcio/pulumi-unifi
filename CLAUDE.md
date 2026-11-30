# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Status

**Read path + write-path codegen complete AND the live Tier-2 round-trip works (BUILD-PLAN Phases
1–4).** The Go module, deterministic codegen (`schema.json`/`metadata.json`/`openapi_generated.yml`),
Python SDK, provider config, read path, and a test harness all exist. Phase 4 write enablement landed
at Tier-1 (`coalesceDiscriminatedCRUD` — all 19 framework resources round-trip full CRUD — `allowInsecure`, and
list-pagination auto-aggregation, verified by unit tests + the Prism write-dispatch test) AND is now
proven live: `make test-e2e` runs a real authenticated Create→Read→Diff→Update→Delete round-trip
(`DnsARecord`) + a live data-source read against a **real UniFi OS Server**, booted fresh from the
pinned installer's own image and set up headlessly (first-run setup + key mint over HTTP,
`test/live/uosboot`). **Key finding:** the Integration API is UniFi-OS-coupled — the standalone
Network app refuses it (403, mode-refusal), so the live tier MUST run the full UniFi OS Server image and
is therefore an **offline/local tier, not stock CI** (see `test/e2e/README.md`). The model kinds
(docs/design/private-binding.md, slice 2 through §S2.12 step 6b) are built into the **one** provider:
**one build, one schema, one plugin, one SDK, one token scheme** (docs/design/public-surface.md, built;
its §14 records the deviations and what is left). Step 6c (serving IPv6 ACL rules) waits for a Network
version that accepts them. The public API is a committed **contract** (docs/design/contract-first.md,
steps 1-3 and half of 4 built, §12-§15): `contract/` (public meaning, one YAML per module) + `bindings/` (wire
facts) are the **only author** of `schema.json`, `surface.json` and `metadata.json`
(`provider/pkg/contract`, `provider/pkg/unified`); the pinned spec and model feed conformance
(`make conform`, blocking; `make propose`, advisory), the borrowed descriptions and the framework's
runtime doc. To change the API, edit the contract; `make contract-delta` classifies the change.
Every function is served by the engine (`Engine.Invoke`, step 3), and so is every resource (step 4,
§15-§16: no resource or function reaches the framework, whose CRUD map is empty;
`TestEngineServesEverything`). Remaining: contract-first steps 5-6 (5 removes the framework), Phase 5 (release; publishing the model-derived kinds
is owner decision D1, decided: OK) and CI for Tier-1 only. Read [docs/DESIGN.md](docs/DESIGN.md) for architecture,
[docs/BUILD-PLAN.md](docs/BUILD-PLAN.md) for the sequence. All work happens in this repo; **do not
modify the separate `iac` repo** — consuming the SDK there is a later, separate effort.

## What this builds

A standalone, regenerable, native **Pulumi provider** for **UniFi Network**, code-generated from two
pinned inputs: the [beezly/unifi-apis](https://github.com/beezly/unifi-apis) OpenAPI 3.1 spec of the
official Integration API, and a kind model extracted from the pinned UniFi OS Server installer (for
the kinds the spec lacks; docs/design/private-binding.md). It produces **one** API: tokens
`unifi:<module>:<Name>` over 12 domain modules (`index`, `network`, `wifi`, `firewall`, `acl`, `dns`,
`qos`, `dpi`, `vpn`, `client`, `device`, `system`). Which backend serves a kind (official, v2,
classic) is an internal routing fact of dispatch/engine (`surface.json` `api`), never public: no
token, type, id, config key or message names it (docs/design/public-surface.md I1-I6). There is no
build flag and no second variant; if one appears, the design is broken. Not terraform-bridge.

## Codegen pipeline

The provider is **generated, not hand-written** — the committed contract is the source of truth
for the public API, and the pinned inputs are checked against it. Hand-written Go is confined to
thin glue (auth callbacks, codegen entrypoint, spec fixes + an `ExcludedPaths` list).

```
contract/ + bindings/ (committed) ──▶ conform.Run against the pinned inputs (a failure stops the build)
   │                                     ▲ beezly spec (pinned SHA)   ▲ build/uos/model.json (pinned installer)
   ├─▶ contract.Emit (+ borrowed spec descriptions) ─▶ schema.json
   ├─▶ contract.Surface ─▶ surface.json      ├─▶ contract.Metadata ─▶ metadata.json
   └─ spec ─▶ FixOpenAPIDoc + pulschema + stage passes (gen.Stage) ─▶ openapi_generated.yml
                       (provider/pkg/unified: the one generate path)
                                            ▼
          plugin pulumi-resource-unifi (dispatch → framework | engine) ─▶ gen-sdk ─▶ sdk/python
```

**Nothing model-derived, generated or fetched is committed** except reviewable editorial facts
and the contract (`contract/`, `bindings/`: names, paths, types and our own descriptions only,
owner decision D1; a description still taken from the pinned spec is a `docs:` JSON pointer in
the binding, never its text, and their count only shrinks). The
spec, the model, `schema.json` (the ONE schema, served by GetSchema and handed to the framework),
`surface.json`, `openapi_generated.yml` and `sdk/` are gitignored build artifacts; the plugin
`//go:embed`s exactly those four files plus nothing else (`TestOneBuildOutput`). Committed:
`metadata.json` (the framework's CRUD and name maps, compiled from `bindings/`, byte-checked by
`TestContractCompilesMetadata`), `provider/pkg/contract/testdata/leak-allowlist.txt`, and
`provider/pkg/uosmodel/testdata/digests.txt` (hashes of the model, schema.json, surface.json). The
contract is the token census (the spec-stage golden and `tokens.txt` are retired). `make build`/`make test` fetch + regenerate on demand; the first build
on a machine downloads the 875 MB installer once unless `UOS_INSTALLER=` or `UOS_MODEL=` is given.

Toolchain roles:
- [pulschema](https://github.com/cloudy-sky-software/pulschema) — OpenAPI → Pulumi schema + CRUD endpoint map. Translates types/`$ref`, and **auto-derives resource grouping** from the path shape + verbs. A `oneOf`+`discriminator` body is split into **one resource per variant**, not a Pulumi tagged union.
- [pulumi-provider-framework](https://github.com/cloudy-sky-software/pulumi-provider-framework) — generic Go HTTP CRUD runtime executing `metadata.json`. This is the plugin binary. It derives the **auth header name from the spec's security scheme** and swaps **only the server host** (`apiHost`) at runtime. It serves nothing since contract-first step 4 (no resource or function reaches it); it stays, until step 5, as the reference the wire transcript tests compare the engine with (its CRUD lifecycle, its `OnPostInvoke` page aggregation).
- `pulumi package gen-sdk` — emits language SDKs (Python first).

The pipeline is **deterministic**: same contract + same pinned inputs → identical `schema.json`,
`metadata.json`, `surface.json` and SDK. A spec bump changes nothing public by itself: `make
conform` says whether the bindings still resolve, `make propose` what the new spec offers, and a
person accepts a proposal by editing the contract (docs/design/contract-first.md §6.1). (Determinism required `ensureSchemaTitles`: every component schema
gets a unique title so discriminated-getter names don't collapse.) After pulschema runs, a
deterministic gen-layer post-process `coalesceDiscriminatedCRUD` repairs the discriminated resources'
CRUD bindings (see Gotchas).

## Two key design concepts

**Public naming (one surface)** — every kind, spec or model, is named in the contract
(`contract/<module>.yaml`) by the naming rules: R1 module per file, R2 no repeated module word, R3
`<Variant><Concept>`, R5 `get<Resource>`/`list<Plural>` (every getter keyed by `id`), R6 acronyms
and units (`Ghz`, `Mhz`) in Pascal case, R7 no type noise, a getter's result `<X>Result` where a
resource `<X>` exists else `<X>`, a list item `<X>Summary`, a page `<Singular>Page`. The rules are
lints over the schema the contract emits (`provider/pkg/contract/lint_surface.go`: the naming,
domain and leak rules, mutation-tested; `TestContractNoLeak`), never generator passes. A wire field
whose name reads badly (a broadcast's per-band `2.4`/`5`/`6`, `durationSec`) takes a public name
(`band2Point4Ghz`, `durationSeconds`) bound in `bindings/<module>.yaml propertyNames:` (wire name
and former names), compiled into the framework's SDK↔API name map; every former SDK name stays
readable from state (`provider/pkg/provider/legacy.go`; a bound field's `legacy:` for engine kinds).
Every resource keeps its stage (legacy) token and its aliases, so state migrates in place; a
removed alias or a rename without one fails `make contract-delta`. The leak lint fails on any
backend word, URL version, wire detail or name the naming rules would not give (never
allowlisted); only three shape defects may sit in its shrink-only allowlist.

**Resource grouping (auto-derived; the editorial layer is exclusions)** — OpenAPI is operation-centric;
Pulumi is resource-centric. **pulschema auto-derives** the grouping from the
`/v1/sites/{siteId}/<entity>[/{id}]` path shape and the verbs present — there is **no hand-authored
`grouping.{go,yaml}`**. The narrow editorial surface is `ExcludedPaths` (in `provider/pkg/gen/schema.go`,
dropping non-CRUD RPC/ordering endpoints) plus `FixOpenAPIDoc` / `SanitizeSpecBytes` (making the
low-quality spec consumable). The stage tokens are `sites/v1`-based (`unifi:sites/v1:DnsARecord`);
they are internal and become aliases of the public tokens (`unifi:dns:ARecord`).

**Self-scoping to write coverage** — the provider does not hardcode a resource list. Each entity is
classified by the verbs the pinned spec exposes: create/update/delete → managed **resource**; GET-only
→ **data source**. The official API is **partially writable** today (Ubiquiti ships writes through 2026);
the pinned 10.4.57 spec yields **19 official resources + 52 functions** (all engine-served since
contract-first.md step 4); with the other engine-served kinds
(`acl:RuleOrdering` from `mappings.yaml` `singletons:`, and six model kinds) the one schema holds
**26 resources and 59 functions** (`acl:Ipv6Rule` is built but not served): every resource has a
getter `get<Resource>` keyed by `id` (an engine kind's is generated from its surface data,
a contract function bound to the engine, served by `engine.Get`; `TestEveryResourceHasGetter`). Bumping the
pinned spec no longer moves the API by itself: a write that lands shows up in `make propose` as a
new verb on a bound path, and taking it is a contract + binding edit. No per-resource Go code.

## Provider config

One connection model (public-surface.md §4) for every kind: `apiKey` (env `UNIFI_APIKEY`, **secret**,
**required for every resource and function**: one error, `unifi:apiKey (or UNIFI_APIKEY) is
required`), `apiHost` (env `UNIFI_API_HOST`, host swap only), `siteId` (env `UNIFI_SITEID`, a site
name or id, default `default`, resolved once at Configure by the one `controller.SiteResolver` and
handed to the framework as the id; every resource and every site-scoped function also takes the
same optional `siteId`, canonicalized to the site's id by dispatch through the same resolver),
`allowInsecure` (env `UNIFI_ALLOW_INSECURE`). With it off, trust
the console CA at the OS level or via `SSL_CERT_FILE`; with it on, the framework's transport is
replaced by `controller.RetryTransport(controller.Transport(true))`, so 429 retry is kept on every
kind. The engine kinds go through the authenticated edge `https://<apiHost>/proxy/network`.
`networkBaseUrl` and the keyless pre-wizard path are removed. The version guard fails only the kinds
whose `versionPolicy` is `exact` (every model kind) when the console's Network version is not the
pin's.

## Commands

`make fetch` (the two pinned codegen inputs: the spec, and the model from the pinned 875 MB
installer, downloaded once into a cache outside the repo; `UOS_INSTALLER=<path>` reuses a local
installer, `UOS_MODEL=<path>` an extracted model), `make generate` (→ the four generated files + the
Python SDK; deterministic), `make build` (→ `bin/pulumi-resource-unifi`), `make test` (Go unit gate,
no Docker; runs the unified gates too when `build/uos/model.json` is present), `make schema-check`
(model-free contract gate: `contract/` + `bindings/` load, validate, C2, the leak and naming
lints over the schema they emit, metadata.json compiled byte for byte, the convention linter and
docs-truth bijection), `make conform` (every binding against the pinned spec and model; blocking,
and `make generate` runs it first), `make propose` (`build/conform/proposals.md` + `.json`: new
endpoints, verbs, fields, enum values, variants, deprecations), `make contract-delta
CONTRACT_BASE_REF=<ref>` (every contract change classified additive/compatible/breaking; a breaking
one needs a CHANGELOG `### Breaking` bullet naming its token; a rename without an alias always
fails; `schema-delta` is its former name), `make model-check` (model gate: schema/surface digests,
unified leak lint, aliases, conformance on the real inputs, model digest, pin ties, `kinds.yaml`
resolution, extract-twice determinism; `private-check` is its former name), `make schema` (rebase
the digests after a reviewed contract change), `make test-mock` (Prism TLS mock; Docker), `make install`,
`make uos-fetch`, `make uos-model`, `make uos-parity` (Go extractor vs the `tools/uos-extract`
prototype). There is **no `PRIVATE` switch**: one build, always with the model.

Prereqs: Go 1.26, the Pulumi CLI 3.278.0 (the Makefile `PULUMI_VERSION`, equal to go.mod's
pulumi/pkg and pulumi/sdk; `PULUMI=<path>`), Python 3 + venv, network access to GitHub (build fetches the pinned
spec), Docker (Compose v2) for the mock/e2e tiers, and for live testing a reachable **UniFi OS
Server** with a minted `X-API-Key` (Network app → Settings → Integrations).

## Tests

- **Tier 1 — `make test`** (no Docker): codegen determinism, spec sanitization, `FixOpenAPIDoc`, provider
  callbacks, and the wire transcript gate (`TestFunctionWireTranscripts`: every function's requests
  under the engine equal the framework's, on `provider/pkg/internal/fakectl`). Default gate.
  **`make test-mock`** (Docker): reads a data source (through the plugin's stack) and dispatches
  create/update/delete through the real provider over TLS against a Prism mock of
  `openapi_generated.yml` behind a Caddy TLS front (cert trusted via `allowInsecure`).
- **Tier 2 — `make test-e2e`** (Docker + caps + the pinned installer; OFFLINE/local, not stock CI):
  boots a **fresh** UniFi OS Server from the pinned installer's own image (`uosserver:uos-<ver>-<sha12>`,
  the only kind of image that authenticates the Integration API; no volume, no seed), completes
  first-run setup with a throwaway local owner and mints an `X-API-Key` over HTTP (`test/live/uosboot`:
  `POST /api/setup`, `/api/auth/login`, `/proxy/users/api/v2/user/<id>/keys`; the password never
  leaves that process, the key reaches the harness on its stdout into the environment only), gates
  on authenticated JSON and on the edge refusing a keyless call, then runs a real authenticated CRUD
  round-trip + live read, then a Pulumi CLI driver (`test/e2e/cli`, the one SDK, pinned CLI 3.278.0
  via `PULUMI=`) for the ACL rules, their ordering, the alias migration and the **migration proof**: a
  stack created by the provider of `E2E_MIGRATE_FROM` (built in a worktree; old tokens, `official:`/
  `private:` ids) goes through `pulumi up` on the one provider with no change, then refresh normalizes
  the ids and every renamed property's name (each set in the old state at a measured input;
  `cli/migrate2` holds what cannot share that stack; a QoS rule's date bounds cannot move, README
  step 9). The boot
  recipe is `test/live/lib.sh`, with sandbox workarounds (privileged, a discovery stub, an nginx keeper
  that strips IPv6 listens, removes a stale `uos-internal.sock` and reloads on every config change)
  that `E2E_SANDBOX=auto` turns on only when the kernel has no IPv6. See `test/e2e/README.md`.
- **Edge tier — `make test-e2e-edge`** (`make test-e2e-private` is its former name; the Tier-2 boot +
  the pinned installer; OFFLINE/local): the engine-kind driver (`test/e2e-private`) on the freshly
  set up controller, through the authenticated edge with the minted key (`E2E_DRIVERS=edge
  test/e2e/run.sh`): `wifi:ApGroup`, `client:MemberGroup`, `firewall:AppBlock`, `qos:Rule`, then
  `qos:BandwidthProfile` and the `system:NtpSettings` singleton (adopt on create, release on destroy;
  the original ntp settings are put back and checked). The keyless pre-wizard mode is gone.
  `make test-live` runs the gRPC, CLI (with the migration proof, required) and edge drivers on one
  boot.
- **Regression tier — `make test-regression`** (same boot and vars; OFFLINE/local): every entry of
  `test/regression/coverage.yaml` (every resource and function token and every config behaviour,
  classified crud / singleton / read / config / blocked-with-a-measured-reason) through the one
  data-driven program and the shared live harness (`test/live/harness`, also used by the CLI and
  edge drivers), then a per-token coverage summary (`build/regression/coverage.json`).
  `TestCoverageManifest` in `make test` fails on a token without an entry or an entry without a
  token. See `test/regression/README.md`.

## Gotchas

- **Spec provenance:** beezly repo has **no license**. The spec is **fetched at build** from a pinned
  commit SHA (recorded in `openapi/SOURCE` + `fetch.sh`, checksum-verified) and **not committed** —
  treated strictly as a codegen input. Re-extractable from an owned controller. Builds require network
  access to GitHub; bump the SHA + checksum to update.
- **Low-quality capture:** the spec has invalid component keys, type-less schemas, and `null` items that
  crash pulschema; `SanitizeSpecBytes` normalizes them.
- **`oneOf` + `discriminator`** → a whole request body is split into **per-variant resources** (e.g. WiFi
  broadcast → `Standard` / `IotOptimized`); every other use of a variant family is a **Pulumi union** of
  its variant types (next gotcha).
- **CRUD fragmentation (repaired in gen):** that same split scatters an entity's verbs across per-verb
  tokens — pulschema binds only **create** to each variant, leaving 18 of the spec's resources as create-only
  stubs that die on the next `pulumi up` (read endpoint unknown). `coalesceDiscriminatedCRUD`
  (`provider/pkg/gen/schema.go`, deterministic, analogous to `FixOpenAPIDoc`) fills the missing
  R/U/D/P from the shared item path (`P_coll + "/{param}"`; the discriminator rides in the request
  body) and prunes orphan keys → all 19 framework resources round-trip full CRUD; the committed
  `crudMap` (compiled from `bindings/`) holds exactly the framework-served resources: none since
  contract-first step 4 (the transcript tests give each kind's entry back to build the reference).
  Long-term fix is upstream.
- **Framework lifecycle corrections:** the framework reads the discriminated body's base only and PUTs
  the inputs alone, and an official PUT replaces the object. `provider/pkg/provider` (body.go, read.go,
  update.go, diff.go, import.go) resolves the variant: refresh and import inputs (import = required
  inputs), a detailed diff (an add at the live value is no change), an update that keeps unmanaged
  fields, 404 = gone on read and delete, import by name. `make test-regression` measures each live.
  The engine reproduces each for the official collections it serves (`engine.Kind.Replace`: a binding
  with `runtime: engine`, the framework's facts and no `fields:`, typed by its contract); the
  correction tests run on both runtimes and `TestResourceWireTranscripts` compares their wire
  (contract-first.md §15-§16; where the framework itself crashes, on a firewall policy's or a
  broadcast's nested unions, the steps it completed, and the engine's lifecycle alone from there).
  Conformance fails an engine-served collection whose top-level wire `uniqueItems` input the
  contract does not declare `set: true` (the framework compared those as sets).
- **ACL rules (slice 2):** `acl:Ipv4Rule`/`acl:MacRule` (stage `AclRuleIpv4`/`AclRuleMac`, formerly
  `TrafficMatchIpv4`/`TrafficMatchMac`; every former token is an alias, so state migrates in place).
  `index` is output only (`outputOnly:`); the order is `acl:RuleOrdering`, served
  by `provider/pkg/engine` through `provider/pkg/binding/official` over `provider/pkg/controller`, not by
  the framework; in `surface.json` it is Kind data (`shape: singleton`, `keyedBySite`, a field with
  `merge: leadingBlock`), never a name check. A variant's own `required` list is lifted into `requiredInputs` (`pass_variant_required.go`).
  See docs/design/private-binding.md Part 2.
- **Model kinds (slice 2):** 4 v2 kinds, the classic bandwidth profile (`qos:BandwidthProfile`, the
  model's `UserGroup`) and the settings singleton `system:NtpSettings` (`shape: singleton`).
  The contract names each and describes it in domain terms, its binding carries the wire facts
  (checked against the model by `make conform`); `kinds.yaml` keeps source facts and each kind's
  stage token (`token:`, an alias), which drive the model-side generator `uosmodel/gen` (it builds
  `acl:Ipv6Rule` and the model checks), not the served schema. `acl:Ipv6Rule` (the G-Q4 variant exception: only
  `type: IPV6`, which the official API does not serve) is built and Tier-1 tested but **NOT SERVED**:
  Network 10.4.57 and 10.5.67 both refuse IPv6 ACL rules, so `kinds.yaml` leaves `servedFrom` unset.
  `CheckTwinVariants` (in `make test`) fails once the official API serves IPV6 itself. Classic kinds
  need measured `verbs:`/`listPath:`/`itemGet:` entries (the model leaves them unknown).
- **Contract (contract-first.md §4):** `contract/<module>.yaml` names no path, wire field,
  backend or envelope (C2, `LintSeparation`); a resource's fields are declared with its required
  inputs first, in their order; a union names its members and the discriminator field, and its
  mapping is the members' own constants. `bindings/<module>.yaml` carries `runtime` (`engine` for
  every kind and function since step 4: a function is a read on its `path`, or an engine kind's
  getter with none), `api`, paths/verbs, the variant, an official collection's `deleteQuery`
  (the wire delete's query, `force=false`), and an engine kind's wire fields;
  `docs:` borrows spec text by pointer; `propertyNames:` binds a framework property's wire name.
  `provider/pkg/contract` imports no generator or runtime layer (TestLayerBoundaries);
  `provider/pkg/conform` checks the bindings against the pinned inputs and imports only the
  contract and the model types.
- **Layers (private-binding.md §S2.2):** `provider/pkg/dispatch` routes (a resource token in
  `surface.json` → the engine, which since step 4 is every resource; else → the framework, until step 5; every function → the engine; no token prefix
  means anything); `provider/pkg/engine` is the one
  lifecycle for every engine-served kind and knows Kinds, not wire formats; `provider/pkg/binding/
  {official,v2,classic}` know wire formats, not Pulumi; `provider/pkg/controller` is the one client (TLS
  policy, `X-API-Key`, 429 retry, the one site resolver). `provider/pkg/unified` is the one generate
  path (gen + the model merge + public naming); `provider/pkg/uosmodel` keeps the overrides, the model
  gen and the model checks. `TestLayerBoundaries` checks the imports, `TestNoBackendInMessages` the
  runtime messages; `TestNoWirePathInErrors` (dispatch) the values: no error names a URL, an API
  path or a backend (the request goes to `logging.V(3)`).
- **Variant families are unions (contract-first.md §5.2):** the spec's 77 discriminated families
  (a base whose `discriminator.mapping` names variants that `allOf` it) are, wherever they are not a
  whole resource body (a nested property, a list item, a read result), a schema `oneOf` of the variant
  types with a `discriminator` (property → type token). `openapi_variant_unions.go` rewrites the spec
  before pulschema (every non-root use of a base → its family; a family of one variant → that variant;
  the matching list's get-one, which pulschema took for a list because its operationId says "list", is
  split by variant: `firewall:getIpv4MatchingList`/`getIpv6MatchingList`/`getPortMatchingList`; a base
  whose type name equals a variant's yields: `_family`, `spec_sanitize.go`); `pass_variant_unions.go`
  rebuilds each mapping from the spec, fixes each variant's discriminator (a `const` with that default,
  or a closed enum for one variant many values share: the ~48 named protocols minus those with their own
  variant), requires it, lifts the variant's own `required`, and points a per-variant getter at its
  member type. So the members are wire-distinguishable and the SDK types both sides (Pulumi ≥ 3.270
  codegen; the runtime reduces an output to the member its discriminator selects). A Python function
  result must be an object to be typed, so no getter returns a bare union. The `typed-inputs`
  regression step builds the variant Args its discriminator picks.
- **Collection-replacing create:** `Kind.CreateList` (only `firewall:AppBlock`) means the POST body is
  the whole collection (measured: a post of one app block deleted the others); the engine posts the
  live list plus the new object and serializes the kind's writes. The controller answers some enum
  values in another case (`repeatOnDays`: `MON` in, `mon` back); the engine reads them as declared.
- **Ids:** the canonical id, no prefix (the site id for the singletons `acl:RuleOrdering` and
  `system:NtpSettings`, the object id for the other model kinds). Legacy `private:<id>`/`official:<site>` ids are accepted everywhere and Read returns the
  canonical id, so `pulumi refresh` rewrites state. Import takes the id or the natural key.
- **Determinism:** re-running `make generate` must produce no diff in `schema.json` / `metadata.json` /
  `surface.json` / `sdk/`; keep `ensureSchemaTitles`.
- **Licence:** never commit the installer, extracted files, the model or the unified schema/surface;
  `TestNoUbiquitiArtifacts` fails on JSON naming a model kind's token (public or legacy).
- Test write round-trips on a **throwaway test SSID** only; never commit a real `X-API-Key`.
