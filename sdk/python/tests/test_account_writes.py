from __future__ import annotations

import dataclasses
import inspect
import json
from typing import Any, cast

import httpx
import pytest
from conftest import Factory

import godwit


async def call(client: Any, name: str, *args: Any, **kwargs: Any) -> Any:
    result = getattr(client.admin, name)(*args, **kwargs)
    return await result if inspect.isawaitable(result) else result


@pytest.mark.parametrize(
    "name", ["create_account", "update_account", "delete_account", "presets"]
)
async def test_writes_require_admin_token(make_client: Factory, name: str) -> None:
    h = make_client(admin_token=None)
    args: tuple[Any, ...] = () if name == "presets" else ("a",)
    if name in ("create_account", "update_account"):
        args += ({},)
    with pytest.raises(ValueError, match="admin_token"):
        await call(h.client, name, *args)
    assert not h.requests


@pytest.mark.parametrize(
    "body",
    [
        {},
        {"account": "a", "result": "refused", "reload": {}},
        {
            "account": "a",
            "result": "applied",
            "reload": {"results": None, "watch_errors": []},
        },
        {
            "account": "a",
            "result": "applied",
            "reload": {"results": [], "watch_errors": [None]},
        },
    ],
)
async def test_invalid_write_result(make_client: Factory, body: Any) -> None:
    h = make_client(lambda _: httpx.Response(200, json=body))
    with pytest.raises(godwit.ResponseFormatError):
        await call(h.client, "delete_account", "a")


async def test_nested_write_result_is_typed_and_immutable(make_client: Factory) -> None:
    h = make_client(
        lambda _: httpx.Response(
            200,
            json={
                "account": "a",
                "result": "applied",
                "reload": {"results": [], "watch_errors": []},
            },
        )
    )
    result = await call(
        h.client, "create_account", "a", {"models": ["m"]}, preset="openai"
    )
    assert isinstance(result, godwit.AccountWriteResult)
    assert isinstance(result.reload, godwit.ReloadResult)
    assert result.reload.ok
    with pytest.raises(dataclasses.FrozenInstanceError):
        cast(Any, result).result = "changed"
    with pytest.raises(TypeError):
        cast(Any, result.reload.body)["results"] = []
    assert json.loads(h.requests[0].content) == {
        "account": "a",
        "definition": {"models": ["m"]},
        "preset": "openai",
    }


async def test_source_tags_are_written_and_removed(make_client: Factory) -> None:
    answer = {
        "account": "a",
        "result": "applied",
        "reload": {"results": [], "watch_errors": []},
    }
    h = make_client(lambda _: httpx.Response(200, json=answer))
    definition = {"models": ["m"], "source_tags": ["standard", "vip"]}
    await call(h.client, "create_account", "a", definition)
    await call(h.client, "update_account", "a", {"source_tags": None})
    assert [json.loads(sent.content) for sent in h.requests] == [
        {"account": "a", "definition": definition},
        {"account": "a", "patch": {"source_tags": None}},
    ]


async def test_submitted_credential_redacted_from_error(make_client: Factory) -> None:
    marker = 'test-only-private-credential"\\'
    h = make_client(
        lambda _: httpx.Response(
            400, json={"error": {"code": "invalid_account", "message": marker}}
        )
    )
    with pytest.raises(godwit.AdminError) as caught:
        await call(h.client, "update_account", "a", {"credential": marker})
    assert caught.value.code == "invalid_account"
    assert marker not in str(caught.value) + caught.value.body_text
    assert "[REDACTED]" in caught.value.body_text
