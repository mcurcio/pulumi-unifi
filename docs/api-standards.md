# UniFi Provider — API Standards & Stability

This document states the naming, shape, and stability rules for the public
surface of the `unifi-native` Pulumi provider — the package **schema** and the SDKs
generated from it. It is hand-written and lives on `main`; the machine-checkable
specifics (the module set, the secret and immutable claim lists) live in
[`docs/api-standards.yaml`](api-standards.yaml) and are bound to the schema the
contract emits by tests, so this prose cannot quietly become false.

The design and rationale are in
[`docs/design/contract-first.md`](design/contract-first.md) (the contract, as
built through step 2, §12-§13), which supersedes the golden-schema design of
[`docs/design/api-contract.md`](design/api-contract.md).

## 1. What is guaranteed

The provider's wire facts come from a **volatile upstream OpenAPI spec**
(`beezly/unifi-apis`, pinned in `openapi/pin.env`) and a model extracted from the
pinned UniFi OS Server installer. To stop upstream churn from silently changing
the public API, the committed **contract** (`contract/`, the public API, and
`bindings/`, its wire mapping) is **the only author of `schema.json`**; the pinned
inputs are checked against it (`make conform`) and never edit it.

The contract makes four promises, in descending strength. What is **enforced** (a
required CI check fails otherwise) versus what is **convention** is stated
honestly:

| Property | Enforcement rung | Mechanism |
| --- | --- | --- |
| Any surface change is a reviewed contract edit | **enforced (test)** | the contract is the only author; the `schema.json`/`surface.json` digests (`make model-check`) |
| Every binding resolves against the pinned inputs | **enforced (build, CI)** | `make conform` (run first by `make generate`; CI job `conform`) |
| A breaking change is not merged unacknowledged | **enforced (test, CI)** | `TestContractDelta` (`make contract-delta`; CI job `contract-delta` supplies the base, the release job the previous release tag) |
| Naming / shape / secret / immutable invariants hold on the shipped artifact | **enforced (test)** | `TestContractLint` (`make lint-schema`), `TestContractNoLeak` |
| Doc claims (module set, secret/immutable) match the contract | **enforced (test)** | `TestStandardsInventoryMatchesGolden` |
| Additive / compatible / breaking *category* | **enforced (test)** | `contract.Delta` (`make contract-delta` logs the classes and the bump) |
| The **version bump** matches the classification | **enforced (test, CI)** | semantic-release computes the version from the Conventional Commits; `TestContractDelta` fails when they declare less than the classes need (§4) |

1. **One author.** `schema.json` and `surface.json` are emitted
   from the contract; moving the surface is a contract edit in a reviewed commit
   (then `make schema` records the new digests).
2. **Breaking-delta acknowledgement.** `make contract-delta` diffs the contract
   at the base branch against the PR's and **fails on a breaking change** (a
   removed kind, field, alias or function, a new required input, a narrowed type,
   a removed enum value, an added `replaceOnChanges`, a removed `secret`, an
   identity change) **unless its Conventional Commits declare it** (a `!` or a
   `BREAKING CHANGE:` footer; docs/RELEASING.md). A rename without an alias
   always fails.
3. **Convention conformance.** A Go linter binds the contract's schema and asserts the
   naming/shape invariants (token grammar, non-empty top-level descriptions,
   secret config and secret type properties, immutable/replace flags, enum
   canonicalization).
4. **Docs-truth.** This doc's machine-checkable inventory (`api-standards.yaml`)
   is bound to the contract's schema — a module bijection plus an assertion of every
   immutable and secret claim, config-level *and* type-level. The **per-token
   census is the contract itself**, not a hand-authored list.

What the contract does **not** cover: runtime/wire CRUD behavior (owned by the
mock and e2e tiers, and the frozen wire transcripts), and
SDK-surface stability across a Pulumi codegen-toolchain bump. See
[`docs/design/api-contract.md`](design/api-contract.md) §1 and §7 for the full
list of stated non-goals and residual risks.

## 2. Naming conventions

Every resource, function and type token follows the grammar
`unifi-native:<module>:<Name>` ([design/public-surface.md](design/public-surface.md) §2):

- **Module** — a UniFi domain (`index`, `network`, `wifi`, `firewall`, `acl`,
  `dns`, `qos`, `dpi`, `vpn`, `client`, `device`, `system`), never an API version
  or a backend (the API version is the package semver). The closed set is
  declared in [`api-standards.yaml`](api-standards.yaml) `modules:`, equal to
  the naming lint's closed module list (`contract.ModuleWords`) and bound to the
  surface by a bijection;
  a new module is a deliberate, reviewed event.
- **Resources** use a `PascalCase` short name without its module word (e.g.
  `firewall:Policy`, `dns:ARecord`; variants are `<Variant><Concept>`).
- **Functions** (data sources) use `get<Resource>` / `list<Plural>` (e.g.
  `firewall:getPolicy`, `firewall:listPolicies`).
- **Nothing public names a backend**: `TestPublicSurfaceNoLeak` fails on any
  backend word, URL version or wire detail in a token, name or description.

The module set and the secret/immutable specifics are **not** duplicated in this
prose — they live in the machine-checked `api-standards.yaml`.

## 3. Resource shape rules

- **Immutable identity → `replaceOnChanges`.** Inputs that form a resource's
  identity are marked `replaceOnChanges`, so changing one forces a replace rather
  than an in-place update the API would reject or silently drop. The declared
  immutable inputs are `siteId` (the per-resource site-scope override — the API
  has no move-to-another-site edit) and `vlanId` (a network's VLAN is identity).
  Declared in `api-standards.yaml` `guarantees.immutableInputs`.
- **Secret config + secret type properties.** Credential-bearing fields are marked
  `secret` so Pulumi redacts them in state and CLI output. This holds at **config
  level** (`apiKey`) and at **type level** (`unifi-native:client:HotspotVoucherDetails`
  property `code`, a guest-access voucher credential). Declared in
  `api-standards.yaml` `guarantees.secretConfig` and `guarantees.secretProperties`.
- **Discriminated variants are distinct tokens.** A discriminated entity (e.g. a
  managed network's gateway/switch/unmanaged variants) is fragmented into distinct
  PascalCase resource tokens, each with its discriminator pinned to a `Const` and
  marked immutable. There is no single polymorphic resource.

## 4. Stability & deprecation policy

### Breaking-change taxonomy

A change to the contract is classified against the base branch's contract
(`contract.Delta`; [`docs/design/contract-first.md`](design/contract-first.md) §7.2):

- **Breaking** — token removal/rename, a token kind flip (resource ↔ function),
  an **added required input** (or an optional input made required), a **removed
  output property**, a **type narrowing** (`string` → enum, enum value removal,
  array → scalar), an **added `replaceOnChanges`**, or a **removed `secret`**.
- **Additive** — a new resource/function token, a new optional input, a new output
  property, a new enum value, or a newly-added `secret` flag.
- **Compatible** — description text, a new alias, a default made explicit, an
  input relaxed to optional, and any binding-only (wire) change.

### Breaking-change acknowledgement (enforced)

Every class is gated by `TestContractDelta` (`make contract-delta`, in
`provider/pkg/release`): the Conventional Commits of the range **must** declare at
least what the changes need, or the required `contract-delta` CI job fails: a
breaking change a breaking marker (`feat!:`, `fix(acl)!:`, any type with `!`, or a
`BREAKING CHANGE:` footer), an additive one a `feat`, a compatible one a `fix`. On a
pull request its title must too, since a squash-merge releases by the title alone.
The commits are what semantic-release releases by and what the release notes on
the GitHub Release are written from, so the breaking change reaches users' notes. A
resource renamed without an alias fails whatever the commits say: its existing
state would be orphaned. (Until 2026-11-30 the acknowledgement was a `### Breaking`
bullet in a hand-written `CHANGELOG.md`.)

### Version policy

No person picks a version number: semantic-release computes it on every merge to
`main` from the Conventional Commits of the merged range (docs/RELEASING.md), and
the gate above makes the commits declare at least what the contract changes need.
So the version follows the taxonomy: breaking → **major**, additive → **minor**,
compatible → **patch** (strict SemVer).

- **0.x.** semantic-release has no 0.x mode. Whether the first release is `1.0.0`
  or the line stays on `0.x` (a breaking marker then bumps the minor, by one more
  release rule in `.releaserc.json`) is an owner decision
  (docs/RELEASING.md, *The first release*); the gate checks the commits' markers,
  not the number, so it holds either way.
- **Spec bumps are not automatically releases.** Bumping `openapi/pin.env` changes
  no public name by itself: `make conform` says whether the bindings still resolve,
  `make propose` lists what the new spec offers, and each accepted proposal is a
  contract edit the delta gate classifies. A bump with no contract delta is a patch
  (or no release).

The release job runs the same gate against the previous release tag before
semantic-release runs, so a release whose commits declare less than the contract
changes since the previous release need fails before anything is published.

### Deprecation

A token or property slated for removal is first marked with a `deprecationMessage`
for **at least one minor release** before it is removed, so consumers get a
migration window. Enforcement of the window (a "no removal of a non-deprecated
token" linter) needs a prior-release schema reference and is **deferred**.

## 5. How the contract is enforced

| Gate | Target | Type |
| --- | --- | --- |
| Contract load + checks, metadata compiled byte for byte, leak/naming lints, linter, doc bijection | `make schema-check` | required (`contract` job) |
| Contract delta classified; the commits declare the step it needs | `make contract-delta` | required (`contract-delta` job, on a PR and a push; the release job) |
| Every binding resolves against the pinned spec and model | `make conform` (and `make generate`) | required (the build) |
| What the pinned inputs offer beyond the contract | `make propose` | advisory |
| Convention linter alone | `make lint-schema` | required (subset of `schema-check`) |

To move the public surface deliberately (a new resource, a shape change, an
accepted proposal), edit `contract/` and `bindings/`, run `make contract-delta`,
commit with the Conventional Commit type the change needs (`feat`, `fix`, or a
breaking marker), run **`make schema`** to record
the new digests, review the `git diff`, and commit it.

The machine-checked specifics this doc refers to (the module set, the immutable and
secret claim lists) are declared once in
[`docs/api-standards.yaml`](api-standards.yaml) and bound to the contract's schema by
`TestContractLint` and `TestStandardsInventoryMatchesGolden`.
