# Tier-2 e2e — a real UniFi OS Server, set up headlessly on every run

End-to-end verification against a **real, running UniFi OS controller** serving the
official Integration API. This is the only tier that proves real **X-API-Key
auth**, real decode of live data, and a **true create→read→update→delete
round-trip** with persisted state — things the stateless Prism mock (Tier-1)
structurally cannot.

| | Tier-1 (`make test-mock`) | Tier-2 (`make test-e2e`) |
|---|---|---|
| What it is | Prism mock of `openapi_generated.yml` behind a Caddy TLS front | a real UniFi OS Server, booted fresh from the pinned installer's own image |
| Proves | the API **shape** (paths, schemas, CRUD dispatch) — unauthenticated | real **auth**, real JSON decode, real persisted **CRUD round-trip** |
| Privilege | none — portable, runs anywhere (incl. CI) | systemd + caps + cgroup — **offline / local only** |

Every run starts from a blank controller: [`test/live/uosboot`](../live/uosboot)
completes the UniFi OS first-run setup with a throwaway local owner (password
generated in that process, never printed) and mints an `X-API-Key` over HTTP, in
about 25 s (docs/research/private-api-model-source.md "Headless bootstrap
probe"). No snapshot, no manual step, no third-party image (an earlier committed volume
snapshot of a community repackage, baked by hand, is gone).

## Why the heavy image (the crux — get this right)

The official UniFi **Integration API** (`/proxy/network/integration/v1/...`,
`X-API-KEY` header auth) is **architecturally coupled to UniFi OS**. It **cannot**
be served by the standalone `unifi-network-application`. This was proven
empirically on Network 10.4.57:

- On a real UniFi OS controller, the Network app serves the Integration API on a
  **dedicated internal port `:8081`**, and authorization is **delegated to
  `unifi-core`** (a Node service backed by Postgres). unifi-core validates the
  `X-API-KEY` against Postgres, then an nginx `auth_request` injects **trusted
  headers** (`X-UserAccessMask`, `X-UserPermissionMask`, `X-ApiKeyId`) and proxies
  to the Network app, which trusts those headers.
- The **standalone Network app does NOT open `:8081`** and returns a hard
  **`403 api.forbidden`** on `/integration` for **every** request — including with
  the exact captured trusted headers. This is **mode-refusal**, NOT "the surface is
  present, just needs a key."

  > **Correcting the record.** Earlier docs interpreted that `403` as "the
  > integration surface is routed and merely auth-gated — supply a key and it
  > works." **That is false.** The standalone app never serves the integration
  > endpoint at all; no key, header set, or proxy shim makes it. The lean
  > Network-app approach (and the `controller/` image, the Caddy prefix-rewrite,
  > the `mongodump`-transplant) cannot work and have been removed.

- Therefore the **only** image that can authenticate the Integration API is the
  **full UniFi OS Server** image — here Ubiquiti's own, extracted from the pinned
  installer (`uos/pin.env`: UniFi OS 5.1.15, Network 10.4.57) and docker-loaded as
  `uosserver:uos-<version>-<sha12>`, the same installer the private-API model comes
  from. It carries **both halves**: the Network app *and* unifi-core + Postgres +
  the nginx auth_request edge.

### Why offline, not CI

The full UniFi OS image runs **systemd as PID 1** with ~10 services, so it needs
`cgroup: host` + a capability set + a `/sys/fs/cgroup` mount (see
[docker-compose.yml](docker-compose.yml)). A CI runner *can* technically grant
those in a `run:` step, but this is deliberately treated as a **local / offline
tier**. Tier-1 (`make test`, `make test-mock`, the Prism mock) remains the
portable, zero-privilege gate, and it already validates the full API **shape**
unauthenticated.

## Prerequisites

- **Docker** (Compose v2) able to run **privileged / capability** containers —
  i.e. a normal local Docker daemon, **not** a constrained CI service container.
  The stack needs `cgroup: host`, a cap set, and a `/sys/fs/cgroup` mount.
- **The pinned UniFi OS Server installer** (875 MB, `uos/pin.env`): downloaded
  once into `~/.cache/pulumi-unifi/uos` (`UNIFI_UOS_CACHE`), or reuse a local copy
  with `UOS_INSTALLER=<path>`. The first run streams its `image.tar` straight
  into `docker load` (no copy is kept on disk); later runs reuse the tag
  (`E2E_RELOAD=1` loads it again). Once the image is loaded and the model
  extracted, `make uos-prune` deletes the cached installer (875 MB); it is
  downloaded again only for a reload or a pin bump.
- Go, Python 3, and the Pulumi CLI pinned in `provider/go.mod` (3.230.0,
  `PULUMI=<path>`) for the CLI and edge drivers.

## Repeatable run — one executable entrypoint

The whole pipeline is a single executable, **[`run.sh`](run.sh)**. `make test-e2e`
just builds the provider and calls it; you can also run it directly (it self-builds
the generated artifacts if they're missing):

```sh
make test-e2e                 # build the provider, then run the pipeline
# or, directly:
./test/e2e/run.sh             # the pipeline on its own
./test/e2e/run.sh --keep-up   # leave the controller up afterwards (debugging)
./test/e2e/run.sh -- -v       # forward extra args (after --) to `go test`
```

No manual steps. `run.sh`:

1. **Image**: `live_uos_image` (test/live/lib.sh) tags the pinned installer's
   own image (`pulumi-gen-unifi uos-image | docker load`, SHA-256 checked).
2. `docker compose up -d` — boots a **fresh** UniFi OS Server
   ([docker-compose.yml](docker-compose.yml)): no volume, no seed. The
   container runs Ubiquiti's own entrypoint with the variables it reads
   (`UOS_UUID`, a version-5 UUID, and the version and platform from the pin).
3. **Headless setup + key**: `live_bootstrap` builds and runs
   [`test/live/uosboot`](../live/uosboot): wait for `GET /api/system` JSON
   (refusing a controller that is already set up), `POST /api/setup` with a
   local owner (no UI account, no firmware update), `POST /api/auth/login`, then
   `POST /proxy/users/api/v2/user/<owner id>/keys`. The key comes back on
   uosboot's stdout into `UNIFI_APIKEY` in this process only.
4. **Readiness gate on AUTHENTICATED JSON.** It polls the Integration API **with**
   the key and waits for a body that is real JSON (during boot the edge serves
   **`200` with an HTML loading page** before the Network app is ready), then
   checks that the edge itself refuses a keyless request (an edge 401, not the
   Network app's): the post-setup nginx config is live.
5. Runs the chosen drivers (below) with `UNIFI_E2E_ADDR=127.0.0.1:11443`.
6. Tears the stack down via `trap … EXIT` (even if bring-up fails, unless
   `--keep-up`).

Measured in a sandbox without IPv6 (2026-11-28): edge up 3 s after the
workarounds, setup 22 s, login + mint under 1 s, authenticated JSON 6 s later.

The provider's generated server URL is
`https://<host>/proxy/network/integration/v1`, and the heavy edge serves the
Integration API at **exactly** that path on `:11443`. So pointing the provider at
`:11443` matches the real path verbatim — **no Caddy / prefix-rewrite is needed**
(unlike the Tier-1 mock).

### What the tests cover (`provider/pkg/provider/e2e_test.go`, `//go:build e2e`)

- **TestE2ELiveRead** — invokes the `getCountry` data source and asserts a
  non-empty decoded result. `getCountry` has no path params, so it isolates the
  fundamentals: the minted key authorizes, the URL composes, TLS connects, JSON
  decodes.
- **TestE2ECRUDRoundTrip** — a `DnsARecord` (a flat discriminated variant, no
  foreign keys, so it provisions on a bare site):
  Create → Read → Diff (DIFF_NONE, the no-op second-`up` invariant) → Update →
  Read → Delete → Read (gone). Two live-API specifics it handles:
  - it supplies the `type` discriminator (`A_RECORD`) **and** `ttlSeconds` — the
    real controller rejects the create without them (`400 "ttlSeconds must not be
    null"`);
  - it **discovers the real site UUID at runtime** via the `listSiteOverviews` data
    source, because the live API rejects the `"default"` siteId alias on
    siteId-scoped paths (`"'default' is not a valid 'siteId' value"`) — it requires
    the UUID.

The tests are env-gated: without `UNIFI_E2E_ADDR` they **skip**, so a bare
`go test -tags e2e ./...` (the compile check) needs no controller.

### The Pulumi CLI driver (`test/e2e/cli`, `//go:build e2e_cli`)

After the gRPC tests, `run.sh` regenerates and installs the one Python SDK into
`build/e2e/venv` and drives the **pinned Pulumi CLI** (3.230.0; pass
`PULUMI=<path>`) over `cli/program` against the same controller, checking every
step with raw HTTP against the official API (docs/design/private-binding.md
§S2.11):

1. **create** an `acl.Ipv4Rule` and an `acl.MacRule` (its `networkIdFilter` is the
   `Default` network's UUID, listed at run time) and an `acl.RuleOrdering` of `[r2, r1]`;
2. **no-op**: refresh, `preview --expect-no-changes`, `up --expect-no-changes`;
3. **update** in place: r1 changes its action and drops `protocolFilter` (the
   official PUT replaces the whole rule, so the filter is gone), r2 is renamed,
   the order becomes `[r1, r2]`; then no drift (the ordering PUT renumbers
   `index`, which is output only);
4. **unmanaged rules kept**: a rule created with the official API and one created
   with the private v2 API land in the tail; a reorder sends them too;
5. **drift**: an out-of-band move of an unmanaged rule ahead of the managed block
   shows as one update of the ordering, and `up --refresh` restores it;
6. **import** the ordering by site name (`default`): stored id `<site UUID>` (no prefix);
7. **destroy**: both rules gone; the ordering is released (the remaining order is
   left as is);
8. **alias migration**: a stack whose state holds the oldest former token
   `TrafficMatchIpv4` (built, exported, rewritten, imported) previews with no
   changes under `acl:Ipv4Rule`, and `up` moves the state to the new token with no
   create, delete or replace; the rule keeps its id;
9. **migration proof** (docs/design/public-surface.md §8 step 7): the provider of
   `E2E_MIGRATE_FROM` (default in `make test-live`: the last commit before the one
   public surface, built in a throwaway worktree; or `E2E_OLD_BIN` + `E2E_OLD_SDK`)
   creates a stack of `cli/migrate` (a DNS record, an ACL rule and its ordering, a
   QoS rule and a bandwidth profile) with the old tokens and `official:`/`private:`
   ids; the one provider then previews every step as `same`, runs `up
   --expect-no-changes`, `refresh` rewrites the ids to their canonical form, a
   preview finds nothing, a QoS rule imports from a legacy id, an id and its name,
   and `destroy` removes it all. `make test-live` requires the step
   (`E2E_REQUIRE_MIGRATION=1`).

The key minted at boot is in the environment (`UNIFI_APIKEY`) only: never on a
command line, in Pulumi config or in the transcript.

### The engine-kind driver through the edge (`make test-e2e-edge`)

`E2E_DRIVERS` picks the drivers `run.sh` runs on one boot: `grpc cli` (the
default, `make test-e2e`), `edge` (`make test-e2e-edge`), `grpc cli edge`
(`make test-live`) or `regression` (`make test-regression`, the
[regression suite](../regression/README.md)), all on the one plugin and SDK.
The Go drivers share the live harness in `test/live/harness`. The `edge` driver runs the
[`test/e2e-private`](../e2e-private/README.md) driver
against this freshly set up controller
(docs/design/private-binding.md §S2.10): the model kinds (`qos.Rule`,
`wifi.ApGroup`, `client.MemberGroup`, `firewall.AppBlock`) through
`https://127.0.0.1:11443/proxy/network` with the minted key, the stack config
holding only `unifi:apiHost`, `unifi:allowInsecure=true` and `unifi:siteId=default`.
A first step checks that the edge refuses the private API without the key (401),
so the rest proves key-authenticated private reads and writes. Then the classic
kinds (§S2.8): `UserGroup` (create, no-op, update, drift, duplicate name
refused, import by name, drop-reset, destroy) and the `SettingNtp` singleton
(adopt, update, drift, import by `ntp`, drop-reset, destroy releases it); the
run captures the controller's ntp document first and puts it back, checked by re-read.
The key reaches the driver and the provider as `UNIFI_APIKEY` in the environment
only.

### Sandbox workarounds (`test/live/`)

The boot recipe is the shared harness [`test/live/lib.sh`](../live/lib.sh). On a
kernel without IPv6 (`E2E_SANDBOX=auto`, the default; `1`/`0` force it) it:
runs the container privileged (a sandbox may lack `CAP_SYS_RESOURCE`) with
`host.docker.internal` pointing at the container; starts our own
[discovery stub](../live/discovery-stub.js) with the image's node (unifi-core asks
a host-side agent for the LAN interfaces and otherwise never writes its nginx
site configs); and runs an nginx keeper that strips the `listen [::]` lines
unifi-core writes and reloads nginx whenever a site config changes (never
restarting it: the unit's pre-start wipes those configs), first removing a stale
`uos-internal.sock` that nothing listens on. That socket otherwise makes every
reload after setup fail while `nginx -s reload` still exits 0, so the pre-setup
config stays live and the edge passes every key, valid or not, to the Network
app unauthenticated (the "edge enforces" check above catches it). Whether a
normal host with IPv6 and the installer's own agents needs any of this is NOT
RUN; the cap list in the compose file is likewise untested there.

## TLS

UniFi OS serves its **own self-signed cert** on the edge. The tests trust it via
the provider's `allowInsecure=true` flag (the same approach as Tier-1) to keep the
focus on the live CRUD round-trip. No Caddy, no generated certs.
