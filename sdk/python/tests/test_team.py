from __future__ import annotations

import copy
import dataclasses
import inspect
import json
from typing import Any, cast

import httpx
import pytest
from conftest import Factory
from test_contract import CASES, managed_arguments, operation

import godwit
from godwit._my import MY_ROUTES
from godwit._team import TEAM_ROUTES

MANAGED = {**TEAM_ROUTES, **MY_ROUTES}
SUCCESS: dict[str, dict[str, Any]] = {}
for _case in CASES:
    if _case["expect"]["status"] == 200:
        SUCCESS.setdefault(operation(_case)["operationId"], _case)
BODIES = {name: SUCCESS[name]["expect"]["body"] for name in MANAGED}
USER = BODIES["team_user"]
GROUP = BODIES["team_group"]
PROJECT = BODIES["team_project"]
KEY = BODIES["team_key"]
DROP = object()


async def run(client: Any, name: str, /, *args: Any, **kwargs: Any) -> Any:
    result = getattr(client.admin, name)(*args, **kwargs)
    return await result if inspect.isawaitable(result) else result


async def invoke(client: Any, name: str) -> Any:
    args, kwargs = managed_arguments(name, SUCCESS[name]["request"])
    return await run(client, name, *args, **kwargs)


def answering(body: Any) -> Any:
    return lambda _: httpx.Response(200, json=body)


def changed(body: dict[str, Any], path: list[Any], value: Any) -> dict[str, Any]:
    out = copy.deepcopy(body)
    target: Any = out
    for step in path[:-1]:
        target = target[step]
    if value is DROP:
        del target[path[-1]]
    else:
        target[path[-1]] = value
    return out


@pytest.mark.parametrize("name", MANAGED)
async def test_every_method_needs_the_admin_token(
    make_client: Factory, name: str
) -> None:
    keyless = make_client(admin_token=None)
    with pytest.raises(ValueError, match="admin_token is required for management"):
        await invoke(keyless.client, name)
    assert not keyless.requests


@pytest.mark.parametrize("name", MANAGED)
async def test_every_answer_is_frozen_and_checked_field_by_field(
    make_client: Factory, name: str
) -> None:
    body = BODIES[name]
    result = await invoke(make_client(answering(body)).client, name)
    if dataclasses.is_dataclass(result):
        with pytest.raises(dataclasses.FrozenInstanceError):
            cast(Any, result).result = "changed"
    else:
        with pytest.raises(TypeError):
            result["changed"] = True
    for broken in ([], *({**body, k: [{}]} for k in body)):
        h = make_client(answering(broken))
        with pytest.raises(godwit.ResponseFormatError):
            await invoke(h.client, name)
    for field in body:
        if name == "my_calls_stats" and field == "groups":
            continue
        h = make_client(answering({k: v for k, v in body.items() if k != field}))
        with pytest.raises(godwit.ResponseFormatError):
            await invoke(h.client, name)


@pytest.mark.parametrize(
    ("name", "args", "message"),
    [
        ("team_user", ("",), "user_id is required"),
        ("disable_user", ("",), "user_id is required"),
        ("change_user_access", ("",), "user_id is required"),
        ("team_group", ("",), "group is required"),
        ("create_group", ("",), "group is required"),
        ("update_group", ("",), "group is required"),
        ("delete_group", ("",), "group is required"),
        ("team_project", ("",), "project is required"),
        ("create_project", ("",), "project is required"),
        ("update_project", ("",), "project is required"),
        ("delete_project", ("",), "project is required"),
        ("grant_project_member", ("", "p"), "user_id is required"),
        ("grant_project_member", ("u", ""), "project is required"),
        ("revoke_project_member", ("", "p"), "user_id is required"),
        ("revoke_project_member", ("u", ""), "project is required"),
        ("team_key", ("",), "key_id is required"),
        ("disable_key", ("",), "key_id is required"),
        ("my_project", ("",), "project is required"),
        ("my_call", ("",), "call is required"),
        ("my_key", ("",), "key_id is required"),
        ("disable_my_key", ("",), "key_id is required"),
        ("change_user_access", ("u",), "at least one user access field"),
        ("update_group", ("g",), "at least one group field"),
        ("update_project", ("p",), "at least one project field"),
    ],
)
async def test_missing_arguments_are_refused_before_sending(
    make_client: Factory, name: str, args: tuple[str, ...], message: str
) -> None:
    h = make_client()
    with pytest.raises(ValueError, match=message):
        await run(h.client, name, *args)
    assert not h.requests


@pytest.mark.parametrize(
    ("name", "field", "message"),
    [
        ("change_user_access", "id", "unknown user access field: id"),
        ("change_user_access", "role", "unknown user access field: role"),
        ("create_group", "new_name", "unknown group field: new_name"),
        ("update_group", "name", "unknown group field: name"),
        ("create_project", "origin", "unknown project field: origin"),
        ("update_project", "new_name", "unknown project field: new_name"),
    ],
)
async def test_unknown_fields_are_refused_before_sending(
    make_client: Factory, name: str, field: str, message: str
) -> None:
    h = make_client()
    with pytest.raises(ValueError, match=message):
        await run(h.client, name, "x", **{field: "y"})
    assert not h.requests


@pytest.mark.parametrize(
    ("name", "answer", "fields", "sent"),
    [
        (
            "change_user_access",
            USER,
            {"extra_sources": None, "restrict_models": {"models": ("m",)}},
            {"id": "x", "extra_sources": None, "restrict_models": {"models": ["m"]}},
        ),
        ("create_group", GROUP, {}, {"name": "x"}),
        (
            "update_group",
            GROUP,
            {"new_name": "y", "members": []},
            {"name": "x", "new_name": "y", "members": []},
        ),
        ("create_project", PROJECT, {}, {"name": "x"}),
        (
            "update_project",
            PROJECT,
            {"deadline": None, "accounts": ["a"], "queue_limit": 0},
            {"name": "x", "deadline": None, "accounts": ["a"], "queue_limit": 0},
        ),
    ],
)
async def test_writes_send_null_and_leave_out_what_is_not_given(
    make_client: Factory,
    name: str,
    answer: dict[str, Any],
    fields: dict[str, Any],
    sent: dict[str, Any],
) -> None:
    h = make_client(answering(answer))
    await run(h.client, name, "x", **fields)
    assert json.loads(h.requests[0].content) == sent


async def test_an_answer_can_be_written_back(make_client: Factory) -> None:
    h = make_client(answering(GROUP))
    group = await run(h.client, "team_group", "research")
    await run(
        h.client,
        "update_group",
        group["name"],
        source_access=group["source_access"],
        model_access=group["model_access"],
        members=[member["user_id"] for member in group["members"]],
    )
    assert json.loads(h.requests[1].content) == {
        "name": GROUP["name"],
        "source_access": GROUP["source_access"],
        "model_access": GROUP["model_access"],
        "members": [member["user_id"] for member in GROUP["members"]],
    }


@pytest.mark.parametrize(
    ("name", "answer", "value", "raw_path"),
    [
        ("team_user", USER, "a/b", "/admin/v1/users/a%2Fb"),
        ("team_group", GROUP, "..", "/admin/v1/groups/%2E%2E"),
        ("team_project", PROJECT, "~ann lee", "/admin/v1/projects/~ann%20lee"),
        ("team_project", PROJECT, "lab/eval", "/admin/v1/projects/lab%2Feval"),
        (
            "my_project",
            BODIES["my_project"],
            "lab/eval",
            "/admin/v1/my/projects/lab%2Feval",
        ),
        ("team_key", KEY, "k?x", "/admin/v1/keys/k%3Fx"),
        ("my_project", BODIES["my_project"], "评测", None),
        ("my_call", BODIES["my_call"], "17@t", "/admin/v1/my/calls/17@t"),
        ("my_key", BODIES["my_key"], "k", "/admin/v1/my/keys/k"),
    ],
)
async def test_path_values_are_one_escaped_segment(
    make_client: Factory,
    name: str,
    answer: dict[str, Any],
    value: str,
    raw_path: str | None,
) -> None:
    h = make_client(answering(answer))
    await run(h.client, name, value)
    expected = raw_path or "/admin/v1/my/projects/%E8%AF%84%E6%B5%8B"
    assert h.requests[0].url.raw_path.decode() == expected


@pytest.mark.parametrize(
    ("name", "kwargs", "query"),
    [
        ("team_keys", {}, ""),
        ("team_keys", {"owner": None, "include_archived": None}, ""),
        ("team_keys", {"owner": "u&1"}, "owner=u%261"),
        ("team_keys", {"include_archived": False}, "include_archived=false"),
        (
            "team_keys",
            {"owner": "u", "include_archived": True},
            "include_archived=true&owner=u",
        ),
        ("my_keys", {}, ""),
        ("my_keys", {"include_archived": True}, "include_archived=true"),
    ],
)
async def test_key_lists_send_the_given_query(
    make_client: Factory, name: str, kwargs: dict[str, Any], query: str
) -> None:
    h = make_client(answering({"keys": []}))
    assert (await run(h.client, name, **kwargs))["keys"] == ()
    assert h.requests[0].url.query.decode() == query


@pytest.mark.parametrize(
    ("name", "body"),
    [
        ("team_user", changed(USER, ["id"], "")),
        ("team_user", changed(USER, ["role"], None)),
        ("team_user", changed(USER, ["status"], 1)),
        ("team_user", changed(USER, ["projects"], [1])),
        ("team_user", changed(USER, ["extra_models"], {"all": True})),
        ("team_user", changed(USER, ["created_at"], "2026-01-01T00:00:00Z")),
        ("team_user", changed(USER, ["updated_at"], None)),
        ("team_group", changed(GROUP, ["name"], "Research")),
        ("team_group", changed(GROUP, ["description"], "x" * 513)),
        ("team_group", changed(GROUP, ["source_access"], None)),
        ("team_group", changed(GROUP, ["source_access", "all"], 1)),
        ("team_group", changed(GROUP, ["source_access", "source_tags"], ["A"])),
        ("team_group", changed(GROUP, ["source_access", "source_tags"], ["a", "a"])),
        ("team_group", changed(GROUP, ["source_access", "accounts"], [""])),
        ("team_group", changed(GROUP, ["model_access", "models"], DROP)),
        ("team_group", changed(GROUP, ["members"], [{"user_id": "u"}])),
        ("team_project", changed(PROJECT, ["origin"], None)),
        ("team_project", changed(PROJECT, ["models"], [])),
        ("team_project", changed(PROJECT, ["accounts"], [])),
        ("team_project", changed(PROJECT, ["max_concurrency"], 1001)),
        ("team_project", changed(PROJECT, ["queue_limit"], 10001)),
        ("team_project", changed(PROJECT, ["queue_wait_s"], 3601)),
        ("team_project", changed(PROJECT, ["queue_wait_s"], -1)),
        ("team_project", changed(PROJECT, ["members"], [{"user_id": "u"}])),
        ("team_key", changed(KEY, ["prefix"], "gwk_short")),
        ("team_key", changed(KEY, ["name"], "x" * 129)),
        ("team_key", changed(KEY, ["origin"], None)),
        ("team_key", changed(KEY, ["no_project"], 1)),
        ("team_key", changed(KEY, ["status"], None)),
        ("team_key", changed(KEY, ["allowed_cidrs"], None)),
        ("team_key", changed(KEY, ["expires_at"], "soon")),
        ("delete_group", {"name": "g", "result": None}),
        ("delete_project", {"name": "p", "result": 1}),
        ("grant_project_member", {"user_id": "u", "project": "p", "result": None}),
        ("revoke_project_member", {"user_id": "u", "project": 1, "result": "revoked"}),
        ("disable_key", {"id": "k", "result": True}),
    ],
)
async def test_malformed_answers_are_rejected(
    make_client: Factory, name: str, body: dict[str, Any]
) -> None:
    h = make_client(answering(body))
    with pytest.raises(godwit.ResponseFormatError):
        await invoke(h.client, name)


async def test_results_carry_their_fields_and_the_body(make_client: Factory) -> None:
    body = {"user_id": "u", "project": "p", "result": "granted"}
    h = make_client(answering(body))
    granted = await run(h.client, "grant_project_member", "u", "p")
    assert isinstance(granted, godwit.GrantMemberResult)
    assert (granted.user_id, granted.project, granted.result) == ("u", "p", "granted")
    assert dict(granted.body) == body
    for name in ("disable_key", "disable_my_key"):
        h = make_client(answering({"id": "k", "result": "disabled"}))
        disabled = await run(h.client, name, "k")
        assert isinstance(disabled, godwit.DisableKeyResult)
        assert (disabled.id, disabled.result) == ("k", "disabled")


@pytest.mark.parametrize(
    ("status", "code"),
    [
        (400, "invalid_scope"),
        (400, "key_depth_exceeded"),
        (403, "browser_session_required"),
        (404, "not_found"),
        (409, "name_conflict"),
        (409, "config_read_only"),
        (409, "user_not_disabled"),
        (409, "key_not_active"),
        (409, "key_limit_exceeded"),
        (409, "last_admin_protected"),
        (429, "rate_limited"),
    ],
)
@pytest.mark.parametrize("name", ["team_users", "disable_user", "disable_my_key"])
async def test_reason_codes_are_reported_once_and_never_retried(
    make_client: Factory, name: str, status: int, code: str
) -> None:
    h = make_client(
        lambda _: httpx.Response(
            status, json={"error": {"code": code, "message": "refused"}}
        )
    )
    with pytest.raises(godwit.AdminError) as caught:
        await invoke(h.client, name)
    error = caught.value
    assert (error.status_code, error.code, error.attempts) == (status, code, 1)
    assert len(h.requests) == 1


@pytest.mark.parametrize(
    "reason",
    [
        "static key id is already used by a stored key",
        "project name is already used by a stored project",
    ],
)
async def test_reload_reports_conflicts_with_stored_entries(
    make_client: Factory, reason: str
) -> None:
    source = {"source": "config.yaml", "result": "invalid", "reason": reason}
    h = make_client(answering({"results": [source], "watch_errors": []}))
    result = await run(h.client, "reload")
    assert result.ok is False
    assert result.results[0].reason == reason
