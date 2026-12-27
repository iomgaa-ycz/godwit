from __future__ import annotations

import asyncio
import dataclasses
import inspect
import json
from typing import Any, cast

import httpx
import pytest
from conftest import Factory

import godwit


async def invoke(client: Any, name: str, *args: Any, **kwargs: Any) -> Any:
    result = getattr(client.admin, name)(*args, **kwargs)
    return await result if inspect.isawaitable(result) else result


@pytest.mark.parametrize(
    "status", ["pending", "writing", "done", "failed", "expired", "cancelled"]
)
async def test_login_status_is_typed(make_client: Factory, status: str) -> None:
    body = {"session": "session", "account": "a", "status": status}
    if status == "done":
        body["plan_type"] = "plus"
    if status == "failed":
        body["error"] = "upstream_failed"
    h = make_client(lambda _: httpx.Response(200, json=body))
    result = await invoke(h.client, "codex_login_status", "session")
    assert isinstance(result, godwit.CodexLoginStatus)
    assert result.status == status
    assert result.terminal is (status not in ("pending", "writing"))
    assert json.loads(h.requests[0].content) == {"session": "session"}
    with pytest.raises(dataclasses.FrozenInstanceError):
        cast(Any, result).status = "done"
    with pytest.raises(TypeError):
        cast(Any, result.body)["status"] = "done"


async def test_login_start_preserves_optional_fields(make_client: Factory) -> None:
    body = {
        "session": "session",
        "verification_url": "https://auth.example/device",
        "user_code": "ABCD",
        "expires_at": "2026-01-01T00:15:00Z",
    }
    h = make_client(lambda _: httpx.Response(200, json=body))
    result = await invoke(
        h.client,
        "codex_login_start",
        "a",
        [{"name": "m", "alias": "n"}],
        proxy="direct",
        settings={},
    )
    assert isinstance(result, godwit.CodexLoginStarted)
    assert result.user_code == "ABCD"
    assert json.loads(h.requests[0].content) == {
        "account": "a",
        "models": [{"name": "m", "alias": "n"}],
        "proxy": "direct",
        "settings": {},
    }


@pytest.mark.parametrize("status", ["done", "failed", "expired", "cancelled"])
async def test_login_wait_stops_at_each_terminal(
    make_client: Factory, monkeypatch: pytest.MonkeyPatch, status: str
) -> None:
    sleeps: list[float] = []
    monkeypatch.setattr("godwit._client.time.sleep", sleeps.append)

    async def sleep(interval: float) -> None:
        sleeps.append(interval)

    monkeypatch.setattr(asyncio, "sleep", sleep)
    states = iter(["pending", "writing", status])

    def handler(_: httpx.Request) -> httpx.Response:
        state = next(states)
        body = {"session": "session", "account": "a", "status": state}
        if state == "done":
            body["plan_type"] = "plus"
        if state == "failed":
            body["error"] = "denied"
        return httpx.Response(200, json=body)

    h = make_client(handler)
    result = await invoke(h.client, "codex_login_wait", "session", interval=2)
    assert result.status == status
    assert sleeps == [2, 2]
    assert len(h.requests) == 3


@pytest.mark.parametrize(
    "body",
    [
        {"session": "s", "account": "a", "status": "unknown"},
        {"session": "s", "account": "a", "status": "done"},
        {"session": "s", "account": "a", "status": "failed", "error": "invented"},
        {"session": "s", "account": "a", "status": "pending", "plan_type": "plus"},
    ],
)
async def test_invalid_login_responses(make_client: Factory, body: Any) -> None:
    h = make_client(lambda _: httpx.Response(200, json=body))
    with pytest.raises(godwit.ResponseFormatError):
        await invoke(h.client, "codex_login_cancel", "s")


async def test_login_start_omits_models_and_sends_new_fields(
    make_client: Factory,
) -> None:
    body = {
        "session": "session",
        "verification_url": "https://auth.example/device",
        "user_code": "ABCD",
        "expires_at": "2026-01-01T00:15:00Z",
    }
    h = make_client(lambda _: httpx.Response(200, json=body))
    result = await invoke(h.client, "codex_login_start", "a")
    assert isinstance(result, godwit.CodexLoginStarted)
    assert json.loads(h.requests[0].content) == {"account": "a"}

    h = make_client(lambda _: httpx.Response(200, json=body))
    await invoke(
        h.client,
        "codex_login_start",
        "a",
        auto_models=True,
        exclude_models=["re:^gpt-.*-image$", "*preview*"],
    )
    assert json.loads(h.requests[0].content) == {
        "account": "a",
        "auto_models": True,
        "exclude_models": ["re:^gpt-.*-image$", "*preview*"],
    }


async def test_start_proxy_redacted_in_errors(make_client: Factory) -> None:
    proxy = "http://test-user:test-pass@proxy.invalid:8080"
    h = make_client(
        lambda _: httpx.Response(
            502, json={"error": {"code": "login_upstream_failed", "message": proxy}}
        )
    )
    with pytest.raises(godwit.AdminError) as caught:
        await invoke(h.client, "codex_login_start", "a", ["m"], proxy=proxy)
    assert caught.value.code == "login_upstream_failed"
    assert proxy not in str(caught.value) + caught.value.body_text
    assert len(h.requests) == 1
