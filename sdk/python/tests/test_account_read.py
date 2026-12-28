from __future__ import annotations

import inspect
from typing import Any

import httpx
import pytest
from conftest import Factory
from test_admin import ACCOUNT, SNAPSHOT_AT

import godwit
from godwit import _client

DETAIL: dict[str, Any] = {
    **ACCOUNT,
    "snapshot_at": SNAPSHOT_AT,
    "file": {"adapter": "up"},
    "file_status": "current",
}
PRESET: dict[str, Any] = {
    "id": "p",
    "adapter": "up",
    "description": "d",
    "settings": {"k": 1},
    "auth": "key",
    "metering": "balance",
    "suggested_models": ["m"],
    "top_up_url": None,
    "low_balance": {"amount": "1.00", "currency": "CNY"},
    "group": "payg",
}


async def call(client: Any, name: str, *args: Any) -> Any:
    result = getattr(client.admin, name)(*args)
    return await result if inspect.isawaitable(result) else result


@pytest.mark.parametrize(
    ("account", "raw_path"),
    [
        ("a", "/admin/v1/accounts/a"),
        ("a/b", "/admin/v1/accounts/a%2Fb"),
        ("a b?c#d%e", "/admin/v1/accounts/a%20b%3Fc%23d%25e"),
        ("..", "/admin/v1/accounts/%2E%2E"),
        ("none", "/admin/v1/accounts/none"),
    ],
)
async def test_account_path_is_one_escaped_segment(
    make_client: Factory, account: str, raw_path: str
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=DETAIL))
    result = await call(h.client, "account", account)
    assert result["file_status"] == "current"
    sent = h.requests[0]
    assert sent.method == "GET"
    assert sent.url.raw_path.decode() == raw_path
    assert sent.content == b""
    assert "content-type" not in sent.headers


async def test_account_requires_a_name_and_admin_token(make_client: Factory) -> None:
    h = make_client(lambda _: httpx.Response(200, json=DETAIL))
    with pytest.raises(ValueError, match="account is required"):
        await call(h.client, "account", "")
    keyless = make_client(admin_token=None)
    with pytest.raises(ValueError, match="admin_token"):
        await call(keyless.client, "account", "a")
    assert not h.requests
    assert not keyless.requests


@pytest.mark.parametrize(
    "body",
    [
        {**DETAIL, "extra": 1},
        {k: v for k, v in DETAIL.items() if k != "file_status"},
        {k: v for k, v in DETAIL.items() if k != "state"},
        {**DETAIL, "file_status": "gone"},
        {**DETAIL, "file": []},
        {k: v for k, v in DETAIL.items() if k != "snapshot_at"},
        {**DETAIL, "snapshot_at": "2026-01-01T00:00:00Z"},
        {**DETAIL, "snapshot_at": "2026-01-01T00:00:00.123Z"},
        {**DETAIL, "snapshot_at": None},
        {**DETAIL, "admission": {"active": 0}},
        {**DETAIL, "in_flight": 0},
        {**DETAIL, "state": "idle"},
        {**DETAIL, "state_reason": "unknown"},
        {**DETAIL, "recovers_at": "x"},
        {**DETAIL, "callable": "yes"},
        {**DETAIL, "needs_person": 1},
        {**DETAIL, "can_restore_quota": None},
        {**DETAIL, "proxy_set": 0},
        {**DETAIL, "preset": 1},
        {**DETAIL, "weight": -1},
        {**DETAIL, "weight": "1"},
        {**DETAIL, "priority": 1.5},
        {**DETAIL, "priority": None},
        {**DETAIL, "limits": {"max_concurrency": 0}},
        {**DETAIL, "limits": {**ACCOUNT["limits"], "max_rpm": -1}},
        [],
    ],
)
async def test_account_answer_is_checked_strictly(
    make_client: Factory, body: Any
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=body))
    with pytest.raises(godwit.ResponseFormatError):
        await call(h.client, "account", "a")


@pytest.mark.parametrize("priority", [-5, 0, 9])
async def test_priority_may_be_negative(make_client: Factory, priority: int) -> None:
    h = make_client(
        lambda _: httpx.Response(200, json={**DETAIL, "priority": priority})
    )
    assert (await call(h.client, "account", "a"))["priority"] == priority


async def test_account_file_may_be_null(make_client: Factory) -> None:
    body = {**DETAIL, "file": None, "file_status": "missing"}
    h = make_client(lambda _: httpx.Response(200, json=body))
    assert (await call(h.client, "account", "a"))["file"] is None


async def test_account_not_found_is_an_admin_error(make_client: Factory) -> None:
    body = {"error": {"code": "account_not_found", "message": "no"}}
    h = make_client(lambda _: httpx.Response(404, json=body))
    with pytest.raises(godwit.AdminError) as caught:
        await call(h.client, "account", "a")
    assert caught.value.code == "account_not_found"


async def test_preset_carries_the_new_fields(make_client: Factory) -> None:
    other = {**PRESET, "id": "q", "low_balance": None, "top_up_url": "https://x.test"}
    h = make_client(lambda _: httpx.Response(200, json={"presets": [PRESET, other]}))
    first, second = await call(h.client, "presets")
    assert (first.auth, first.metering, first.group) == ("key", "balance", "payg")
    assert first.suggested_models == ("m",)
    assert first.low_balance == godwit.LowBalance("1.00", "CNY")
    assert first.top_up_url is None
    assert second.low_balance is None
    assert second.top_up_url == "https://x.test"


@pytest.mark.parametrize(
    "entry",
    [
        {k: v for k, v in PRESET.items() if k != "group"},
        {**PRESET, "extra": 1},
        {**PRESET, "auth": "oauth"},
        {**PRESET, "metering": "x"},
        {**PRESET, "group": "x"},
        {**PRESET, "suggested_models": "m"},
        {**PRESET, "suggested_models": [1]},
        {**PRESET, "top_up_url": 1},
        {**PRESET, "low_balance": {"amount": "1"}},
        {**PRESET, "low_balance": {"amount": 1, "currency": "CNY"}},
        {**PRESET, "low_balance": {"amount": "1", "currency": "CNY", "x": 1}},
    ],
)
async def test_preset_answer_is_checked_strictly(
    make_client: Factory, entry: Any
) -> None:
    h = make_client(lambda _: httpx.Response(200, json={"presets": [entry]}))
    with pytest.raises(godwit.ResponseFormatError):
        await call(h.client, "presets")


async def synthetic(
    make_client: Factory,
    monkeypatch: pytest.MonkeyPatch,
    path: dict[str, str],
    query: dict[str, Any],
) -> httpx.Request:
    monkeypatch.setitem(
        _client.ADMIN_ROUTES, "counters", ("GET", "/admin/v1/things/{id}/parts/{part}")
    )
    h = make_client(lambda _: httpx.Response(200, json={"counters": []}))
    request = h.client._admin_request("counters", path=path, query=query)
    result = h.client._send(request)
    if inspect.isawaitable(result):
        await result
    return h.requests[0]


async def test_path_and_query_parameters_are_escaped_and_none_is_dropped(
    make_client: Factory, monkeypatch: pytest.MonkeyPatch
) -> None:
    sent = await synthetic(
        make_client,
        monkeypatch,
        {"id": "a/b c?#%", "part": ".."},
        {"limit": 5, "order": None, "flag": False, "on": True, "text": "x y&z=1"},
    )
    assert sent.method == "GET"
    assert sent.url.raw_path.decode().split("?", 1)[0] == (
        "/admin/v1/things/a%2Fb%20c%3F%23%25/parts/%2E%2E"
    )
    assert sorted(sent.url.params.multi_items()) == [
        ("flag", "false"),
        ("limit", "5"),
        ("on", "true"),
        ("text", "x y&z=1"),
    ]
    assert "order" not in sent.url.query.decode()
    assert sent.content == b""
    assert "content-type" not in sent.headers


async def test_query_order_does_not_change_the_request(
    make_client: Factory, monkeypatch: pytest.MonkeyPatch
) -> None:
    first = await synthetic(
        make_client, monkeypatch, {"id": "a", "part": "b"}, {"a": 1, "b": 2, "c": 3}
    )
    second = await synthetic(
        make_client, monkeypatch, {"id": "a", "part": "b"}, {"c": 3, "b": 2, "a": 1}
    )
    assert first.url == second.url


async def test_no_query_sends_no_query_string(
    make_client: Factory, monkeypatch: pytest.MonkeyPatch
) -> None:
    sent = await synthetic(
        make_client, monkeypatch, {"id": "a", "part": "b"}, {"x": None}
    )
    assert sent.url.query == b""
    assert sent.url.raw_path.decode() == "/admin/v1/things/a/parts/b"


@pytest.mark.parametrize(
    "path",
    [{}, {"id": "a"}, {"id": "a", "part": ""}, {"id": "a", "part": "b", "x": "c"}],
)
async def test_path_parameters_must_match_the_route(
    make_client: Factory, monkeypatch: pytest.MonkeyPatch, path: dict[str, str]
) -> None:
    monkeypatch.setitem(
        _client.ADMIN_ROUTES, "counters", ("GET", "/admin/v1/things/{id}/parts/{part}")
    )
    h = make_client()
    with pytest.raises(ValueError):
        h.client._admin_request("counters", path=path)
    assert not h.requests
