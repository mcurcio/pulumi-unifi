# contract/

The provider's public API, committed and hand-reviewed
([docs/design/contract-first.md](../docs/design/contract-first.md) §4, step 1 built).

- `provider.yaml`: the package, its connection config (`apiKey`, `apiHost`, `siteId`,
  `allowInsecure`) and the versions it is built for.
- `<module>.yaml`: one domain module (`index`, `network`, `wifi`, `firewall`, `acl`, `dns`, `qos`,
  `dpi`, `vpn`, `client`, `device`, `system`): its resources, functions and types, in public
  terms only. No path, wire field name, backend or envelope (C2).
- `contract.schema.json`: the format of both.

The wire mapping of each module is [`../bindings/<module>.yaml`](../bindings), keyed by the public
names here. A location with no description here takes the pinned spec's text through that file's
`docs:` pointer; that text is never committed, and the number of such locations only shrinks.

`provider/pkg/contract` loads, validates and lints both directories, emits `schema.json` and
compiles the engine surface and the framework CRUD map. Until step 2 the generator is still the
author: `TestContractMatchesGenerated` (`make test`, `make model-check`) fails when the contract
does not emit the generated `schema.json` byte for byte, naming the first differing line, so a
change to the generated surface needs the same edit here.
