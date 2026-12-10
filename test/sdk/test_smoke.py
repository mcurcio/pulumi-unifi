"""Python SDK smoke test of the one SDK (docs/design/public-surface.md §2).

Asserts the generated pulumi_unifi_native SDK is importable and exposes one
CustomResource class per resource token of the one schema (the schema the
contract emits, provider/cmd/pulumi-resource-unifi-native/schema.json, which the SDK
is generated from), in its domain module, with the legacy
token as an alias, and that no versioned or backend-named module remains.

This file lives OUTSIDE the gitignored sdk/ tree (which `make python_sdk`
removes and regenerates) so it is committed. `make test-sdk` runs it after
`make python_sdk` against the freshly generated, pip-installed SDK. When
pulumi_unifi_native is absent it skips, so a bare local `pytest` is graceful.
"""

import importlib
import importlib.metadata
import inspect
import json
import pathlib

import pytest

pulumi_unifi_native = pytest.importorskip(
    "pulumi_unifi_native",
    reason="pulumi_unifi_native not importable; run `make python_sdk` and `pip install ./sdk/python pulumi` first",
)

SCHEMA = pathlib.Path(__file__).resolve().parents[2] / "provider/cmd/pulumi-resource-unifi-native/schema.json"


def _tokens(kind):
    if not SCHEMA.exists():
        return []
    section = {"resource": "resources", "function": "functions"}[kind]
    out = []
    for tok in sorted(json.loads(SCHEMA.read_text())[section]):
        _, module, name = tok.split(":")
        out.append((module, name))
    return out


def _module(module):
    return pulumi_unifi_native if module == "index" else importlib.import_module("pulumi_unifi_native." + module)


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
    assert cls is not None, f"expected pulumi_unifi_native.{module}.{name}"
    assert issubclass(cls, pulumi.CustomResource)


@pytest.mark.parametrize("module,name", _tokens("function"))
def test_function(module, name):
    assert hasattr(_module(module), _snake(name)), f"expected pulumi_unifi_native.{module}.{_snake(name)}"


def test_package_name():
    """The distribution and the plugin the SDK asks for carry the schema's
    package name (TestContractPackageName pins it everywhere else)."""
    name = json.loads(SCHEMA.read_text())["name"]
    assert importlib.metadata.version("pulumi-" + name)
    plugin = json.loads((pathlib.Path(pulumi_unifi_native.__file__).parent / "pulumi-plugin.json").read_text())
    assert plugin["name"] == name


def test_no_versioned_or_backend_module():
    for gone in ("sites", "pending_devices", "countries", "info"):
        with pytest.raises(ImportError):
            importlib.import_module("pulumi_unifi_native." + gone)


def test_legacy_token_is_an_alias():
    """A resource keeps its former tokens as aliases, the one under the
    package's former name included, so state moves in place."""
    src = inspect.getsource(importlib.import_module("pulumi_unifi_native.dns").ARecord)
    assert '"unifi:sites/v1:DnsARecord"' in src
    assert '"unifi:dns:ARecord"' in src


def test_provider_has_no_network_base_url():
    """One connection model: apiKey, apiHost, siteId, allowInsecure."""
    params = inspect.signature(pulumi_unifi_native.ProviderArgs.__init__).parameters
    assert "network_base_url" not in params
    assert {"api_key", "api_host", "site_id", "allow_insecure"} <= set(params)


def test_variant_union_inputs_are_typed():
    """A field holding a variant family takes the variants' typed Args
    (docs/design/contract-first.md §5.2): a broadcast's security
    configuration, a matching list's items."""
    wifi = importlib.import_module("pulumi_unifi_native.wifi")
    ann = str(inspect.signature(wifi.StandardBroadcast._internal_init).parameters["security_configuration"].annotation)
    for variant in ("Open", "Wpa2Personal", "Wpa3Personal", "Wpa2Wpa3Personal", "Wpa2Enterprise", "Wpa3Enterprise", "Wpa2Wpa3Enterprise"):
        assert f"{variant}SecurityConfigurationArgs" in ann, ann
    args = wifi.Wpa2PersonalSecurityConfigurationArgs(passphrase="x" * 8, fast_roaming_enabled=True)
    assert args.type == "WPA2_PERSONAL", "a variant fixes its discriminator"
    firewall = importlib.import_module("pulumi_unifi_native.firewall")
    ann = str(inspect.signature(firewall.Ipv4MatchingList._internal_init).parameters["items"].annotation)
    assert "AddressIpv4MatchingArgs" in ann and "SubnetIpv4MatchingArgs" in ann, ann


def test_variant_union_outputs_reduce_to_their_variant():
    """A function result holding a family is typed per variant: the runtime
    reduces the wire value to the member its discriminator selects."""
    from pulumi.runtime import rpc

    get = importlib.import_module("pulumi_unifi_native.wifi.get_standard_broadcast")
    wire = {"securityConfiguration": {"type": "WPA2_PERSONAL", "passphrase": "x" * 8, "fastRoamingEnabled": True},
            "name": "ssid"}
    res = rpc.translate_output_properties(wire, lambda k: k, get.GetStandardBroadcastResult)
    sc = res.security_configuration
    assert type(sc).__name__ == "Wpa2PersonalSecurityConfiguration", type(sc)
    assert sc.fast_roaming_enabled is True and sc.passphrase == "x" * 8
    lists = importlib.import_module("pulumi_unifi_native.dns.list_records")
    page = rpc.translate_output_properties(
        {"items": [{"type": "A_RECORD", "id": "1", "domain": "a.test", "ipv4Address": "192.0.2.1", "ttlSeconds": 60, "enabled": True,
                    "metadata": {"origin": "USER_DEFINED"}}]},
        lambda k: k, lists.ListRecordsResult)
    item = page.items[0]
    assert type(item).__name__ == "ARecordSummary" and item.ipv4_address == "192.0.2.1", (type(item), item)


@pytest.mark.parametrize("module,name", [t for t in _tokens("function") if t[1].startswith("list")])
def test_list_returns_its_items(module, name):
    """Every list returns its items alone (owner decision P1): a result with
    one property, `items`, and nothing of the API's paging."""
    fn = importlib.import_module(f"{_module(module).__name__}.{_snake(name)}")
    result = getattr(fn, name[0].upper() + name[1:] + "Result")
    props = sorted(n for n, v in vars(result).items() if isinstance(v, property))
    assert props == ["items"], (name, props)
    assert list(inspect.signature(result.__init__).parameters) == ["__self__", "items"], name


def test_getters_take_id():
    """Every getter is keyed by `id` (docs/design/public-surface.md §2.4) and
    returns <X>Result where a resource <X> exists, else <X> (§2.6)."""
    dns = importlib.import_module("pulumi_unifi_native.dns")
    params = inspect.signature(dns.get_a_record).parameters
    assert "id" in params and "dns_policy_id" not in params, list(params)
    out = importlib.import_module("pulumi_unifi_native.dns.outputs")
    assert hasattr(out, "ARecordSummary") and not hasattr(out, "DnsARecord")
    # A result only a getter returns is the SDK's Get<X>Result alone; a list
    # item that summarizes it is <X>Summary (owner decision N1), so no
    # module's outputs hold an <X>Result class.
    get = importlib.import_module("pulumi_unifi_native.dns.get_a_record")
    assert hasattr(get, "GetARecordResult") and not hasattr(out, "ARecordResult")
    for mod in ("acl", "dns", "firewall", "network", "wifi", "qos", "client", "device", "system", "vpn", "dpi"):
        names = [n for n in vars(importlib.import_module(f"pulumi_unifi_native.{mod}.outputs")) if n.endswith("Result")]
        assert not names, (mod, names)
    device = importlib.import_module("pulumi_unifi_native.device.outputs")
    assert hasattr(device, "DeviceSummary") and not hasattr(device, "AdoptedDeviceOverview")


def test_unit_and_enum_names():
    """Units are one word in every SDK (broadcasting_frequencies_ghz), and an
    enum value that starts with a digit is named (IEEE8023AF)."""
    wifi = importlib.import_module("pulumi_unifi_native.wifi")
    params = inspect.signature(wifi.StandardBroadcast._internal_init).parameters
    assert "broadcasting_frequencies_ghz" in params, list(params)
    assert "broadcasting_frequencies_g_hz" not in params
    device = importlib.import_module("pulumi_unifi_native.device")
    assert device.PoeStandard.IEEE8023AF.value == "802.3af"
