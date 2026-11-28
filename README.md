# pulumi-unifi

A **code-generated Pulumi provider** for Ubiquiti's official **UniFi Network Integration API**
(`/proxy/network/integration/v1/...`, `X-API-KEY` auth).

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

The pipeline (see [docs/DESIGN.md](docs/DESIGN.md)):

```
beezly OpenAPI spec ─▶ FixOpenAPIDoc ─▶ pulschema ─▶ Pulumi schema + CRUD metadata
                                          │  (grouping auto-derived from path + verbs)
                                          ▼
   pulumi-provider-framework (Go REST-CRUD plugin) ─▶ pulumi package gen-sdk ─▶ Python SDK
```

## Scope

- **Official API by default.** Targets Ubiquiti's documented Network Integration API with `X-API-KEY`
  auth. An **opt-in private-API binding** (`unifi:network:*` kinds over the controller's own
  `/api/s/...` and `/v2/api/...` routes) is built locally with `PRIVATE=1` from the pinned UniFi OS
  Server installer and is **not published**; see
  [docs/design/private-binding.md](docs/design/private-binding.md). The default build (`PRIVATE=0`)
  is byte-identical to the official-only provider.
- **Self-scoping to write coverage.** The official API is partially writable today (Ubiquiti is
  rolling write endpoints out through 2026). The provider classifies each spec entity by the verbs
  the pinned spec exposes: entities with create/update/delete become managed **resources**, GET-only
  entities become **data sources**. The pinned 10.4.57 spec yields **21 resources + 50 data
  sources**; bumping the spec auto-promotes data sources to resources as Ubiquiti ships writes.

## Project scope (built vs. in development)

The end goal is a regenerable, native Pulumi provider with full read + write coverage of the
official API, released with a `PluginDownloadURL` and a published Python SDK. Where that stands:

**Built (Phases 1–3 + Phase 4 at Tier-1):**
- Deterministic codegen: pinned spec → `schema.json` / `metadata.json` / `openapi_generated.yml` →
  Python SDK. Re-running `make generate` produces no diff (guarded by `TestPipelineDeterministic`).
- Plugin binary (`make build`), provider config (`apiKey` / `apiHost` / `siteId` / `allowInsecure`),
  and the read **and write** paths wired through the framework.
- **Full CRUD for all 21 resources.** pulschema fragments each discriminated entity's verbs across
  per-variant tokens (only `create` binds); `coalesceDiscriminatedCRUD` — a deterministic gen
  post-process — fills the missing read/update/delete from the shared item path, so every resource
  round-trips instead of dying on the second `pulumi up`.
- **List reads auto-aggregate pages** (`OnPostInvoke` follows `offset`/`limit` to completion, since
  the framework issues only one GET) and **`allowInsecure`** swaps in a verification-skipping
  transport for self-signed controllers.
- Test harness: a no-Docker unit gate (`make test`), a Prism-TLS-mock read + write-dispatch
  test (`make test-mock`), the Tier-2 live controller tier (`make test-e2e`) and the private-API tier
  (`make test-e2e-private`).
- **Private-API binding (opt-in, local, `PRIVATE=1`).** A Go extractor reads the pinned UniFi OS
  Server installer into a gitignored kind model; the generator merges the private kinds into a
  gitignored `schema.merged.json`, and an engine in `provider/pkg/private` serves them. Proven end to
  end by `make test-e2e-private` (Pulumi CLI create/read/update/drift/import/destroy against a real
  controller booted from the same installer). See
  [docs/design/private-binding.md](docs/design/private-binding.md).

**Proven (Tier-1):** against a **spec-driven Prism mock** over real TLS — URL composition, response
decode, and `{siteId}` substitution for both a no-`siteId` and a site-scoped data source; create →
update → delete **dispatch** for a managed resource (`FirewallZone`). The bare `X-API-Key` header and
the `siteId=default` default are asserted on the actual wire by an httptest unit test; codegen
determinism and spec sanitization are unit-tested.

**Proven (Tier-2, live):** `make test-live` boots a fresh UniFi OS Server from the pinned installer's
own image, completes first-run setup and mints an `X-API-Key` over HTTP, then runs a real
authenticated create → read → diff → update → delete round-trip, the Pulumi CLI driver for the ACL
rules and their ordering, and the private kinds through the authenticated edge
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

The provider's public surface (the Pulumi package `schema.json`) is **frozen
byte-for-byte** and owned by this repo, so an upstream spec bump cannot change the
public API without turning a required check red. The naming/shape/secret/immutable
rules, the enforced-vs-convention split, and the version & deprecation policy are
documented in **[docs/api-standards.md](docs/api-standards.md)** (machine-checked
against the golden via `docs/api-standards.yaml`). To move the surface
deliberately, run `make schema`, review the diff, and commit. See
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
                   #   pkg/{gen,provider,version} (official API)
                   #   pkg/{uos,kind,private} (private API: installer extractor, kind model, engine)
uos/               # private-API installer pin (pin.env + fetch.sh); the installer is fetched (gitignored)
tools/uos-extract/ # research prototype of the private-API extractor (the parity oracle)
sdk/python/        # generated Python SDK (pulumi_unifi) — build artifact, gitignored
test/
  mock/            # Tier-1: Prism mock + TLS front (make test-mock)
  live/            # shared live harness: boot, sandbox workarounds, headless setup + key mint (uosboot)
  e2e/             # Tier-2: a fresh UniFi OS Server per run, gRPC + CLI + edge drivers (make test-e2e / test-live)
  e2e-private/     # private-API tier: installer-booted controller + Pulumi CLI (make test-e2e-private)
```

The live tiers boot a fresh UniFi OS Server from the pinned installer's own image and set it up
headlessly on every run (no snapshot, no manual step). See
[test/e2e/README.md](test/e2e/README.md) for the full runbook.

## Getting started (for the build session)

1. Read [docs/DESIGN.md](docs/DESIGN.md) for the architecture.
2. Follow [docs/BUILD-PLAN.md](docs/BUILD-PLAN.md) phase by phase.
