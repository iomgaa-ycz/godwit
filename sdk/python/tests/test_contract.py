from __future__ import annotations

import inspect
import json
import re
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
from godwit._client import ADMIN_ROUTES, Admin, AsyncAdmin
from godwit._filters import ADMIN_FILTERS
from godwit._my import MY_ROUTES
from godwit._team import TEAM_ROUTES

CONTRACT = Path(__file__).resolve().parents[3] / "api" / "admin"
DOCUMENT = yaml.safe_load((CONTRACT / "openapi.yaml").read_text())
OPERATIONS = {
    route["operationId"]: (method.upper(), path, route)
    for path, routes in DOCUMENT["paths"].items()
    for method, route in routes.items()
}
BROWSER_ONLY = {
    name for name, (_, _, route) in OPERATIONS.items() if route.get("x-browser-only")
}
MANAGED = {**TEAM_ROUTES, **MY_ROUTES}
WHOLE_ANSWERS = {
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
    "pricing",
    "capabilities",
    "my_tokens",
    *MANAGED,
} - {
    "delete_group",
    "delete_project",
    "grant_project_member",
    "revoke_project_member",
    "disable_key",
    "disable_my_key",
}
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
    assert len(ALL_CASES) - len(CASES) == 716
    assert sum(1 for c in CASES if c["id"].endswith("-insecure_transport")) == 58
    replayed_names = {operation(case)["operationId"] for case in CASES}
    assert replayed_names == set(OPERATIONS) - BROWSER_ONLY
    assert len(OPERATIONS) == 87
    assert len(BROWSER_ONLY) == 29
    assert (len(TEAM_ROUTES), len(MY_ROUTES)) == (20, 10)


def test_every_route_but_the_browser_only_ones_has_a_method() -> None:
    assert ADMIN_ROUTES == {
        name: (method, path)
        for name, (method, path, _) in OPERATIONS.items()
        if name not in BROWSER_ONLY
    }
    for admin in (Admin, AsyncAdmin):
        for name in ADMIN_ROUTES:
            method = OPERATIONS[name][2].get("x-sdk-name", name)
            assert callable(getattr(admin, method))
        for name in BROWSER_ONLY:
            assert not hasattr(admin, name)


def test_prices_and_live_streams_are_left_to_the_browser() -> None:
    assert {
        "set_price_override",
        "delete_price_override",
        "live_stream",
        "my_live_stream",
    } <= BROWSER_ONLY
    for admin in (Admin, AsyncAdmin):
        names = [name for name in dir(admin) if re.search("pric|live", name)]
        assert names == ["pricing"]
    assert not {
        "revision_conflict",
        "price_not_convertible",
        "too_many_overrides",
        "live_streams_full",
        "live_unavailable",
    } & set(godwit.ADMIN_REASON_CODES)


@pytest.mark.parametrize(
    ("name", "count"),
    [
        ("calls", 48),
        ("calls_stats", 44),
        ("events", 12),
        ("team_keys", 2),
        ("my_calls", 42),
        ("my_calls_stats", 37),
        ("my_keys", 1),
    ],
)
def test_filters_are_the_query_parameters_of_the_contract(
    name: str, count: int
) -> None:
    filters = ADMIN_FILTERS[name][1]
    parameters = OPERATIONS[name][2]["parameters"]
    assert filters == {item["name"] for item in parameters}
    assert len(filters) == count


@pytest.mark.parametrize(
    "name",
    [
        "Budget",
        "BudgetCountLog",
        "BudgetsAnswer",
        "MyBudgetsAnswer",
        "MyKey",
        "MyKeysAnswer",
        "MyOwnBudget",
        "MyProject",
        "MyProjectsAnswer",
        "MySharedBudget",
        "MySource",
        "MySourcesAnswer",
        "TeamGroup",
        "TeamGroups",
        "TeamKey",
        "TeamKeys",
        "TeamProject",
        "TeamProjects",
        "TeamUser",
        "TeamUsers",
        "TokenWeights",
        "UnpricedModel",
    ],
)
def test_answer_types_name_the_fields_of_the_contract(name: str) -> None:
    schema = DOCUMENT["components"]["schemas"][name]
    assert set(getattr(godwit, name).__required_keys__) == set(schema["required"])


@pytest.mark.parametrize(
    ("name", "schema", "key"),
    [
        ("UserAccessChanges", "UserAccessRequest", "id"),
        ("GroupSettings", "CreateGroupRequest", "name"),
        ("GroupChanges", "UpdateGroupRequest", "name"),
        ("ProjectSettings", "ProjectSettingsRequest", "name"),
        ("ProjectSettings", "UpdateProjectRequest", "name"),
    ],
)
def test_request_types_name_the_fields_of_the_contract(
    name: str, schema: str, key: str
) -> None:
    properties = DOCUMENT["components"]["schemas"][schema]["properties"]
    assert getattr(godwit, name).__optional_keys__ == set(properties) - {key}


def query_fields(target: str) -> list[str]:
    return sorted(target.partition("?")[2].split("&"))


def managed_arguments(
    name: str, request: dict[str, Any]
) -> tuple[tuple[Any, ...], dict[str, Any]]:
    path, _, query = request["path"].partition("?")
    if "{" in MANAGED[name][1]:
        return (unquote(path.rsplit("/", 1)[1]),), {}
    body = request["body"]
    if body is None:
        return (), {
            key: value == "true" if key == "include_archived" else value
            for key, value in parse_qsl(query)
        }
    if set(body) == {"user_id", "project"}:
        return (body["user_id"], body["project"]), {}
    key = "id" if "id" in body else "name"
    return (body[key],), {k: v for k, v in body.items() if k != key}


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
    kwargs: dict[str, Any] = {}
    if name in MANAGED:
        args, kwargs = managed_arguments(name, request)
    elif name == "revoke_my_token":
        args = (request["body"]["id"],)
    elif request["body"] is not None:
        args = (request["body"].get("account", request["body"].get("session")),)
    elif name in ("account", "call_detail", "event_detail"):
        args = (unquote(request["path"].split("?", 1)[0].rsplit("/", 1)[1]),)
    else:
        args = ()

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
            actual = plain(result if name in WHOLE_ANSWERS else result.body)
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
        elif name == "reset_breaker":
            assert result.account == expected["body"]["account"]
            assert result.reset is expected["body"]["reset"]
            assert plain(result.breaker) == expected["body"]["breaker"]
        elif name == "restore":
            assert result.result == expected["body"]["result"]
            assert result.restored is (expected["body"]["result"] == "restored")
            assert plain(result.quota) == expected["body"]["quota"]
        elif name == "revoke_my_token":
            assert result.id == expected["body"]["id"]
            assert result.result == expected["body"]["result"]
            assert result.revoked is True
        elif name in MANAGED and name not in WHOLE_ANSWERS:
            fields = {key: getattr(result, key) for key in expected["body"]}
            assert fields == expected["body"]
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
    target = sent.url.raw_path.decode()
    assert target.partition("?")[0] == request["path"].partition("?")[0]
    assert query_fields(target) == query_fields(request["path"])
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


def test_reason_codes_match_the_contract() -> None:
    codes = {
        code for name in ADMIN_ROUTES for code in OPERATIONS[name][2]["x-reason-codes"]
    }
    assert len(codes) == 44
    assert list(godwit.ADMIN_REASON_CODES) == sorted(codes)


def test_only_routes_with_query_parameters_have_filters() -> None:
    assert set(ADMIN_FILTERS) == {
        name
        for name in ADMIN_ROUTES
        if any(p["in"] == "query" for p in OPERATIONS[name][2].get("parameters", []))
    }
