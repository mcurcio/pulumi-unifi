# pulumi-unifi

A **code-generated Pulumi provider** for **UniFi Network**: networks, Wi-Fi, firewall, ACLs, DNS,
QoS and more, as one API (`import pulumi_unifi as unifi`; `unifi.dns.ARecord`,
`unifi.acl.RuleOrdering`, `unifi.qos.Rule`, ...), authenticated with a console API key.

> **Status: read + write paths complete; Phase 4 proven at Tier-1.** See **Project scope** below for
> what exists today vs. what's in development. Full sequence in [docs/BUILD-PLAN.md](docs/BUILD-PLAN.md).

## Documentation

Full docs are published at **<https://mcurcio.github.io/pulumi-unifi/>** (MkDocs
Material, versioned with `mike` — the `latest` alias tracks the newest stable
release). The site covers installation, authentication, a getting-started
example, and an auto-generated API reference. Build it locally with `make docs`.

## What this is

The provider is generated from the OpenAPI 3.1 specs published by
[beezly/unifi-apis](https://github.com/beezly/unifi-apis), which are auto-extracted from UniFi
controllers (one JSON per controller version). Those specs are machine-consumable — full `paths`,
typed parameters, request/response schemas via `$ref`, `oneOf`+`discriminator`, clean
`operationId`s, and a REST-ful `/v1/sites/{siteId}/<entity>/{id}` shape — which makes a real,
regenerable Pulumi provider feasible.

Kinds the official spec does not cover are generated from a second pinned codegen input: a kind
model extracted from the pinned UniFi OS Server installer (never committed). Both feed **one** build
([docs/design/public-surface.md](docs/design/public-surface.md)):

```
beezly OpenAPI spec ─▶ FixOpenAPIDoc ─▶ pulschema + passes ─▶ spec stage ─┐
UniFi OS Server model (from the pinned installer) ─▶ model kinds ─────────┤ merge
                                                                          ▼
               public surface (unifi:<module>:<Name>, aliases) ─▶ ONE schema + surface.json
                                                                          ▼
   plugin (framework for the spec CRUD, engine for the rest) ─▶ pulumi package gen-sdk ─▶ ONE SDK
```

Which backend serves a kind (the official Integration API, or the Network application's own v2 and
classic APIs) is an internal routing fact of the plugin; nothing public names it.

## Scope

- **One provider, one API.** One build produces one schema, one plugin and one SDK over twelve
  domain modules (`index`, `network`, `wifi`, `firewall`, `acl`, `dns`, `qos`, `dpi`, `vpn`,
  `client`, `device`, `system`). The first build downloads the pinned 875 MB installer once to
  extract the model (or pass `UOS_INSTALLER=<path>` / `UOS_MODEL=<path>`). Publishing the
  model-derived kinds is an open owner decision (public-surface.md §12, D1).
- **Self-scoping to write coverage.** The official API is partially writable today (Ubiquiti is
  rolling write endpoints out through 2026). The provider classifies each spec entity by the verbs
  the pinned spec exposes: entities with create/update/delete become managed **resources**, GET-only
  entities become **data sources**. The pinned 10.4.57 spec yields **19 resources + 52 data
  sources** (functions); with the engine-served kinds (the ACL rule
  order and six model kinds) that makes **26 resources and 59 functions**: every resource has a
  getter, `get<Resource>`. Bumping the spec auto-promotes data sources to resources as Ubiquiti
  ships writes.

## Project scope (built vs. in development)

The end goal is a regenerable, native Pulumi provider with full read + write coverage of the
official API, released with a `PluginDownloadURL` and a published Python SDK. Where that stands:

**Built (Phases 1–3 + Phase 4 at Tier-1):**
- Deterministic codegen: pinned spec + pinned model → `schema.json` / `metadata.json` /
  `openapi_generated.yml` / `surface.json` → Python SDK. Re-running `make generate` produces no diff.
- Plugin binary (`make build`), provider config (`apiKey` / `apiHost` / `siteId` / `allowInsecure`),
  and the read **and write** paths wired through the framework.
- **Full CRUD for all 19 framework resources.** pulschema fragments each discriminated entity's verbs across
  per-variant tokens (only `create` binds); `coalesceDiscriminatedCRUD` — a deterministic gen
  post-process — fills the missing read/update/delete from the shared item path, so every resource
  round-trips instead of dying on the second `pulumi up`.
- **The dns, acl and firewall matching-list resources are served by the engine**
  (docs/design/contract-first.md §8 step 4, first half): 12 of the 19 official resources, with
  the framework's wire (a PUT carries the inputs, unmanaged ones at their live value); `wifi`,
  `network` and the firewall zones and policies follow.
- **Every function is served by the engine** (`Engine.Invoke`; docs/design/contract-first.md §8
  step 3): a getter reads by id (or a resource's natural key), a list reads every page
  (`offset`/`limit`, 200 a page), and each result holds the fields the schema declares, secrets
  marked secret. **`allowInsecure`** swaps in a verification-skipping transport for self-signed
  controllers.
- Test harness: a no-Docker unit gate (`make test`), a Prism-TLS-mock read + write-dispatch
  test (`make test-mock`), and the live tiers (`make test-e2e`, `make test-e2e-edge`,
  `make test-live`).
- **Model kinds.** A Go extractor reads the pinned UniFi OS Server installer into a gitignored kind
  model; the one generator merges its kinds, and the engine (`provider/pkg/engine` over
  `provider/pkg/binding/{official,v2,classic}`) serves them with the same lifecycle as the ACL rule
  order. See [docs/design/private-binding.md](docs/design/private-binding.md) and
  [docs/design/public-surface.md](docs/design/public-surface.md).

**Proven (Tier-1):** against a **spec-driven Prism mock** over real TLS — URL composition, response
decode, and `{siteId}` substitution for both a no-`siteId` and a site-scoped data source; create →
update → delete **dispatch** for a managed resource (`FirewallZone`). The bare `X-API-Key` header and
the `siteId=default` default are asserted on the actual wire by an httptest unit test; codegen
determinism and spec sanitization are unit-tested.

**Proven (Tier-2, live):** `make test-live` boots a fresh UniFi OS Server from the pinned installer's
own image, completes first-run setup and mints an `X-API-Key` over HTTP, then runs a real
authenticated create → read → diff → update → delete round-trip, the Pulumi CLI driver for the ACL
rules and their ordering, the migration proof from a pre-change stack, and the model kinds through
the authenticated edge
([test/e2e/README.md](test/e2e/README.md)).

**In development / not yet proven:**
- **Per-resource `siteId` override.** The framework already prioritizes resource-level over global; a
  confirming test + docs line remain.
- **CI / release (Phase 5).** No tagged release or `PluginDownloadURL` asset yet.

## Why it exists

It's the prerequisite for migrating the `unifi/` Terraform stack in the separate `iac` repo to
Pulumi. Consuming the generated SDK from `iac` is a **future, separate effort** — out of scope for
this repo, which only produces the provider + SDK.

## API stability

The provider's public surface is owned by this repo: the committed contract (`contract/`, the
public API, and `bindings/`, its wire mapping) is the only author of the schema, and `make conform`
checks every binding against the pinned spec and model, so an upstream spec or model bump cannot
change the public API; it can only fail conformance or show up in `make propose`. The naming/shape/secret/immutable
rules, the enforced-vs-convention split, and the version & deprecation policy are
documented in **[docs/api-standards.md](docs/api-standards.md)** (machine-checked
against the golden via `docs/api-standards.yaml`). To move the surface
deliberately, edit `contract/` and `bindings/`, run `make contract-delta` (it classifies the change;
a breaking one needs a CHANGELOG `### Breaking` entry naming it), then `make schema` to record the
new digests, review the diff, and commit. See
[docs/design/api-contract.md](docs/design/api-contract.md) for the design.

## Repo layout

```
README.md
docs/
  api-standards.md # API naming/shape/stability contract (machine-checked via api-standards.yaml)
  DESIGN.md        # technical design: toolchain, pipeline, grouping, auth, distribution
  BUILD-PLAN.md    # phased build sequence + verification checklist
openapi/           # pin manifest (SOURCE + fetch.sh); the spec itself is fetched at build (gitignored)
provider/          # Go module: plugin binary, codegen entrypoint,
                   #   pkg/gen (spec stage + public naming), pkg/unified (the one generate path)
                   #   pkg/{dispatch,engine,binding,controller} (runtime layers), pkg/provider
                   #   pkg/{uos,kind,private} (installer extractor, kind model, kinds.yaml + model gen)
uos/               # installer pin (pin.env + fetch.sh); the installer is fetched (gitignored)
tools/uos-extract/ # research prototype of the model extractor (the parity oracle)
sdk/python/        # generated Python SDK (pulumi_unifi) — build artifact, gitignored
test/
  mock/            # Tier-1: Prism mock + TLS front (make test-mock)
  live/            # shared live harness: boot, sandbox workarounds, headless setup + key mint (uosboot)
  e2e/             # Tier-2: a fresh UniFi OS Server per run, gRPC + CLI + edge drivers (make test-e2e / test-live)
  e2e-private/     # the engine-kind driver, run through test/e2e (make test-e2e-edge)
```

The live tiers boot a fresh UniFi OS Server from the pinned installer's own image and set it up
headlessly on every run (no snapshot, no manual step). See
[test/e2e/README.md](test/e2e/README.md) for the full runbook.

## Getting started (for the build session)

1. Read [docs/DESIGN.md](docs/DESIGN.md) for the architecture.
2. Follow [docs/BUILD-PLAN.md](docs/BUILD-PLAN.md) phase by phase.
