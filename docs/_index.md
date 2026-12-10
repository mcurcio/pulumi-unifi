---
title: UniFi
meta_desc: Provides an overview of the UniFi provider for Pulumi, which manages UniFi Network networks, Wi-Fi, firewall, ACLs, DNS and more.
layout: package
---

The UniFi provider for Pulumi manages [UniFi Network](https://ui.com/) through a UniFi console's API
key: networks, Wi-Fi broadcasts, firewall policies and matching lists, switch ACL rules and their
order, DNS records, QoS rules and more.

It is one API over twelve domain modules: the package root (`index`, controller-wide reads such as
sites and countries), `network`, `wifi`, `firewall`, `acl`, `dns`, `qos`, `dpi`, `vpn`, `client`,
`device` and `system`. Every token is `unifi-native:<module>:<Name>`, for example `unifi-native:dns:ARecord` or
`unifi-native:acl:RuleOrdering`. A resource has a getter keyed by its id (`get<Resource>`), and a list is
`list<Plural>`.

The SDK is available for Python.

## Example

```python
import pulumi
import pulumi_unifi_native as unifi

# A managed DNS A record on the provider's site.
web = unifi.dns.ARecord(
    "web",
    domain="web.example.lan",
    ipv4_address="192.168.1.20",
    enabled=True,
    ttl_seconds=600,
)

# Read it back by its id, and list every DNS record of the site.
same = unifi.dns.get_a_record_output(id=web.id)
records = unifi.dns.list_records()

pulumi.export("address", same.ipv4_address)
pulumi.export("record_count", len(records.items))
```

## Installation

The Python SDK is published on PyPI as `pulumi-unifi-native`:

```bash
pip install pulumi-unifi-native
```

The provider plugin is downloaded from the provider's GitHub releases on the first `pulumi up` (or
`pulumi install`): the SDK names its plugin version, and the schema's `pluginDownloadURL` is
`github://api.github.com/mcurcio/pulumi-unifi`. To install the plugin ahead of time:

```bash
pulumi plugin install resource unifi-native <version> --server github://api.github.com/mcurcio/pulumi-unifi
```

## Configuration

The provider reads four configuration keys, each with an environment variable fallback:

| Key | Environment variable | Description |
| --- | --- | --- |
| `unifi-native:apiKey` | `UNIFI_APIKEY` | API key for the UniFi console (Network, Settings, Integrations). Secret; required for every resource and function. |
| `unifi-native:apiHost` | `UNIFI_API_HOST` | Host and optional port of the console, e.g. `192.168.1.1` or `unifi.example.com:443` (no scheme, no path). |
| `unifi-native:siteId` | `UNIFI_SITEID` | Site name or id; defaults to `default`. Every resource and site-scoped function also takes its own optional `siteId`. |
| `unifi-native:allowInsecure` | `UNIFI_ALLOW_INSECURE` | Skip TLS certificate verification, for a console with a self-signed certificate. Use only on a trusted network; defaults to `false`. |

```bash
pulumi config set unifi-native:apiHost 192.168.1.1
pulumi config set --secret unifi-native:apiKey <your-api-key>
```

Each release is built and tested for one UniFi Network version; see the provider's
[documentation](https://mcurcio.github.io/pulumi-unifi/) for the supported versions, authentication
and more examples.
