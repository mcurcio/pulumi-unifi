# Examples

Short, self-contained examples (Python). See [Getting Started](getting-started.md)
for full setup, and the [Reference](reference.md) for every resource and data
source.

## Read a data source

Data sources are Pulumi functions (GET-only entities). This reads the list of
countries known to the controller:

```python
import pulumi
import pulumi_unifi as unifi

result = unifi.list_countries()

pulumi.export("country_count", result.count)
pulumi.export("countries", result.data)
```

## Create a managed resource

A managed resource has a full create/read/update/delete lifecycle. This creates
an A record:

```python
import pulumi
import pulumi_unifi as unifi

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

You can feed a data-source output into a resource. For example, read an existing
record and export it alongside a newly created one:

```python
import pulumi
import pulumi_unifi as unifi

new_record = unifi.dns.ARecord(
    "api",
    domain="api.example.lan",
    ipv4_address="192.168.1.21",
    enabled=True,
    ttl_seconds=300,
)

pulumi.export("new_domain", new_record.domain)
```

## Order ACL rules

The order of a site's ACL rules (first match wins) is its own resource, one per
site; the rules it lists lead the order:

```python
import pulumi_unifi as unifi

block = unifi.acl.Ipv4Rule("block", name="block-iot", enabled=True,
                           action=unifi.AclRuleAction.BLOCK)
allow = unifi.acl.Ipv4Rule("allow", name="allow-dns", enabled=True,
                           action=unifi.AclRuleAction.ALLOW)
unifi.acl.RuleOrdering("order", ordered_acl_rule_ids=[allow.id, block.id])
```

Every resource lives in a domain module (`network`, `wifi`, `firewall`, `acl`,
`dns`, `qos`, `dpi`, `vpn`, `client`, `device`, `system`; controller-wide reads
are at the package root). See the [Reference](reference.md).
