# Design: one unified public surface

**The package's name:** this document writes tokens as `unifi:<module>:<Name>`, the name of its time.
The package is now `unifi-native`, so a bridged provider named `unifi` can share its stack; every
public token is `unifi-native:<module>:<Name>`, with the `unifi:` one as a resource's alias
([migration](../site/migration.md)).

**Status:** BUILT (branch `research/private-api-model-source`, commits 3582bad..), with the
deviations and the remaining items recorded in §14. [contract-first.md](contract-first.md) (built) moved the authority for this surface from generation to a committed contract, and the engine serves every kind: since its step 5 (§17) pulumi-provider-framework, pulschema, the gen passes, `mappings.yaml`, `metadata.json` and `openapi_generated.yml` are gone. Where this document names them (the "framework kinds", a pass, a `mappings.yaml` table, the four embedded files), it records the mechanics as they were built then; the invariants I1-I6 and the naming rules R1-R7 hold as written, held by the contract and its lints. This is the design for removing the two-variant build
(`PRIVATE=0`/`PRIVATE=1`) and the backend leaks in the public surface. It supersedes the parts of
[private-binding.md](private-binding.md) that assume an opt-in private build (§4 "Switch", §5 "Token",
"Config" and "Merge", §7 `networkBaseUrl`, §S2.9 stored-id prefixes) and the module and token-grammar
rules in [api-contract.md](api-contract.md) §3.6 and `docs/api-standards.yaml`. Where any older text
describes two builds, two schemas or backend-named modules, it describes the mechanics this design
removes, not a requirement.

**Basis:** branch `research/private-api-model-source` at 39d3ab0; two surface audits that generated and
inspected both current variants; two competing proposals (A: minimal, one flat `index` module; B:
domain-first modules). §0 records the choice.

---

## 0. How this was chosen

The owner's requirement is fixed: **the project produces one API.** One generate path, one schema, one
plugin, one SDK, one token scheme. Which backend serves a kind (the official Integration API, the
private v2 API or the classic `rest/` API) is an internal routing fact of `dispatch` and `engine`, and
nothing else.

| Criterion | A (flat `index`) | B (domain modules) | Decision |
|---|---|---|---|
| No leaks | Removes the version and backend from tokens. | Same, and states the invariants (I1-I5) and the tests that keep them. | B's invariants. |
| Semantic coherence | One flat namespace of 26 resources, 57 functions and 150+ types; the domain is implicit in each name. | Modules follow the UniFi domain a network engineer knows (`dns`, `firewall`, `wifi`, ...). | **B.** The owner values semantic domain boundaries, and a flat module only postpones the split to a second aliased rename. |
| State migration | Automatic aliases from the old token; legacy ids accepted and rewritten on Read. | Explicit alias table; `ResolveID` with legacy forms; refresh normalizes ids. | B's table, A's automatic derivation (no hand-kept alias per token). |
| Determinism / generation | Renames as data in the existing passes. | Same, plus a `modules:` table and a type-rename pass. | Both are data-driven; B's extra table is the cost of the domain split. |
| Licence | Commits only editorial facts (tokens, digests); the unified schema is never committed. | Proposes committing the unified schema (open question D1). | **A.** The repo rule forbids committing anything carrying model-derived field names. |
| Size | Smaller. | Larger (module table, type moves). | B's naming, scoped to one build step, with A's in-step parity fixes where they are cheap. |

**Decision: B is the base (domain modules, the invariants, the naming rules, the test set).** Grafted
from A:

- the committed-artifact split that keeps model-derived names out of git (§7.2), and a token inventory
  that also lists types, so the renames are reviewable without committing the schema;
- automatic alias derivation from the pre-rename token (§2.5);
- removing `networkBaseUrl` and the keyless pre-wizard path outright: the live tiers now set up a fresh
  controller headlessly (`test/live/uosboot`), so the scenario has no remaining use (§4);
- per-kind `idField`/`idRefs` data and a lint that fails on an unclassified reference field (§3.4);
- `versionPolicy` as kind data instead of a backend test (§5.2);
- the in-step parity fixes B deferred but which are pure data: Pulumi enum types for model kinds,
  `hidden`/`outputOnly` for internal fields, getters for engine kinds, natural-key import for framework
  kinds, and one autonaming rule (§6);
- the risk that the framework must accept the unified schema (§8, step 1).

Added here, from neither proposal:

- a **ratchet allowlist** for the known non-backend shape defects (discriminator-only objects, page
  envelopes) so the leak lint is strict from day one and the list can only shrink (§9.1);
- the option to source the spec from the same pinned installer, which would make the installer the one
  codegen input (§7.4, follow-up).

---

## 1. Principles

- **I1 One build output.** One `schema.json` (generated, embedded, served by GetSchema), one
  `metadata.json`, one `surface.json`, one plugin, one SDK. No build flag, no "fragment", no "merged".
- **I2 Backend-blind surface.** No token, module, type, property, id, import id, config key,
  description, enum or error message names a backend, a wire path, a URL version, `Dto`, "Integration
  API", "private", "official", "classic" or "v2".
- **I3 A backend move changes nothing public.** Re-routing a kind (for example `acl:Ipv6Rule` from v2
  to the official API once Network serves IPv6 ACL rules) changes only its `api` field in
  `surface.json`. Its token and the schema bytes stay the same; its id format stays the same when its
  identity is `uuid` (§3.1).
- **I4 Generated, not hand-coded.** Every rule is a gen pass driven by data. `mappings.yaml` owns the
  public naming of every kind, model kinds included. `kinds.yaml` owns only source facts: where a
  model kind comes from and how its wire maps. An unmapped entity fails the build.
- **I5 Deterministic.** The pinned spec plus the pinned model (both digest-verified) plus the editorial
  YAML give byte-identical artifacts.
- **I6 One lifecycle contract.** Site handling, import forms, id format, enum typing, data-source
  coverage and error wording are the same for every kind. Where a capability still differs between
  framework and engine kinds, the difference is named as a capability, in user terms, and is on the
  follow-up list (§10).

### 1.1 Layers (unchanged, restated)

`dispatch` routes by membership in `surface.json` (engine) or else to the framework (`metadata.json`).
`engine` knows Kinds, not wire formats. `binding/{official,v2,classic}` know wire formats, not Pulumi.
`controller` is the one client (TLS, `X-API-Key`, 429 retry, site resolution). `TestLayerBoundaries`
keeps the imports honest. The only change is that the token namespace no longer carries the routing:
`surface.go` loses its `PrivateTokenPrefix` and "official kind in the private module" checks, and
`Binding.API()` stays only as an internal routing and log label.

---

## 2. Tokens

### 2.1 Grammar

`unifi:<module>:<Name>`. No API-version segment: the API version is the package semver. `<module>` is
from a closed list in `docs/api-standards.yaml`:

| module | domain |
|---|---|
| `index` (package root) | controller-wide reads: application info, sites, countries |
| `network` | LAN/VLAN networks, WANs |
| `wifi` | Wi-Fi broadcasts (SSIDs), AP groups |
| `firewall` | zones, policies, matching lists, app blocks |
| `acl` | switch ACL rules and their ordering |
| `dns` | DNS records and forward domains |
| `qos` | QoS rules, bandwidth profiles |
| `dpi` | DPI application catalogue |
| `vpn` | VPN servers, site-to-site tunnels |
| `client` | clients, client groups, hotspot vouchers |
| `device` | adopted and pending devices, switch stacks, LAGs, tags |
| `system` | per-site settings singletons, RADIUS profiles |

Regex (TokenGrammar): resources and types
`^unifi:(index|network|wifi|firewall|acl|dns|qos|dpi|vpn|client|device|system):[A-Z][A-Za-z0-9]*$`,
functions the same with `[a-z][A-Za-z0-9]*`. Python: `import pulumi_unifi as unifi`,
`unifi.dns.ARecord(...)`, `unifi.acl.RuleOrdering(...)`, `unifi.list_sites()`.

### 2.2 Naming rules (each is a gen rule)

- **R1 Module** is derived from the spec path family or the model kind through a new `mappings.yaml
  modules:` table keyed by path prefix (`/dns/` → dns, `/traffic-matching-lists` → firewall,
  `/acl-rules` → acl, `/switching/`, `/devices`, `/pending-devices` → device, `/hotspot/vouchers` →
  client) or by model kind (`apgroups` → wifi, `Setting.ntp` → system). No module found → build error.
- **R2 No repeated module word.** A name starting with its module word drops it: `FirewallPolicy` →
  `firewall:Policy`, `DnsForwardDomain` → `dns:ForwardDomain`.
- **R3 Variants are `<Variant><Concept>`.** `mappings.yaml resources.entityConcepts` (replacing
  `entityPrefixes`) gives the concept per collection: dns → `Record`, acl → `Rule`, wifi → `Broadcast`,
  networks → `Network`, traffic-matching lists → `MatchingList`. The variant is PascalCase of the
  discriminator value, with `variantNames:` overrides where the wire value reads badly
  (`IPV4_ADDRESSES: Ipv4`). A variant that already ends with the concept is not suffixed again
  (`A_RECORD` → `ARecord`).
- **R4 Singletons** are `<Thing>Settings` for a settings section and `<Concept>Ordering` for an order.
- **R5 Functions** are `get<Resource>` (input `id`) and `list<Plural>`, in the resource's module. A
  getter is per variant exactly when the spec's read response is split by variant; otherwise one shared
  getter (`firewall:getMatchingList`). A function that returns many items is `list*`, never `get*`.
  Every resource has a getter that returns it (§6.3).
- **R6 Acronyms are Pascal case:** Acl, Ip, Ipv4, Ipv6, Mac, Dns, Dpi, Wan, Vpn, Mdns, Lag, Iot, Ntp,
  Qos, Radius (the existing `functions.acronymFixups` table moves to the top level and applies to every
  name).
- **R7 Types** go through a new `pass_type_rename.go`: strip `GetIntegration`, `Integration`, `Dto`,
  `Get`; apply R6; place a type in the module of its referrers when they share one, else in `index`. A
  collision is a build error.

### 2.3 Resources (state-bearing; every row is aliased, §2.5)

| current token | new token |
|---|---|
| `sites/v1:AclRuleIpv4` | `acl:Ipv4Rule` (also aliases `sites/v1:TrafficMatchIpv4`) |
| `sites/v1:AclRuleMac` | `acl:MacRule` (also aliases `sites/v1:TrafficMatchMac`) |
| `sites/v1:AclRuleOrdering` | `acl:RuleOrdering` |
| `network:AclRuleIpv6` (built, not served) | `acl:Ipv6Rule` |
| `sites/v1:DnsARecord` | `dns:ARecord` |
| `sites/v1:DnsAaaaRecord` | `dns:AaaaRecord` |
| `sites/v1:DnsCnameRecord` | `dns:CnameRecord` |
| `sites/v1:DnsMxRecord` | `dns:MxRecord` |
| `sites/v1:DnsSrvRecord` | `dns:SrvRecord` |
| `sites/v1:DnsTxtRecord` | `dns:TxtRecord` |
| `sites/v1:DnsForwardDomain` | `dns:ForwardDomain` |
| `sites/v1:FirewallPolicy` | `firewall:Policy` |
| `sites/v1:FirewallZone` | `firewall:Zone` |
| `sites/v1:TrafficMatchIpv4Addresses` | `firewall:Ipv4MatchingList` |
| `sites/v1:TrafficMatchIpv6Addresses` | `firewall:Ipv6MatchingList` |
| `sites/v1:TrafficMatchPorts` | `firewall:PortMatchingList` |
| `sites/v1:ManagedNetworkGateway` | `network:GatewayNetwork` |
| `sites/v1:ManagedNetworkSwitch` | `network:SwitchNetwork` |
| `sites/v1:ManagedNetworkUnmanaged` | `network:UnmanagedNetwork` |
| `sites/v1:WifiBroadcastStandard` | `wifi:StandardBroadcast` |
| `sites/v1:WifiBroadcastIotOptimized` | `wifi:IotOptimizedBroadcast` |
| `network:ApGroup` | `wifi:ApGroup` |
| `network:FirewallAppBlock` | `firewall:AppBlock` |
| `network:NetworkMembersGroup` | `client:MemberGroup` (D2) |
| `network:QosRule` | `qos:Rule` |
| `network:UserGroup` | `qos:BandwidthProfile` (D2) |
| `network:SettingNtp` | `system:NtpSettings` |

26 served resources (19 framework, 7 engine when built; all 26 engine-served since contract-first.md §8 step 4) plus the unserved `acl:Ipv6Rule`. The old module name
`network` is reused for the networks domain, so `TestAliasesNeverShadow` (§9) forbids any live token
from equalling any alias: `unifi:network:ApGroup` can never come back as a live token.

### 2.4 Functions (no state; Pulumi has no function aliases, so these are pure renames)

| current (`sites/v1:` unless shown) | new |
|---|---|
| `info/v1:getInfo` | `index:getApplicationInfo` (as built, §14.1; `index:getInfo` until the naming review) |
| `listSiteOverviews` | `index:listSites` |
| `countries/v1:getCountry` | `index:listCountries` |
| `dpi/v1:getDpiApplication` | `dpi:listApplications` |
| `dpi/v1:getDpiApplicationCategory` | `dpi:listApplicationCategories` |
| `getDnsARecord` / `getDnsAaaaRecord` / `getDnsCnameRecord` / `getDnsMxRecord` / `getDnsSrvRecord` / `getDnsTxtRecord` | `dns:getARecord` / `getAaaaRecord` / `getCnameRecord` / `getMxRecord` / `getSrvRecord` / `getTxtRecord` |
| `getDnsForwardDomainPolicy` | `dns:getForwardDomain` |
| `listDnsPolicies` | `dns:listRecords` (the site's DNS records and forward domains; `dns:listPolicies`, after UniFi's umbrella term "DNS policies", until the naming review, §14.1) |
| `getFirewallPolicy` / `listFirewallPolicies` | `firewall:getPolicy` / `firewall:listPolicies` |
| `getFirewallZone` | `firewall:getZone` |
| `getTrafficMatchingList` / `listTrafficMatchingLists` | `firewall:getMatchingList` / `firewall:listMatchingLists` |
| `getIpAclRule` / `getMacAclRule` / `listAclRules` | `acl:getIpv4Rule` / `acl:getMacRule` / `acl:listRules` |
| `getGatewayManagedNetworkDetails` / `getSwitchManagedNetworkDetails` / `getUnmanagedNetworkDetails` | `network:getGatewayNetwork` / `getSwitchNetwork` / `getUnmanagedNetwork` |
| `listNetworksOverviews` / `listWansOverviews` | `network:listNetworks` / `network:listWans` |
| `getStandardWifiBroadcastDetail` / `getIotOptimizedWifiBroadcastDetail` / `listWifiBroadcasts` | `wifi:getStandardBroadcast` / `wifi:getIotOptimizedBroadcast` / `wifi:listBroadcasts` |
| `listVpnServers` / `listSiteToSiteVpnTunnels` | `vpn:listServers` / `vpn:listSiteToSiteTunnels` |
| `getWiredClientDetails` / `getWirelessClientDetails` / `getVpnClientConnectionDetails` / `getTeleportClientConnectionDetails` | `client:getWiredClient` / `getWirelessClient` / `getVpnClient` / `getTeleportClient` |
| `listConnectedClientOverviews` | `client:listClients` |
| `getVoucher` | `client:getVoucher` |
| `getAdoptedDeviceDetail` / `listAdoptedDeviceOverviews` | `device:getDevice` / `device:listDevices` |
| `pending-devices/v1:listPendingDevices` | `device:listPendingDevices` |
| `listDeviceTags` | `device:listTags` |
| `getSwitchStack` / `listSwitchStacks` | `device:getSwitchStack` / `device:listSwitchStacks` |
| `getLocalLagGlobal` / `getMcLagGlobal` / `getSwitchStackLagGlobal` / `listLags` | `device:getLocalLag` / `getMcLag` / `getSwitchStackLag` / `listLags` |
| `getMcLagDomain` / `listMcLagDomains` | `device:getMcLagDomain` / `device:listMcLagDomains` |
| `listRadiusProfileOverviews` | `system:listRadiusProfiles` |

These are the 50 functions of today, renamed. New, for the engine kinds (§6.3): `wifi:getApGroup`,
`firewall:getAppBlock`, `client:getMemberGroup`, `qos:getRule`, `qos:getBandwidthProfile`,
`system:getNtpSettings`, `acl:getRuleOrdering`: 57 functions (as built, 59: the matching list's
get-one is split by variant, §14.1).

Every getter's id input is `id` (today `dnsPolicyId`, `aclRuleId`, `wifiBroadcastId`, ...). The
framework's path parameter is mapped in gen: the `{param}` name in `openapi_generated.yml` and the
crudMap is rewritten to `{id}` by the same pass that renames the input, so the two cannot drift.

### 2.5 Aliases

`pass_aliases` derives aliases automatically: every resource gets its pre-rename token (the token it
had in the last committed `tokens.txt`) as an alias, and keeps that token's own aliases (the
`TrafficMatch*` chain). The explicit `aliases:` block in `mappings.yaml` is kept only for history the
derivation cannot see. For model kinds the derivation uses `unifi:network:<old kinds.yaml token>`.

### 2.6 Types

Types are renamed by R7, not by a hand table. So the renames are reviewable without committing the
schema, `tokens.txt` gains `type:` lines (all types, generated, sorted); the diff of that file in the
commit is the old→new type table. Examples of the effect: `GetIntegrationDnsARecordDto` →
`dns:ARecordResult` (a getter's result type is `<Resource>Result`, in its resource's module),
`IntegrationAclRulePageDto` → `acl:RulePage` (until the envelope fix, §11), `ACLRuleAction` → `acl:RuleAction`,
`IPv4Matching` → `firewall:Ipv4Matching`, `WANOverview` → `network:WanOverview`, `MDNSFilteringConfiguration`
→ `MdnsFilteringConfiguration`. Collapsing the seven one-field `*EntityMetadata` types is a follow-up
(§10).

---

## 3. Ids, import ids, references

### 3.1 One id rule, held as kind data

The id is the object's canonical identity with **no prefix**. Every engine kind declares
`identity:` in `kinds.yaml` (framework kinds are always `uuid`):

- `uuid`: the controller-minted UUID (the official `id`, stored by the controller as `external_id`).
  Allowed only with a measured `source:` showing the field is server-minted and stable. The research
  id table records it for ACL rules (equal on both sides), sites, networks and v2 AP groups.
- `objectId`: the 24-hex controller object id. **The default** until a kind is measured, so a wrong
  `uuid` claim cannot be made by omission.
- `site`: singletons. The id is the resolved site UUID (`acl:RuleOrdering`, `system:NtpSettings`).

`kinds.yaml idField:` names the wire field that carries the identity (`_id`, `id` or `external_id`).
The binding maps the canonical id to the wire id (through the list-and-filter lookup v2 and classic
already use where there is no item GET); the engine knows only "an id of this Kind". Gen checks every
`identity: uuid` claim against the model (the field must exist on the kind) and fails otherwise.

`storedAPIs`, `otherAPI`, the id role of `Binding.API()` and the reserved `mac:` prefix are deleted.

I3 for ids: a kind moving between backends keeps its id format when its identity is `uuid`, because
both backends carry the same UUID. An `objectId` kind moving to the official API would change id
format; `TestBackendMoveKeepsSurface` therefore reports every served `objectId` kind that has an
official twin, and the move of such a kind must carry a measured `uuid` identity first.

### 3.2 What changes

| kind | id today | id after |
|---|---|---|
| framework kinds | bare UUID | unchanged |
| `acl:RuleOrdering` | `official:<siteUUID>` | `<siteUUID>` |
| v2 kinds | `private:<_id>` | `<uuid>` where measured, else `<_id>` |
| classic `qos:BandwidthProfile` | `private:<_id>` | `<_id>` |
| `system:NtpSettings` | `private:<_id>` | `<siteUUID>` (now `keyedBySite`) |

### 3.3 Migration

- `engine.ResolveID(kind, id)` accepts the canonical form and the legacy forms `private:<x>` and
  `official:<x>`. For a legacy `private:<_id>` on a `uuid` kind it looks the object up by wire id and
  returns the canonical id; for a legacy NtpSettings id it resolves the site that owns the document.
- Read returns the canonical id, so `pulumi refresh` rewrites state in place. Diff, Update and Delete
  keep accepting legacy ids until at least 1.0 (Pulumi cannot change an id in an Update response).
- With the aliases (§2.5), an existing stack moves to the new token and the new id with no replace.
  Migration guidance (docs/site/migration.md): "run `pulumi refresh` once to normalize ids".
- `acl:RuleOrdering.orderedRuleIds` (formerly `orderedAclRuleIds`, still read from state) already hold rule UUIDs; nothing changes there.

### 3.4 Import, one convention

`pulumi import <token> <name> <X>`, where X is the canonical id, a legacy prefixed id (normalized), the
natural key for kinds that have one, or, for singletons, the site name or UUID (the legacy `ntp` is
still accepted for NtpSettings). Natural key: a required `name` input by default, `naturalKey:` in
`kinds.yaml` overrides for engine kinds. This holds for **every** kind: for framework tokens, the
framework glue (`provider/pkg/provider/import.go`) resolves a required `name` before the framework's
Read, through one paged list of the crudMap collection path (the derivation `coalesceDiscriminatedCRUD`
already uses), matched within the token's variant (its pinned discriminator); no framework kind has
another natural key, so `mappings.yaml` has no override. Error:
`import id "X" is not the id or name of a <Resource>` (with the names it found).

### 3.5 Cross-kind references

Every reference property takes the canonical id of the resource it references (for example
`firewall:AppBlock.networkIds` takes `network:*Network` ids). `kinds.yaml idRefs: [{field, kind}]`
records the referenced kind; the binding translates to `_id` on the wire through that kind's identity
lookup (cached per Configure), and gen writes the description "The ids of `<Resource>` resources."
Lint: a model-kind field named `*_id`/`*_ids` (or an array of them) without an `idRefs` entry or an
explicit `opaque: true` with a measured `source:` fails gen. Today that decides `qos:Rule`
`source.networkIds` and `firewall:AppBlock` `networkIds`/`clientMacs` (MACs are `opaque`); each needs a
live probe in the build step.

---

## 4. Config

| key | decision | description |
|---|---|---|
| `apiKey` (env `UNIFI_APIKEY`, secret) | Kept; **required for every resource and function**. | "API key for the UniFi console (Network → Settings → Integrations)." |
| `apiHost` (env `UNIFI_API_HOST`) | Kept. | "Host[:port] of the UniFi console." |
| `siteId` (env `UNIFI_SITEID`, default `default`) | Kept under its name (a rename would break config for nothing). One meaning: a site name or UUID, resolved once by `controller.SiteResolver` for **every** kind. Dispatch resolves it in Configure and passes the UUID to the framework; a per-resource or per-function `siteId` is resolved through the same resolver in the framework pre-request callback. (Since contract-first.md step 3 every function is the engine's, which resolves the call's site, else the provider's, through the same resolver.) | "Site name or id (default `default`)." |
| `allowInsecure` (env `UNIFI_ALLOW_INSECURE`) | Kept; same behaviour for every kind. The framework's insecure transport is built from the controller transport, which retries 429 on both TLS paths. | "Skip TLS certificate verification (self-signed console certificates)." |
| `networkBaseUrl` | **Removed** from schema and code, with the keyless pre-wizard path. The private e2e tier boots a fresh controller, sets it up headlessly (`test/live/uosboot`), mints a key and runs through the authenticated edge. | n/a |

Per-resource `siteId`: every site-scoped resource and function gets the same optional `siteId` input
(replaceOnChanges on resources, from `mappings.yaml descriptions.inputs.siteId`). Engine kinds gain it
through gen from the kind's site scope; on functions it stops being required. As built, dispatch is
where it meets the one resolver for every kind: Check canonicalizes a resource's `siteId` to the site's
id (an unknown site is a check failure), Diff compares the ids (a state holding the name is no change)
and the effective sites (a `siteId` set, on one side only, to the site the resource is on is no move:
the site its outputs recorded, else, for a state written before the outputs carried it, the provider's
site, by name or id), and Invoke resolves a function's; the engine scopes every binding call of a resource to its site, and
the framework falls back to the provider's resolved site when the input is absent. (Every function is
the engine's since contract-first.md step 3: a function without `siteId` reads the provider's site.)

`dispatch.officialErr` is deleted; a missing key has one error for every kind (§5).

---

## 5. Messages

### 5.1 Rewording

| today (location) | new |
|---|---|
| `... is not served by this build of the provider (private kinds: ...); build with PRIVATE=1` (dispatch.go:245) | Branch deleted: every schema token is served. Anything else gets the standard unknown-resource-type error. |
| `a UniFi API key is required for the official resources` (dispatch.go:222, official.go) | `unifi:apiKey (or UNIFI_APIKEY) is required` |
| version guard (guard.go:47) | §5.2 |
| `stored id %q does not name the %s API (want %s%s)` (engine.go:96) | `%q is not a <Resource> id` |
| `import id %q names another API; ...` (engine.go:657,665) | `import id %q is not the id or name of a <Resource>` |
| variant flip `... it is served by an official resource now` (engine.go:570) | `this object is now a <OtherResource>; remove it from state and import it as <OtherResource>` |
| `is not a classic object id (24 hex digits)` (classic.go:253) | `%q is not a <Resource> id` |
| `no binding serves the %s API`, `the official binding serves only singletons keyed by their site` | `internal error: <Resource> cannot be served`, detail at `logging.V(3)` |

`<Resource>` is the user-facing type name (`dns:ARecord`), never a backend.

### 5.2 The version guard

The guard stays: some kinds are coupled to the pin's Network version. It becomes kind data:
`surface.json` carries `versionPolicy: exact` on every kind whose source has no compatibility
guarantee (gen sets it for every model-sourced kind; the decision is a property of the kind's source,
not a name shown to the user). `Kind.IsPrivate()` is replaced by `Kind.VersionPolicy`. Message:

> This provider release supports UniFi Network 10.4.57; the console runs X. These resources are
> unavailable on it: `<tokens>`. Use a provider release that matches the console's Network version.

Kinds without `versionPolicy: exact` get the same first sentence as a warning diagnostic. Each
version-coupled resource's description gains "Supported on UniFi Network 10.4.57.", and
`docs/site/compatibility.md` gets one supported-version line. The error-versus-warning severity is the
one remaining visible difference between kinds, and it is described by capability.

---

## 6. Behaviour parity in this step

### 6.1 Model kinds enter the same pass pipeline

One `pulumi-gen-unifi schema -spec <spec> -model <model.json>`. Model kinds are converted to schema
entries first and then go through the same editorial passes as spec kinds (token and type rename,
descriptions, enum, outputOnly, aliases, siteId). The `private` subcommand, the fragment and the merge
are deleted. `kinds.yaml` keeps source facts only (model kind, `api`, `servedFrom`, measured
`verbs:`/`listPath:`/`itemGet:`, wire overrides, `identity:`, `idField:`, `idRefs:`, `hidden:`,
`names:`); its `token:` entries move to `mappings.yaml`. The Go package `provider/pkg/private` is
renamed `provider/pkg/uosmodel` (named for its role) and `TestLayerBoundaries` follows.

### 6.2 Field shape of model kinds (data in `kinds.yaml`)

- Closed value sets become Pulumi enum types and go through `pass_enum` (naming, dedupe); no more
  "One of ..." strings as typing.
- `hidden:` drops `attrHiddenId`, `attrNoDelete` (internal controller flags).
- `outputOnly:` for `predefined`, `originId`, `originType`, `externalId` (where `externalId` is the
  identity, it is the id and not a property at all).
- `forWlanconf`: hidden until a probe shows what a user would set it for; then renamed through
  `names:`.
- `qos:Rule.index` stays an input, documented as the rule's position, until the model shows a QoS
  ordering route; then it becomes output-only with a `qos:RuleOrdering` singleton, matching
  `acl:RuleOrdering` (follow-up, §10).
- Every description is written in domain terms in `mappings.yaml descriptions.resources`, for every
  token. The private-gen template (`A \`apgroups\` object ... private API`) is deleted.

### 6.3 Data sources for every resource

Every resource has a getter (R5). For engine kinds, gen emits `get<Name>(id | natural key, siteId?)`
(singletons: `get<Name>(siteId?)`) and dispatch routes Invoke to `engine.Read`. List functions for
engine kinds wait for the list-envelope fix (§10) so list shapes are not split two ways. (As built,
singletons take a required `id` too, and dispatch routes to `engine.Get`: §14.1.)

### 6.4 One naming rule for `name`

The `autoNameMap` for `firewall:Policy`/`firewall:Zone` is removed: `name` is required on every kind
that has it, as the spec says, and natural-key import relies on user-chosen names. Encoded as one gen
rule (no autonaming), not a pulschema accident.

### 6.5 Drop semantics

"A property removed from the program returns to the controller default on the next update" is stated
once, in one shared description paragraph, **only on kinds where it holds** (engine kinds today).
`test-live` gains one drop case on a framework kind (`dns:ARecord`); if the framework diverges, the
follow-up is that dispatch applies the engine's default fill to framework kinds too.

### 6.6 Shared description paragraphs

Gen writes one import paragraph (§3.4) on every resource, one adopt/release paragraph on every
singleton ("Creating it adopts the site's existing settings; destroying it leaves them as they are"
with the per-kind restore rule from kind data), and the version sentence (§5.2). Package description
(schema, pyproject, README): "Manage UniFi Network (networks, Wi-Fi, firewall, ACLs, DNS, QoS, ...)
with Pulumi." DNS descriptions lose "managed via the UniFi DNS policy API".

---

## 7. One build

### 7.1 Makefile

- Remove `PRIVATE`, `PRIVATE_MODEL_DEP`, `PRIVATE_MODEL_ARG`, `UNIFI_REQUIRE_PRIVATE_SDK`.
- `make fetch` fetches the spec and the model (§7.3). `generate_schema` always depends on `$(SPEC)` and
  `$(UOS_MODEL)`; `Generate(nil, ...)` is an error: "the pinned UniFi OS Server model is required
  (make fetch)".
- `private-check` becomes `model-check` (same tests, now part of the default build's inputs check).
- `test-live`, `test-e2e-private` and `test-e2e-edge` build the one plugin and SDK. `test-e2e-private`
  becomes the engine-kind driver on a fresh headless boot through the edge (the pre-wizard mode is
  deleted); its name is kept as an alias for one release and then folded into `test-live`.
- The plugin embeds four generated files: `schema.json`, `metadata.json`, `openapi_generated.yml`,
  `surface.json`.

### 7.2 Committed versus generated (licence)

The unified schema carries field names derived from the model, so it is **generated and gitignored,
never committed**, exactly like the SDK. The output is still one schema; what changes is which facts
the repo commits to review it:

| committed | content | gate |
|---|---|---|
| `provider/pkg/gen/testdata/spec-stage.golden.json` (moved from `provider/cmd/pulumi-resource-unifi/schema.json`) | Byte golden of the spec-derived stage, before model kinds are added. An internal test fixture: never embedded, served or published. | `TestSpecStageMatchesGolden` (model-free, fast) |
| `provider/cmd/pulumi-resource-unifi/metadata.json` | Spec-only CRUD map, as today. | `TestMetadataMatchesGolden` |
| `provider/pkg/gen/testdata/tokens.txt` | **One** inventory: every resource, function and type token of the unified schema (our editorial names). `provider/pkg/private/testdata/tokens.txt` is deleted. | model-free: stage tokens ∪ `mappings.yaml` model-kind tokens == tokens.txt; with the model: unified schema tokens == tokens.txt |
| `provider/pkg/uosmodel/testdata/digests.txt` | SHA-256 of `model.json`, the unified `schema.json` and `surface.json`. Hashes only. | `model-check`, and a cheap `model-verify` |

`TestNoUbiquitiArtifacts` changes its schema rule from "JSON naming a `unifi:network:` token" to "JSON
naming any model-sourced token from `mappings.yaml`" (tokens.txt is text and exempt by type). For
reviewers, `make surface-diff` builds the base and head schemas locally and prints a semantic diff;
nothing it writes is tracked.

### 7.3 The model as a pinned input

- Pins: `uos/pin.env` (URL, size, SHA-256, Network version, the tie to `openapi/pin.env`);
  `digests.txt` holds the expected `model.json` SHA-256.
- Cache outside the repo: `${XDG_CACHE_HOME:-~/.cache}/pulumi-unifi/model/<model-sha256>.json`.
  Resolution order: `UOS_MODEL=<path>` (verified) → cache hit (verified) → the installer
  (`UOS_INSTALLER=<path>` or `uos/fetch.sh`), extract, verify, write the cache. `build/uos/model.json`
  is a copy of the cache entry, gitignored.
- New `make build` prerequisite: the first build on a machine downloads the 875 MB installer once
  unless a model is supplied or cached. CLAUDE.md and the installation docs say so.
- CI: a `model` job restores `actions/cache` keyed `uos-model-<model-sha256>`; on a miss it downloads
  the pinned installer from the vendor URL, verifies, extracts, verifies the model digest and saves.
  Later jobs restore by the same key and re-verify. The model, installer and schema are never uploaded
  as workflow artifacts. Fork PRs: D3.

### 7.4 Follow-up option: one input

`uos/pin.env` already ties the installer's own `integration.json` to `SPEC_SHA256`. Sourcing the spec
from the installer would make the installer the single pinned codegen input and drop the beezly fetch.
Not in this step (it changes the spec provenance story), recorded as an option.

### 7.5 Determinism and schema-delta

- Determinism gate unchanged: `make generate` twice, no diff; the unified-schema digest proves the same
  bytes on every machine for the same pins.
- `TestNoModelIsGolden` and every PRIVATE=0 byte-identity assertion are deleted, replaced by
  `TestGenerateRequiresModel` and the digest.
- `make schema-delta` runs on the unified schema. Its base is built by `scripts/base-schema.sh` (a
  `git worktree` at the base, `make generate_schema` with the base's own pins; models cached by digest).
  For the transition commit only, the base is the committed spec-only golden. New delta classes, each
  failing unless acknowledged (then a `CHANGELOG ## [Unreleased] ### Breaking` bullet; since
  2026-11-30 a breaking marker in the commits, docs/RELEASING.md): `removed-resource` (neither live
  nor aliased), `removed-function`, `renamed-type` (aggregated), `removed-config`, plus informational
  `module-moved`. The existing alias-aware comparison already checks required inputs, removed outputs,
  narrowing and replaceOnChanges across a rename.
- The contract gates (TokenGrammar, ContractLint, the standards bijection, schema-delta) now see every
  kind; until now they never saw the model kinds. With `UNIFI_REQUIRE_UOS_MODEL=1` in CI a skipped
  unified gate is a failure.

---

## 8. Build order (one build step, seven commits)

Every commit runs: `make test`, `make schema-check`, `make model-check UOS_INSTALLER=...`, determinism
(`make generate` twice, no diff), `make test-mock`, `make test-live UOS_INSTALLER=... PULUMI=...`,
`make test-e2e-private` (same vars), on the committed tree.

1. **`build!: one generate path`.** Remove PRIVATE; model in `fetch`; one gen command; move the stage
   golden; one tokens.txt and digests; delete TestNoModelIsGolden; CI model cache and base-schema
   script. **Risk:** at PRIVATE=1 the framework was handed the spec-only schema; it must now accept the
   unified schema, which holds engine tokens with no crudMap entry. If it does not, gen writes a
   gitignored internal `framework.schema.json` (the spec stage) for the framework only; it is never
   served, and a test asserts GetSchema serves `schema.json`.
2. **`feat(gen)!: domain modules`.** `modules:` table, R1-R7, `pass_type_rename.go`, automatic aliases,
   the function renames and `id` inputs, removed autonaming, rewritten `api-standards.yaml` and
   TokenGrammar, the leak lint (§9.1) with its ratchet allowlist.
3. **`feat(engine)!: one id scheme`.** `identity:`/`idField:`, `ResolveID` with legacy forms, singletons
   keyed by site, removed surface prefix checks and `storedAPIs`, `versionPolicy`, reworded messages.
4. **`feat(dispatch)!: one connection model`.** apiKey required everywhere, `networkBaseUrl` removed,
   one SiteResolver for all kinds, insecure transport with 429 retry, natural-key import for framework
   kinds, engine-kind getters, optional function `siteId`.
5. **`feat(uosmodel)!: model kinds follow the shared rules`.** Enums, `hidden`/`names`/`outputOnly`,
   `idRefs` and its lint, descriptions from mappings, per-kind `siteId`, CheckTwinVariants extended to
   property-name parity with the official siblings (a `names:` map is the fix-up), so an `acl:Ipv6Rule`
   moved to the official API keeps its property names too.
6. **`docs: one provider`.** README, docs/site (one config table, one id/import convention, one module
   map, `import pulumi_unifi as unifi`), CLAUDE.md (one build; corrected counts: 19 framework + 7
   engine = 26 resources; 57 functions), private-binding.md status lines pointing here, the corrected
   note in `docs/reviews/01-pulumi-best-practices.md:287` (the missing passphrase is the nested-union
   collapse, not the spec).
7. **`test(e2e): migration proof`.** Drivers on the new tokens; a stack created by the pre-change plugin
   (old tokens, `private:`/`official:` ids) moves with `pulumi up` on the new plugin with no replaces,
   then `pulumi refresh` normalizes the ids; import from a legacy id, from an id and from a natural key.

---

## 9. Test plan

### 9.1 The generated-surface lint (`TestPublicSurfaceNoLeak`, in `make test` over the unified schema, and over the spec stage when no model is present)

It walks every token, module, type name, property name, enum name and value name, config key,
description (resource, property, function, type, config, package) and the package metadata, and fails
on:

- a token that does not match the TokenGrammar regex (§2.1), or a module not in `api-standards.yaml`;
- a URL version anywhere in a token or module (`/v\d`, `v\d+:`);
- a backend or codegen word in a token, module, type or property name: `private`, `official`,
  `classic`, `integration`, `dto`, `rest`, `uos`, a standalone `v2`, a `Get`/`List` type prefix, a
  `Page`/`PageDto` type suffix;
- in any description: `private`, `official`, `Integration API`, `PRIVATE`, `binding`, `Dto`, a
  backtick-quoted wire path (`` `[a-z-]+/[a-z]` ``), `/proxy/`, `/v1/`, `rest/`, a stored-id prefix
  (`private:`, `official:`), or a leading HTTP-verb summary (`Create `, `Get `, `List `, `Update `,
  `Delete `);
- an object type whose only property is its discriminator;
- a list function whose result type holds anything but its items (one required list, `items`: no
  `count`/`totalCount`/`offset`/`limit`, no `data`);
- a resource input that is a const discriminator.

The last three are real defects that this step does not fix (§10). They are listed in
`provider/pkg/gen/testdata/leak-allowlist.txt` (one `rule token` per line, sorted); the test fails on
any violation not in the file **and on any line in the file that no longer violates**, so the list can
only shrink and every fix must delete its line. No other rule may be allowlisted.
**Since 2026-12-01 only the const discriminator inputs remain** (the allowlist is now
`provider/pkg/contract/testdata/leak-allowlist.txt`): the page envelopes are fixed (owner decision
P1, §11), and a fixed class leaves the allowlistable rules, so `page-envelope` and
`discriminator-only` can never be listed again (`TestPageEnvelopeNeverAllowlisted`).

### 9.2 Other new tests

- `TestNoBackendInMessages`: scans string literals passed to `fmt.Errorf`, `status.Errorf` and
  diagnostics in `dispatch`, `engine` and `binding/*` for the description word list; internal-error
  details at `logging.V(3)` are exempt.
- `TestAliasesNeverShadow`: no live token equals any alias.
- `TestBackendMoveKeepsSurface` (I3): regenerate with a perturbed `api` for every engine kind and with
  `acl:Ipv6Rule` rerouted; `schema.json` must be byte-identical, only `surface.json` routing may
  differ; reports served `objectId` kinds with an official twin (§3.1).
- `TestLegacyStoredIDs`: Read, Diff, Update and Delete accept `private:`/`official:` ids; Read returns
  the canonical id; import accepts an id, a legacy id, a natural key, or a site for singletons.
- `TestEveryResourceHasGetter`: every resource has a getter that returns it (R5).
- `TestReferenceFieldsClassified`: every model-kind `*_id(s)` field has `idRefs` or `opaque` (§3.5).
- `TestIdentityClaimsMeasured`: every `identity: uuid` names an existing field and carries a `source:`.
- `TestOneBuildOutput`: the Makefile defines no `PRIVATE`; the plugin embeds exactly the four files of
  §7.1; GetSchema returns the embedded `schema.json`.
- `TestGenerateRequiresModel`: gen without a model fails with the §7.1 message.
- `TestOneSiteResolver`: a framework resource and an engine resource given the same site name resolve
  to the same UUID through one resolver (Prism mock plus a stub site list).

### 9.3 Kept, now over every kind

`TestSpecStageMatchesGolden` (renamed), `TestMetadataMatchesGolden`, `TestTokenSetMatchesGolden` (now
with types), `TestContractLint`, `TestStandardsInventoryMatchesGolden`, `CheckTwinVariants`,
`TestLayerBoundaries`, `TestNoKeyOnCommandLine`, `TestNoUbiquitiArtifacts` (new schema rule).

### 9.4 Live

`make test-live` (gRPC, CLI and edge drivers on one fresh headless boot) on the new tokens, plus the
migration proof of step 7 and the framework drop case of §6.5. `make test-e2e-private` drives the engine
kinds through the edge with the minted key.

---

## 10. Breaking changes

There is no release yet (Phase 5 pending); all of these land before the first release, gated by
the contract delta (`make contract-delta`, formerly `make schema-delta`). They were acknowledged
as bullets under `CHANGELOG ## [Unreleased] ### Breaking`; since 2026-11-30 the commits declare a
breaking change (a `!` or a `BREAKING CHANGE:` footer, docs/RELEASING.md), semantic-release writes
the release notes onto the GitHub Release, and the migration guidance is docs/site/migration.md.

1. **Tokens and modules.** Every resource token moves to a domain module (§2.3). State migrates through
   aliases with no replace. Programs must use the new modules and classes: `pulumi_unifi.sites.v1`,
   `pulumi_unifi.pending_devices.v1` and the other versioned packages are gone.
2. **`pulumi_unifi.network` changes meaning**: it now holds networks, not the former model kinds.
3. **Functions renamed** (§2.4); getter id inputs renamed to `id`; `getCountry`/`getDpiApplication*`
   become `list*`.
4. **Types renamed and moved** (R7); affects code naming input or output classes.
5. **Ids** lose the `private:`/`official:` prefixes; measured v2 kinds switch to their UUID;
   `system:NtpSettings` is keyed by site. Legacy ids are still accepted; run `pulumi refresh` once.
6. **Config**: `networkBaseUrl` removed; `apiKey` required for every resource and function; `siteId` is
   a name or UUID everywhere (a behaviour change for framework kinds).
7. **Model kinds**: string → enum narrowing; `attr*` removed; `predefined`, `origin*`, `externalId` stop
   being inputs; optional `siteId` added.
8. **Required inputs**: `name` becomes required on `firewall:Policy` and `firewall:Zone`.
9. Additive: `siteId` optional on functions; seven new getters.

## 11. Follow-ups (not in this step)

Each is a shape fix, not a backend leak, and each removes lines from the leak allowlist when it lands:

- flatten nested `oneOf` types that collapse to `{type}` (Wi-Fi security, the network reference,
  matching-list items, firewall policy action and filters, ACL endpoints), with secret passphrases;
- hide const discriminator inputs (inject the constant into the body);
- unwrap page envelopes into `{items}`, then list functions for engine kinds. **Envelopes done
  (owner decision P1, option a, 2026-12-01):** every list returns its `<Singular>Page` with one
  field, `items` (formerly `data`; `count`, `totalCount`, `offset` and `limit` removed), the 21
  `page-envelope` allowlist lines are gone and the rule can no longer be allowlisted; the missing
  official lists landed with it (`firewall:listZones`, `client:listVouchers`, §14.2). A breaking
  change, released as 0.2.0 (docs/site/migration.md). List functions for the engine kinds remain;
- collapse the seven `*EntityMetadata` types into one `EntityMetadata {origin: Origin}`;
- `qos:RuleOrdering` once the model shows the route (§6.2);
- `ntpServer1..4` as a list; the bandwidth profile `-1` sentinel as an optional "unlimited";
- drop semantics for framework kinds, if the §6.5 probe shows they differ;
- the spec sourced from the installer (§7.4).

## 12. Decisions left to the owner

- **D1 Publishing.** The one SDK and plugin carry the model kinds; CLAUDE.md says the private binding
  is "not published". Phase 5 publishes the unified provider or nothing; there is no official-only
  build to publish instead. The licence posture for publishing model-derived names is the owner's call
  at Phase 5 (private-binding.md §9). **Decided 2026-11-29: the owner is fine publishing the SDK** (see
  [contract-first.md](contract-first.md) §10 Q1 for what that covers).
- **D2 Names.** `qos:BandwidthProfile` for the classic user group (a rate-limit group) and
  `client:MemberGroup` for the network members group (alternative: `firewall:MemberGroup` if it is only
  a policy target). Changing either before release costs one line in `mappings.yaml`.
  **Decided 2026-11-29: keep both names.**
- **D3 CI and fork PRs.** Fork PRs can restore base-branch caches; either fork PRs download from the
  vendor URL, or they skip the model-dependent jobs.
  **Decided 2026-11-29: skip them on a fork PR, with a notice** (`.github/workflows/ci.yml`: the
  model-dependent steps are skipped and a `::notice::` says they run once a maintainer pushes the
  branch; the model-free contract jobs run).

The owner's other answers of 2026-11-29 (the decisions page, round 1):

- **R1 Release:** PyPI project `pulumi-unifi` (import `pulumi_unifi`), trusted publishing (OIDC)
  from the GitHub environment `pypi` (docs/RELEASING.md). First tag `v0.1.0` was the plan.
  **Superseded 2026-11-30:** releases are made by semantic-release on merge to `main`, with no
  manual approval (owner: "i dont want to have to approve releases before they go to pypi -- if i
  approve merges to main, thats equivalent to my approving an automated release"); this
  supersedes the draft-release and required-reviewer flow. The version comes from the
  Conventional Commits. **Stay on 0.x** (owner, 2026-11-30): a breaking marker bumps the minor
  until 1.0.0, so the first release is 0.1.0 (docs/RELEASING.md, *The first release, and 0.x*).
  **Release notes on the GitHub Releases page** (owner, 2026-11-30): a release commits nothing to
  `main` (no CHANGELOG.md commit), so `main`'s ruleset needs no bypass; only the tag is pushed.
- **R2 Provenance:** GitHub artifact attestations on every release asset, with the checksums.
- **S1 Old seed snapshot:** leave it in `main`'s history; no rewrite.
- **Q2, Q3, Q5:** see [contract-first.md](contract-first.md) §10 (exact pin; YAML per module; the
  framework kept until every module moved).
- **N1 Names:** keep `device:State` and `index:FilterAction`; a list's items are `<X>Summary`, never
  `<X>Result` (the `list-item` lint rule).
- **N2 Getter secrets:** a getter returns a secret field, marked secret.
- **C1 Live tests:** stay local (the OFFLINE tiers), run before each release; no live tier in CI.
- **L1 SDK languages:** Python only. Pulumi requires no particular set; the Registry asks that each
  published SDK has a matching release.
- **V6 IPv6 ACL rules:** wait for a Network release that accepts them, then bump the pin and serve
  `acl:Ipv6Rule`.

## 13. Corrections recorded

- CLAUDE.md's "21 framework resources ... 22 resources in the golden" is stale: the golden and
  tokens.txt hold 20 resources (19 framework plus `AclRuleOrdering`). Fixed in step 6.
- `engine.go` reserves a `mac:` stored-id prefix the design marks deferred; deleted in step 3.

## 14. As built: deviations and what is left

Recorded when the design met the code. Each item is either a deliberate deviation (with why) or
work not done in this step (a follow-up). Nothing here reintroduces a second variant: there is one
build, one schema, one plugin, one SDK and one token scheme.

> **Since [contract-first.md](contract-first.md) step 2** (§13), the committed contract is the
> only author of the schema: `ApplyPublicSurface` (`pass_public_surface.go`), the type naming pass,
> the engine getter pass, the naming tables of `mappings.yaml publicSurface:`, the spec-stage golden
> and `tokens.txt` are retired. The naming rules below hold as lints over the contract's schema
> (`provider/pkg/contract/lint_surface.go`, allowlist `provider/pkg/contract/testdata/leak-allowlist.txt`);
> `make schema-delta` is the former name of `make contract-delta`. Where this section names a
> retired file or pass, it records how the surface was first built.

### 14.1 Deviations

- **Build order.** Done in four commits (one build and the public surface; the live drivers and the
  migration proof; one site resolver; a run.sh fix), not seven: the pieces are interdependent (the
  public pass is what makes the unified schema backend-blind, and the id and config changes were
  needed for the drivers to pass at all), so splitting them would have produced commits that do not
  build or gate.
- **Where public naming runs.** The spec passes still produce the stage (the legacy names); the model
  kinds are merged into the stage with their stage tokens (`unifi:network:<kinds.yaml token>`), and
  one pass, `ApplyPublicSurface` (`provider/pkg/gen/pass_public_surface.go`), names the whole unified
  schema last. So the aliases are derived from the **stage token** (the legacy naming, equal to the
  last released tokens) rather than from git history of `tokens.txt` (§2.5); the result is the same
  table with no git dependency. `kinds.yaml` keeps `token:` as that stage name (the alias source)
  instead of moving it to `mappings.yaml`; the public name lives in `mappings.yaml publicSurface.names`.
- **R5 is a table where operationIds are irregular.** Functions are named `verb + R2(rest)` by rule;
  the 27 whose operationId reads badly are listed in `publicSurface.names` (the §2.4 table, as data).
- **R7 for types.** Types are stripped of `GetIntegration`/`Integration`/`Get` and every `Dto`, take
  Pascal acronyms, and are placed in the module their users share (else `index`). The naming review
  (below) then names every type by rule, R2 included. Because two stage modules can meet in one
  public module (`pending-devices` and `sites` in `device`), the enum dedup runs again after
  renaming.
- **Property names with no letter.** Not in the plan: the wire keys a broadcast's per-band
  settings by band (`2.4`, `5`, `6`), which pulschema named `24`/`5`/`6` and newer Pulumi schema
  binding refuses. `mappings.yaml publicSurface.propertyNames` names them `band2Point4Ghz`,
  `band5Ghz`, `band6Ghz` (first `band2Point4GHz`, ... as the spec spells `GHz`; the units rule
  below made them `Ghz`), through the framework's SDK↔API name map, which also keeps each former
  SDK name (`24`, and `band2Point4GHz` through `formerPropertyNames`); the framework glue reads
  those as legacy names and rewrites them in the state it is handed (as `Field.Legacy` does for
  model kinds). Any property name with no ASCII letter fails the build.
- **Variant families as unions** (contract-first.md §5.2, done after this step). Every use of a
  family that is not a whole resource body is a `oneOf` union of the variant types with a
  `discriminator` (openapi_variant_unions.go, pass_variant_unions.go). Three choices differ from
  the plan:
  - **No shared getter.** R5 keeps one `firewall:getMatchingList` over the variants; a Pulumi
    function's result must be an object for the SDK to type it (a union result is an untyped
    `dict` in Python), so the matching list's read is split by variant like the other six family
    reads: `firewall:getIpv4MatchingList`, `getIpv6MatchingList`, `getPortMatchingList` (its
    operationId says "list", which is why pulschema had not split it).
  - **Variant type names are R7 of the spec's variant names, not R3.** The spec names each variant
    schema (`Wifi WPA2 personal security configuration detail`, `Firewall policy action allow`),
    and a variant schema can belong to several families (the entity-metadata variants), so
    `<Variant><Concept>` has no single concept; R7 and the naming review give
    `wifi:Wpa2PersonalSecurityConfiguration`, `firewall:PolicyActionAllow`. A variant shared by
    many values keeps its spec name (`firewall:PolicyIpv4NamedProtocolDefault`, its `name` the
    closed enum `firewall:Ipv4ProtocolName`). `IpV4`/`IpV6` join the R6 acronyms.
  - **Leak lint.** `discriminator-only` flags a type whose one property is a free-string `type` (a
    family base collapsed to its discriminator); a variant whose fixed `type` is all it says (a
    const: the ALLOW action) or an object of one closed value (an enum) is complete. Every
    `discriminator-only` line left the allowlist: those bases are unions now.
- **API naming review** (after the variant unions; the owner's "fix any poorly named API
  interfaces", pre-v1). Every public name is given by a rule, as data and gen passes, and the leak
  lint holds the rules (`module-word`, `noise-word`, `repeated-word`, `acronym-case`,
  `getter-result`, `getter-id`, `list-result`, `list-item`, `function-verb`, `enum-value-name`; never
  allowlisted, mutation-tested in `TestLeakLintCatchesMutations`):
  - **Types** (`pass_type_names.go`, after R7): `mappings.yaml publicSurface.typeNames` (keyed by
    the R7 token) names what no rule derives (enums named for their value: `firewall:Weekday`,
    `firewall:Region`, `index:FilterAction` for the ALLOW/BLOCK an ACL rule and a broadcast's
    client filter share); a getter's result is `<X>Result` when a resource `<X>` lives in its
    module (§2.6; the SDK has an `<X>` class and its `<X>Args` already), else `<X>`
    (`device:Device`, `client:Voucher`); a list's page is `<Singular>Page`; else the noise words
    (`typeNoiseWords`: `Properties`, `Detail`, `Details`) go, a name that starts with the stem of
    a getter's result takes the getter's subject (`IpAclRuleNetworkEndpointFilter` →
    `acl:Ipv4RuleNetworkEndpointFilter`), R2 drops the module word (the collision §14.1 kept the
    prefix for is now the `Result` suffix), an enum's trailing `Item` goes and a doubled word is
    said once. One concept has one base name: the spec's `...Detail` (input and get) and
    `...Overview` (list item) are `<X>` and `<X>Summary`. A list item is never `<X>Result`
    (owner decision N1, 2026-11-29: `<X>Result` only means a getter's answer): where the spec
    lists the getter's own shape (`acl:listRules`, `dns:listRecords`,
    `firewall:listMatchingLists`, `firewall:listPolicies`) the item is a `<X>Summary` with the
    same fields (`dns:ARecordSummary` of `dns:ARecordResult`, the contract's `fieldsOf:`); a
    read-only kind's item stays `<X>` where its getter answers the same shape (`device:LocalLag`).
    The `list-item` rule holds it. The module's own entity keeps its word
    in a role (`client:ClientPage`, `device:DeviceSummary`). Types no resource or function reaches
    are dropped (`index:FirewallZonesPage`, `index:HotspotVoucherDetailPage`: the spec has no
    list function for them). Model kinds' types are named by property path, so a renamed field's
    type follows it (`system:NtpSettingsMode`).
  - **Functions**: `index:getInfo` → `index:getApplicationInfo`, `dns:listPolicies` →
    `dns:listRecords`, and every getter's id input is `id` (§2.4). Not by rewriting `{param}`
    to `{id}` in `openapi_generated.yml` as §2.4 planned: the framework already reads a read path's
    last parameter from `id` when no input carries its name and the name ends in `Id`, so the
    wire path and the resources' paths stay as they are; gen fails the build for a getter whose
    last parameter is not id-like. Function descriptions keep a one-letter name (`Reads one A
    record.`) and plural acronyms (`Lists the LAGs.`).
  - **Properties**: R6 extends to units (`publicSurface.units`: `GHz` → `Ghz`, `MHz` → `Mhz`,
    `MBytes` → `Megabytes`, so `broadcasting_frequencies_ghz` in Python, not `..._g_hz`), and
    `propertyNames` spells out abbreviations (`durationSeconds`, `portIndexes`). Model kinds
    take `kinds.yaml rename:` entries (`deviceMacAddresses`, `applicationIds`,
    `clientMacAddresses`, `ipAddresses`, the schedules' `startDate`/`stopDate`/`startTime`/
    `stopTime`/`allDay` as `firewall:Policy`'s schedules say, `system:NtpSettings.mode`) and the
    ordering singleton a `name:` (`orderedRuleIds`, R2 for the property). Every former name stays
    readable from state; the engine now normalizes former names in every engine kind's old inputs
    and outputs (`engine.CurrentNames`), as the framework glue does. The migration proof covers
    every renamed property, each at an input measured on a fresh controller (test/e2e/README.md
    step 9): the broadcast's per-band settings and both handoff thresholds, the order, an AP
    group, two app blocks (every schedule bound, `applicationIds`, `applicationCategoryIds`,
    `clientMacAddresses`), the QoS rules' nested fields and time bounds, the NTP settings. One
    exception, measured: a QoS rule takes date bounds only with `repeatOnDays`, which the
    controller answers in lower case; the pre-change provider stored those days, the one SDK
    refuses them as an output, and a refresh before the first `up` does not apply the aliases, so
    such a state cannot move in place (the rename is unit-tested, and the one provider's create
    and refresh of such a rule are proven live). The proof also found and fixed two engine bugs:
    a closed-set value now reads in its declared case, and an app block create no longer deletes
    the site's other app blocks (the controller's create replaces the collection).
  - **Enum values** whose wire value starts with a digit are named
    (`publicSurface.enumValueNames`: `802.3af` → `Ieee8023af`), so no SDK falls back to the type
    name as a prefix.
  - **Kept, with reasons**: the resource tokens (no token reads badly; D2 is the owner's);
    UniFi's own terms (`trafficMatchingListId`, `GatewayManaged...`/`SwitchManaged...` for the
    network's `management` value, `Ipv6Iid` for the IPv6 interface identifier,
    `channel2gLockedTo6`); the vouchers' `rxRateLimitKbps`/`txRateLimitKbps` (a direction a
    rename would have to guess); `idx` (its `index` would collide with the rules' `index` in the
    framework's global name map); the spec's variant names (`PolicyIpv4NamedProtocolDefault`).
- **Engine-kind getters** (§6.3; after the naming review). Every engine-served kind has its
  getter, so every one of the 26 resources has one and the schema holds 59 functions
  (`TestEveryResourceHasGetter`, in `make test` and `make model-check`, fails on a resource
  without one, or whose getter's result is not its outputs):
  - **Generated, not written.** `gen.AddEngineGetters` (`pass_engine_getters.go`), called by the
    one generate path (`provider/pkg/unified`) after public naming, from each surface kind's data
    (its token, natural key and `keyedBySite`): `unifi:<module>:get<Name>` with a required `id` and
    the common optional `siteId`, returning `<Name>Result`, which is the resource's outputs
    (the same property specs, secret marks and required list) plus a required `id`. The kind
    records its getter's token (`surface.json` `getter`), which dispatch routes to `Engine.Get`,
    as it routes the resource token to the lifecycle; no token prefix or name is matched. The
    descriptions follow the functions' rule ("Reads one rule.", "Reads one AP group."), and
    "Reads a site's NTP settings." for a singleton keyed by its site; `AP` and `NTP` joined the
    R6 acronyms for them (no spec name changes).
  - **A pure read.** `Engine.Get` reads through the same bindings, controller, site resolver and
    version guard as the resource (`versionPolicy: exact` fails a model kind's getter on another
    Network version, naming both); it never adopts, writes or creates.
  - **The id is what import takes** (§3.4): the canonical id, a legacy `private:`/`official:`
    id, or the natural key (the engine's import lookup, shared). Not found is an error that names
    the operation, the public token and the id, and no wire detail:
    `get qos:Rule: "x" not found: no object has that id or name`. Two objects with the name ask
    for the id.
  - **Singletons: `id` is required, as for every getter**, and names the site (its name or id):
    `system:getNtpSettings(id="default")`, `acl:getRuleOrdering(id=<site id>)`. Not optional with
    the provider's site as the default (as §6.3 planned): one getter shape for every kind (the
    `getter-id` rule, `TestEveryResourceHasGetter`, and one SDK signature), the site is the
    singleton's identity just as its import id is, and `id` defaulting would make
    `get_ntp_settings()` silently read whichever site the provider is configured for. The legacy
    forms import takes (`ntp`, the document's own id, `private:<_id>`, `official:<site id>`) are
    accepted and read the document of the call's site (`siteId`, else the provider's); a `siteId`
    that names another site than `id` is an error. The ordering's result is what an import adopts:
    `orderedRuleIds` and `effectiveOrder` the whole live order, `unlisted` `LAST`.
  - **Fields.** Hidden fields are never results; a `notReturned` field is absent (the controller
    does not return it); a secret field the controller returns is returned as a secret value (as
    every getter does since contract-first.md step 3, a broadcast's passphrase included), and the result type marks it secret
    as the resource's output is. (A resource's Read keeps an undeclared secret out of state; a
    getter has no declared inputs and nothing it reads enters state unless the program exports
    it.) No engine kind has a secret field today; the engine and dispatch tests use a synthetic one.
  - **Regression.** Every getter is a `read` entry (get, not-found). A collection kind's get reads a
    fixture made through the provider by its id and by its name, and must equal the resource's own
    outputs field by field (`Same`; the model's wire names are its own) and the raw object
    (`Raw`); a singleton's reads the run's site by its name and id against the raw document.
- **Function descriptions** are written from the public name and its module ("Reads one DNS A
  record.", "Lists the sites."), since every spec summary was an HTTP-verb phrase naming the old
  entity. The module's word (`mappings.yaml publicSurface.moduleWords`: QoS, DNS, Wi-Fi, ...; none for
  `index` and `system`) leads the name unless the name already says it ("Reads one VPN client."), so
  no two getters read alike ("Reads one QoS rule." against "Reads one ACL IPv4 rule."); the leak
  lint's `domain` rule (never allowlisted) fails a description that does not name its domain.
- **Leak lint details.** The `Page`/`PageDto` type-suffix check of §9.1 is carried by the
  `page-envelope` rule (no longer allowlisted: the envelope fix landed, §11; the page keeps its
  `<Singular>Page` name and holds `items` alone); the HTTP-verb-summary rule applies to resource and function descriptions only (a property
  description "List of ..." is not a summary).
- **Ids: identity data not added.** No kind claims `identity: uuid` yet, so every model kind keeps
  its object id (`_id`, or `id` for `client:MemberGroup`), which is the `objectId` default of §3.1,
  and no wire lookup is needed for legacy ids (stripping the prefix gives the canonical id).
  `system:NtpSettings` is keyed by its site as designed (§3.2): its id is the site's id, it is
  imported by the site's name or id, and the legacy forms (`ntp`, the document's `_id`, `private:<_id>`)
  are accepted and rewritten by a refresh. `acl:RuleOrdering` is keyed by its site as designed.
- **Model-kind field shape (§6.2).** Built as data in `kinds.yaml`: `hidden:` (the ApGroup `attr*`
  flags and `forWlanconf`: never a property, kept on the wire as the controller holds them),
  `outputOnly:` (`predefined`, `originId`, `originType`, ApGroup `externalId`), closed value sets as
  enum types (deduped like the spec's: `qos:RuleBurst`), and the domain names through `kinds.yaml
  rename:` rather than `mappings.yaml names:` (`qos:BandwidthProfile.downloadLimitKbps`/`uploadLimitKbps`,
  as `qos:Rule` names the same limits). A renamed property's former name stays readable from state
  (`Field.Legacy`), so a stack written before the rename diffs as no change. The leak lint's
  `wire-name` rule (a snake-case or `attr*` property) keeps them from coming back.
- **Messages carry no wire detail.** The controller client's and the bindings' errors hold the status
  and the console's message only (the request is kept for `logging.V(3)`); the framework glue turns the
  framework's refusal and transport errors into the same form; dispatch names the operation and the
  public token (`create dns:ARecord: HTTP 400: ...`) and scrubs any URL or API path a console message
  still quotes. `TestNoWirePathInErrors` and the regression suite's `leaks` check hold it.
- **The model cache.** The model is still extracted into `build/uos/model.json` from the cached
  installer (`~/.cache/pulumi-unifi/uos/<sha>/installer`) and verified by the generator against
  `digests.txt`; there is no separate cache keyed by the model digest (§7.3). `UOS_MODEL=<path>` uses
  an extracted model as given. CI restores `build/uos/model.json` with `actions/cache` keyed by the
  pins and the extractor sources.
- **Package names, built.** `provider/pkg/private` is renamed `provider/pkg/uosmodel` (§6.1), with
  its `gen` subpackage; the digests moved with it to `provider/pkg/uosmodel/testdata/digests.txt`
  (content unchanged). The one generate path lives in a separate package, `provider/pkg/unified`.
- **Published docs.** Until D1 settles publishing model-derived names, `docs.yml` publishes **no** API
  reference (a placeholder page says so), never one rendered from the model-free spec-stage golden,
  which would be a second, smaller surface (`TestOnePublishedReference`). `make docs` renders the one
  schema's reference locally.
- **Version messaging (§5.2), built.** One sentence for every resource, whichever API serves it:
  `unified` ends each description with "Supported on UniFi Network <pin>." (the model kinds' copy
  moved there from the model gen, so there is one). The guard's error keeps the §5.2 text; the
  kinds it does not check (the framework kinds and every engine kind without `versionPolicy: exact`)
  get its first sentence ("This provider release supports UniFi Network 10.4.57; the console runs
  X.") as a warning diagnostic through the engine host, once per Configure, on the first Check, Read
  or Invoke of such a kind; the version is read once and shared with the guard, and a console that
  cannot be asked is asked once (no warning). `docs/site/compatibility.md` carries the one
  supported-version line, kept on the pin by `TestCompatibilityPageNamesThePin`.
- **Diff of the effective site (§4), built.** Dispatch compares the effective sites: a `siteId` equal
  to the provider's site (name or id) on one side and absent on the other is no move, for every kind.
  After review, the engine records the effective site (as the site's id) in every resource's outputs
  at Create, Read and Update, and a `siteId` added to a resource that had none is compared with that
  recorded site: had the provider's `siteId` moved since the object was written, adding the new
  provider site would otherwise have read as no move while the object stayed on the old site. A
  state that recorded no site keeps the provider-site rule until its next refresh or update.

### 14.2 Not done in this step (follow-ups)

- ~~List functions for `firewall` zones and `client` vouchers~~: done with the envelope fix (§11):
  `firewall:listZones` (`ZonePage` of `ZoneSummary`) and `client:listVouchers` (`VoucherPage` of
  `Voucher`, the getter's type), and `TestEveryPagedReadHasList` keeps every paged read of the
  pinned spec (not excluded) bound to a list.
- `idRefs`/`opaque` and `TestReferenceFieldsClassified` (§3.5); `TestIdentityClaimsMeasured`;
  `TestBackendMoveKeepsSurface` (§9.2).
- Model-kind property descriptions beyond the kinds' own fields (`mappings.yaml
  descriptions.properties` covers each kind's top-level properties; nested types' fields are not yet
  described), and `qos:Rule.index` as output-only with a `qos:RuleOrdering` (§6.2, §10).
- `make surface-diff`, `scripts/base-schema.sh` and the new `schema-delta` classes (§7.5): the delta
  gate runs on the spec-stage golden (falling back to the former `schema.json` on the base branch).
- The drop case on a framework kind in `test-live` (§6.5).
- A pre-change state of a QoS rule with date bounds cannot move in place (§14.1, API naming
  review): either dispatch serves a former token on Read so a refresh can run first, or Diff
  reports the stored lower-case days as a change; neither is built.

### 14.3 Proven

`make test`, `make schema-check`, `make model-check`, determinism (`make generate` twice), `make
test-mock`, `make test-live` (gRPC, CLI with the migration proof, edge) and `make test-e2e-private`
ran on the committed tree; the build report lists each result.
