from __future__ import annotations

import inspect
import json
from collections.abc import Mapping
from pathlib import Path
from typing import Any
from urllib.parse import parse_qsl, unquote

import httpx
import jsonschema
import pytest
import yaml
from conftest import Factory
from parity import shared

import godwit
from godwit._client import ADMIN_FILTERS, ADMIN_ROUTES

CONTRACT = Path(__file__).resolve().parents[3] / "api" / "admin"
DOCUMENT = yaml.safe_load((CONTRACT / "openapi.yaml").read_text())
ALL_CASES = [
    json.loads(path.read_text()) for path in sorted((CONTRACT / "cases").glob("*.json"))
]


def pattern(path: str) -> str:
    path = path.split("?", 1)[0]
    if path in DOCUMENT["paths"]:
        return path
    matches = [
        candidate
        for candidate in DOCUMENT["paths"]
        if "{" in candidate
        and len(candidate.split("/")) == len(path.split("/"))
        and all(
            part.startswith("{") or part == actual
            for part, actual in zip(candidate.split("/"), path.split("/"), strict=True)
        )
    ]
    assert len(matches) == 1, path
    return str(matches[0])


def replayed(case: dict[str, Any]) -> bool:
    if case.get("browser_only"):
        return False
    request = case["request"]
    route = DOCUMENT["paths"][pattern(request["path"])][request["method"].lower()]
    return not route.get("x-browser-only")


CASES = [case for case in ALL_CASES if replayed(case)]


def plain(value: Any) -> Any:
    if isinstance(value, Mapping):
        return {key: plain(item) for key, item in value.items()}
    if isinstance(value, tuple):
        return [plain(item) for item in value]
    return value


def operation(case: dict[str, Any]) -> dict[str, Any]:
    request = case["request"]
    result: dict[str, Any] = DOCUMENT["paths"][pattern(request["path"])][
        request["method"].lower()
    ]
    return result


def response_validator(case: dict[str, Any]) -> Any:
    response = operation(case)["responses"][str(case["expect"]["status"])]
    if "$ref" in response:
        response = DOCUMENT["components"]["responses"][response["$ref"].split("/")[-1]]
    schema = {
        "$schema": "https://json-schema.org/draft/2020-12/schema",
        "components": DOCUMENT["components"],
        "allOf": [response["content"]["application/json"]["schema"]],
    }
    jsonschema.Draft202012Validator.check_schema(schema)
    return jsonschema.Draft202012Validator(
        schema, format_checker=jsonschema.FormatChecker()
    )


def test_shared_cases_are_present_and_unique() -> None:
    assert DOCUMENT["openapi"] == "3.1.0"
    assert CASES
    assert len({case["id"] for case in CASES}) == len(CASES)
    assert len(ALL_CASES) - len(CASES) == 52
    assert sum(1 for c in CASES if c["id"].endswith("-insecure_transport")) == 26
    assert {operation(case)["operationId"] for case in CASES} == {
        "accounts",
        "account",
        "counters",
        "calls",
        "calls_stats",
        "call_detail",
        "events",
        "event_detail",
        "status",
        "config",
        "plugins",
        "capabilities",
        "my_tokens",
        "revoke_my_token",
        "clear_cooldown",
        "restore",
        "refresh_models",
        "reload",
        "create_account",
        "update_account",
        "delete_account",
        "presets",
        "codex_login_start",
        "codex_login_relogin",
        "codex_login_status",
        "codex_login_cancel",
    }


@pytest.mark.parametrize("case", [shared("case", case) for case in CASES])
async def test_shared_contract_sdk_replay(
    make_client: Factory, case: dict[str, Any]
) -> None:
    expected = case["expect"]
    request = case["request"]
    assert request["secret"] is True
    response_validator(case).validate(expected["body"])
    headers = [(k, v) for k, vs in expected.get("headers", {}).items() for v in vs]
    h = make_client(
        lambda _: httpx.Response(
            expected["status"], json=expected["body"], headers=headers
        )
    )
    name = operation(case)["operationId"]
    method = getattr(h.client.admin, operation(case).get("x-sdk-name", name))
    args: tuple[Any, ...]
    if name == "revoke_my_token":
        args = (request["body"]["id"],)
    elif request["body"] is not None:
        args = (request["body"].get("account", request["body"].get("session")),)
    elif name in ("account", "call_detail", "event_detail"):
        args = (unquote(request["path"].split("?", 1)[0].rsplit("/", 1)[1]),)
    else:
        args = ()

    kwargs: dict[str, Any] = {}
    if name in ("calls", "calls_stats", "events"):
        kwargs.update(
            {
                key: int(value) if value.isdigit() else value
                for key, value in parse_qsl(request["path"].partition("?")[2])
            }
        )
    if name == "codex_login_start":
        if "models" in request["body"]:
            args += (request["body"]["models"],)
        kwargs.update(
            {k: v for k, v in request["body"].items() if k not in ("account", "models")}
        )
    elif name == "create_account":
        args += (request["body"]["definition"],)
        if "preset" in request["body"]:
            kwargs["preset"] = request["body"]["preset"]
    elif name == "update_account":
        args += (request["body"]["patch"],)

    async def call() -> Any:
        value = method(*args, **kwargs)
        return await value if inspect.isawaitable(value) else value

    if expected["status"] >= 300:
        with pytest.raises(godwit.AdminError) as caught:
            await call()
        assert type(caught.value) is godwit.AdminError
        assert caught.value.status_code == expected["status"]
        assert caught.value.code == expected["body"]["error"]["code"]
        assert json.loads(caught.value.body_text) == expected["body"]
    else:
        result = await call()
        if name == "presets":
            actual = {"presets": [plain(preset.body) for preset in result]}
            for preset, entry in zip(result, expected["body"]["presets"], strict=True):
                assert {name: plain(getattr(preset, name)) for name in entry} == {
                    **entry,
                    "low_balance": entry["low_balance"]
                    and godwit.LowBalance(**entry["low_balance"]),
                }
        else:
            actual = plain(
                result
                if name
                in (
                    "accounts",
                    "account",
                    "counters",
                    "calls",
                    "calls_stats",
                    "call_detail",
                    "events",
                    "event_detail",
                    "status",
                    "config",
                    "plugins",
                    "capabilities",
                    "my_tokens",
                )
                else result.body
            )
        if name in ("create_account", "update_account", "delete_account"):
            assert result.account == expected["body"]["account"]
            assert result.result == "applied"
            assert plain(result.reload.body) == expected["body"]["reload"]
        assert actual == expected["body"]
        response_validator(case).validate(actual)
        if name == "clear_cooldown":
            assert result.account == expected["body"]["account"]
            assert plain(result.cleared) == expected["body"]["cleared"]
            assert plain(result.remaining) == expected["body"]["remaining"]
        elif name == "restore":
            assert result.result == expected["body"]["result"]
            assert result.restored is (expected["body"]["result"] == "restored")
            assert plain(result.quota) == expected["body"]["quota"]
        elif name == "revoke_my_token":
            assert result.id == expected["body"]["id"]
            assert result.result == expected["body"]["result"]
            assert result.revoked is True
        elif name == "reload":
            sources = expected["body"]["results"]
            assert result.ok is (
                all(source["result"] == "applied" for source in sources)
                and not expected["body"]["watch_errors"]
            )
            assert [source.source for source in result.skipped] == [
                source["source"] for source in sources if source["result"] == "skipped"
            ]
            assert plain(result.watch_errors) == expected["body"]["watch_errors"]
    assert len(h.requests) == 1
    sent = h.requests[0]
    assert sent.method == request["method"]
    assert sent.url.raw_path.decode() == request["path"]
    assert sent.headers["Authorization"] == f"Bearer {h.admin_token}"
    assert h.api_key not in str(sent.headers)
    assert not any(name.startswith("x-godwit-") for name in sent.headers)
    assert not {"origin", "sec-fetch-site", "cookie"} & set(sent.headers)
    assert sent.extensions["timeout"] == {
        "connect": 10,
        "read": 150,
        "write": 10,
        "pool": 10,
    }
    if request["body"] is None:
        assert sent.content == b""
    else:
        assert json.loads(sent.content) == request["body"]


def sdk_routes() -> list[tuple[str, str, dict[str, Any]]]:
    return [
        (method.upper(), path, route)
        for path, item in DOCUMENT["paths"].items()
        for method, route in item.items()
        if "operationId" in route and not route.get("x-browser-only")
    ]


def test_reason_codes_match_the_contract() -> None:
    codes = {code for _, _, route in sdk_routes() for code in route["x-reason-codes"]}
    assert list(godwit.ADMIN_REASON_CODES) == sorted(codes)


def test_routes_and_filters_match_the_contract() -> None:
    assert {
        name: (method, path, set(ADMIN_FILTERS.get(name, ("", ()))[1]))
        for name, (method, path) in ADMIN_ROUTES.items()
    } == {
        route["operationId"]: (
            method,
            path,
            {p["name"] for p in route.get("parameters", []) if p["in"] == "query"},
        )
        for method, path, route in sdk_routes()
    }
