# Engine-kind e2e driver (`make test-e2e-edge`)

The live test of the kinds the plugin's engine serves from the model (`docs/design/private-binding.md`
§11, §S2.8, §S2.10; `docs/design/public-surface.md` §9.4). It proves, against a real UniFi OS
Server, that the **one** provider and Python SDK round-trip `qos.Rule`, `wifi.ApGroup`,
`client.MemberGroup` and `firewall.AppBlock`, then `qos.BandwidthProfile` and the
`system.NtpSettings` singleton, under the frame's rules 1-3 and G-Q1.

**Offline/local tier, not stock CI.** The controller image runs systemd and needs `--privileged`
plus the host cgroup mount, and the pinned installer is 875 MB. Tier 1 (`make test`, `make
test-mock`) stays the portable gate.

## Run it

```sh
PULUMI=/path/to/pulumi-3.278.0/pulumi \
UOS_INSTALLER=/path/to/a/local/copy/of/the/pinned/installer \
make test-e2e-edge        # make test-e2e-private is its former name
```

`test/e2e/run.sh` (with `E2E_DRIVERS=edge`) boots a fresh controller from the pinned installer's
own image, sets it up and mints a key headlessly (`test/live/uosboot`), regenerates the one SDK and
runs `e2e_test.go` with `E2E_API_HOST=127.0.0.1:11443` and that throwaway key in `UNIFI_APIKEY` (in
the environment only, never on a command line or in stack config). The stacks set `unifi-native:apiHost`,
`unifi-native:allowInsecure=true` and `unifi-native:siteId=default`, the one connection model of every kind; the
provider and the raw checks reach the Network application at `https://<apiHost>/proxy/network`
with the key. `test/e2e-private/run.sh` is kept for one release as a wrapper of that. The keyless
pre-wizard mode (and its forwarder) is gone (`docs/design/public-surface.md` §4).

Step 0 checks that the edge answers 401 without the key. Steps 1-6 are below; steps 7-14 run the
classic kinds on their own stacks.

## What the driver asserts

Every object is named `e2e-<unix time>-…`; every check is a raw HTTP read of the controller.

| Step | Assertion |
|---|---|
| 1 create | `up` creates all 4; each stored id is the object's id (no prefix); the raw object holds the declared values |
| 2 read, no-op | `refresh`, then `preview --expect-no-changes`, then a second `up --expect-no-changes` (rule 1) |
| 3 update | Raw PUTs change **unmanaged** fields (`qos:Rule` `enabled`, `download_burst`; `firewall:AppBlock` `client_macs`). Step 2 of the program changes managed fields on all 4 kinds and drops QosRule `destination.port_matching_type` and `destination.port`. After `up`: no replace, the managed values changed, the dropped fields are back at their defaults (`ANY`, cleared) and the unmanaged ones kept (rule 2, G-Q1); `preview --refresh` is clean |
| 4 drift | A raw PUT of a managed field (QosRule `download_limit_kbps`): `preview --refresh --json` shows exactly one update, of that resource, on that one property; `up --refresh` restores it and keeps the unmanaged fields |
| 5 import | A fresh stack: importing a missing natural key fails with the zero-match error; `pulumi import` adopts `wifi:ApGroup` (bare key), `client:MemberGroup` (`name=…`) and `firewall:AppBlock` by natural key; the stored ids equal the originals; `preview --expect-no-changes` with a program that declares more than the import adopted (rule 3) |
| 6 destroy | `destroy`; the raw lists hold none of the run's objects |

A failed step stops the run; cleanup then destroys the stack and sweeps any object with the run's
prefix.

| Step | `qos:BandwidthProfile` | `system:NtpSettings` (one per site) |
|---|---|---|
| 7 create | created; raw GET shows the declared limit | **adopted**: the id is the existing document's, no second document |
| 8 read no-op | refresh, `preview --expect-no-changes`, `up --expect-no-changes` | same |
| 9 update | managed field changed, an unmanaged one set raw is kept, same id | same |
| 10 drift | a raw change of a managed field shows as one update on it; `up --refresh` restores it | same |
| 11 duplicate | a second stack declaring the same name fails "already exists (id …)"; still one group | — |
| 12 import | `pulumi import` by name, same id, no changes | `pulumi import … ntp`, same id, no changes |
| 13 drop | dropped limit resets to -1 | dropped fields reset (`auto`; the controller puts its own servers back in `auto`) |
| 14 destroy | deleted | **released**: values left as they were; then the run puts the original document back and checks it by re-read |


`acl:Ipv6Rule` has no live rows: it is not served on this pin (§S2.7).

## Files

| Path | Role |
|---|---|
| `run.sh` | Wrapper of `test/e2e/run.sh` with `E2E_DRIVERS=edge` (one release) |
| `e2e_test.go` | Go driver (`//go:build e2e_private`); standard library only |
| `program/` | The Python program; inputs from stack config (`prefix`, `step`, `mode`) |
| `go.mod` | Own module, so the provider build and `make test` never see this tier |

Nothing here contains Ubiquiti files or extracted text; the installer, image and model live in the
cache and `build/` (both outside git).
