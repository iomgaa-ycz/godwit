from __future__ import annotations

import dataclasses
import json
from typing import Any

import httpx
import pytest
from conftest import Factory

import godwit

CLEAR = {
    "account": "account",
    "cleared": {"account_cooldown": True, "model_cooldowns": 2},
    "remaining": {
        "credential_locked": True,
        "breaker": "open",
        "breaker_open_until": None,
    },
}
RESET = {
    "account": "account",
    "reset": True,
    "breaker": {
        "state": "open",
        "open_until": "2026-01-01T00:00:00Z",
        "consecutive_failures": 5,
        "samples": 0,
        "failures": 0,
        "health": None,
    },
}
RELOAD = {
    "results": [{"source": "config.yaml", "result": "applied", "reason": None}],
    "watch_errors": [],
}
DISCOVERY = {
    "models": ["m"],
    "fetched_at": "2026-01-01T00:00:00Z",
    "attempted_at": "2026-01-01T00:00:00Z",
    "last_error": None,
    "last_error_status": None,
}


def refresh(discovery: Any) -> dict[str, Any]:
    return {"account": "a", "result": "succeeded", "discovery": discovery}


WINDOW = {"name": "w", "used_percent": 0, "resets_at": None, "span_seconds": 1}
QUOTA_NUMBER_NAME = {"observed_at": None, "windows": [{**WINDOW, "name": 1.5}]}
QUOTA_BAD_WINDOWS = {"observed_at": None, "windows": 5}
DISCOVERY_NUMBER_MODELS = {**DISCOVERY, "models": [1.5]}

ACCOUNT: dict[str, Any] = {
    "id": "account",
    "adapter": "up",
    "source_tags": ["standard"],
    "models": ["m"],
    "configured_models": ["m"],
    "auto_models": True,
    "exclude_models": [],
    "discovery": DISCOVERY,
    "generation": 1,
    "cooldown_until": None,
    "credential_locked": False,
    "model_cooldowns": [],
    "quota": {"observed_at": None, "windows": [WINDOW]},
    "breaker": {
        "state": "closed",
        "open_until": None,
        "consecutive_failures": 0,
        "samples": 0,
        "failures": 0,
        "health": 0,
    },
    "admission": {"active": 0, "queued": 0},
    "limits": {
        "max_concurrency": 0,
        "queue_limit": 0,
        "queue_wait_seconds": 0,
        "max_rpm": 0,
    },
    "weight": 1,
    "priority": 0,
    "preset": None,
    "proxy_set": False,
    "state": "normal",
    "state_reason": None,
    "recovers_at": None,
    "callable": True,
    "needs_person": False,
    "can_restore_quota": False,
}


SNAPSHOT_AT = "2026-01-01T00:00:00.000000000Z"


def accounts(account: Any) -> dict[str, Any]:
    return {
        "accounts": [account],
        "discovery_storage": "memory",
        "snapshot_at": SNAPSHOT_AT,
    }


@pytest.mark.parametrize(
    ("operation", "path", "method", "body"),
    [
        ("accounts", "/admin/v1/accounts", "GET", accounts(ACCOUNT)),
        (
            "counters",
            "/admin/v1/counters",
            "GET",
            {"counters": [{"event": "e", "count": 1}]},
        ),
        ("clear_cooldown", "/admin/v1/accounts/clear-cooldown", "POST", CLEAR),
        ("reset_breaker", "/admin/v1/accounts/reset-breaker", "POST", RESET),
        (
            "restore",
            "/admin/v1/accounts/restore",
            "POST",
            {"account": "account", "result": "restored", "quota": None},
        ),
        ("reload", "/admin/v1/reload", "POST", RELOAD),
    ],
)
async def test_admin_routes_key_and_timeout(
    make_client: Factory, operation: str, path: str, method: str, body: Any
) -> None:
    h = make_client(
        lambda _: httpx.Response(200, json=body),
        project="project",
        policy="policy",
        deadline_s=1,
    )
    result = await h.call(operation)
    request = h.requests[0]
    assert request.url.path == path
    assert request.method == method
    assert request.headers["Authorization"] == f"Bearer {h.admin_token}"
    assert h.api_key not in str(request.headers)
    assert not any(name.startswith("x-godwit-") for name in request.headers)
    assert request.extensions["timeout"] == {
        "connect": 10,
        "read": 150,
        "write": 10,
        "pool": 10,
    }
    if operation in ("restore", "clear_cooldown", "reset_breaker"):
        assert json.loads(request.content) == {"account": "account"}
    else:
        assert request.content == b""
    if operation in ("accounts", "counters"):
        with pytest.raises(TypeError):
            result[operation][0]["id"] = "changed"
    else:
        with pytest.raises(dataclasses.FrozenInstanceError):
            result.body = {}
        with pytest.raises(TypeError):
            result.body["changed"] = True
    assert len(h.requests) == 1


@pytest.mark.parametrize(
    "operation",
    [
        "accounts",
        "counters",
        "clear_cooldown",
        "reset_breaker",
        "restore",
        "reload",
        "refresh_models",
    ],
)
async def test_admin_token_required(make_client: Factory, operation: str) -> None:
    h = make_client(admin_token=None)
    with pytest.raises(ValueError, match="admin_token"):
        await h.call(operation)
    assert not h.requests


async def test_admin_only_client(make_client: Factory) -> None:
    body = {"accounts": [], "discovery_storage": "memory", "snapshot_at": SNAPSHOT_AT}
    h = make_client(lambda _: httpx.Response(200, json=body), api_key=None)
    assert (await h.call("accounts"))["accounts"] == ()


@pytest.mark.parametrize(
    "result",
    [
        "restored",
        "not_restored",
        "uncertain",
        "adapter_error",
        "panic",
        "discarded",
        "timeout",
    ],
)
async def test_restored_only_on_restored(make_client: Factory, result: str) -> None:
    quota = {"observed_at": "2026-11-16T00:00:00Z", "windows": [{"used_percent": 1.0}]}
    h = make_client(
        lambda _: httpx.Response(
            200, json={"account": "account", "result": result, "quota": quota}
        )
    )
    response = await h.call("restore")
    assert response.result == result
    assert response.restored is (result == "restored")
    assert response.quota["windows"][0]["used_percent"] == 1.0
    with pytest.raises(TypeError):
        response.quota["windows"][0]["used_percent"] = 100


@pytest.mark.parametrize(
    ("results", "watch_errors", "ok", "skipped"),
    [
        ([], [], True, ()),
        (["applied"], [], True, ()),
        (["applied", "applied"], [], True, ()),
        (["invalid"], [], False, ()),
        (["refused"], [], False, ()),
        (["failed"], [], False, ()),
        (["skipped"], [], False, ("source-0",)),
        (["applied", "skipped"], [], False, ("source-1",)),
        (["applied"], ["accounts"], False, ()),
        ([], ["accounts"], False, ()),
    ],
)
async def test_reload_all_applied_watch_errors_and_skipped(
    make_client: Factory,
    results: list[str],
    watch_errors: list[str],
    ok: bool,
    skipped: tuple[str, ...],
) -> None:
    body = {
        "results": [
            {
                "source": f"source-{i}",
                "result": value,
                "reason": "invalid configuration" if value == "invalid" else None,
            }
            for i, value in enumerate(results)
        ],
        "watch_errors": watch_errors,
    }
    h = make_client(lambda _: httpx.Response(200, json=body))
    response = await h.call("reload")
    assert response.ok is ok
    assert tuple(source.source for source in response.skipped) == skipped
    assert response.watch_errors == tuple(watch_errors)
    assert tuple(source.result for source in response.results) == tuple(results)
    if response.results:
        with pytest.raises(dataclasses.FrozenInstanceError):
            response.results[0].result = "applied"
        with pytest.raises(TypeError):
            response.body["results"][0]["result"] = "applied"


ADMIN_ERRORS = [
    (400, "bad_request"),
    (400, "template_account"),
    (400, "restore_unsupported"),
    (401, "unauthorized"),
    (403, "cross_origin"),
    (403, "remote_disabled"),
    (403, "insecure_transport"),
    (403, "banned"),
    (404, "not_found"),
    (404, "account_not_found"),
    (405, "method_not_allowed"),
    (409, "generation_changed"),
    (409, "restore_in_progress"),
    (500, "internal_error"),
    (503, "reload_unavailable"),
    (503, "restore_unavailable"),
    (504, "reload_timeout"),
]


@pytest.mark.parametrize(("status", "code"), ADMIN_ERRORS)
async def test_admin_errors_separate_mapping(
    make_client: Factory, status: int, code: str
) -> None:
    h = make_client(
        lambda _: httpx.Response(
            status,
            json={"error": {"code": code, "message": "failed"}},
            headers={"X-Godwit-Outcome": "deadline_exceeded"},
        )
    )
    with pytest.raises(godwit.AdminError) as caught:
        await h.call("reload")
    assert type(caught.value) is godwit.AdminError
    assert caught.value.status_code == status
    assert caught.value.code == code
    assert len(h.requests) == 1


@pytest.mark.parametrize(
    "content",
    [
        b"404 page not found",
        b"[]",
        b'{"detail":{"code":"internal_error"}}',
        b'{"error":{"code":"not_found"}}',
        b'{"error":{"code":1,"message":"bad"}}',
    ],
)
async def test_non_admin_error_format_has_no_code(
    make_client: Factory, content: bytes
) -> None:
    h = make_client(lambda _: httpx.Response(404, content=content))
    with pytest.raises(godwit.AdminError) as caught:
        await h.call("accounts")
    assert caught.value.code is None


@pytest.mark.parametrize(
    ("operation", "body"),
    [
        ("accounts", {}),
        ("accounts", {"accounts": None}),
        ("accounts", {"accounts": [1]}),
        ("accounts", {"accounts": [], "discovery_storage": "disk"}),
        ("accounts", {"accounts": [], "storage": "memory"}),
        ("accounts", {"accounts": [], "discovery_storage": None}),
        ("accounts", accounts({k: v for k, v in ACCOUNT.items() if k != "quota"})),
        ("accounts", accounts({**ACCOUNT, "auto_models": "yes"})),
        ("accounts", accounts({**ACCOUNT, "configured_models": "m"})),
        ("accounts", accounts({**ACCOUNT, "exclude_models": [1]})),
        ("accounts", accounts({**ACCOUNT, "source_tags": None})),
        ("accounts", accounts({**ACCOUNT, "source_tags": ["Standard"]})),
        ("accounts", accounts({**ACCOUNT, "source_tags": ["x" * 65]})),
        (
            "accounts",
            accounts({k: v for k, v in ACCOUNT.items() if k != "source_tags"}),
        ),
        ("accounts", accounts({**ACCOUNT, "discovery": 1})),
        ("accounts", accounts({**ACCOUNT, "id": None})),
        ("accounts", accounts({**ACCOUNT, "adapter": 1})),
        ("accounts", accounts({**ACCOUNT, "models": "m"})),
        ("accounts", accounts({**ACCOUNT, "generation": "1"})),
        ("accounts", accounts({**ACCOUNT, "generation": -1})),
        ("accounts", accounts({**ACCOUNT, "admission": []})),
        ("accounts", accounts({**ACCOUNT, "admission": {"active": 0}})),
        ("accounts", accounts({**ACCOUNT, "admission": {"active": 0, "queued": None}})),
        ("accounts", {**accounts(ACCOUNT), "snapshot_at": None}),
        ("accounts", {**accounts(ACCOUNT), "snapshot_at": "2026-01-01T00:00:00Z"}),
        ("accounts", {**accounts(ACCOUNT), "snapshot_at": "2026-01-01T00:00:00.123Z"}),
        (
            "accounts",
            {**accounts(ACCOUNT), "snapshot_at": "2026-01-01T00:00:00.1234567890Z"},
        ),
        (
            "accounts",
            {**accounts(ACCOUNT), "snapshot_at": "2026-01-01T00:00:00.123456789+00:00"},
        ),
        (
            "accounts",
            {k: v for k, v in accounts(ACCOUNT).items() if k != "snapshot_at"},
        ),
        ("accounts", accounts({**ACCOUNT, "credential_locked": 1})),
        (
            "accounts",
            accounts({**ACCOUNT, "cooldown_until": "2026-01-01T00:00:00,5Z"}),
        ),
        ("accounts", accounts({**ACCOUNT, "model_cooldowns": {}})),
        ("accounts", accounts({**ACCOUNT, "model_cooldowns": [{"model": "m"}]})),
        ("accounts", accounts({**ACCOUNT, "quota": "x"})),
        ("accounts", accounts({**ACCOUNT, "quota": QUOTA_BAD_WINDOWS})),
        ("accounts", accounts({**ACCOUNT, "breaker": None})),
        ("accounts", accounts({**ACCOUNT, "id": 1.5})),
        ("accounts", accounts({**ACCOUNT, "adapter": 1e0})),
        ("accounts", accounts({**ACCOUNT, "models": [1.5]})),
        ("accounts", accounts({**ACCOUNT, "configured_models": [1e0]})),
        ("accounts", accounts({**ACCOUNT, "exclude_models": [1.5]})),
        ("accounts", accounts({**ACCOUNT, "discovery": DISCOVERY_NUMBER_MODELS})),
        ("accounts", accounts({**ACCOUNT, "quota": QUOTA_NUMBER_NAME})),
        ("refresh_models", refresh({**DISCOVERY, "models": [1.5]})),
        ("refresh_models", refresh({**DISCOVERY, "models": [1e0]})),
        (
            "accounts",
            accounts(
                {**ACCOUNT, "discovery": {**DISCOVERY, "last_error_status": 502.5}}
            ),
        ),
        (
            "accounts",
            accounts(
                {
                    **ACCOUNT,
                    "discovery": {
                        **DISCOVERY,
                        "fetched_at": "2026-01-01T00:00:00,5Z",
                    },
                }
            ),
        ),
        ("counters", {"counters": {}}),
        ("counters", {"counters": [None]}),
        ("clear_cooldown", {}),
        ("clear_cooldown", {**CLEAR, "account": None}),
        (
            "clear_cooldown",
            {**CLEAR, "cleared": {"account_cooldown": 1, "model_cooldowns": 1}},
        ),
        (
            "clear_cooldown",
            {**CLEAR, "cleared": {"account_cooldown": True, "model_cooldowns": -1}},
        ),
        ("clear_cooldown", {**CLEAR, "remaining": {}}),
        ("reset_breaker", {k: v for k, v in RESET.items() if k != "breaker"}),
        ("reset_breaker", {**RESET, "reset": 1}),
        ("reset_breaker", {**RESET, "breaker": "open"}),
        ("reset_breaker", {**RESET, "breaker": {"state": "open"}}),
        ("restore", {"account": "a", "result": "restored"}),
        ("restore", {"account": "a", "result": "restored", "quota": []}),
        ("refresh_models", refresh(None)),
        ("refresh_models", refresh({})),
        ("refresh_models", refresh({**DISCOVERY, "models": 5})),
        ("refresh_models", refresh({**DISCOVERY, "models": ["m", 1]})),
        ("refresh_models", refresh({**DISCOVERY, "fetched_at": "not-a-time"})),
        (
            "refresh_models",
            refresh({**DISCOVERY, "attempted_at": "2026-01-01T00:00:00"}),
        ),
        ("refresh_models", refresh({**DISCOVERY, "last_error_status": -5})),
        ("refresh_models", refresh({**DISCOVERY, "last_error_status": True})),
        (
            "refresh_models",
            refresh({**DISCOVERY, "attempted_at": "2026-01-01X00:00:00Z"}),
        ),
        ("refresh_models", refresh({**DISCOVERY, "fetched_at": "20260101T000000Z"})),
        (
            "refresh_models",
            refresh({**DISCOVERY, "attempted_at": "2026-01-01 00:00:00Z"}),
        ),
        (
            "refresh_models",
            refresh({**DISCOVERY, "fetched_at": "2026-01-01T00:00:00+00:00"}),
        ),
        (
            "refresh_models",
            refresh({**DISCOVERY, "attempted_at": "2026-01-01T00:00:60Z"}),
        ),
        (
            "refresh_models",
            refresh({**DISCOVERY, "fetched_at": "2026-02-30T00:00:00Z"}),
        ),
        ("refresh_models", refresh({**DISCOVERY, "last_error_status": 502.5})),
        ("reload", {}),
        ("reload", {"results": [], "watch_errors": None}),
        ("reload", {"results": [], "watch_errors": [None]}),
        (
            "reload",
            {"results": [{"source": "a", "result": "applied"}], "watch_errors": []},
        ),
        ("reload", {"results": [None], "watch_errors": []}),
    ],
)
async def test_admin_malformed_2xx_rejected(
    make_client: Factory, operation: str, body: Any
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=body))
    with pytest.raises(godwit.ResponseFormatError):
        await h.call(operation)


@pytest.mark.parametrize(
    "stamp",
    [
        "2026-01-01T00:00:00Z",
        "2026-01-01T00:00:00.5Z",
        "2026-01-01T00:00:00.123456789Z",
        "0000-01-01T00:00:00Z",
        "2024-02-29T23:59:59Z",
    ],
)
async def test_admin_accepts_rfc3339_discovery_timestamps(
    make_client: Factory, stamp: str
) -> None:
    h = make_client(
        lambda _: httpx.Response(
            200,
            json=refresh({**DISCOVERY, "fetched_at": stamp, "attempted_at": stamp}),
        )
    )
    result = await h.call("refresh_models")
    assert result.discovery["fetched_at"] == stamp
    assert result.discovery["attempted_at"] == stamp


RAW_REFRESH = (
    '{"account":"a","result":"succeeded","discovery":{"models":["m"],'
    '"fetched_at":"2026-01-01T00:00:00Z","attempted_at":"2026-01-01T00:00:00Z",'
    '"last_error":null,"last_error_status":%s}}'
)


def raw_refresh(literal: str) -> httpx.Response:
    return httpx.Response(200, content=RAW_REFRESH % literal)


@pytest.mark.parametrize(
    "literal",
    [
        "502.00000000000001",
        "9007199254740992.5",
        "1e-999",
        "65536",
        "1e999",
        "-502",
    ],
)
async def test_admin_rejects_non_integral_discovery_status(
    make_client: Factory, literal: str
) -> None:
    h = make_client(lambda _: raw_refresh(literal))
    with pytest.raises(godwit.ResponseFormatError):
        await h.call("refresh_models")


@pytest.mark.parametrize(
    "literal", ["502", "502.0", "65535", "0e999999999999999999999"]
)
async def test_admin_accepts_integral_discovery_status(
    make_client: Factory, literal: str
) -> None:
    h = make_client(lambda _: raw_refresh(literal))
    result = await h.call("refresh_models")
    assert result.result == "succeeded"
    assert result.discovery["last_error_status"] == float(literal)


@pytest.mark.parametrize(
    ("path", "literal", "accepted"),
    [
        ("generation", "1.0", True),
        ("generation", "1e0", True),
        ("generation", "1.5", False),
        ("admission.active", "1.0", True),
        ("admission.queued", "1e0", True),
        ("discovery.last_error_status", "65535", True),
        ("discovery.last_error_status", "65536", False),
        ("discovery.last_error_status", "502.5", False),
        ("quota.windows.0.used_percent", "1e999", False),
        ("quota.windows.0.used_percent", "1e308", True),
        ("quota.windows.0.used_percent", "1.7976931348623158e308", True),
        ("quota.windows.0.span_seconds", "1e-999", False),
        ("breaker.health", "1e999", False),
    ],
)
async def test_admin_account_view_uses_raw_json_numbers(
    make_client: Factory, path: str, literal: str, accepted: bool
) -> None:
    account = {**ACCOUNT, "generation": 0, "admission": {"active": 0, "queued": 0}}
    account["discovery"] = {**DISCOVERY, "last_error_status": 0}
    leaf = path.rsplit(".", 1)[-1]
    raw = json.dumps(accounts(account)).replace(f'"{leaf}": 0', f'"{leaf}": {literal}')
    if leaf == "span_seconds":
        raw = raw.replace('"span_seconds": 1', f'"span_seconds": {literal}')
    h = make_client(lambda _: httpx.Response(200, content=raw))
    if not accepted:
        with pytest.raises(godwit.ResponseFormatError):
            await h.call("accounts")
        return
    node = (await h.call("accounts"))["accounts"][0]
    for key in path.split("."):
        node = node[int(key)] if key.isdigit() else node[key]
    assert node == float(literal)


@pytest.mark.parametrize(
    "operation",
    [
        "accounts",
        "counters",
        "clear_cooldown",
        "reset_breaker",
        "restore",
        "reload",
        "refresh_models",
    ],
)
@pytest.mark.parametrize("content", [b"", b"invalid", b"[]", b"null"])
async def test_admin_2xx_invalid_json(
    make_client: Factory, operation: str, content: bytes
) -> None:
    h = make_client(lambda _: httpx.Response(200, content=content))
    with pytest.raises(godwit.ResponseFormatError):
        await h.call(operation)


async def test_session_cookie_headers_do_not_change_parsing(
    make_client: Factory,
) -> None:
    headers = [
        ("Set-Cookie", "godwit_admin_session=abc; Path=/admin; HttpOnly"),
        ("Cache-Control", "no-store"),
    ]
    h = make_client(
        lambda _: httpx.Response(200, json={"counters": []}, headers=headers)
    )
    assert dict(await h.call("counters")) == {"counters": ()}
    assert dict(await h.call("counters")) == {"counters": ()}
    for request in h.requests:
        assert request.headers["Authorization"] == f"Bearer {h.admin_token}"
        assert not {"origin", "sec-fetch-site"} & set(request.headers)
