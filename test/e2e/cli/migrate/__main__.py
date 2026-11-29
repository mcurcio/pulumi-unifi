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
bandwidth profile, formerly UserGroup), an ACL rule the order lists, and a
broadcast (a throwaway SSID) that sets the per-band settings, whose property
names were digits ("24", "5", "6") before they were renamed (band2Point4GHz,
band5GHz, band6GHz, now band2Point4Ghz, band5Ghz, band6Ghz under the units
rule, which also renamed the broadcast's ...GHz properties to ...Ghz): the
state keeps the former names until a refresh.

The properties the API naming review renamed are declared here too, so the
stack proves each moves in place: the order's orderedAclRuleIds
(orderedRuleIds), an AP group's deviceMacs (deviceMacAddresses), an app
block's appIds, clientMacs and schedule.timeAllDay (applicationIds,
clientMacAddresses, schedule.allDay) and the NTP settings' settingPreference
(mode, at auto: the controller's default, so nothing changes on the site).
"""

import inspect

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
    # The model kinds whose properties the naming review renamed. Nested
    # values are plain dicts with schema keys (every SDK takes them).
    apg = net.ApGroup("apg", name=f"{prefix}-mig-apg", device_macs=[])
    fab = net.FirewallAppBlock("fab", name=f"{prefix}-mig-fab", app_ids=[5], client_macs=["02:00:5e:00:00:21"],
                               schedule={"mode": "EVERY_DAY", "timeAllDay": True})
    ntp = net.SettingNtp("ntp", setting_preference="auto")
else:
    acl, dns, q = unifi.acl, unifi.dns, unifi.qos
    rule = acl.Ipv4Rule("rule", name=f"{prefix}-mig", enabled=True, action=unifi.FilterAction.BLOCK)
    order = acl.RuleOrdering("order", ordered_rule_ids=[rule.id])
    rec = dns.ARecord("rec", domain=f"{prefix}-mig.example.invalid", ipv4_address="192.0.2.10",
                      ttl_seconds=300, enabled=True)
    qos = q.Rule(
        "qos", name=f"{prefix}-mig-qos", objective="LIMIT",
        schedule=q.RuleScheduleArgs(mode="ALWAYS"),
        source=q.RuleSourceArgs(matching_target="ANY"),
        destination=q.RuleDestinationArgs(matching_target="ANY"),
        download_limit_kbps=1000)
    profile = q.BandwidthProfile("profile", name=f"{prefix}-mig-bw", download_limit_kbps=500)
    apg = unifi.wifi.ApGroup("apg", name=f"{prefix}-mig-apg", device_mac_addresses=[])
    fab = unifi.firewall.AppBlock("fab", name=f"{prefix}-mig-fab", application_ids=[5],
                                  client_mac_addresses=["02:00:5e:00:00:21"],
                                  schedule={"mode": "EVERY_DAY", "allDay": True})
    ntp = unifi.system.NtpSettings("ntp", mode="auto")


def bands(args_cls, **ghz):
    """The per-band settings keyed as this SDK names them (schema names:
    plain dicts pass through every SDK), from 2.4=, 5=, 6= values."""
    former = "_5" in inspect.signature(args_cls.__init__).parameters
    names = {"24": "24", "5": "5", "6": "6"} if former else {"24": "band2Point4Ghz", "5": "band5Ghz", "6": "band6Ghz"}
    return {names[k.lstrip("g")]: v for k, v in ghz.items()}


broadcast = dict(
    enabled=True, hide_name=False, client_isolation_enabled=False,
    multicast_to_unicast_conversion_enabled=False, uapsd_enabled=False,
    channel2g_locked_to6=False, dtim_period2g_locked_to3=False,
    advertise_device_name=False, arp_proxy_enabled=False, bss_transition_enabled=False,
    network={"type": "NATIVE"},
    security_configuration={"type": "WPA2_PERSONAL", "passphrase": "migration-only-passphrase",
                            "fastRoamingEnabled": False},
)
if legacy:
    rates = bands(unifi.sites.v1.IntegrationWifiBasicDataRateConfigurationDtoArgs, g24=1000, g5=6000)
    dtim = bands(unifi.sites.v1.IntegrationWifiDtimPeriodConfigurationDtoArgs, g24=1, g5=3, g6=3)
    ssid = unifi.sites.v1.WifiBroadcastStandard(
        "ssid", name=f"{prefix}-mig-ssid", basic_data_rate_kbps_by_frequency_g_hz=rates,
        dtim_period_by_frequency_g_hz_override=dtim, broadcasting_frequencies_g_hz=[2.4, 5], **broadcast)
else:
    rates = bands(unifi.wifi.BasicDataRateConfigurationArgs, g24=1000, g5=6000)
    dtim = bands(unifi.wifi.DtimPeriodConfigurationArgs, g24=1, g5=3, g6=3)
    ssid = unifi.wifi.StandardBroadcast(
        "ssid", name=f"{prefix}-mig-ssid", basic_data_rate_kbps_by_frequency_ghz=rates,
        dtim_period_by_frequency_ghz_override=dtim, broadcasting_frequencies_ghz=[2.4, 5], **broadcast)

pulumi.export("ids", {"rule": rule.id, "order": order.id, "rec": rec.id, "qos": qos.id, "profile": profile.id,
                      "ssid": ssid.id, "apg": apg.id, "fab": fab.id, "ntp": ntp.id})
