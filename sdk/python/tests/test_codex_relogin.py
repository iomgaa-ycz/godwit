from __future__ import annotations

import inspect
import json
from typing import Any

import httpx
import pytest
from conftest import Factory

import godwit

STARTED = {
    "session": "session",
    "verification_url": "https://auth.example/device",
    "user_code": "ABCD",
    "expires_at": "2026-01-01T00:15:00Z",
}


async def invoke(client: Any, name: str, *args: Any, **kwargs: Any) -> Any:
    result = getattr(client.admin, name)(*args, **kwargs)
    return await result if inspect.isawaitable(result) else result


async def test_relogin_sends_only_the_account(make_client: Factory) -> None:
    h = make_client(lambda _: httpx.Response(200, json=STARTED))
    result = await invoke(h.client, "codex_login_relogin", "a")
    assert isinstance(result, godwit.CodexLoginStarted)
    assert result.session == "session"
    request = h.requests[0]
    assert (request.method, request.url.path) == (
        "POST",
        "/admin/v1/codex/login/relogin",
    )
    assert json.loads(request.content) == {"account": "a"}


async def test_relogin_takes_no_other_arguments(make_client: Factory) -> None:
    h = make_client(lambda _: httpx.Response(200, json=STARTED))
    with pytest.raises(TypeError):
        await invoke(h.client, "codex_login_relogin", "a", proxy="direct")
    assert not h.requests


async def test_relogin_rejects_a_malformed_answer(make_client: Factory) -> None:
    h = make_client(lambda _: httpx.Response(200, json={**STARTED, "extra": 1}))
    with pytest.raises(godwit.ResponseFormatError):
        await invoke(h.client, "codex_login_relogin", "a")


async def test_relogin_errors_keep_their_codes(make_client: Factory) -> None:
    body = {"error": {"code": "template_account", "message": "fixed"}}
    h = make_client(lambda _: httpx.Response(400, json=body))
    with pytest.raises(godwit.AdminError) as caught:
        await invoke(h.client, "codex_login_relogin", "a")
    assert caught.value.code == "template_account"


@pytest.mark.parametrize(
    ("error", "accepted"),
    [("account_mismatch", True), ("account_changed", True), ("brand_new", False)],
)
async def test_status_error_values(
    make_client: Factory, error: str, accepted: bool
) -> None:
    body = {"session": "s", "account": "a", "status": "failed", "error": error}
    h = make_client(lambda _: httpx.Response(200, json=body))
    if accepted:
        result = await invoke(h.client, "codex_login_status", "s")
        assert result.error == error and result.terminal
    else:
        with pytest.raises(godwit.ResponseFormatError):
            await invoke(h.client, "codex_login_status", "s")
