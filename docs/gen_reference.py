#!/usr/bin/env python3
"""Generate the DISPOSABLE in-repo API reference from the Pulumi schema.

This is a stopgap. At the first real release the full, canonical API reference
lives on the Pulumi Registry; this generator and its single output page
(docs/site/reference.md) are then deletable in one step:

    rm docs/gen_reference.py docs/site/reference.md   # (and drop the nav entry)

By design it has ZERO coupling to the provider or SDK build: plain Python 3,
stdlib only, no pulumi imports. It reads the already-generated schema.json (a
gitignored build artifact produced by `make build`) and emits ONE markdown
file. Keeping it to a single page avoids MkDocs `--strict` "page not in nav"
failures and keeps the whole thing trivially disposable.

Determinism: everything is sorted by key, so re-running produces byte-identical
output that diffs cleanly.
"""

import argparse
import json
import os
import sys

DEFAULT_SCHEMA = "provider/cmd/pulumi-resource-unifi-native/schema.json"
DEFAULT_OUT = "docs/site/reference.md"

BANNER = """<!--
  DO NOT EDIT BY HAND. This page is AUTO-GENERATED from the provider schema
  (schema.json) by docs/gen_reference.py. Any manual edits are overwritten on
  the next `make docs` / CI run.
-->

!!! warning "Auto-generated, disposable stopgap"
    This reference is **auto-generated** from the provider schema
    (`schema.json`) by `docs/gen_reference.py`. It is a **disposable stopgap**:
    at the first real release it is superseded by the canonical reference on the
    **[Pulumi Registry](https://www.pulumi.com/registry/)**. **Do not edit it by
    hand** — regenerate with `make docs`.
"""


def type_name(ref):
    """'#/types/unifi-native:wifi:WifiSecurity' -> 'WifiSecurity'."""
    return ref.rsplit(":", 1)[-1]


def type_anchor(token):
    """A stable heading id for a type token: 'unifi-native:wifi:Foo' -> 'type-wifi-foo'."""
    _, module, name = token.split(":", 2)
    return ("type-%s-%s" % (module, name)).lower()


def ref_type_name(ref, types=None):
    """Render a schema $ref as a short type name, linked to its entry in the
    Types section when the schema defines it.

    - '#/types/unifi-native:wifi:Foo' -> [`Foo`](#type-wifi-foo)
    - 'pulumi.json#/Any' / '.../Asset' / '.../Archive' -> `any`, `asset`, ...
    - anything else -> its final segment, never the raw ref.
    """
    if ref.startswith("#/types/"):
        token = ref[len("#/types/"):]
        if types is not None and token in types:
            return "[`%s`](#%s)" % (type_name(token), type_anchor(token))
        return "`%s`" % type_name(token)
    if ref.startswith("pulumi.json#/"):
        return "`%s`" % ref.rsplit("/", 1)[-1].lower()
    tail = ref.rsplit("/", 1)[-1]
    return "`%s`" % tail.rsplit(":", 1)[-1]


def render_type(prop, types=None):
    """Render a Pulumi property type spec as a short, readable string."""
    if not isinstance(prop, dict):
        return "-"
    if "const" in prop:
        return "`%s`" % json.dumps(prop["const"])
    if "oneOf" in prop:
        # A variant family: one of its variant types, told apart by the
        # discriminator property.
        members = [render_type(m, types) for m in prop["oneOf"]]
        disc = (prop.get("discriminator") or {}).get("propertyName")
        text = "one of " + " \\| ".join(members)
        if disc:
            text += " (by `%s`)" % disc
        return text
    if "$ref" in prop:
        return ref_type_name(prop["$ref"], types)
    t = prop.get("type")
    if t == "array":
        return "List&lt;%s&gt;" % _inner(render_type(prop.get("items", {}), types))
    if t == "object":
        ap = prop.get("additionalProperties")
        if ap is not None:
            return "Map&lt;%s&gt;" % _inner(render_type(ap, types))
        return "`object`"
    if t:
        return "`%s`" % t
    return "`any`"


def _inner(rendered):
    """Strip surrounding backticks so nested renders read as List<Foo>."""
    if rendered.startswith("`") and rendered.endswith("`") and rendered.count("`") == 2:
        return rendered[1:-1]
    return rendered


def esc(text):
    """Escape a description for a single markdown table cell."""
    if not text:
        return ""
    return " ".join(str(text).split()).replace("|", "\\|")


def render_table(properties, required, types=None):
    """Render a name/type/required/description table, sorted by name."""
    req = set(required or [])
    lines = [
        "| Name | Type | Required | Description |",
        "| --- | --- | --- | --- |",
    ]
    for name in sorted(properties):
        prop = properties[name] or {}
        lines.append(
            "| `%s` | %s | %s | %s |"
            % (
                name,
                render_type(prop, types),
                "yes" if name in req else "no",
                ("**Secret.** " if prop.get("secret") else "") + esc(prop.get("description")),
            )
        )
    return "\n".join(lines)


def render_resources(resources, types):
    out = ["## Resources", ""]
    if not resources:
        out.append("_No resources in the current schema._")
        out.append("")
        return out
    for token in sorted(resources):
        res = resources[token]
        out.append("### `%s`" % token)
        out.append("")
        if res.get("description"):
            out.append(esc(res["description"]))
            out.append("")
        inputs = res.get("inputProperties", {})
        if inputs:
            out.append("**Inputs**")
            out.append("")
            # Resources carry input-required under `requiredInputs`; fall back
            # to `required` for robustness against older/other shapes.
            out.append(
                render_table(inputs, res.get("requiredInputs", res.get("required")), types)
            )
            out.append("")
        outputs = res.get("properties", {})
        if outputs:
            out.append("**Outputs**")
            out.append("")
            out.append(render_table(outputs, res.get("required"), types))
            out.append("")
    return out


def render_function_io(io, types):
    """A function's inputs/outputs is either {properties,required} or a $ref."""
    if not io:
        return None
    if "$ref" in io:
        return "Returns: %s" % render_type(io, types)
    props = io.get("properties", {})
    if not props:
        return None
    return render_table(props, io.get("required"), types)


def render_functions(functions, types):
    out = ["## Data Sources", ""]
    if not functions:
        out.append("_No data sources in the current schema._")
        out.append("")
        return out
    for token in sorted(functions):
        fn = functions[token]
        out.append("### `%s`" % token)
        out.append("")
        if fn.get("description"):
            out.append(esc(fn["description"]))
            out.append("")
        inputs = render_function_io(fn.get("inputs"), types)
        if inputs:
            out.append("**Inputs**")
            out.append("")
            out.append(inputs)
            out.append("")
        outputs = render_function_io(fn.get("outputs"), types)
        if outputs:
            out.append("**Outputs**")
            out.append("")
            out.append(outputs)
            out.append("")
    return out


def render_types(types):
    """Every object and enum type, so each linked type name resolves."""
    out = ["## Types", ""]
    if not types:
        out.append("_No types in the current schema._")
        out.append("")
        return out
    for token in sorted(types):
        ty = types[token]
        out.append("### `%s` { #%s }" % (token, type_anchor(token)))
        out.append("")
        if ty.get("description"):
            out.append(esc(ty["description"]))
            out.append("")
        if "enum" in ty:
            out.append("Values:")
            out.append("")
            for v in ty["enum"]:
                line = "- `%s`" % json.dumps(v.get("value"))
                if v.get("description"):
                    line += ": " + esc(v["description"])
                out.append(line)
            out.append("")
            continue
        props = ty.get("properties", {})
        if props:
            out.append(render_table(props, ty.get("required"), types))
            out.append("")
    return out


def build(schema):
    resources = schema.get("resources", {})
    functions = schema.get("functions", {})
    types = schema.get("types", {})
    lines = ["# API Reference", ""]
    lines.append(BANNER)
    lines.append("")
    lines.append(
        "Generated from schema version `%s` covering **%d resources**, "
        "**%d data sources** and **%d types**."
        % (schema.get("version") or "unreleased", len(resources), len(functions), len(types))
    )
    lines.append("")
    lines.extend(render_resources(resources, types))
    lines.extend(render_functions(functions, types))
    lines.extend(render_types(types))
    # Single trailing newline, deterministic.
    return "\n".join(lines).rstrip("\n") + "\n"


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--schema", default=DEFAULT_SCHEMA, help="path to schema.json")
    parser.add_argument("--out", default=DEFAULT_OUT, help="output markdown path")
    args = parser.parse_args(argv)

    if not os.path.exists(args.schema):
        sys.stderr.write(
            "error: schema not found at %s; run `make build` first\n" % args.schema
        )
        return 1

    with open(args.schema, encoding="utf-8") as fh:
        schema = json.load(fh)

    content = build(schema)
    os.makedirs(os.path.dirname(args.out), exist_ok=True)
    with open(args.out, "w", encoding="utf-8") as fh:
        fh.write(content)

    sys.stderr.write(
        "wrote %s (%d resources, %d data sources)\n"
        % (args.out, len(schema.get("resources", {})), len(schema.get("functions", {})))
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
