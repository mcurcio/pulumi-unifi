"""The migration proof program (docs/design/public-surface.md §3.3, §8 step 7).

One program, two SDKs: run first with the SDK built before the one public
surface (versioned modules, `unifi:sites/v1:*` and `unifi:network:*` tokens,
`official:`/`private:` ids), then, over the same stack, with the one SDK
(domain modules). The resources and their inputs are the same; only the
classes differ, so the second `pulumi up` must find nothing to change: the
aliases move every resource to its new token in place.

  prefix  unique name prefix for this run (every object carries it)

Covered: a framework kind (the A record), the ACL rule order (engine,
site-keyed), a v2 model kind (the QoS rule), a classic model kind (the
bandwidth profile, formerly UserGroup), and an ACL rule the order lists.
"""

import pulumi
import pulumi_unifi as unifi

cfg = pulumi.Config()
prefix = cfg.require("prefix")
legacy = hasattr(unifi, "sites")  # the SDK built before the one public surface

if legacy:
    v1, net = unifi.sites.v1, unifi.network
    rule = v1.AclRuleIpv4("rule", name=f"{prefix}-mig", enabled=True, action=v1.ACLRuleAction.BLOCK)
    order = v1.AclRuleOrdering("order", ordered_acl_rule_ids=[rule.id])
    rec = v1.DnsARecord("rec", domain=f"{prefix}-mig.example.invalid", ipv4_address="192.0.2.10",
                        ttl_seconds=300, enabled=True)
    qos = net.QosRule(
        "qos", name=f"{prefix}-mig-qos", objective="LIMIT",
        schedule=net.QosRuleScheduleArgs(mode="ALWAYS"),
        source=net.QosRuleSourceArgs(matching_target="ANY"),
        destination=net.QosRuleDestinationArgs(matching_target="ANY"),
        download_limit_kbps=1000)
    profile = net.UserGroup("profile", name=f"{prefix}-mig-bw", qos_rate_max_down=500)
else:
    acl, dns, q = unifi.acl, unifi.dns, unifi.qos
    rule = acl.Ipv4Rule("rule", name=f"{prefix}-mig", enabled=True, action=unifi.AclRuleAction.BLOCK)
    order = acl.RuleOrdering("order", ordered_acl_rule_ids=[rule.id])
    rec = dns.ARecord("rec", domain=f"{prefix}-mig.example.invalid", ipv4_address="192.0.2.10",
                      ttl_seconds=300, enabled=True)
    qos = q.Rule(
        "qos", name=f"{prefix}-mig-qos", objective="LIMIT",
        schedule=q.RuleScheduleArgs(mode="ALWAYS"),
        source=q.RuleSourceArgs(matching_target="ANY"),
        destination=q.RuleDestinationArgs(matching_target="ANY"),
        download_limit_kbps=1000)
    profile = q.BandwidthProfile("profile", name=f"{prefix}-mig-bw", download_limit_kbps=500)

pulumi.export("ids", {"rule": rule.id, "order": order.id, "rec": rec.id, "qos": qos.id, "profile": profile.id})
