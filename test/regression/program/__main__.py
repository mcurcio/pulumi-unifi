"""The regression suite's one program (test/regression/README.md).

Every suite drives this same program through the Pulumi CLI and the one Python
SDK. What it declares comes from the stack config value `spec` (JSON), which
the Go harness (test/regression/stack.go) writes before each step:

  resources  [{name, token, inputs, import?, typed?, outputs?}]
             token unifi-native:<module>:<Name> -> pulumi_unifi_native.<module>.<Name>
             (module "index" -> pulumi_unifi_native); inputs are keyword arguments,
             already in the SDK's Python names; import adopts an existing
             object (ResourceOptions.import_). With typed, every nested
             object is built with the SDK's typed Args class instead of a
             plain dict (its keys schema names, turned into the Args' Python
             names): what a typed program can set (an Args class that lacks
             a field fails the program). Where the field is a union of
             variant Args classes, the value's discriminator picks the one
             variant whose fixed discriminator it carries. With outputs, the
             resource's outputs are exported (a getter's result is compared
             with them).
  invokes    [{name, token, fn, args, refs?}]
             fn is the SDK's Python function name (get_a_record); the
             *_output form is called, so refs ({arg: resource name}) can pass
             a declared resource's id. Every invoke depends on every declared
             resource, so a list reads the fixtures it is meant to find.

Exports: ids {name: id}, invokes {name: result as a plain dict} and outputs
{name: the outputs of a resource declared with outputs, as a plain dict}.
The API key comes from the UNIFI_APIKEY environment variable only.
"""

import importlib
import inspect
import re

import pulumi
import pulumi_unifi_native

spec = pulumi.Config().require_object("spec")


def module(token: str):
    _, mod, _ = token.split(":")
    if mod == "index":
        return pulumi_unifi_native
    return importlib.import_module(f"pulumi_unifi_native.{mod}")


def plain(v):
    """An SDK result (output types are plain classes) as JSON-able data."""
    if isinstance(v, (str, int, float, bool)) or v is None:
        return v
    if type(v) is dict:
        # A plain dict only: an output type is a dict subclass whose
        # properties (a matching list's `items`) can shadow dict methods.
        return {k: plain(x) for k, x in dict.items(v)}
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


def args_classes(annotation, home):
    """The typed Args classes an annotation names: one for an object, the
    variants for a union, none for a scalar or a map."""
    out = []
    for mod_name, cls_name in ARGS_REF.findall(str(annotation)):
        mod = importlib.import_module(f"pulumi_unifi_native.{mod_name}") if mod_name else home
        cls = getattr(mod, cls_name)
        if cls not in out:
            out.append(cls)
    return out


def build(value, cls, home):
    """value (plain JSON, schema key names) built with the Args class cls."""
    params = inspect.signature(cls.__init__).parameters
    kwargs = {}
    for k, v in value.items():
        name = py_name(k)
        if name not in params:
            raise TypeError(f"{cls.__name__} has no field {name!r} (schema {k!r}): a typed program cannot set it")
        kwargs[name] = typed(v, args_classes(params[name].annotation, home), home)
    obj = cls(**kwargs)
    # A variant fixes its discriminator whatever is passed: the value must
    # still carry what it was given (else it is another variant's).
    for k, v in value.items():
        if isinstance(v, (str, int, float, bool)) and pulumi.get(obj, py_name(k)) != v:
            raise TypeError(f"{cls.__name__} fixes {k!r} to {pulumi.get(obj, py_name(k))!r}, not {v!r}")
    return obj


def typed(value, classes, home):
    """value built with the Args class of classes it belongs to (the one, or
    for a union the variant its discriminator selects)."""
    if isinstance(value, list):
        return [typed(v, classes, home) for v in value]
    if not isinstance(value, dict) or not classes:
        return value
    if len(classes) == 1:
        return build(value, classes[0], home)
    built, errors = [], []
    for cls in classes:
        try:
            built.append(build(value, cls, home))
        except TypeError as e:
            errors.append(str(e))
    if len(built) != 1:
        raise TypeError(f"{len(built)} of the variants {[c.__name__ for c in classes]} take {value!r}: {errors}")
    return built[0]


def typed_inputs(cls, inputs, home):
    """A resource's keyword arguments with every nested object typed."""
    params = inspect.signature(cls._internal_init).parameters
    return {k: typed(v, args_classes(params[k].annotation, home), home) if k in params else v
            for k, v in inputs.items()}


def outputs_of(res):
    """A resource's outputs (the properties its SDK class declares) as one
    output of a plain dict."""
    names = sorted(n for n, v in vars(type(res)).items() if isinstance(v, property) and not n.startswith("_"))
    return pulumi.Output.all(*[getattr(res, n) for n in names]).apply(
        lambda vals: {n: plain(v) for n, v in zip(names, vals)})


declared = {}
exported = {}
for r in spec.get("resources", []):
    home = module(r["token"])
    cls = getattr(home, r["token"].split(":")[2])
    opts = pulumi.ResourceOptions(import_=r["import"]) if r.get("import") else None
    inputs = r.get("inputs", {})
    if r.get("typed"):
        inputs = typed_inputs(cls, inputs, home)
    declared[r["name"]] = cls(r["name"], opts=opts, **inputs)
    if r.get("outputs"):
        exported[r["name"]] = outputs_of(declared[r["name"]])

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
pulumi.export("outputs", exported)
