# Examples

Short, self-contained examples (Python). See [Getting Started](getting-started.md)
for full setup, and the [Reference](reference.md) for every resource and data
source.

## Read a data source

Data sources are Pulumi functions (GET-only entities). This reads the list of
countries known to the controller. A list function returns its `items`: every
item, however many pages the controller answers them in.

```python
import pulumi
import pulumi_unifi_native as unifi

result = unifi.list_countries()

pulumi.export("country_count", len(result.items))
pulumi.export("countries", result.items)
```

## Create a managed resource

A managed resource has a full create/read/update/delete lifecycle. This creates
an A record:

```python
import pulumi
import pulumi_unifi_native as unifi

record = unifi.dns.ARecord(
    "web",
    domain="web.example.lan",
    ipv4_address="192.168.1.20",
    enabled=True,
    ttl_seconds=600,
)

pulumi.export("record_domain", record.domain)
```

## Combine them

A data source can feed a resource, and a resource's id can feed a data source.
This creates a record, reads it back by its id, and lists every DNS record of
the site; each listed item is typed as its own kind (`ARecordSummary`,
`AaaaRecordSummary`, `CnameRecordSummary`, ...):

```python
import pulumi
import pulumi_unifi_native as unifi

api = unifi.dns.ARecord(
    "api",
    domain="api.example.lan",
    ipv4_address="192.168.1.21",
    enabled=True,
    ttl_seconds=300,
)

same = unifi.dns.get_a_record_output(id=api.id)
records = unifi.dns.list_records()

pulumi.export("read_back", same.ipv4_address)
pulumi.export("record_count", len(records.items))
```

## Order ACL rules

The order of a site's ACL rules (first match wins) is its own resource, one per
site; the rules it lists lead the order:

```python
import pulumi_unifi_native as unifi

block = unifi.acl.Ipv4Rule("block", name="block-iot", enabled=True,
                           action=unifi.FilterAction.BLOCK)
allow = unifi.acl.Ipv4Rule("allow", name="allow-dns", enabled=True,
                           action=unifi.FilterAction.ALLOW)
unifi.acl.RuleOrdering("order", ordered_rule_ids=[allow.id, block.id])
```

Every resource lives in a domain module (`network`, `wifi`, `firewall`, `acl`,
`dns`, `qos`, `dpi`, `vpn`, `client`, `device`, `system`; controller-wide reads
are at the package root). See the [Reference](reference.md).
