"""The regression suite's one program (test/regression/README.md).

Every suite drives this same program through the Pulumi CLI and the one Python
SDK. What it declares comes from the stack config value `spec` (JSON), which
the Go harness (test/regression/stack.go) writes before each step:

  resources  [{name, token, inputs, import?, typed?}]
             token unifi:<module>:<Name> -> pulumi_unifi.<module>.<Name>
             (module "index" -> pulumi_unifi); inputs are keyword arguments,
             already in the SDK's Python names; import adopts an existing
             object (ResourceOptions.import_). With typed, every nested
             object is built with the SDK's typed Args class instead of a
             plain dict (its keys schema names, turned into the Args' Python
             names): what a typed program can set (an Args class that lacks
             a field fails the program).
  invokes    [{name, token, fn, args, refs?}]
             fn is the SDK's Python function name (get_a_record); the
             *_output form is called, so refs ({arg: resource name}) can pass
             a declared resource's id. Every invoke depends on every declared
             resource, so a list reads the fixtures it is meant to find.

Exports: ids {name: id} and invokes {name: result as a plain dict}.
The API key comes from the UNIFI_APIKEY environment variable only.
"""

import importlib
import inspect
import re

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


def py_name(s: str) -> str:
    """The SDK's Python name for a schema name (test/regression/spec.go PyName)."""
    out = []
    for i, c in enumerate(s):
        if c.isupper() and i > 0:
            prev, nxt = s[i - 1], s[i + 1] if i + 1 < len(s) else ""
            if prev.islower() or prev.isdigit() or (prev.isupper() and nxt.islower()):
                out.append("_")
        out.append(c.lower())
    return "".join(out)


ARGS_REF = re.compile(r"ForwardRef\('(?:_?(\w+)\.)?(\w+Args)'\)")


def args_class(annotation, home):
    """The typed Args class an annotation names (None for a scalar or a map)."""
    m = ARGS_REF.search(str(annotation))
    if not m:
        return None
    mod = importlib.import_module(f"pulumi_unifi.{m.group(1)}") if m.group(1) else home
    return getattr(mod, m.group(2))


def typed(value, cls, home):
    """value (plain JSON, schema key names) built with the Args class cls."""
    if isinstance(value, list):
        return [typed(v, cls, home) for v in value]
    if not isinstance(value, dict) or cls is None:
        return value
    params = inspect.signature(cls.__init__).parameters
    kwargs = {}
    for k, v in value.items():
        name = py_name(k)
        if name not in params:
            raise TypeError(f"{cls.__name__} has no field {name!r} (schema {k!r}): a typed program cannot set it")
        kwargs[name] = typed(v, args_class(params[name].annotation, home), home)
    return cls(**kwargs)


def typed_inputs(cls, inputs, home):
    """A resource's keyword arguments with every nested object typed."""
    params = inspect.signature(cls._internal_init).parameters
    return {k: typed(v, args_class(params[k].annotation, home), home) if k in params else v
            for k, v in inputs.items()}


declared = {}
for r in spec.get("resources", []):
    home = module(r["token"])
    cls = getattr(home, r["token"].split(":")[2])
    opts = pulumi.ResourceOptions(import_=r["import"]) if r.get("import") else None
    inputs = r.get("inputs", {})
    if r.get("typed"):
        inputs = typed_inputs(cls, inputs, home)
    declared[r["name"]] = cls(r["name"], opts=opts, **inputs)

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
