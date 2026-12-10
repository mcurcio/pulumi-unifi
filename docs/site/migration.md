# Migration

This page is for programs and stacks written against the provider before its
one public API: the changes since the pre-release `v0.0.1`, which the first
release built by the current release flow carries. Release notes for every
release after that are on the
[GitHub releases](https://github.com/mcurcio/pulumi-unifi/releases) page,
written from the commits by the release flow.

Existing state moves in place: every resource keeps its former tokens as
aliases, and legacy ids are still accepted (run `pulumi refresh` once to
normalize them). What a program has to change is under
[Breaking changes](#breaking-changes); the rest is what changed underneath.
A later release that breaks a program says what to change in its own section,
first below. The sections before 0.4 use the package's name of the time,
`unifi`.

## 0.4: the package is `unifi-native`

The Pulumi package is renamed `unifi` → **`unifi-native`**, the pattern of
`aws` and `aws-native`. Pulumi refuses a program that uses two plugins with
one package name ("package unifi is provided by more than one plugin",
[pulumi/pulumi#24167](https://github.com/pulumi/pulumi/issues/24167)), so under
its old name this provider could not share a stack with a bridged provider
named `unifi`. Resources, functions, properties and ids are otherwise the same.

| | Before 0.4 | From 0.4 |
| --- | --- | --- |
| Python distribution | `pulumi-unifi` | `pulumi-unifi-native` |
| Python module | `pulumi_unifi` | `pulumi_unifi_native` |
| Tokens | `unifi:dns:ARecord` | `unifi-native:dns:ARecord` |
| Configuration keys | `unifi:apiHost` | `unifi-native:apiHost` |
| Plugin | `pulumi-resource-unifi` | `pulumi-resource-unifi-native` |

The repository (`mcurcio/pulumi-unifi`), the `pluginDownloadURL` and the
`UNIFI_*` environment variables keep their names. There is no package under
the old name from 0.4 on.

**The program.** Replace the dependency (uninstall `pulumi-unifi`) and the
import:

```diff
-import pulumi_unifi as unifi
+import pulumi_unifi_native as unifi
```

A `providers` map given to a component is keyed by the package name, so its key
changes too (the list form, `providers=[home]`, needs no change):

```diff
-Office("office", opts=pulumi.ResourceOptions(providers={"unifi": home}))
+Office("office", opts=pulumi.ResourceOptions(providers={"unifi-native": home}))
```

**The preview does not reveal a key left as `unifi`.** Pulumi ignores it, and
the component's resources use the default provider instead: an error if that
has no configuration, but with a configuration for another console they move to
that console, and the preview looks exactly like a correct one. In a stack that
uses only explicit providers, turn the default one off before the first
preview, and a missed key is an error:

```bash
pulumi config set --path 'pulumi:disable-default-providers[0]' unifi-native
```

**The configuration.** Set every `unifi:` key the stack has under
`unifi-native:`, before the first preview, and remove the old ones (environment variables need no
change):

```bash
pulumi config set unifi-native:apiHost 192.168.1.1
pulumi config set --secret unifi-native:apiKey <your-api-key>
pulumi config rm unifi:apiHost
pulumi config rm unifi:apiKey
```

**The state.** Nothing to edit: every resource carries its former token as an
alias, so the next `pulumi up` moves it in place, with the same id and no write
to the console. Preview first. With the default provider the preview shows
every resource unchanged; with an explicit `unifi.Provider` it also shows the
new provider resource created and the old one deleted, which are entries in the
state only. A create, replacement or delete of anything else means the program
or configuration differs from the one that made the state: stop there. (A
missed `providers` key, above, shows no such sign.) A
`pulumi refresh` before that first `up` still runs the plugin the state names
(0.3 or older), which Pulumi downloads if it is missing.

Checked from 0.3.0 with a DNS record and a bandwidth profile against a
simulated console, with a default and with an explicit provider, and from the
tokens older than 0.1; the `providers` map and list, and the missed key, with a
component holding the DNS record. Once moved, the stack previews with a bridged provider
named `unifi` beside this one.

## 0.3: an adopted device is a resource

`device:Device` is now a resource: it takes over a device the controller has
already adopted, found by its MAC address, and sets its name. Because the
resource takes the name, the result type of the getter `device:getDevice` is
renamed **`device:Device` → `device:DeviceResult`** (a getter's result is
`<X>Result` where a resource `<X>` exists, as for every other getter). Its
properties are unchanged, and so is a program that only calls `get_device`
and reads them; a program that names the type itself uses the new name. No
resource and no state changes.

## 0.2: a list returns its items

Every list function (`list<Plural>`) reads the whole collection, every page,
so the `count` and `totalCount` its result carried only repeated the length of
its list, and five of them (`dpi:listApplicationCategories`,
`dpi:listApplications`, `firewall:listMatchingLists`, `firewall:listPolicies`,
`index:listCountries`) also carried an `offset` and `limit` that described no
page. From 0.2 every list result has
exactly one property, **`items`** (formerly `data`): the list of every item,
typed as before (`<X>Summary`, a variant union, or the getter's type). This is
the case for all 21 lists of 0.1: `acl:listRules`, `client:listClients`,
`device:listDevices`, `device:listLags`, `device:listMcLagDomains`,
`device:listPendingDevices`, `device:listSwitchStacks`, `device:listTags`,
`dns:listRecords`, `dpi:listApplicationCategories`, `dpi:listApplications`,
`firewall:listMatchingLists`, `firewall:listPolicies`, `index:listCountries`,
`index:listSites`, `network:listNetworks`, `network:listWans`,
`system:listRadiusProfiles`, `vpn:listServers`, `vpn:listSiteToSiteTunnels`,
`wifi:listBroadcasts`. The result types keep their names (`dns:RecordPage`,
...). No resource and no state changes.

The change in a program:

```diff
 records = unifi.dns.list_records()
-pulumi.export("record_count", records.count)        # or records.total_count
-pulumi.export("domains", [r.domain for r in records.data])
+pulumi.export("record_count", len(records.items))
+pulumi.export("domains", [r.domain for r in records.items])
```

After (0.2), whole:

```python
import pulumi
import pulumi_unifi_native as unifi  # pulumi_unifi before 0.4

records = unifi.dns.list_records()
pulumi.export("record_count", len(records.items))
pulumi.export("domains", [r.domain for r in records.items])
```

Added in 0.2: `firewall:listZones` (every firewall zone, as `ZoneSummary`) and
`client:listVouchers` (every hotspot voucher, as `Voucher`; its `code` is a
secret), the two collections the API pages that no list read before.

## Breaking changes

- **One provider, one API** ([docs/design/public-surface.md](https://github.com/mcurcio/pulumi-unifi/blob/main/docs/design/public-surface.md)).
  There is one build: one schema, one plugin, one SDK, with every kind, whichever
  backend serves it. The `PRIVATE=0/1` switch, `schema.merged.json` and the
  opt-in private build are gone; the UniFi OS Server model is now a required
  codegen input next to the spec (`make fetch`; the first build downloads the
  pinned installer once unless `UOS_INSTALLER=` or `UOS_MODEL=` is given).
- **Tokens and modules.** Every resource moved to a domain module,
  `unifi:<module>:<Name>`, over `index`, `network`, `wifi`, `firewall`, `acl`,
  `dns`, `qos`, `dpi`, `vpn`, `client`, `device`, `system` (the table is in
  public-surface.md §2.3: e.g. `unifi:sites/v1:DnsARecord` → `unifi:dns:ARecord`,
  `unifi:sites/v1:AclRuleOrdering` → `unifi:acl:RuleOrdering`,
  `unifi:network:QosRule` → `unifi:qos:Rule`). Each resource carries its former
  token (and that token's own aliases) as an alias, so existing state moves in
  place with no replace. Programs must use the new modules and classes:
  `pulumi_unifi.sites.v1`, `pulumi_unifi.pending_devices.v1` and the other
  versioned packages are gone.
- **`pulumi_unifi.network` changes meaning:** it now holds networks
  (`GatewayNetwork`, `SwitchNetwork`, `UnmanagedNetwork`, `list_networks`,
  `list_wans`), not the former model kinds, which moved to `wifi.ApGroup`,
  `firewall.AppBlock`, `client.MemberGroup`, `qos.Rule`, `qos.BandwidthProfile`
  and `system.NtpSettings`.
- **Functions renamed** (public-surface.md §2.4): e.g. `getDnsARecord` →
  `dns:getARecord`, `listSiteOverviews` → `index:listSites`; the many-item
  `getCountry`/`getDpiApplication`/`getDpiApplicationCategory` become
  `index:listCountries`/`dpi:listApplications`/`dpi:listApplicationCategories`.
  Pulumi has no function aliases: programs must use the new names.
- **Types renamed and moved** (rule R7): the `GetIntegration`/`Integration`/`Get`
  prefixes and `Dto` are gone, acronyms are Pascal case, and each type lives in
  the module its users share (e.g. `unifi:sites/v1:IPv4Matching` →
  `unifi:firewall:Ipv4Matching`). The `type:` lines of `tokens.txt` list them all.
- **Ids lose their backend prefix.** The engine-served kinds store the canonical
  id: `acl:RuleOrdering` its site's id (was `official:<site id>`), the model
  kinds their object id (was `private:<id>`), and `system:NtpSettings`, a
  singleton like `acl:RuleOrdering`, its site's id (was the settings
  document's id); it is imported by the site's name or id (`ntp` and the
  document id are still accepted). Legacy ids are still accepted everywhere;
  run `pulumi refresh` once to normalize them in state.
- **Model kinds' fields in domain terms** (public-surface.md §6.2):
  `qos:BandwidthProfile.qosRateMaxDown`/`qosRateMaxUp` are
  `downloadLimitKbps`/`uploadLimitKbps` (as on `qos:Rule`; a stack written
  with the old names diffs as no change); `wifi:ApGroup` loses the internal
  `attrHiddenId`/`attrNoDelete` outputs and the `forWlanconf` input, and its
  `externalId` is an output only; `qos:Rule.predefined`, `originId` and
  `originType` are outputs only; closed value sets of the model kinds are
  enum types (`qos:RuleObjective`, `qos:RuleBurst`, ...), not strings.
- **One site concept** (public-surface.md §4): every resource, the model
  kinds included, takes the same optional `siteId` (a site name or id; a
  change replaces the resource), and every site-scoped function's `siteId` is
  optional (the provider's site by default). Every value goes through the one
  site resolver, so state holds the site's id. A resource's outputs record the
  site it was written to, so adding a `siteId` that names another site than
  that one (the provider's `siteId` having changed since) is a move.
- **Config: one connection model.** `networkBaseUrl` (and its env var
  `UNIFI_NETWORK_BASE_URL`) is removed with the keyless pre-wizard path;
  `apiKey` is required for every resource and function (one error:
  `unifi:apiKey (or UNIFI_APIKEY) is required`). `allowInsecure` now keeps the
  429 retry on every kind.
- **`name` is required** on `firewall:Policy` and `firewall:Zone` (no
  autonaming: one naming rule for every kind).
- **Messages name the resource, never a backend:** the version guard reads
  "This provider release supports UniFi Network 10.4.57; the console runs X.
  These resources are unavailable on it: ...", and import, id and variant errors
  name the resource type. Every error of a resource or function names the
  operation and the type (`create dns:ARecord: HTTP 400: ...`) and never a
  request URL or API path.
- **ACL rule resources renamed.** `unifi:sites/v1:TrafficMatchIpv4` and
  `unifi:sites/v1:TrafficMatchMac` are now `unifi:sites/v1:AclRuleIpv4` and
  `unifi:sites/v1:AclRuleMac` (Python: `pulumi_unifi.sites.v1.AclRuleIpv4` /
  `AclRuleMac`; the `TrafficMatchIpv4`/`TrafficMatchMac` classes are gone). Each
  new token carries the old one as a type alias, so existing state moves to the
  new token in place, with no replace; programs must use the new class names.
  The traffic-matching-list resources keep their `TrafficMatch*` names.
- **`AclRuleMac.networkIdFilter` is required.** The spec requires it and the
  server answers 400 "networkIdFilter must not be null" without it; it was
  optional by a codegen loss (the variant's `allOf` required list was dropped).
- **`index` is no longer an input** of `AclRuleIpv4`/`AclRuleMac` (it stays an
  output). The spec marks it deprecated with no effect, and the server ignores
  it; the order of a site's rules is set with the new `AclRuleOrdering`.
- **Variant required inputs restored from the spec** (the same `allOf` codegen
  fix): `DnsARecord` (`domain`, `ipv4Address`, `ttlSeconds`), `DnsAaaaRecord`
  (`domain`, `ipv6Address`, `ttlSeconds`), `DnsCnameRecord` (`domain`,
  `targetDomain`, `ttlSeconds`), `DnsForwardDomain` (`domain`, `ipAddress`),
  `DnsMxRecord` (`domain`, `mailServerDomain`, `priority`), `DnsSrvRecord`
  (`domain`, `port`, `priority`, `protocol`, `serverDomain`, `service`,
  `weight`), `DnsTxtRecord` (`domain`, `text`).
- **Variant required inputs restored from the spec:** `ManagedNetworkGateway`
  (`cellularBackupEnabled`, `internetAccessEnabled`, `ipv4Configuration`,
  `isolationEnabled`), `ManagedNetworkSwitch` (`cellularBackupEnabled`,
  `deviceId`, `ipv4Configuration`, `isolationEnabled`).
- **Variant required inputs restored from the spec:** `TrafficMatchIpv4Addresses`,
  `TrafficMatchIpv6Addresses` and `TrafficMatchPorts` (`items`);
  `WifiBroadcastStandard` (`advertiseDeviceName`, `arpProxyEnabled`,
  `broadcastingFrequenciesGHz`, `bssTransitionEnabled`).
- **Per-band broadcast settings renamed.** The properties of
  `wifi:WifiBasicDataRateConfiguration` (`basicDataRateKbpsByFrequencyGHz`) and
  `wifi:WifiDtimPeriodConfiguration` (`dtimPeriodByFrequencyGHzOverride`) were
  the wire's band names with the dot dropped, `24`, `5` and `6` (Python `_24`,
  `_5`, `_6`), which no SDK can spell well and newer Pulumi schema binding
  refuses. They are `band2Point4GHz`, `band5GHz` and `band6GHz` now (the
  spec's own `band5GHzRssiThreshold` style); the wire is unchanged. Programs
  must use the new names; existing state keyed by the former names diffs as
  no change, and a refresh writes the new names. A property name with no
  letter now fails the build.
- **The SDK is generated by Pulumi 3.278.0** (was 3.230.0; the CLI, CI and
  `provider/go.mod`'s `pulumi/pkg` and `pulumi/sdk` move together, kept equal
  by `TestPulumiPinsAgree`). The Python SDK's annotations change throughout
  (e.g. `Optional[pulumi.Input[str]]` → `pulumi.Input[Optional[str]]`; a
  fixed discriminator such as `type` is `Literal['A_RECORD']`), and it requires
  `pulumi>=3.278.0` at run time. Code that only calls the SDK is unaffected;
  code that inspects its type annotations sees the new forms. The generator's
  pulschema moves to the first commit that builds against Pulumi 3.278
  (`6804330`); the spec stage and `metadata.json` it produces are byte-identical.
- **Variant families are unions** ([contract-first.md](https://github.com/mcurcio/pulumi-unifi/blob/main/docs/design/contract-first.md)
  §5.2). Wherever the spec's 77 discriminated objects are used other than as a
  whole resource body (a nested property, a list item, a read result), the
  schema no longer types them as their base alone (which dropped every variant
  field: a broadcast's `securityConfiguration.passphrase`, a matching list's
  `items[].value`, `dns:listPolicies` items' `ipv4Address`/`ttlSeconds`,
  `acl:listRules` filters, a network's DHCP details, `metadata.configurable`)
  but as a union of the variant types with a discriminator. In the Python SDK
  an input takes one of the variants' Args classes (e.g.
  `wifi.WifiWpa2PersonalSecurityConfigurationDetailArgs(passphrase=...)`,
  `firewall.AddressIpv4MatchingArgs(value=...)`; each fixes its discriminator,
  so `type=` may be left out), and an output is the variant's class. Code that
  used the 44 base types (`wifi.WifiSecurityConfigurationDetailObject`,
  `firewall.Ipv4Matching`, `firewall.PolicyAction`, `dns.DnsPolicy`, every
  `*EntityMetadata` union base, ... — the `type:` lines removed from
  `tokens.txt`) must use the variant types (172 `type:` lines added). A
  broadcast's and a preshared key's `passphrase` is secret.
- **`firewall:getMatchingList` is split by variant** into
  `firewall:getIpv4MatchingList`, `getIpv6MatchingList` and
  `getPortMatchingList`, each returning its variant (a function result must be
  an object to be typed; this matches the other variant reads, e.g.
  `wifi:getStandardBroadcast`). Pulumi has no function aliases: programs must
  call the getter of their list's variant.
- The per-variant getters return the variant types (`dns:getARecord` →
  `dns:DnsARecord`, as before by name), now with every field the variant has.
  Existing state needs no change: resource tokens, ids and wire bodies are the
  same (proven by the migration proof).
- **API naming review** ([public-surface.md](https://github.com/mcurcio/pulumi-unifi/blob/main/docs/design/public-surface.md)
  §2.4, §2.6, §14.1). Every public name now follows the naming rules, which the
  leak lint enforces (`module-word`, `noise-word`, `repeated-word`,
  `acronym-case`, `getter-result`, `getter-id`, `list-result`,
  `function-verb`, `enum-value-name`; none may be allowlisted). No resource
  token changes. Types and functions have no aliases in Pulumi, so programs
  that name a renamed function, type or input must use the new name; state
  needs no change (the renamed resource properties below read from existing
  state, proven by the migration proof).
- **Functions renamed:** `index:getInfo` → `index:getApplicationInfo` (it reads
  the Network application's info), `dns:listPolicies` → `dns:listRecords` (it
  lists the DNS records and forward domains).
- **Every getter is keyed by `id`** (public-surface.md §2.4): the 25 getters'
  `aclRuleId`, `clientId`, `deviceId`, `dnsPolicyId`, `firewallPolicyId`,
  `firewallZoneId`, `lagId`, `mcLagDomainId`, `networkId`, `switchStackId`,
  `trafficMatchingListId`, `voucherId` and `wifiBroadcastId` inputs are `id`
  (Python `get_a_record(id=...)`). The wire path is unchanged.
- **Types renamed** (226, plus 2 removed): the module word is gone from type
  names (R2, as for resources: `wifi:WifiDevicesFilter` → `wifi:DevicesFilter`,
  `firewall:FirewallPolicyActionAllow` → `firewall:PolicyActionAllow`); so are
  the spec's `Detail`/`Details`/`Properties`/`Item` words; a getter's result is
  `<X>Result` where a resource `<X>` exists (`dns:DnsARecord` →
  `dns:ARecordResult`, and since 0.3 `device:AdoptedDeviceDetails` →
  `device:DeviceResult`), else `<X>` (`device:DevicePendingAdoption` →
  `device:PendingDevice`); a list item that summarizes a fuller shape is
  `<X>Summary` (`wifi:StandardWifiBroadcastOverview` →
  `wifi:StandardBroadcastSummary`), else `<X>` (`index:SiteOverview` →
  `index:Site`); a list's page is `<Singular>Page`; enums are named for what
  they hold (`firewall:...RepeatOnDaysItem` → `firewall:Weekday`,
  `index:AclRuleAction` → `index:FilterAction`); acronyms are Pascal case
  (`network:PXEConfiguration` → `network:PxeConfiguration`). The complete
  table (old → new, by module; the `type:` lines of `tokens.txt` list the
  result):
  - `acl`: `AclRuleDevicesFilter` → `RuleDevicesFilter`, `AclRulePage` → `RulePage`, `IpAclRule` → `Ipv4RuleResult`, `IpAclRuleNetworkEndpointFilter` → `Ipv4RuleNetworkEndpointFilter`, `IpAclRulePortEndpointFilter` → `Ipv4RulePortEndpointFilter`, `IpAclRuleSubnetEndpointFilter` → `Ipv4RuleSubnetEndpointFilter`, `MacAclRule` → `MacRuleResult`, `MacAclRuleMacAddressEndpointFilter` → `MacRuleMacAddressEndpointFilter`, `ProtocolFilterItem` → `Protocol`.
  - `client`: `ClientOverviewPage` → `ClientPage`, `DefaultClientAccessDetails` → `DefaultClientAccess`, `DefaultClientAccessOverview` → `DefaultClientAccessSummary`, `GuestAccessDetails` → `GuestAccess`, `GuestAccessOverview` → `GuestAccessSummary`, `GuestAuthorizationDetails` → `GuestAuthorization`, `GuestAuthorizationDetailsAuthorizationMethod` → `GuestAuthorizationMethod`, `GuestAuthorizationUsageDetails` → `GuestAuthorizationUsage`, `HotspotVoucherDetails` → `Voucher`, `TeleportClientConnectionDetailsProperties` → `TeleportClient`, `TeleportClientConnectionOverview` → `TeleportClientSummary`, `VpnClientConnectionDetails` → `VpnClient`, `VpnClientConnectionOverview` → `VpnClientSummary`, `WiredClientDetails` → `WiredClient`, `WiredClientOverview` → `WiredClientSummary`, `WirelessClientDetails` → `WirelessClient`, `WirelessClientOverview` → `WirelessClientSummary`.
  - `device`: `AccessPointFeatureOverview` → `AccessPointFeature`, `AdoptedDeviceDetails` → `DeviceResult` (`Device` before 0.3), `AdoptedDeviceOverview` → `DeviceSummary`, `AdoptedDeviceOverviewFeaturesItem` → `Feature`, `AdoptedDeviceOverviewInterfacesItem` → `InterfaceKind`, `AdoptedDeviceOverviewPage` → `DevicePage`, `DeviceFeatures` → `Features`, `DevicePendingAdoption` → `PendingDevice`, `DevicePendingAdoptionPage` → `PendingDevicePage`, `DevicePhysicalInterfaces` → `PhysicalInterfaces`, `DeviceState` → `State`, `DeviceTag` → `Tag`, `DeviceTagPage` → `TagPage`, `DeviceUplinkInterfaceOverview` → `UplinkInterface`, `LocalLagGlobal` → `LocalLag`, `LocalLagLocal` → `LocalLagSummary`, `McLagGlobal` → `McLag`, `McLagLocal` → `McLagSummary`, `PortOverview` → `Port`, `PortOverviewConnector` → `PortConnector`, `PortOverviewState` → `PortState`, `PortPoeOverview` → `PortPoe`, `PortPoeOverviewStandard` → `PoeStandard`, `PortPoeOverviewState` → `PoeState`, `SwitchStackLagGlobal` → `SwitchStackLag`, `SwitchStackLagLocal` → `SwitchStackLagSummary`, `SwitchingFeatureOverview` → `SwitchingFeature`, `WirelessRadioOverview` → `WirelessRadio`, `WirelessRadioOverviewWlanStandard` → `WlanStandard`.
  - `dns`: `DnsARecord` → `ARecordResult`, `DnsAaaaRecord` → `AaaaRecordResult`, `DnsCnameRecord` → `CnameRecordResult`, `DnsForwardDomainPolicy` → `ForwardDomainResult`, `DnsMxRecord` → `MxRecordResult`, `DnsPolicyPage` → `RecordPage`, `DnsSrvRecord` → `SrvRecordResult`, `DnsTxtRecord` → `TxtRecordResult`.
  - `dpi`: `DpiApplication` → `Application`, `DpiApplicationPage` → `ApplicationPage`, `DpiCategory` → `ApplicationCategory`, `DpiCategoryPage` → `ApplicationCategoryPage`.
  - `firewall`: `AppBlockScheduleRepeatOnDays` → `AppBlockWeekday`, `ConnectionStateFilterItem` → `ConnectionState`, `FirewallPolicy` → `PolicyResult`, `FirewallPolicyActionAllow` → `PolicyActionAllow`, `FirewallPolicyActionBlock` → `PolicyActionBlock`, `FirewallPolicyActionReject` → `PolicyActionReject`, `FirewallPolicyDestinationApplicationCategoryFilter` → `PolicyDestinationApplicationCategoryFilter`, `FirewallPolicyDestinationApplicationFilter` → `PolicyDestinationApplicationFilter`, `FirewallPolicyDestinationDomainFilter` → `PolicyDestinationDomainFilter`, `FirewallPolicyDestinationIpAddressFilter` → `PolicyDestinationIpAddressFilter`, `FirewallPolicyDestinationIpv6IidFilter` → `PolicyDestinationIpv6IidFilter`, `FirewallPolicyDestinationNetworkFilter` → `PolicyDestinationNetworkFilter`, `FirewallPolicyDestinationPortFilter` → `PolicyDestinationPortFilter`, `FirewallPolicyDestinationRegionFilter` → `PolicyDestinationRegionFilter`, `FirewallPolicyDestinationSiteToSiteVpnTunnelFilter` → `PolicyDestinationSiteToSiteVpnTunnelFilter`, `FirewallPolicyDestinationVpnServerFilter` → `PolicyDestinationVpnServerFilter`, `FirewallPolicyIpAddressTrafficMatchingListFilter` → `PolicyIpAddressTrafficMatchingListFilter`, `FirewallPolicyIpMatchingIpAddress` → `PolicyIpMatchingIpAddress`, `FirewallPolicyIpMatchingRange` → `PolicyIpMatchingRange`, `FirewallPolicyIpMatchingSubnet` → `PolicyIpMatchingSubnet`, `FirewallPolicyIpv4AndIpv6NamedProtocolDefault` → `PolicyIpv4AndIpv6NamedProtocolDefault`, `FirewallPolicyIpv4AndIpv6NamedProtocolDefaultName` → `Ipv4AndIpv6ProtocolName`, `FirewallPolicyIpv4AndIpv6NamedProtocolFilter` → `PolicyIpv4AndIpv6NamedProtocolFilter`, `FirewallPolicyIpv4AndIpv6ProtocolPresetFilter` → `PolicyIpv4AndIpv6ProtocolPresetFilter`, `FirewallPolicyIpv4AndIpv6ProtocolPresetTcpUdp` → `PolicyIpv4AndIpv6ProtocolPresetTcpUdp`, `FirewallPolicyIpv4AndIpv6ProtocolScope` → `PolicyIpv4AndIpv6ProtocolScope`, `FirewallPolicyIpv4NamedProtocolDefault` → `PolicyIpv4NamedProtocolDefault`, `FirewallPolicyIpv4NamedProtocolDefaultName` → `Ipv4ProtocolName`, `FirewallPolicyIpv4NamedProtocolFilter` → `PolicyIpv4NamedProtocolFilter`, `FirewallPolicyIpv4NamedProtocolIcmp` → `PolicyIpv4NamedProtocolIcmp`, `FirewallPolicyIpv4NamedProtocolIcmpPropertiesTypenameFilter` → `IcmpTypeName`, `FirewallPolicyIpv4ProtocolPresetFilter` → `PolicyIpv4ProtocolPresetFilter`, `FirewallPolicyIpv4ProtocolPresetTcpUdp` → `PolicyIpv4ProtocolPresetTcpUdp`, `FirewallPolicyIpv4ProtocolScope` → `PolicyIpv4ProtocolScope`, `FirewallPolicyIpv6NamedProtocolDefault` → `PolicyIpv6NamedProtocolDefault`, `FirewallPolicyIpv6NamedProtocolDefaultName` → `Ipv6ProtocolName`, `FirewallPolicyIpv6NamedProtocolFilter` → `PolicyIpv6NamedProtocolFilter`, `FirewallPolicyIpv6NamedProtocolIcmpv6` → `PolicyIpv6NamedProtocolIcmpv6`, `FirewallPolicyIpv6NamedProtocolIcmpv6PropertiesTypenameFilter` → `Icmpv6TypeName`, `FirewallPolicyIpv6ProtocolPresetFilter` → `PolicyIpv6ProtocolPresetFilter`, `FirewallPolicyIpv6ProtocolPresetTcpUdp` → `PolicyIpv6ProtocolPresetTcpUdp`, `FirewallPolicyIpv6ProtocolScope` → `PolicyIpv6ProtocolScope`, `FirewallPolicyPage` → `PolicyPage`, `FirewallPolicyPortReferenceFilter` → `PolicyPortReferenceFilter`, `FirewallPolicyPortValueFilter` → `PolicyPortValueFilter`, `FirewallPolicySourceIpAddressFilter` → `PolicySourceIpAddressFilter`, `FirewallPolicySourceIpv6IidFilter` → `PolicySourceIpv6IidFilter`, `FirewallPolicySourceMacAddressFilter` → `PolicySourceMacAddressFilter`, `FirewallPolicySourceNetworkFilter` → `PolicySourceNetworkFilter`, `FirewallPolicySourcePortFilter` → `PolicySourcePortFilter`, `FirewallPolicySourceRegionFilter` → `PolicySourceRegionFilter`, `FirewallPolicySourceSiteToSiteVpnTunnelFilter` → `PolicySourceSiteToSiteVpnTunnelFilter`, `FirewallPolicySourceVpnServerFilter` → `PolicySourceVpnServerFilter`, `FirewallPolicySpecificDomainFilter` → `PolicySpecificDomainFilter`, `FirewallPolicySpecificIpAddressFilter` → `PolicySpecificIpAddressFilter`, `FirewallScheduleCustom` → `ScheduleCustom`, `FirewallScheduleCustomPropertiesRepeatOnDaysItem` → `Weekday`, `FirewallScheduleEveryDay` → `ScheduleEveryDay`, `FirewallScheduleEveryWeek` → `ScheduleEveryWeek`, `FirewallScheduleOneTimeOnly` → `ScheduleOneTimeOnly`, `FirewallScheduleTime` → `ScheduleTime`, `FirewallZone` → `ZoneResult`, `Ipv4TrafficMatchingList` → `Ipv4MatchingListResult`, `Ipv6TrafficMatchingList` → `Ipv6MatchingListResult`, `PolicyRegionFilterRegionsItem` → `Region`, `PortTrafficMatchingList` → `PortMatchingListResult`, `TrafficMatchingListsPage` → `MatchingListPage`.
  - `index`: `AclRuleAction` → `FilterAction`, `CountryDefinition` → `Country`, `CountryDefinitionPage` → `CountryPage`, `SiteOverview` → `Site`, `SiteOverviewPage` → `SitePage`.
  - `network`: `DhcpConfigurationForIpv6Network` → `Ipv6DhcpConfiguration`, `GatewayManagedNetworkDetails` → `GatewayNetworkResult`, `GatewayManagedNetworkOverview` → `GatewayNetworkSummary`, `NatOutboundAutoConfigurationPropertiesIpAddressSelectionMode` → `IpAddressSelectionMode`, `NetworkDhcpGuarding` → `DhcpGuarding`, `NetworkOverviewPage` → `NetworkPage`, `PXEConfiguration` → `PxeConfiguration`, `RouterAdvertisementConfigurationPriority` → `RouterAdvertisementPriority`, `SwitchManagedNetworkDetails` → `SwitchNetworkResult`, `SwitchManagedNetworkOverview` → `SwitchNetworkSummary`, `UnmanagedNetworkDetails` → `UnmanagedNetworkResult`, `UnmanagedNetworkOverview` → `UnmanagedNetworkSummary`, `WanOverview` → `Wan`, `WanOverviewPage` → `WanPage`.
  - `qos`: `RuleScheduleRepeatOnDays` → `Weekday`.
  - `system`: `NtpSettingsSettingPreference` → `NtpSettingsMode`, `RadiusProfileOverview` → `RadiusProfile`, `RadiusProfileOverviewPage` → `RadiusProfilePage`.
  - `vpn`: `DerivedSiteToSiteTunnelMetadataPropertiesSource` → `DerivedSiteToSiteTunnelMetadataSource`, `L2tpServerOverview` → `L2tpServer`, `OpenVpnServerOverview` → `OpenVpnServer`, `PptpServerOverview` → `PptpServer`, `SiteToSiteIpsecTunnelOverview` → `SiteToSiteIpsecTunnel`, `SiteToSiteOpenVpnTunnelOverview` → `SiteToSiteOpenVpnTunnel`, `SiteToSiteVpnTunnelOverviewPage` → `SiteToSiteTunnelPage`, `SiteToSiteWireguardTunnelOverview` → `SiteToSiteWireguardTunnel`, `UidVpnServerOverview` → `UidVpnServer`, `VpnServerOverviewPage` → `ServerPage`, `WireguardServerOverview` → `WireguardServer`.
  - `wifi`: `BlackoutScheduleConfigurationPerDayDay` → `Weekday`, `IotOptimizedWifiBroadcastDetail` → `IotOptimizedBroadcastResult`, `IotOptimizedWifiBroadcastOverview` → `IotOptimizedBroadcastSummary`, `StandardWifiBroadcastDetail` → `StandardBroadcastResult`, `StandardWifiBroadcastOverview` → `StandardBroadcastSummary`, `WifiBasicDataRateConfiguration` → `BasicDataRateConfiguration`, `WifiBlackoutScheduleConfigurationPerAllDay` → `BlackoutScheduleConfigurationPerAllDay`, `WifiBlackoutScheduleConfigurationPerDayWithTimeRange` → `BlackoutScheduleConfigurationPerDayWithTimeRange`, `WifiBlackoutScheduleConfigurationTimeRange` → `BlackoutScheduleConfigurationTimeRange`, `WifiBroadcastPage` → `BroadcastPage`, `WifiCaptivePortalConfigurationDetail` → `CaptivePortalConfiguration`, `WifiClientFilteringPolicy` → `ClientFilteringPolicy`, `WifiDerivedNasId` → `DerivedNasId`, `WifiDerivedNasIdPropertiesSource` → `DerivedNasIdSource`, `WifiDeviceTagsFilter` → `DeviceTagsFilter`, `WifiDevicesFilter` → `DevicesFilter`, `WifiDnsAssistanceAutoConfiguration` → `DnsAssistanceAutoConfiguration`, `WifiDnsAssistanceManualConfiguration` → `DnsAssistanceManualConfiguration`, `WifiDtimPeriodConfiguration` → `DtimPeriodConfiguration`, `WifiEnterpriseRadiusConfiguration` → `EnterpriseRadiusConfiguration`, `WifiHandoffSuggestionsConfiguration` → `HandoffSuggestionsConfiguration`, `WifiHotspotConfigurationOverview` → `HotspotConfigurationSummary`, `WifiHotspotConfigurationOverviewType` → `HotspotType`, `WifiMdnsProxyAllowPolicy` → `MdnsProxyAllowPolicy`, `WifiMdnsProxyAutoConfiguration` → `MdnsProxyAutoConfiguration`, `WifiMdnsProxyBlockPolicy` → `MdnsProxyBlockPolicy`, `WifiMdnsProxyCustomConfiguration` → `MdnsProxyCustomConfiguration`, `WifiMdnsProxyCustomService` → `MdnsProxyCustomService`, `WifiMdnsProxyPredefinedService` → `MdnsProxyPredefinedService`, `WifiMdnsProxyPredefinedServicePropertiesName` → `MdnsProxyPredefinedServiceName`, `WifiMulticastFilteringAllowPolicy` → `MulticastFilteringAllowPolicy`, `WifiMulticastFilteringBlockPolicy` → `MulticastFilteringBlockPolicy`, `WifiNativeNetwork` → `NativeNetwork`, `WifiNonEnterpriseRadiusConfiguration` → `NonEnterpriseRadiusConfiguration`, `WifiOpenSecurityConfigurationDetail` → `OpenSecurityConfiguration`, `WifiOpenSecurityConfigurationDetailPropertiesEncryption` → `OpenEncryption`, `WifiOpenSecurityConfigurationOverview` → `OpenSecurityConfigurationSummary`, `WifiPasspointConfigurationDetail` → `PasspointConfiguration`, `WifiPresharedKey` → `PresharedKey`, `WifiRadiusMacAuthenticationConfiguration` → `RadiusMacAuthenticationConfiguration`, `WifiRadiusMacAuthenticationConfigurationMacAddressFormat` → `MacAddressFormat`, `WifiSaeConfiguration` → `SaeConfiguration`, `WifiSpecificNetwork` → `SpecificNetwork`, `WifiUserDefinedNasId` → `UserDefinedNasId`, `WifiWpa2EnterpriseSecurityConfigurationDetail` → `Wpa2EnterpriseSecurityConfiguration`, `WifiWpa2EnterpriseSecurityConfigurationOverview` → `Wpa2EnterpriseSecurityConfigurationSummary`, `WifiWpa2PersonalSecurityConfigurationDetail` → `Wpa2PersonalSecurityConfiguration`, `WifiWpa2PersonalSecurityConfigurationDetailPropertiesPmfMode` → `PmfMode`, `WifiWpa2PersonalSecurityConfigurationOverview` → `Wpa2PersonalSecurityConfigurationSummary`, `WifiWpa2Wpa3EnterpriseSecurityConfigurationDetail` → `Wpa2Wpa3EnterpriseSecurityConfiguration`, `WifiWpa2Wpa3EnterpriseSecurityConfigurationOverview` → `Wpa2Wpa3EnterpriseSecurityConfigurationSummary`, `WifiWpa2Wpa3PersonalSecurityConfigurationDetail` → `Wpa2Wpa3PersonalSecurityConfiguration`, `WifiWpa2Wpa3PersonalSecurityConfigurationOverview` → `Wpa2Wpa3PersonalSecurityConfigurationSummary`, `WifiWpa3EnterpriseSecurityConfigurationDetail` → `Wpa3EnterpriseSecurityConfiguration`, `WifiWpa3EnterpriseSecurityConfigurationDetailPropertiesSecurityMode` → `Wpa3EnterpriseSecurityMode`, `WifiWpa3EnterpriseSecurityConfigurationOverview` → `Wpa3EnterpriseSecurityConfigurationSummary`, `WifiWpa3PersonalSecurityConfigurationDetail` → `Wpa3PersonalSecurityConfiguration`, `WifiWpa3PersonalSecurityConfigurationOverview` → `Wpa3PersonalSecurityConfigurationSummary`.
  - removed (no resource or function used them): `index:FirewallZonesPage`, `index:HotspotVoucherDetailPage`.
- **Enum values that started with a digit are named:** `device:PoeStandard`
  (`802.3af`, ...) and `device:WlanStandard` (`802.11a`, ...) values are
  `Ieee8023af`, ..., `Ieee80211be` (Python `IEEE8023AF`, was
  `PORT_POE_OVERVIEW_STANDARD_8023AF`); the wire values are unchanged.
- **Units are one Pascal word in property names** (R6 for units): `GHz` →
  `Ghz`, `MHz` → `Mhz`, `MBytes` → `Megabytes`, so every SDK splits them as
  one word (Python `broadcasting_frequencies_ghz`, was
  `broadcasting_frequencies_g_hz`). Resources: `wifi:StandardBroadcast` and
  `wifi:IotOptimizedBroadcast` `basicDataRateKbpsByFrequencyGHz` →
  `basicDataRateKbpsByFrequencyGhz`; `wifi:StandardBroadcast`
  `dtimPeriodByFrequencyGHzOverride` →
  `dtimPeriodByFrequencyGhzOverride`, `broadcastingFrequenciesGHz` →
  `broadcastingFrequenciesGhz`, the per-band `band2Point4GHz`/`band5GHz`/
  `band6GHz` → `band2Point4Ghz`/`band5Ghz`/`band6Ghz`, and
  `handoffSuggestionsConfiguration.band5GHzRssiThreshold`/`band6GHzRssiThreshold`
  → `band5GhzRssiThreshold`/`band6GhzRssiThreshold`. Function results:
  `frequencyGHz` → `frequencyGhz`, `channelWidthMHz` → `channelWidthMhz`,
  `dataUsageLimitMBytes` → `dataUsageLimitMegabytes`.
- **Abbreviations spelled out:** function results `durationSec` →
  `durationSeconds`, `portIdxs` → `portIndexes`, `linkPortIdxs` →
  `linkPortIndexes`. Resources: `acl:RuleOrdering.orderedAclRuleIds` →
  `orderedRuleIds` (the module already says ACL); `wifi:ApGroup.deviceMacs` →
  `deviceMacAddresses`; `firewall:AppBlock` `appIds`/`appCategoryIds`/`clientMacs`
  → `applicationIds`/`applicationCategoryIds`/`clientMacAddresses` (as
  `firewall:Policy` and the spec name them); `qos:Rule` `source.clientMacs` →
  `source.clientMacAddresses`, `destination.appIds`/`appCategoryIds`/`ips` →
  `destination.applicationIds`/`applicationCategoryIds`/`ipAddresses`.
- **Schedules name their bounds as `firewall:Policy`'s do:** the
  `firewall:AppBlock` and `qos:Rule` `schedule` `dateStart`/`dateEnd`/
  `timeRangeStart`/`timeRangeEnd`/`timeAllDay` are
  `startDate`/`stopDate`/`startTime`/`stopTime`/`allDay`.
- **`system:NtpSettings.settingPreference` is `mode`** (auto or manual; its
  enum `system:NtpSettingsSettingPreference` is `system:NtpSettingsMode`).
- Every renamed resource property's former name stays readable from state (a
  stack written before diffs as no change; a refresh writes the new names):
  the framework kinds through the name map (`metadata.json` `sdkToApiNameMap`),
  the engine kinds through `Field.Legacy` (now also for the ordering
  singleton, and for every engine kind's old inputs and outputs on Diff,
  Read and Update).
- **A list's items are `<X>Summary`, never `<X>Result`** (owner decision N1:
  `<X>Result` is only a getter's answer). Four lists returned the getter's
  result type as their item; their items are now a `<X>Summary` type with the
  same fields (the contract's `fieldsOf:`), so a program that names the item
  class must use the new name. The getters are unchanged (in Python each
  returns its `Get<X>Result`); with no list item left on them, the Python SDK
  no longer has the `<module>.outputs.<X>Result` classes below:
  - `acl:listRules` (`unifi:acl:RulePage.data`): `acl:Ipv4RuleResult` →
    `acl:Ipv4RuleSummary`, `acl:MacRuleResult` → `acl:MacRuleSummary`.
  - `dns:listRecords` (`unifi:dns:RecordPage.data`): `dns:ARecordResult` →
    `dns:ARecordSummary`, `dns:AaaaRecordResult` → `dns:AaaaRecordSummary`,
    `dns:CnameRecordResult` → `dns:CnameRecordSummary`,
    `dns:ForwardDomainResult` → `dns:ForwardDomainSummary`,
    `dns:MxRecordResult` → `dns:MxRecordSummary`, `dns:SrvRecordResult` →
    `dns:SrvRecordSummary`, `dns:TxtRecordResult` → `dns:TxtRecordSummary`.
  - `firewall:listMatchingLists` (`unifi:firewall:MatchingListPage.data`):
    `firewall:Ipv4MatchingListResult` → `firewall:Ipv4MatchingListSummary`,
    `firewall:Ipv6MatchingListResult` → `firewall:Ipv6MatchingListSummary`,
    `firewall:PortMatchingListResult` → `firewall:PortMatchingListSummary`.
  - `firewall:listPolicies` (`unifi:firewall:PolicyPage.data`):
    `firewall:PolicyResult` → `firewall:PolicySummary`.

  The naming lint's new `list-item` rule (never allowlisted) fails a list
  whose item is named `<X>Result` or as a resource.

## Added

- **Every request names the provider:** `User-Agent: pulumi-unifi/<version>`
  (the plugin's build version), set by the one controller client every
  backend sends through (a Pulumi Registry requirement).
- **Release pipeline** ([docs/RELEASING.md](https://github.com/mcurcio/pulumi-unifi/blob/main/docs/RELEASING.md)).
  semantic-release releases on every merge to `main` whose Conventional
  Commits ask for one: it builds the plugin for linux/darwin/windows ×
  amd64/arm64 as `pulumi-resource-unifi-v<V>-<os>-<arch>.tar.gz` (the names
  the schema's `pluginDownloadURL` resolves) with a checksums file and the
  Python SDK's sdist and wheel, proves a clean offline install through the
  `pluginDownloadURL` (`make release-verify`), publishes the GitHub Release
  with the assets, attests them, and uploads the SDK to PyPI
  (`pulumi-unifi`) by trusted publishing. Every pull request runs the same
  build with a made-up version; `make release-dryrun` runs it locally.
- The Python package has a README (PyPI's description), from the contract's
  `language.python.readme`.

- **The public API is committed as a contract**
  ([docs/design/contract-first.md](https://github.com/mcurcio/pulumi-unifi/blob/main/docs/design/contract-first.md) §8 step 1):
  `contract/` holds the package (`provider.yaml`) and one hand-reviewed YAML
  file per domain module, public meaning only; `bindings/` holds each module's
  wire facts, keyed by the public names; `contract.schema.json` and
  `bindings.schema.json` validate them. `provider/pkg/contract` loads, lints
  (C2 separation; the leak and naming lints over the schema it emits), emits
  `schema.json` and compiles the engine surface and the framework CRUD map.
  No behaviour change: the gate `TestContractMatchesGenerated` proves the
  emitted schema byte-identical to the generated one and the compiled surface
  and CRUD map equal to the generated ones. No description text of the pinned
  spec is committed: 353 locations borrow theirs by JSON pointer until we
  write them in our own words.

- **The contract is the only author of the schema** (contract-first.md §8
  step 2): `make generate` emits `schema.json`, `surface.json` and
  `metadata.json` from `contract/` and `bindings/` (the bytes did not change).
  The pinned spec and model now feed **`make conform`** (every binding must
  resolve against them, or the build stops: endpoints and verbs, fields and
  their types, required fields, enums, variants, the version pins) and
  **`make propose`** (`build/conform/proposals.md` and `proposals.json`: what a
  new spec or model offers, for a person to take as a contract edit). A spec
  bump no longer changes the API by itself.
- **`make contract-delta`** replaces `make schema-delta` (its former name, kept
  one release): every change to the contract against the base is classified
  additive, compatible or breaking, with the version bump it needs, and the
  Conventional Commits of the range must declare that bump (a breaking change
  a `!` or a `BREAKING CHANGE:` footer); a rename without an alias always
  fails. The spec-stage golden and `tokens.txt` are retired: the contract is
  the census. It also compares the schema the base's own emitter emits with
  the head's, so a change to the emitter that moves the schema with no
  contract edit is classified too (the release job does the same against the
  previous release).

- **A getter for every engine-served resource**, as every framework resource
  has: `acl:getRuleOrdering`, `client:getMemberGroup`, `firewall:getAppBlock`,
  `qos:getRule`, `qos:getBandwidthProfile`, `system:getNtpSettings` and
  `wifi:getApGroup` (Python `pulumi_unifi.qos.get_rule(id=...)` and the
  `_output` forms). Each takes `id` (the id, a legacy prefixed id, or the name,
  as import does; for `acl:getRuleOrdering` and `system:getNtpSettings` the
  site's name or id) and the optional `siteId`, and returns `<Name>Result`: the
  resource's outputs and its `id`. A getter only reads: it never adopts or
  changes the object. Every resource now has a getter (59 functions); a test
  fails for a resource without one.

- `unifi:sites/v1:AclRuleOrdering`: the order of a site's ACL rules (first match
  wins), one per site, on the official `acl-rules/ordering` endpoint. The listed
  rules lead the order, in the declared order; unlisted rules follow (`LAST`,
  the default) or fail the update (`REJECT`). Destroy leaves the order as it is.

- The live regression suite (`make test-regression`, `test/regression`): a
  coverage manifest of every resource and function token and every config
  behaviour, gated in `make test`, and suites over one data-driven program
  that report, per token, passed / failed / blocked (with the measured reason)
  / pending. The shared live harness (`test/live/harness`) now serves the CLI,
  edge and regression drivers.

## Changed

- **Versions come from git tags** (`tools/release/version.sh`): a build of a
  commit tagged `vX.Y.Z` is `X.Y.Z`, plugin and SDK alike; any other build is
  the unreleased `0.0.0-dev` (was a fixed `0.0.1`). A release's SDK carries its
  version and names the plugin version to download (the contract's
  `respectSchemaVersion`); a dev build's SDK still names none.

- **Every function is served by the engine** (docs/design/contract-first.md
  §8 step 3), with the requests the framework sent (a list still reads every
  page). A function's result now holds exactly the fields its type declares
  (undeclared wire fields, such as a page's `offset` and `limit`, which the SDK
  already dropped, are gone), and the secrets the controller sends are marked
  secret, as the schema declares: the Wi-Fi broadcast getters' passphrases and
  `client:getVoucher`'s code. A getter of a resource with a required name
  (`dns:getARecord`, `firewall:getPolicy`, ...) also takes the name as its
  `id`, as that resource's import does.

- **The `dns` records, the `acl` IPv4 and MAC rules and the `firewall` matching
  lists are served by the engine** (docs/design/contract-first.md §8 step 4, first
  half), with the requests the framework sent: an update still PUTs the inputs,
  keeping the ones the program does not manage at their live value, and a dropped
  input goes back to the console's default. No public change; existing stacks see
  no change. What differs: a delete reads the object first (to check its type), a
  resource's outputs hold the fields its schema declares, `pulumi preview` refuses
  an input the schema does not allow (a value outside an enum, an unknown variant)
  instead of the console refusing it at `up`, and `protocolFilter` and a device
  filter's `deviceIds` are order-free (another order is no change), nested too.

- **The `wifi` broadcasts, the `network` networks and the `firewall` zones and
  policies are served by the engine too** (contract-first.md §8 step 4, second
  half): no resource or function is served by the framework now. The requests
  are the framework's (a broadcast's and a network's delete still send
  `force=false`) and the differences are the first half's (a variant kind's
  delete reads first; typed outputs; `pulumi preview` validates), with two
  more. A firewall policy updates in place with the spec's PUT: the framework
  used the policy's PATCH, which takes `loggingEnabled` only, so changing any
  other input (its name, its action, ...) replaced the policy. A standard
  broadcast's `broadcastingFrequenciesGhz` and a policy's
  `connectionStateFilter` are order-free in the contract, as the framework
  already compared them. No public change; existing stacks see no change.

- Every function's description names its domain ("Reads one QoS rule.",
  "Lists the DNS records.", "Reads one Wi-Fi AP group."), where it read
  "Reads one rule." for `qos:getRule`.

- Every resource's description ends with "Supported on UniFi Network 10.4.57."
  (the model kinds had it; now every kind). On a console that runs another
  Network version, the resources and functions that do not depend on the exact
  version show a warning naming both versions (once per run); the ones that do
  still fail with the guard's message. `docs/site/compatibility.md` names the
  supported version.

- **One runtime** (docs/design/contract-first.md §8 steps 5 and 6). The plugin
  no longer contains pulumi-provider-framework: the engine serves every resource
  and function, as it already did since step 4, so programs and stacks see no
  change. A resource type the provider does not have is refused as `unknown
  resource type <module>:<Name>`. The generator no longer reads pulschema's
  stage, `metadata.json` and `openapi_generated.yml` are no longer generated,
  and the bindings lose their `runtime:` key. CI gains the `contract-delta` and
  `conform` jobs and a scheduled spec-bump report (it bumps nothing).

## Fixed

- A refresh (or an import) of a firewall policy, and of a Wi-Fi broadcast whose
  mDNS proxy or multicast filtering policy is set, crashed the provider: the
  framework's read took a nested union's discriminator (`type`, `ipVersion`,
  `mode`, `action`) from the resource itself, which does not have it. The
  engine serves them now and reads them by their own discriminators (found
  by the resource transcript gate on the in-process console; firewall
  policies need a gateway, so not measured live).

- A variant getter given the id of another variant's object answers not found
  (`dns:getARecord` with a CNAME record's id returned that record, which the
  SDK could not type), as the engine kinds' getters do.

- Setting `siteId` to the provider's own site (its name or id) on a resource
  that had none, or removing such a `siteId`, is no change: it previewed as a
  move to another site (a replacement). For every resource; a real change of
  site is still a replacement.

- System-defined and orchestrated `metadata` declare `configurable`, which
  the controller returns and the spec omits (measured on 10.4.57); without it
  a listed network did not reduce to its variant type.

- The headless bootstrap (`test/live/uosboot`) retries a login the console
  refuses with 403 right after first-run setup (seen on a fresh 5.1.15 boot).

- A value of a closed set that the controller answers in another case reads
  as the declared value. A QoS rule's or app block's `schedule.repeatOnDays`
  goes in as `MON` and comes back as `mon` (measured on 10.4.57), which the
  Python SDK refused as an output, so a program with such a schedule failed
  after its create. A stack whose state holds such lower-case days needs a
  `pulumi refresh` with this provider (not measured for state this provider
  wrote; state from the provider before the one public surface cannot move
  that way: test/e2e/README.md step 9).

- Creating a `firewall:AppBlock` no longer deletes the site's other app
  blocks. The controller's create replaces the whole collection, keeping the
  ids it is sent (measured on 10.4.57: a create of one app block left only
  that one); the provider sent the new block alone. It now sends the live
  blocks plus the new one, and serializes the kind's creates, updates and
  deletes, so parallel creates in one stack keep each other.
