# Changelog

All notable changes to this provider are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/). The provider's public
API surface is the one generated schema; its committed, reviewable record is the
spec-stage golden `provider/pkg/gen/testdata/spec-stage.golden.json` and the
token inventory `provider/pkg/gen/testdata/tokens.txt`
([docs/design/public-surface.md](docs/design/public-surface.md) §7.2); the
stability contract is described in
[docs/design/api-contract.md](docs/design/api-contract.md).

## [Unreleased]

### Breaking

<!--
List token-invariant breaking changes here, one bullet each: an added required
input, a removed output property, a type narrowing (string -> enum, enum value
removal, array -> scalar), an added replaceOnChanges, or a removed secret
(design api-contract.md §4.1). A non-empty bullet in THIS subsection is required
by TestNoUnacknowledgedBreakingDelta (`make schema-delta`) to merge such a
change; leave this subsection empty when there is no breaking change.
-->

- **One provider, one API** ([docs/design/public-surface.md](docs/design/public-surface.md)).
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
  site resolver, so state holds the site's id.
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
- **Variant families are unions** ([contract-first.md](docs/design/contract-first.md)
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

### Added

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

### Changed

### Fixed

- System-defined and orchestrated `metadata` declare `configurable`, which
  the controller returns and the spec omits (measured on 10.4.57); without it
  a listed network did not reduce to its variant type.

- The headless bootstrap (`test/live/uosboot`) retries a login the console
  refuses with 403 right after first-run setup (seen on a fresh 5.1.15 boot).
