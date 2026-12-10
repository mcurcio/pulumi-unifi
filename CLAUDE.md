# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Status

**Read path + write-path codegen complete AND the live Tier-2 round-trip works (BUILD-PLAN Phases
1–4).** The Go module, deterministic codegen (`schema.json`/`surface.json`), Python SDK, provider
config, the read and write paths, and a test harness all exist. Every resource (all 19 official ones
round-trip full CRUD) and every function, with `allowInsecure` and list pagination, is verified by
unit tests + the Prism write-dispatch test AND proven live: `make test-e2e` runs a real authenticated Create→Read→Diff→Update→Delete round-trip
(`DnsARecord`) + a live data-source read against a **real UniFi OS Server**, booted fresh from the
pinned installer's own image and set up headlessly (first-run setup + key mint over HTTP,
`test/live/uosboot`). **Key finding:** the Integration API is UniFi-OS-coupled — the standalone
Network app refuses it (403, mode-refusal), so the live tier MUST run the full UniFi OS Server image and
is therefore an **offline/local tier, not stock CI** (see `test/e2e/README.md`). The model kinds
(docs/design/private-binding.md, slice 2 through §S2.12 step 6b) are built into the **one** provider:
**one build, one schema, one plugin, one SDK, one token scheme** (docs/design/public-surface.md, built;
its §14 records the deviations and what is left). Step 6c (serving IPv6 ACL rules) waits for a Network
version that accepts them. The public API is a committed **contract** (docs/design/contract-first.md,
**BUILT**, steps 1-6, §12-§17): `contract/` (public meaning, one YAML per module) + `bindings/` (wire
facts) are the **only author** of `schema.json` and `surface.json` (`provider/pkg/contract`,
`provider/pkg/unified`); the pinned spec and model feed conformance (`make conform`, blocking;
`make propose`, advisory) and the borrowed descriptions. To change the API, edit the contract;
`make contract-delta` classifies the change. There is **one runtime**: the engine serves every
resource and every function (steps 3-4); pulumi-provider-framework and pulschema are gone (step 5,
`TestOneRuntime`), and CI governs the contract (step 6: the `contract-delta` and `conform` jobs, the
scheduled spec-bump report). Phase 5's releases are **semantic-release on merge to `main`**, no
manual approval (owner, 2026-11-30; docs/RELEASING.md): `ci.yml`'s `release` job, after every
check, takes the version from the Conventional Commits, builds and attests the assets, tags the
merged commit `v<v>` and publishes the GitHub Release with the notes (nothing is committed; release
notes live on the Releases page, and CHANGELOG.md only points there);
`pypi` and `docs` follow from its outputs; every PR runs the release build (`release-build`).
Never hand-tag or hand-edit a version. Publishing the model-derived
kinds is owner decision D1, decided: OK. Remaining: the first release (waits on the owner's
one-time setup: the trusted publisher's workflow now `ci.yml`; it will be 0.1.0, the project stays
on 0.x: a breaking marker bumps the minor, `.releaserc.json`) and CI
for Tier-1 only. Read [docs/DESIGN.md](docs/DESIGN.md) for architecture,
[docs/BUILD-PLAN.md](docs/BUILD-PLAN.md) for the sequence. All work happens in this repo; **do not
modify the separate `iac` repo** — consuming the SDK there is a later, separate effort.

## What this builds

A standalone, regenerable, native **Pulumi provider** for **UniFi Network**, code-generated from two
pinned inputs: the [beezly/unifi-apis](https://github.com/beezly/unifi-apis) OpenAPI 3.1 spec of the
official Integration API, and a kind model extracted from the pinned UniFi OS Server installer (for
the kinds the spec lacks; docs/design/private-binding.md). It produces **one** API: tokens
`unifi-native:<module>:<Name>` over 12 domain modules (`index`, `network`, `wifi`, `firewall`, `acl`, `dns`,
`qos`, `dpi`, `vpn`, `client`, `device`, `system`). The package is
`unifi-native`, so a bridged provider named `unifi` can share its stack; the repository stays
`pulumi-unifi`, and a `unifi:` token is only ever a resource's alias (its former name). Which backend serves a kind (official, v2,
classic) is an internal routing fact of dispatch/engine (`surface.json` `api`), never public: no
token, type, id, config key or message names it (docs/design/public-surface.md I1-I6). There is no
build flag and no second variant; if one appears, the design is broken. Not terraform-bridge.

## Codegen pipeline

The provider is **generated, not hand-written** — the committed contract is the source of truth
for the public API, and the pinned inputs are checked against it. There is no per-kind Go: the
engine runs every kind from its surface data.

```
contract/ + bindings/ (committed) ──▶ conform.Run against the pinned inputs (a failure stops the build)
   │                                     ▲ beezly spec (pinned SHA)   ▲ build/uos/model.json (pinned installer)
   │                                     (provider/pkg/gen: sanitize + load the spec; excluded.yaml)
   ├─▶ contract.Emit (+ borrowed spec descriptions) ─▶ schema.json
   └─▶ contract.Surface ─▶ surface.json
                       (provider/pkg/unified: the one generate path)
                                            ▼
          plugin pulumi-resource-unifi-native (dispatch → the one engine) ─▶ gen-sdk ─▶ sdk/python
```

**Nothing model-derived, generated or fetched is committed** except reviewable editorial facts
and the contract (`contract/`, `bindings/`: names, paths, types and our own descriptions only,
owner decision D1; a description still taken from the pinned spec is a `docs:` JSON pointer in
the binding, never its text, and their count only shrinks). The
spec, the model, `schema.json` (the ONE schema, served by GetSchema), `surface.json` (the engine's
kinds and functions), the Prism mock's doc (`build/mock/openapi.yml`) and `sdk/` are gitignored
build artifacts; the plugin `//go:embed`s exactly `schema.json` and `surface.json`
(`TestOneBuildOutput`). Committed: `provider/pkg/contract/testdata/leak-allowlist.txt`,
`provider/pkg/uosmodel/testdata/digests.txt` (hashes of the model, schema.json, surface.json) and
the frozen wire transcripts (`provider/pkg/dispatch/testdata/transcripts/`: official tokens, paths,
field names and our own test values only). The contract is the token census (the spec-stage
golden, `tokens.txt` and `metadata.json` are retired). `make build`/`make test` fetch + regenerate on demand; the first build
on a machine downloads the 875 MB installer once unless `UOS_INSTALLER=` or `UOS_MODEL=` is given.

Toolchain roles:
- `provider/pkg/contract` — loads, validates and lints `contract/` + `bindings/`, emits the schema and
  compiles the surface. `provider/pkg/conform` checks the bindings against the pinned inputs.
- `provider/pkg/gen` — the spec reader conformance needs: `SanitizeSpecBytes` (the low-quality
  capture, kept as verified), `ConformanceSpec`/`LoadSpec`, the excluded paths (`excluded.yaml`:
  never proposed) and `MockSpec` (the Prism mock's doc). It emits no schema.
- `pulumi package gen-sdk` — emits language SDKs (Python first).

The pipeline is **deterministic**: same contract + same pinned inputs → identical `schema.json`,
`surface.json` and SDK. A spec bump changes nothing public by itself: `make conform` says whether
the bindings still resolve, `make propose` what the new spec offers (and the scheduled CI
spec-bump report, `.github/workflows/spec-bump.yml`, says it of the newest beezly capture with
`pulumi-gen-unifi-native -candidate`; it bumps nothing), and a person accepts a proposal by editing the
contract (docs/design/contract-first.md §6.1).

## Two key design concepts

**Public naming (one surface)** — every kind, spec or model, is named in the contract
(`contract/<module>.yaml`) by the naming rules: R1 module per file, R2 no repeated module word, R3
`<Variant><Concept>`, R5 `get<Resource>`/`list<Plural>` (every getter keyed by `id`), R6 acronyms
and units (`Ghz`, `Mhz`) in Pascal case, R7 no type noise, a getter's result `<X>Result` where a
resource `<X>` exists else `<X>`, a list item `<X>Summary`, a page `<Singular>Page` whose one
field is `items` (a list returns every item, never the API's paging: no `count`, `totalCount`,
`offset` or `limit`; owner decision P1, 2026-12-01). The rules are
lints over the schema the contract emits (`provider/pkg/contract/lint_surface.go`: the naming,
domain and leak rules, mutation-tested; `TestContractNoLeak`), never generator passes. A wire field
whose name reads badly (a broadcast's per-band `2.4`/`5`/`6`, `durationSec`) takes a public name
(`band2Point4Ghz`, `durationSeconds`) bound in `bindings/<module>.yaml propertyNames:` (wire name
and former names), compiled into each official kind's surface fields; every former SDK name stays
readable from state (the field's `legacy:` names in the surface; a model kind's bound field's
`legacy:`).
Every resource keeps its stage (legacy) token and its aliases, so state migrates in place; a
removed alias or a rename without one fails `make contract-delta`. The leak lint fails on any
backend word, URL version, wire detail or name the naming rules would not give (never
allowlisted); only one shape-defect class (`const-discriminator-input`) may sit in its
shrink-only allowlist (`page-envelope` and `discriminator-only` are fixed and never allowlisted).

**Resource grouping (in the bindings)** — OpenAPI is operation-centric; Pulumi is resource-centric.
Each resource's binding names its collection, item path, verbs and (a discriminated body) its
variant; a function's binding its path. `make propose` lists every spec path, verb, field, enum
value and variant no binding takes, except the excluded paths (`provider/pkg/gen/excluded.yaml`:
non-CRUD RPC/ordering endpoints). The former stage tokens (`unifi:sites/v1:DnsARecord`, from the
pulschema stage before contract-first step 5) are aliases of the public tokens
(`unifi-native:dns:ARecord`), so state migrates in place.

**Write coverage (the contract is the list)** — the committed contract names every resource and
function; conformance checks each binding's verbs against the pinned spec and model (`make
conform`), and `make propose` reports what the spec offers that the contract does not take (a new
endpoint, or a new verb on a bound path). The official API is **partially writable** today (Ubiquiti
ships writes through 2026); the contract binds **19 official resources + 54 functions** on the
pinned 10.4.57 spec; with the other kinds
(the official singleton `acl:RuleOrdering`, six model kinds, and `device:Device`) the one schema holds
**27 resources and 61 functions** (`acl:Ipv6Rule` is built but not served): every resource has a
getter `get<Resource>` keyed by `id` (a model kind's or a singleton's is read as its resource is,
`engine.Get`; an official collection's is a read on its item path; `TestEveryResourceHasGetter`). Bumping the
pinned spec no longer moves the API by itself: a write that lands shows up in `make propose` as a
new verb on a bound path, and taking it is a contract + binding edit. No per-resource Go code.

## Provider config

One connection model (public-surface.md §4) for every kind: `apiKey` (env `UNIFI_APIKEY`, **secret**,
**required for every resource and function**: one error, `unifi-native:apiKey (or UNIFI_APIKEY) is
required`), `apiHost` (env `UNIFI_API_HOST`, host swap only), `siteId` (env `UNIFI_SITEID`, a site
name or id, default `default`, resolved once at Configure by the one `controller.SiteResolver`; a
name the console does not have fails every resource; every resource and every site-scoped function
also takes the same optional `siteId`, canonicalized to the site's id by dispatch through the same
resolver), `allowInsecure` (env `UNIFI_ALLOW_INSECURE`). With it off, trust the console CA at the
OS level or via `SSL_CERT_FILE`; with it on, only verification is skipped (the controller client's
429 retry holds either way). Every kind goes through `https://<apiHost>/proxy/network` (the
official API under `/integration`); an `apiHost` with a scheme or a path is refused at Configure.
`networkBaseUrl` and the keyless pre-wizard path are removed. The version guard fails only the kinds
whose `versionPolicy` is `exact` (every model kind) when the console's Network version is not the
pin's.

## Commands

`make fetch` (the two pinned codegen inputs: the spec, and the model from the pinned 875 MB
installer, downloaded once into a cache outside the repo; `UOS_INSTALLER=<path>` reuses a local
installer, `UOS_MODEL=<path>` an extracted model), `make generate` (→ the two generated files + the
Python SDK; deterministic), `make build` (→ `bin/pulumi-resource-unifi-native`), `make test` (Go unit gate,
no Docker; runs the unified gates too when `build/uos/model.json` is present), `make schema-check`
(model-free contract gate: `contract/` + `bindings/` load, validate, C2, the leak and naming
lints over the schema they emit, the convention linter and the docs-truth bijection; all in
`provider/pkg/contract`), `make conform` (every binding against the pinned spec and model; blocking,
and `make generate` runs it first), `make propose` (`build/conform/proposals.md` + `.json`: new
endpoints, verbs, fields, enum values, variants, deprecations), `make contract-delta
CONTRACT_BASE_REF=<ref>` (every contract change classified additive/compatible/breaking, and the
schema the base's own emitter emits against the head's, `tools/contract/base.sh`; the
Conventional Commits of `<ref>..HEAD`, and a PR's title in `CONTRACT_PR_TITLE`, must declare the
step it needs: breaking → a `!` or `BREAKING CHANGE:` footer, additive → `feat`, compatible →
`fix`; `provider/pkg/release`; a rename without an alias always fails; `schema-delta` is its
former name), `make model-check` (model gate: schema/surface digests,
unified leak lint, aliases, conformance on the real inputs, model digest, pin ties, `kinds.yaml`
resolution, extract-twice determinism; `private-check` is its former name), `make schema` (rebase
the digests after a reviewed contract change), `make test-mock` (Prism TLS mock; Docker; writes
`build/mock/openapi.yml` with `pulumi-gen-unifi-native mock-spec`), `make install`,
`make uos-fetch`, `make uos-model`, `make uos-parity` (Go extractor vs the `tools/uos-extract`
prototype), and the release targets (docs/RELEASING.md; semantic-release hands the version in as
`VERSION=X.Y.Z` through `.github/release-build.sh`, else `X.Y.Z` on a commit tagged `vX.Y.Z` or
`0.0.0-dev`, from `tools/release/version.sh`): `make dist` (the plugin for linux/darwin/windows × amd64/arm64
as `pulumi-resource-unifi-native-v<V>-<os>-<arch>.tar.gz` + checksums, `build/release/plugin/`), `make
sdk-dist` (sdist + wheel), `make release-verify` (Docker: a clean offline container installs the
plugin through the `pluginDownloadURL` from a stand-in GitHub API, `test/release/`), `make
release-dryrun` (all three; nothing is published). There is **no `PRIVATE` switch**: one build, always with the model.

Prereqs: Go 1.26, the Pulumi CLI 3.278.0 (the Makefile `PULUMI_VERSION`, equal to go.mod's
pulumi/pkg and pulumi/sdk; `PULUMI=<path>`), Python 3 + venv, Node per `.nvmrc` (only the
release tooling: `npm ci`, semantic-release), network access to GitHub (build fetches the pinned
spec), Docker (Compose v2) for the mock/e2e tiers, and for live testing a reachable **UniFi OS
Server** with a minted `X-API-Key` (Network app → Settings → Integrations).

## Tests

- **Tier 1 — `make test`** (no Docker): codegen determinism, spec sanitization, the contract's
  lints, the lifecycle corrections on the plugin's stack (`provider/pkg/provider`), and the wire
  transcript gates (`TestFunctionWireTranscripts`, `TestResourceWireTranscripts`: every function
  and every official collection's lifecycle sends and answers exactly its frozen transcript, on
  `provider/pkg/internal/fakectl`; the transcripts were the framework's, recorded while it still ran
  as the reference; `UPDATE_GOLDEN=1 go test ./pkg/dispatch/` rebases them after a reviewed
  change). Default gate.
  **`make test-mock`** (Docker): reads functions and dispatches create/update/delete through the
  plugin's stack over TLS against a Prism mock of the pinned spec (`build/mock/openapi.yml`) behind
  a Caddy TLS front (cert trusted via `allowInsecure`).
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
- **Low-quality capture:** the spec has invalid component keys, type-less schemas, and `null` items;
  `SanitizeSpecBytes` normalizes them so it loads. Its other repairs (made for the removed stage
  generator) are kept as verified, so conformance reads the document it was checked against.
- **`oneOf` + `discriminator`** → a whole request body is **one resource per variant** (e.g. WiFi
  broadcast → `StandardBroadcast` / `IotOptimizedBroadcast`; the binding's `variant:` pins the
  discriminator on the wire); every other use of a variant family is a **Pulumi union** of its
  variant types (the "Variant families" gotcha).
- **Official collections (`engine.Kind.Replace`):** a binding with verbs and no `fields:`, typed by
  its contract. The official PUT replaces the object, so an update reads it and PUTs the inputs
  (the managed ones as declared, every other input at its live value, output-only fields never);
  refresh and import read the variant's inputs (import = required inputs, by id or natural key); a
  detailed diff (an add at the live value is no change; a set is order-free); 404 = gone on read and
  delete; a variant kind's delete reads first and checks the variant. These corrections were
  measured live on the framework that served the kinds before step 4 (`make test-regression`
  measures each) and the engine's wire equals its frozen transcript (contract-first.md §15-§17).
  Conformance fails an official collection whose top-level wire `uniqueItems` input the contract
  does not declare `set: true`.
- **ACL rules (slice 2):** `acl:Ipv4Rule`/`acl:MacRule` (stage `AclRuleIpv4`/`AclRuleMac`, formerly
  `TrafficMatchIpv4`/`TrafficMatchMac`; every former token is an alias, so state migrates in place).
  `index` is output only (`outputOnly:`); the order is `acl:RuleOrdering`, served
  by `provider/pkg/engine` through `provider/pkg/binding/official` over `provider/pkg/controller`;
  in `surface.json` it is Kind data (`shape: singleton`, `keyedBySite`, a field with
  `merge: leadingBlock`), never a name check. A variant's own required fields are the contract's.
  See docs/design/private-binding.md Part 2.
- **Model kinds (slice 2):** 4 v2 kinds, the classic bandwidth profile (`qos:BandwidthProfile`, the
  model's `UserGroup`) and the settings singleton `system:NtpSettings` (`shape: singleton`).
  The contract names each and describes it in domain terms, its binding carries the wire facts
  (checked against the model by `make conform`); `kinds.yaml` keeps source facts, each kind's
  stage token (`token:`, an alias) and its stage description, which drive the model-side generator
  `uosmodel/gen` (it builds the model kinds onto the contract's schema, `acl:Ipv6Rule` included, for
  the model checks), not the served schema. `acl:Ipv6Rule` (the G-Q4 variant exception: only
  `type: IPV6`, which the official API does not serve) is built and Tier-1 tested but **NOT SERVED**:
  Network 10.4.57 and 10.5.67 both refuse IPv6 ACL rules, so `kinds.yaml` leaves `servedFrom` unset.
  `CheckTwinVariants` (in `make test`) fails once the pinned spec's ACL rule body offers IPV6 itself. Classic kinds
  need measured `verbs:`/`listPath:`/`itemGet:` entries (the model leaves them unknown).
- **Contract (contract-first.md §4):** `contract/<module>.yaml` names no path, wire field,
  backend or envelope (C2, `LintSeparation`); a resource's fields are declared with its required
  inputs first, in their order; a union names its members and the discriminator field, and its
  mapping is the members' own constants. `bindings/<module>.yaml` carries `api`, paths/verbs, the
  variant, an official collection's `deleteQuery` (the wire delete's query, `force=false`), and a
  model kind's wire fields; a function is a read on its `path`, or (no path) a model kind's or a
  singleton's getter. The former `runtime:` key is gone (one runtime); a contract that still has it
  loads, so `make contract-delta` can compare with one. `docs:` borrows spec text by pointer;
  `propertyNames:` binds an official property's wire name.
  `provider/pkg/contract` imports no generator or runtime layer (TestLayerBoundaries);
  `provider/pkg/conform` checks the bindings against the pinned inputs and imports only the
  contract and the model types.
- **Layers (private-binding.md §S2.2):** `provider/pkg/dispatch` is the plugin's gRPC server and
  routes (a resource token in `surface.json` → the engine; every function → the engine; a token the
  surface does not list is unknown; no token prefix means anything); `provider/pkg/provider`
  assembles the plugin (`New`, `Serve`); `provider/pkg/engine` is the one
  lifecycle for every engine-served kind and knows Kinds, not wire formats; `provider/pkg/binding/
  {official,v2,classic}` know wire formats, not Pulumi; `provider/pkg/controller` is the one client (TLS
  policy, `X-API-Key`, 429 retry, the one site resolver). `provider/pkg/unified` is the one generate
  path (conformance, then the contract's schema and surface); `provider/pkg/uosmodel` keeps the
  overrides, the model gen and the model checks. `TestLayerBoundaries` checks the imports,
  `TestOneRuntime` that nothing imports a second runtime, `TestNoBackendInMessages` the
  runtime messages; `TestNoWirePathInErrors` (dispatch) the values: no error names a URL, an API
  path or a backend (the request goes to `logging.V(3)`).
- **Variant families are unions (contract-first.md §5.2):** the spec's 77 discriminated families
  (a base whose `discriminator.mapping` names variants that `allOf` it) are, wherever they are not a
  whole resource body (a nested property, a list item, a read result), a schema `oneOf` of the variant
  types with a `discriminator` (property → type token), declared in the contract (a union names its
  members and its discriminator; the matching list's get-one is split by variant:
  `firewall:getIpv4MatchingList`/`getIpv6MatchingList`/`getPortMatchingList`). Each member fixes its
  discriminator (a `const`, or a closed enum for one variant many values share: the ~48 named
  protocols minus those with their own variant) and requires it; conformance checks that the
  wire holds a family there. So the members are wire-distinguishable and the SDK types both sides (Pulumi ≥ 3.270
  codegen; the runtime reduces an output to the member its discriminator selects). A Python function
  result must be an object to be typed, so no getter returns a bare union. The `typed-inputs`
  regression step builds the variant Args its discriminator picks.
- **A list returns its items (owner decision P1):** every `list<Plural>` returns a
  `<Singular>Page` whose one field is `items`, a required list (`contract.IsItemsPage`; the compile
  refuses any other result, the leak lint's `page-envelope` rule fails it and is never
  allowlisted). The paging is the binding's: the official binding reads every page
  (`offset`/`limit`, the first at 25, then 200 until `totalCount`) and answers the rows
  (`engine.Reader.ReadAll`), and the engine puts them in `items` (`engine.Function.Items`).
  Conformance fails a list bound to a read that answers no page of rows, and
  `TestEveryPagedReadHasList` (`provider/pkg/unified`) every collection read the pinned spec pages
  (not excluded) that no list reads.
- **Take-over-only kinds (`device:Device`, docs/design/device-take-over.md):** a resource over
  objects the controller makes on its own (`create: takeOverOnly`, `delete: release` in the
  contract; `engine.Kind.Create`/`Delete`). Create finds the one object with the natural key
  (the MAC) and never posts (no match: `engine.NoTakeOverTarget`, E1); delete sends nothing and
  warns. The official API reads devices but writes none, so the binding's `verbs: [read]` plus a
  `write:` (a model kind's binding and a `key:`) compile to `engine.Kind.Writer`: a write finds
  the writer's object by the key's value (never by the official id) and PUTs the managed paths
  only (`{"name"}`), done when the PUT answers, with no wait for the device (an offline device
  takes it on reconnect). The kind takes `versionPolicy: exact` from its writer, so a refresh
  also refuses on another Network version. A fresh controller holds no device, so the live tier
  proves only the refusal (coverage class `takeOver`); the wire is frozen in `resources.json`.
- **Collection-replacing create:** `Kind.CreateList` (only `firewall:AppBlock`) means the POST body is
  the whole collection (measured: a post of one app block deleted the others); the engine posts the
  live list plus the new object and serializes the kind's writes. The controller answers some enum
  values in another case (`repeatOnDays`: `MON` in, `mon` back); the engine reads them as declared.
- **Ids:** the canonical id, no prefix (the site id for the singletons `acl:RuleOrdering` and
  `system:NtpSettings`, the object id for the other model kinds). Legacy `private:<id>`/`official:<site>` ids are accepted everywhere and Read returns the
  canonical id, so `pulumi refresh` rewrites state. Import takes the id or the natural key.
- **Determinism:** re-running `make generate` must produce no diff in `schema.json` /
  `surface.json` / `sdk/`.
- **Licence:** never commit the installer, extracted files, the model or the unified schema/surface;
  `TestNoUbiquitiArtifacts` fails on JSON naming a model kind's token (public or legacy).
- Test write round-trips on a **throwaway test SSID** only; never commit a real `X-API-Key`.
