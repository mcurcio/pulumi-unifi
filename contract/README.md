# contract/

The provider's public API, committed and hand-reviewed
([docs/design/contract-first.md](../docs/design/contract-first.md) §4, step 1 built).

- `provider.yaml`: the package, its connection config (`apiKey`, `apiHost`, `siteId`,
  `allowInsecure`) and the versions it is built for.
- `<module>.yaml`: one domain module (`index`, `network`, `wifi`, `firewall`, `acl`, `dns`, `qos`,
  `dpi`, `vpn`, `client`, `device`, `system`): its resources, functions and types, in public
  terms only. No path, wire field name, backend or envelope (C2).
- `contract.schema.json`: the format of both. A type with `fieldsOf: <Type>` has that type's
  fields (same order and text) under its own name: a list's `<X>Summary` item where the list
  answers what the getter's `<X>Result` does (a list item is never `<X>Result`; the `list-item`
  lint). A list function (`list<Plural>`) returns a `<Singular>Page` whose one field is `items`, a
  required list of its item type: every item of the collection, nothing of how the API pages it
  (the `page-envelope` lint; the binding reads the pages).

The wire mapping of each module is [`../bindings/<module>.yaml`](../bindings), keyed by the public
names here. A location with no description here takes the pinned spec's text through that file's
`docs:` pointer; that text is never committed, and the number of such locations only shrinks.

`provider/pkg/contract` loads, validates and lints both directories, emits `schema.json` and
compiles `surface.json`, the engine's kinds and functions: the two files the plugin embeds. It is
their only author (contract-first.md §8 step 2), and the engine is the only runtime (step 5), so
moving the public API is an edit here, classified by `make contract-delta`.
