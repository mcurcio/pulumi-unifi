# Design

A standalone, regenerable, native **Pulumi provider** for UniFi Network: Ubiquiti's official
Integration API (described by the [beezly/unifi-apis](https://github.com/beezly/unifi-apis)
OpenAPI 3.1 specs) and, for the kinds that API lacks, the Network application's own APIs (described
by a kind model extracted from the pinned UniFi OS Server installer;
[design/private-binding.md](design/private-binding.md)). Its public API is a committed contract
([design/contract-first.md](design/contract-first.md), built); both pinned inputs are checked
against it, and one engine serves every kind.

## 1. API source

[beezly/unifi-apis](https://github.com/beezly/unifi-apis) publishes OpenAPI 3.1 specs
auto-extracted from UniFi controllers — one JSON file per controller version, under
`unifi-network/<version>.json` (and `unifi-protect/<version>.json`, out of scope here). They
describe the **official Network Integration API**:

- Base path: `https://<console>/proxy/network/integration/v1/...`
- Auth: `X-API-KEY: <key>` header (key minted in the Network app: Settings → Integrations).
- REST-ful entity paths: `/v1/sites/{siteId}/<entity>` (collection) and
  `/v1/sites/{siteId}/<entity>/{id}` (item), with pagination (`offset`/`limit`).
- Clean `operationId`s (e.g. `listWifiBroadcasts`, `getWifiBroadcastDetails`,
  `createWifiBroadcast`, `updateWifiBroadcast`, `deleteWifiBroadcast`).
- Schemas via `$ref` in `components`, including polymorphic `oneOf` + `discriminator`
  (e.g. standard vs IoT-optimized WiFi broadcast).

The specs are machine-consumable enough to check a contract against, kind by kind and field by
field, and to propose what a newer one offers.

> **Provenance / license:** the beezly repo has **no license**. Treat the spec strictly as a
> codegen *input*: pin the exact upstream commit SHA + checksum in `openapi/SOURCE` and **fetch it at
> build** (`openapi/fetch.sh`) — it is a gitignored build artifact, never committed. Worst case, the
> same OpenAPI document can be re-extracted from an owned controller.

## 2. Toolchain

| Part | Role |
|---|---|
| `contract/` + `bindings/` (committed) | The public API (names, types, our own descriptions; one YAML per module) and its wire facts (paths, verbs, variants, wire names). The only author of the schema and the surface (contract-first.md §4). |
| `provider/pkg/contract` | Loads and validates both, lints them (naming, leak, separation, convention), emits `schema.json` and compiles `surface.json`. |
| `provider/pkg/conform` + `provider/pkg/gen` | Conformance: every binding against the pinned spec (sanitized and loaded by `gen`) and the pinned model; the proposals of what they offer that the contract does not take. |
| `provider/pkg/dispatch` → `provider/pkg/engine` → `provider/pkg/binding/{official,v2,classic}` → `provider/pkg/controller` | The plugin (gRPC server `pulumi-resource-unifi-native`): one lifecycle for every kind and function, from its surface data; the bindings know the wire formats, the controller client the TLS policy, `X-API-Key`, 429 retry and the one site resolver (private-binding.md §S2.2). |
| `pulumi package gen-sdk` | Emits language SDKs (Python first; TS/Go/.NET available) from `schema.json`. |

**Why Go:** Pulumi provider plugins are gRPC servers distributed as binaries. Go compiles to a
standalone binary with no runtime dependency and has the most mature codegen tooling. There is no
per-kind Go: the engine runs every kind from the surface the contract compiles.

**Why not alternatives:**
- *In-repo `pulumi.dynamic` provider* — ships provider code inside the consumer, Python-only, not
  a reusable plugin. Rejected: we want a real, standalone, multi-language-capable provider.
- *terraform-bridge* — needs an existing Terraform provider and re-introduces a TF dependency.
  Rejected: the whole point is to leave Terraform.
- *Hand-written `pulumi-go-provider` infer types* — viable, but you hand-write the Go structs per
  kind. The contract keeps the public API data, reviewed as data, and checked against the spec.
- *Generating the schema from the spec* (pulschema + pulumi-provider-framework) — how this
  provider began; replaced because a spec bump then moved the public API by itself. The contract
  took authority in contract-first.md step 2 and the engine every kind in steps 3-4; step 5 removed
  both tools.

## 3. Regenerable pipeline

```
contract/ + bindings/ (committed)
        │
        ├──▶ conformance against the pinned beezly spec (commit SHA + checksum)
        │    and the pinned model (installer SHA-256)        (a failure stops the build)
        │
        ├──▶ schema.json  (the one schema; a few descriptions still borrowed from the spec)
        └──▶ surface.json (the engine's kinds and functions, each with the backend that serves it)
                    │
                    ▼
  plugin pulumi-resource-unifi-native (embeds both; dispatch → the one engine)
                    │
                    ▼
  pulumi package gen-sdk --language python  ──────▶  sdk/python  (pulumi_unifi_native)
```

The pipeline is **deterministic**: same contract + same pinned spec + same pinned model →
identical `schema.json`, `surface.json` and SDK. There is **one build**
([design/public-surface.md](design/public-surface.md), built): the plugin `//go:embed`s the two
generated files, both gitignored (they carry model-derived names); the reviewable record is the
contract. Tokens are backend-free domain tokens (`unifi-native:dns:ARecord`, `unifi-native:wifi:ApGroup`, ...);
which backend serves a kind is routing data in `surface.json` only. A spec bump changes no public
name by itself: `make conform` checks every binding against the pinned inputs, `make propose` lists
what they offer, and the scheduled CI spec-bump report does the same against the newest capture.

## 4. Resource grouping (in the bindings)

OpenAPI is **operation-centric** (a flat list of path+method operations); Pulumi is
**resource-centric** (one resource = a CRUD lifecycle around one entity). Each resource's binding
names its collection and item paths and its verbs; a discriminated body (`oneOf` + `discriminator`)
is **one resource per variant**, its binding pinning the variant (`variant: {field, value}`); a
function's binding names its path. Conformance fails a binding whose path, verb, field, type,
required field, enum value or variant the pinned spec does not serve.

The editorial surface beyond the contract is narrow:

- **`provider/pkg/gen/excluded.yaml`** lists the endpoints that are not clean CRUD — RPC-style
  `*/actions`, `*/ordering` mutations, read-only sub-resource lookups — which `make propose` never
  proposes.
- **`SanitizeSpecBytes`** (legalizing component keys, normalizing type-less/`null` schemas the
  low-quality capture ships) makes the spec load.

**Token shape:** `unifi-native:<module>:<Name>` over 12 domain modules (public-surface.md §2). The tokens
of the stage generator before the contract (`unifi:sites/v1:DnsARecord`, ...) are aliases, so
state migrates in place.

## 5. Self-scoping to the official API's write coverage

As of mid-2026 the official API key is **partially writable** — Ubiquiti is rolling write endpoints
out through 2026. The pinned 10.4.57 spec's writable endpoints give **19 official resources**
(one per variant), alongside **54 functions**; with the official ACL rule ordering, six model
kinds and the take-over-only `device:Device` (read through the official device API, written
through the Network app's; docs/design/device-take-over.md), the one schema holds **27 resources
and 61 functions**. Reads cover effectively all
entities.

The contract takes what the pinned spec serves: an entity with create/update/delete is a managed
**resource**, a GET-only one a **function**. A write Ubiquiti ships shows up in `make propose` (and
the spec-bump report) as a new verb on a bound path; taking it is a contract and binding edit,
which `make contract-delta` classifies — no per-resource Go.

## 6. Provider configuration & auth

Provider config (one connection model for every kind; public-surface.md §4):

| Key | Env | Notes |
|---|---|---|
| `apiKey` | `UNIFI_APIKEY` | **secret**; sent as the bare `X-API-Key` request header value; required for every resource and function |
| `apiHost` | `UNIFI_API_HOST` | controller host (and optional `:port`), e.g. `192.168.1.1` or `unifi.example.com:443`; a scheme or a path is refused at Configure |
| `siteId` | `UNIFI_SITEID` | a site name or id, defaults to `default`; resolved once by the one site resolver, and every resource and site-scoped function takes the same optional `siteId` |
| `allowInsecure` | `UNIFI_ALLOW_INSECURE` | bool; skip TLS verification for self-signed controller certs. Defaults to off |

The controller client (`provider/pkg/controller`) is the one client: every request goes to
`https://<apiHost>/proxy/network` (the official API under `/integration`), carries the bare key in
`X-API-Key`, and retries an HTTP 429 (honouring `Retry-After`).

> **`allowInsecure` (TLS verification).** Off by default: the provider trusts the controller CA
> through the OS trust store. That store is platform-specific — on Linux Go's default transport
> honors `SSL_CERT_FILE`; on macOS it verifies against the Security.framework keychain and
> **ignores `SSL_CERT_FILE`** (it also rejects certs valid >398 days). Setting `allowInsecure=true`
> accepts self-signed controller certs; it changes only verification (the 429 retry holds).
>
> The Tier-1 mock tier dogfoods `allowInsecure=true` (so it runs identically on Linux and macOS); the
> CA-pinned secure path (OS trust with `allowInsecure=false`) is validated by the Tier-2 live test.

## 7. Distribution

- **Plugin binary:** built per OS/arch, attached to GitHub Releases. `schema.json` carries a
  `PluginDownloadURL` using the `github://` scheme
  (`github://api.github.com/mcurcio/pulumi-unifi`); Pulumi itself computes the release asset name
  (`pulumi-resource-unifi-native-vX.Y.Z-<os>-<arch>.tar.gz`) — there is no `${OS}/${ARCH}` template — so
  `pulumi up` auto-installs the plugin with no manual `pulumi plugin install`. This requires the
  release job to emit assets named exactly as Pulumi expects and the repo's releases to be public
  (Phase 5, F-M5.1).
- **Python SDK:** generated by `pulumi package gen-sdk` and published to PyPI (or installed from a
  pinned git ref). Consumers `pip install pulumi-unifi-native` and `import pulumi_unifi_native`.

## 8. Open questions / risks

- **Write coverage is a schedule risk, not a tooling one.** The writable resource set grows as
  Ubiquiti ships endpoints through 2026, each taken by a contract edit.
- **Polymorphic schemas.** A discriminated request body is one resource per variant (WiFi
  broadcast → `StandardBroadcast` / `IotOptimizedBroadcast`; matching list → `Ipv4MatchingList` /
  `Ipv6MatchingList` / `PortMatchingList`; network → `GatewayNetwork` / `SwitchNetwork` /
  `UnmanagedNetwork`; DNS records → `ARecord` / `AaaaRecord` / ...). Every other use of a variant
  family (a nested property, a list item, a read result) is a Pulumi union of its variant types,
  declared in the contract (contract-first.md §5.2).
- **The official PUT replaces the object.** An update reads the object and sends the inputs, each
  unmanaged one at its live value (`engine.Kind.Replace`; contract-first.md §15).
- **License/provenance** of the fetched spec — pinned commit SHA + checksum recorded in
  `openapi/SOURCE`; the spec is fetched at build, not committed.
