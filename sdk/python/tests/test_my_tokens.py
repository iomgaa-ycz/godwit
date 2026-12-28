from __future__ import annotations

import copy
import dataclasses
import json
import secrets
from typing import Any

import httpx
import pytest
from conftest import Factory

import godwit

TOKEN: dict[str, Any] = {
    "id": "tok_1",
    "prefix": "gwa_fixture1",
    "name": "ci",
    "permissions": ["auth.manage_own_tokens", "gateway.read"],
    "created_at": "2026-01-02T00:00:00Z",
    "expires_at": None,
    "status": "active",
}
REVOKED = {"id": "tok_1", "result": "revoked"}


def tokens(**changes: Any) -> dict[str, Any]:
    return {"tokens": [{**copy.deepcopy(TOKEN), **changes}]}


async def test_my_tokens_sends_the_bearer_and_returns_the_frozen_body(
    make_client: Factory,
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=tokens()))
    result = await h.call("my_tokens")
    sent = h.requests[0]
    assert (sent.method, sent.url.raw_path) == ("GET", b"/admin/v1/my/tokens")
    assert sent.content == b""
    assert sent.headers["Authorization"] == f"Bearer {h.admin_token}"
    assert "x-godwit-admin-secret" not in sent.headers
    (item,) = result["tokens"]
    assert item["permissions"] == ("auth.manage_own_tokens", "gateway.read")
    assert item["expires_at"] is None
    with pytest.raises(TypeError):
        item["status"] = "revoked"


@pytest.mark.parametrize(
    "body",
    [
        {"tokens": []},
        tokens(status="revoked"),
        tokens(status="expired", expires_at="2026-01-03T00:00:00Z"),
    ],
)
async def test_my_tokens_accepts_every_status(
    make_client: Factory, body: dict[str, Any]
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=body))
    result = await h.call("my_tokens")
    assert [item["status"] for item in result["tokens"]] == [
        item["status"] for item in body["tokens"]
    ]


@pytest.mark.parametrize(
    "body",
    [
        {},
        {"tokens": None},
        {"tokens": [], "extra": 1},
        {"tokens": [{k: v for k, v in TOKEN.items() if k != "expires_at"}]},
        tokens(hash="x"),
        tokens(id=""),
        tokens(prefix="gwa"),
        tokens(prefix="gwa_" + "x" * 13),
        tokens(name=""),
        tokens(permissions=["unknown.perm"]),
        tokens(created_at=None),
        tokens(expires_at="2026-01-02T00:00:00+08:00"),
        tokens(status="disabled"),
    ],
)
async def test_my_tokens_rejects_malformed_answers(
    make_client: Factory, body: dict[str, Any]
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=body))
    with pytest.raises(godwit.ResponseFormatError):
        await h.call("my_tokens")


async def test_revoke_my_token_posts_the_id(make_client: Factory) -> None:
    h = make_client(lambda _: httpx.Response(200, json=REVOKED))
    result = await h.call("revoke_my_token", token_id="tok_1")
    sent = h.requests[0]
    assert (sent.method, sent.url.raw_path) == ("POST", b"/admin/v1/my/tokens/revoke")
    assert json.loads(sent.content) == {"id": "tok_1"}
    assert sent.headers["Authorization"] == f"Bearer {h.admin_token}"
    assert "x-godwit-admin-secret" not in sent.headers
    assert isinstance(result, godwit.RevokeMyTokenResult)
    assert (result.id, result.result, result.revoked) == ("tok_1", "revoked", True)
    assert dict(result.body) == REVOKED
    with pytest.raises(dataclasses.FrozenInstanceError):
        result.id = "changed"  # type: ignore[misc]


@pytest.mark.parametrize(
    "body",
    [
        {"id": "tok_1"},
        {"id": "", "result": "revoked"},
        {"id": "tok_1", "result": "not_revoked"},
        {**REVOKED, "extra": 1},
    ],
)
async def test_revoke_my_token_rejects_malformed_answers(
    make_client: Factory, body: dict[str, Any]
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=body))
    with pytest.raises(godwit.ResponseFormatError):
        await h.call("revoke_my_token", token_id="tok_1")


async def test_revoke_my_token_requires_an_id(make_client: Factory) -> None:
    h = make_client()
    with pytest.raises(ValueError, match="token_id is required"):
        await h.call("revoke_my_token", token_id="")
    assert not h.requests


async def test_revoke_my_token_is_not_retried(make_client: Factory) -> None:
    def fail(request: httpx.Request) -> httpx.Response:
        raise httpx.ReadError("lost", request=request)

    h = make_client(fail)
    with pytest.raises(godwit.GodwitTransportError) as caught:
        await h.call("revoke_my_token", token_id="tok_1")
    assert len(h.requests) == caught.value.attempts == 1


@pytest.mark.parametrize(
    ("operation", "arguments"),
    [("my_tokens", {}), ("revoke_my_token", {"token_id": "tok_1"})],
)
async def test_token_routes_need_admin_token_and_redact_it(
    make_client: Factory, operation: str, arguments: dict[str, str]
) -> None:
    keyless = make_client(admin_token=None)
    with pytest.raises(ValueError, match="admin_token is required for management"):
        await keyless.call(operation, **arguments)
    assert not keyless.requests

    admin_token = "gwa_" + secrets.token_urlsafe(32)
    h = make_client(
        lambda _: httpx.Response(
            403, json={"error": {"code": "forbidden", "message": admin_token}}
        ),
        admin_token=admin_token,
    )
    with pytest.raises(godwit.AdminError) as caught:
        await h.call(operation, **arguments)
    assert caught.value.code == "forbidden"
    assert admin_token not in str(caught.value) + repr(vars(caught.value))
    assert "[REDACTED]" in caught.value.body_text


async def test_admin_token_is_named_in_validation_errors(make_client: Factory) -> None:
    with pytest.raises(ValueError, match="^admin_token must be nonempty") as caught:
        make_client(admin_token="gwa_with space")
    assert "gwa_with" not in str(caught.value)
    with pytest.raises(TypeError, match="admin_key"):
        make_client(admin_key="gwa_old_name")
