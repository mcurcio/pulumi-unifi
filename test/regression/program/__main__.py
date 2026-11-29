"""The regression suite's one program (test/regression/README.md).

Every suite drives this same program through the Pulumi CLI and the one Python
SDK. What it declares comes from the stack config value `spec` (JSON), which
the Go harness (test/regression/stack.go) writes before each step:

  resources  [{name, token, inputs, import?}]
             token unifi:<module>:<Name> -> pulumi_unifi.<module>.<Name>
             (module "index" -> pulumi_unifi); inputs are keyword arguments,
             already in the SDK's Python names; import adopts an existing
             object (ResourceOptions.import_).
  invokes    [{name, token, fn, args, refs?}]
             fn is the SDK's Python function name (get_a_record); the
             *_output form is called, so refs ({arg: resource name}) can pass
             a declared resource's id. Every invoke depends on every declared
             resource, so a list reads the fixtures it is meant to find.

Exports: ids {name: id} and invokes {name: result as a plain dict}.
The API key comes from the UNIFI_APIKEY environment variable only.
"""

import importlib

import pulumi
import pulumi_unifi

spec = pulumi.Config().require_object("spec")


def module(token: str):
    _, mod, _ = token.split(":")
    if mod == "index":
        return pulumi_unifi
    return importlib.import_module(f"pulumi_unifi.{mod}")


def plain(v):
    """An SDK result (output types are plain classes) as JSON-able data."""
    if isinstance(v, (str, int, float, bool)) or v is None:
        return v
    if isinstance(v, dict):
        return {k: plain(x) for k, x in v.items()}
    if isinstance(v, (list, tuple)):
        return [plain(x) for x in v]
    props = {}
    for name in dir(type(v)):
        if name.startswith("_") or not isinstance(getattr(type(v), name, None), property):
            continue
        props[name] = plain(getattr(v, name))
    return props


declared = {}
for r in spec.get("resources", []):
    cls = getattr(module(r["token"]), r["token"].split(":")[2])
    opts = pulumi.ResourceOptions(import_=r["import"]) if r.get("import") else None
    declared[r["name"]] = cls(r["name"], opts=opts, **r.get("inputs", {}))

results = {}
for i in spec.get("invokes", []):
    fn = getattr(module(i["token"]), i["fn"] + "_output")
    args = dict(i.get("args", {}))
    for arg, ref in (i.get("refs") or {}).items():
        args[arg] = declared[ref].id
    opts = pulumi.InvokeOutputOptions(depends_on=list(declared.values())) if declared else None
    results[i["name"]] = fn(**args, opts=opts).apply(plain)

pulumi.export("ids", {name: r.id for name, r in declared.items()})
pulumi.export("invokes", results)
