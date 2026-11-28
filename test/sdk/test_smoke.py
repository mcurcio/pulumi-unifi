"""Python SDK smoke test of the one SDK (docs/design/public-surface.md §2).

Asserts the generated pulumi_unifi SDK is importable and exposes one
CustomResource class per resource token of the unified token inventory
(provider/pkg/gen/testdata/tokens.txt), in its domain module, with the legacy
token as an alias, and that no versioned or backend-named module remains.

This file lives OUTSIDE the gitignored sdk/ tree (which `make python_sdk`
removes and regenerates) so it is committed. `make test-sdk` runs it after
`make python_sdk` against the freshly generated, pip-installed SDK. When
pulumi_unifi is absent it skips, so a bare local `pytest` is graceful.
"""

import importlib
import inspect
import pathlib

import pytest

pulumi_unifi = pytest.importorskip(
    "pulumi_unifi",
    reason="pulumi_unifi not importable; run `make python_sdk` and `pip install ./sdk/python pulumi` first",
)

TOKENS = pathlib.Path(__file__).resolve().parents[2] / "provider/pkg/gen/testdata/tokens.txt"


def _tokens(kind):
    out = []
    for line in TOKENS.read_text().splitlines():
        if line.startswith(kind + ":unifi:"):
            _, _, module, name = line.split(":")
            out.append((module, name))
    return out


def _module(module):
    return pulumi_unifi if module == "index" else importlib.import_module("pulumi_unifi." + module)


def _snake(name):
    out = ""
    for i, c in enumerate(name):
        if c.isupper() and i and (not name[i - 1].isupper() or (i + 1 < len(name) and name[i + 1].islower())):
            out += "_"
        out += c.lower()
    return out


@pytest.mark.parametrize("module,name", _tokens("resource"))
def test_resource_class(module, name):
    import pulumi

    cls = getattr(_module(module), name, None)
    assert cls is not None, f"expected pulumi_unifi.{module}.{name}"
    assert issubclass(cls, pulumi.CustomResource)


@pytest.mark.parametrize("module,name", _tokens("function"))
def test_function(module, name):
    assert hasattr(_module(module), _snake(name)), f"expected pulumi_unifi.{module}.{_snake(name)}"


def test_no_versioned_or_backend_module():
    for gone in ("sites", "pending_devices", "countries", "info"):
        with pytest.raises(ImportError):
            importlib.import_module("pulumi_unifi." + gone)


def test_legacy_token_is_an_alias():
    """A resource keeps its former token as an alias, so state moves in place."""
    src = inspect.getsource(importlib.import_module("pulumi_unifi.dns").ARecord)
    assert "unifi:sites/v1:DnsARecord" in src


def test_provider_has_no_network_base_url():
    """One connection model: apiKey, apiHost, siteId, allowInsecure."""
    params = inspect.signature(pulumi_unifi.ProviderArgs.__init__).parameters
    assert "network_base_url" not in params
    assert {"api_key", "api_host", "site_id", "allow_insecure"} <= set(params)
