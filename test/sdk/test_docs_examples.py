"""Every Python sample in the published docs runs against the one SDK.

Each ```python block of docs/site/*.md (the reference page excepted: it is
generated) and of docs/_index.md (the Pulumi Registry's overview page) is
executed under Pulumi's mock runtime, so a renamed resource, function,
property or enum in a sample fails here, before the site or the Registry
page is published. The mocks echo inputs back and answer every function with an empty
result (a list with no items): the check is that the program resolves and type-checks its calls
against the generated SDK, not what a controller would answer.

It runs in its own pytest process (`make test-sdk`), because it installs the
mock runtime globally.
"""

import asyncio
import pathlib
import re

import pytest

pulumi = pytest.importorskip("pulumi")
pytest.importorskip(
    "pulumi_unifi_native",
    reason="pulumi_unifi_native not importable; run `make test-sdk`",
)

DOCS = pathlib.Path(__file__).resolve().parents[2] / "docs"
SITE = DOCS / "site"
BLOCK = re.compile(r"```python\n(.*?)```", re.S)


def _samples():
    for page in sorted(SITE.glob("*.md")) + [DOCS / "_index.md"]:
        if page.name == "reference.md":
            continue
        for i, code in enumerate(BLOCK.findall(page.read_text(encoding="utf-8"))):
            yield pytest.param(code, id=f"{page.name}#{i}")


class _Mocks(pulumi.runtime.Mocks):
    def new_resource(self, args):
        return [args.name + "-id", dict(args.inputs)]

    def call(self, args):
        # A list answers its items (an empty list), every other function an
        # empty result.
        if args.token.split(":")[-1].startswith("list"):
            return {"items": []}
        return {}


# The mock runtime registers the root stack on the current event loop. Python
# 3.14+ no longer creates one implicitly in the main thread
# (asyncio.get_event_loop), so make it explicit.
asyncio.set_event_loop(asyncio.new_event_loop())
pulumi.runtime.set_mocks(_Mocks(), preview=False)


def test_docs_have_samples():
    assert list(_samples()), "no ```python samples found under docs/site"


@pytest.mark.parametrize("code", _samples())
def test_sample_runs(code):
    exec(compile(code, "<docs sample>", "exec"), {"__name__": "__main__"})
