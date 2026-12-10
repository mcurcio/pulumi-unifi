# pulumi-unifi

A **code-generated Pulumi provider** for **UniFi Network**: networks, Wi-Fi, firewall, ACLs, DNS,
QoS and more, as one API (`import pulumi_unifi_native as unifi`; `unifi.dns.ARecord`,
`unifi.acl.RuleOrdering`, `unifi.qos.Rule`, ...), authenticated with a console API key.

The Pulumi package is named **`unifi-native`** (as `aws-native` is beside `aws`), so it can run in the
same stack as a bridged provider named `unifi`. The repository keeps its name, `pulumi-unifi`.

> **Status: read + write paths complete; Phase 4 proven at Tier-1.** See **Project scope** below for
> what exists today vs. what's in development. Full sequence in [docs/BUILD-PLAN.md](docs/BUILD-PLAN.md).

## Documentation

Full docs are published at **<https://mcurcio.github.io/pulumi-unifi/>** (MkDocs
Material, versioned with `mike` — the `latest` alias tracks the newest stable
release). The site covers installation, authentication, a getting-started
example, and an auto-generated API reference. Build it locally with `make docs`.

## Installation

**From the first release** (none is published yet; releases are cut automatically on merge to
`main`): `pip install pulumi-unifi-native`,
and the first `pulumi up` downloads the matching plugin from the GitHub release through the
schema's `pluginDownloadURL` (`github://api.github.com/mcurcio/pulumi-unifi`; linux, darwin and
windows on amd64 and arm64, with SHA-256 checksums and artifact attestations). Until then, build
from source: `make install` (the plugin) and `pip install ./sdk/python` after `make python_sdk`.
See [docs/site/installation.md](docs/site/installation.md); cutting a release, and the one-time
owner setup it needs, is [docs/RELEASING.md](docs/RELEASING.md).

## What this is

The provider is generated from the OpenAPI 3.1 specs published by
[beezly/unifi-apis](https://github.com/beezly/unifi-apis), which are auto-extracted from UniFi
controllers (one JSON per controller version). Those specs are machine-consumable — full `paths`,
typed parameters, request/response schemas via `$ref`, `oneOf`+`discriminator`, clean
`operationId`s, and a REST-ful `/v1/sites/{siteId}/<entity>/{id}` shape — which makes a real,
regenerable Pulumi provider feasible.

Kinds the official spec does not cover are generated from a second pinned codegen input: a kind
model extracted from the pinned UniFi OS Server installer (never committed). The public API is a
committed **contract** (`contract/`, `bindings/`;
[docs/design/contract-first.md](docs/design/contract-first.md)); both pinned inputs are checked
against it, and it is the only author of **one** build
([docs/design/public-surface.md](docs/design/public-surface.md)):

```
contract/ + bindings/ (committed) ─▶ conformance against the pinned inputs (a failure stops the build)
   │                                     ▲ beezly OpenAPI spec   ▲ UniFi OS Server model (pinned installer)
   └─▶ ONE schema (unifi-native:<module>:<Name>, aliases) + surface.json
                                          ▼
       plugin (dispatch → the one engine) ─▶ pulumi package gen-sdk ─▶ ONE SDK
```

Which backend serves a kind (the official Integration API, or the Network application's own v2 and
classic APIs) is an internal routing fact of the plugin; nothing public names it.

## Scope

- **One provider, one API.** One build produces one schema, one plugin and one SDK over twelve
  domain modules (`index`, `network`, `wifi`, `firewall`, `acl`, `dns`, `qos`, `dpi`, `vpn`,
  `client`, `device`, `system`). The first build downloads the pinned 875 MB installer once to
  extract the model (or pass `UOS_INSTALLER=<path>` / `UOS_MODEL=<path>`). Publishing the
  model-derived kinds is owner decision D1, decided: publish (public-surface.md §12).
- **Self-scoping to write coverage.** The official API is partially writable today (Ubiquiti is
  rolling write endpoints out through 2026). The provider classifies each spec entity by the verbs
  the pinned spec exposes: entities with create/update/delete become managed **resources**, GET-only
  entities become **data sources**. The pinned 10.4.57 spec yields **19 resources + 54 data
  sources** (functions); with the engine-served kinds (the ACL rule
  order, six model kinds and `device:Device`) that makes **27 resources and 61 functions**: every
  resource has a getter, `get<Resource>`.
- **Devices are taken over, never created.** `device:Device` manages the settings of a device the
  site has already adopted (today its name), found by its MAC address. Creating it takes over that
  device and fails, changing nothing, when the site holds no adopted device with that address; it
  never adopts, forgets or restarts one. Destroying it releases the device: it leaves the stack and
  stays adopted, with its current settings. A change is done when the controller stores it: the
  provider never waits for the device to come online, so an offline device takes the change when it
  reconnects. Import it by its id or its MAC address. It is read through the official device API
  and written through the Network application's, so it is pinned to the provider's Network
  version. A spec bump moves nothing public by itself: `make propose` (and the
  scheduled spec-bump report in CI) lists what a newer spec offers, and taking a write that lands
  is a contract and binding edit.

## Project scope (built vs. in development)

The end goal is a regenerable, native Pulumi provider with full read + write coverage of the
official API, released with a `PluginDownloadURL` and a published Python SDK. Where that stands:

**Built (Phases 1–4, contract-first steps 1–6):**
- Deterministic codegen: the committed contract (checked against the pinned spec + pinned model)
  → `schema.json` / `surface.json` → Python SDK. Re-running `make generate` produces no diff.
- Plugin binary (`make build`), provider config (`apiKey` / `apiHost` / `siteId` / `allowInsecure`),
  and one runtime: **every resource and every function is served by the engine**
  (`provider/pkg/engine` over `provider/pkg/binding/{official,v2,classic}`). The 19 official
  resources round-trip full CRUD with the official API's own wire (a PUT carries the inputs,
  unmanaged ones at their live value); a getter reads by id (or a resource's natural key), a list
  reads every page, and each result holds the fields the schema declares, secrets marked secret.
  **`allowInsecure`** swaps in a verification-skipping transport for self-signed controllers.
- Change governance in CI: the contract delta and conformance as required jobs, and a scheduled
  spec-bump report that bumps nothing.
- Test harness: a no-Docker unit gate (`make test`), a Prism-TLS-mock read + write-dispatch
  test (`make test-mock`), and the live tiers (`make test-e2e`, `make test-e2e-edge`,
  `make test-live`).
- **Model kinds.** A Go extractor reads the pinned UniFi OS Server installer into a gitignored kind
  model; the contract names its kinds and conformance checks their bindings against it, and the
  engine serves them with the same lifecycle as every other kind. See [docs/design/private-binding.md](docs/design/private-binding.md) and
  [docs/design/public-surface.md](docs/design/public-surface.md).

**Proven (Tier-1):** against a **spec-driven Prism mock** over real TLS — URL composition, response
decode, and `{siteId}` substitution for both a no-`siteId` and a site-scoped data source; create →
update → delete **dispatch** for a managed resource (`firewall:Zone`) through the plugin's stack. The bare `X-API-Key` header and
the `siteId=default` default are asserted on the actual wire by an httptest unit test; codegen
determinism and spec sanitization are unit-tested.

**Proven (Tier-2, live):** `make test-live` boots a fresh UniFi OS Server from the pinned installer's
own image, completes first-run setup and mints an `X-API-Key` over HTTP, then runs a real
authenticated create → read → diff → update → delete round-trip, the Pulumi CLI driver for the ACL
rules and their ordering, the migration proof from a pre-change stack, and the model kinds through
the authenticated edge
([test/e2e/README.md](test/e2e/README.md)).

**In development / not yet proven:**
- **Release (Phase 5).** semantic-release releases on every merge to `main` whose Conventional
  Commits ask for one (CI's `release` job: the GitHub release with every plugin target, the
  checksums and the SDK sdist + wheel, attested; then PyPI and the version's docs). Every pull
  request runs the same build and a clean offline install through the `pluginDownloadURL` from a
  stand-in for GitHub's releases API (`release-build`; locally `make release-dryrun`). Nothing is
  released yet: the first release waits on the owner's one-time setup and the 1.0.0-or-0.x choice
  ([docs/RELEASING.md](docs/RELEASING.md)).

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
the commits must declare it as Conventional Commits: a breaking one needs a `!` or a
`BREAKING CHANGE:` footer, an additive one a `feat`), then `make schema` to record the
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
sdk/python/        # generated Python SDK (pulumi_unifi_native) — build artifact, gitignored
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
