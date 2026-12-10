# Compatibility

The provider is generated from a **pinned** UniFi Network Integration API spec.
The table below maps the provider version to the UniFi controller version it was
generated against and the SDKs available.

**Supported UniFi Network version: 10.4.57.** Every resource's reference entry
ends with the same "Supported on UniFi Network 10.4.57." sentence. On a console
that runs another Network version, the resources that depend on the exact version
fail with a message naming both versions and those resources, and every other
resource and function works and shows a warning naming both versions.

| Provider version | UniFi Network | UniFi OS | SDKs available |
| --- | --- | --- | --- |
| unreleased (pre-release) | 10.4.57 | 5.1.15 | Python (from source); Go planned |

Notes:

- **Pinned spec.** The provider is currently pinned to UniFi Network `10.4.57`
  (`openapi/pin.env`). This is the version whose OpenAPI spec drives codegen; the
  UniFi OS `5.1.15` pairing is the console version of the pinned installer
  (`uos/pin.env`), whose own image the live tiers boot.
- **Pre-release.** No tagged release, plugin asset, or PyPI package exists yet.
  The `latest` alias on this documentation site will track the newest stable
  release once one is cut.
- **Write coverage grows with the spec.** The set of writable resources is
  exactly what the pinned controller version exposes. Bumping the pinned spec to
  a newer controller version auto-promotes read-only data sources to full
  resources as Ubiquiti ships more write endpoints — no per-resource hand-coding.
- **SDKs.** The Python SDK (`pulumi_unifi_native`) is generated today. A Go SDK
  (import base `github.com/mcurcio/pulumi-unifi/sdk/go/...`) is planned.

Forward and backward compatibility against other controller versions is **not
tested**. Reads target the documented, versioned Integration API and are
expected to be broadly compatible, but resource inputs/outputs track the pinned
spec.
