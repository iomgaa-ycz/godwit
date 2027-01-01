from __future__ import annotations

import inspect
from typing import Any

import httpx
import pytest
from conftest import Factory
from test_calls_validation import DETAIL, LIST
from test_contract import ALL_CASES, plain, response_validator
from test_events import changed
from test_my import OWN_COST
from test_team import MANAGED, SUCCESS, invoke

import godwit

BY_ID = {case["id"]: case for case in ALL_CASES}
ARGUMENTS: dict[str, tuple[Any, ...]] = {
    "account": ("a",),
    "call": ("17",),
    "clear_cooldown": ("a",),
    "codex_login_cancel": ("s",),
    "codex_login_relogin": ("a",),
    "codex_login_status": ("s",),
    "create_account": ("a", {}),
    "event": ("e",),
    "refresh_models": ("a",),
    "reset_breaker": ("a",),
    "restore": ("a",),
    "revoke_my_token": ("t",),
}
WAIT = {"count": 1, "total_ms": 1, "median_ms": 1, "p95_ms": 1, "max_ms": 1}
RICH = {"calls-success": LIST, "call_detail-success": DETAIL}

type Unknown = tuple[str, str, dict[str, Any]]

ROW = {
    "extra": 1,
    "stop": "bogus",
    "pricing_status": "bogus",
    "segment": "bogus",
    "outcome": "bogus",
    "phase": "bogus",
    "stage": "bogus",
    "events": [{"id": "a", "impact": "b", "extra": 1}],
    "usage.tokens.source": "bogus",
    "usage.tokens.extra": 1,
    "attempt_path.0.extra": 1,
    "attempt_path.0.kind": "bogus",
    "attempt_path.0.category": "bogus",
    "attempt_path.0.next": "bogus",
    "attempt_path.0.marks": ["bogus"],
    "attempt_path.0.effect.extra": 1,
    "attempt_path.0.effect.breaker": "bogus",
    "attempt_path.0.effect.cooldown.scope": "bogus",
    "attempt_path.0.effect.cooldown.reason": "bogus",
    "attempt_path.1.stage": "bogus",
    "attempt_path.1.extra": 1,
    "attempt_path.2.reason": "bogus",
    "attempt_path.2.extra": 1,
    "last_failure.extra": 1,
    "last_failure.marks": ["bogus"],
    "last_failure.category": "bogus",
}
ACCESS = {"all": True, "extra": 1}
SOURCE_ACCESS = {**ACCESS, "source_tags": [], "accounts": []}
MODEL_ACCESS = {**ACCESS, "models": []}
USER = {
    "extra": 1,
    "role": "bogus",
    "status": "bogus",
    "extra_sources": SOURCE_ACCESS,
    "restrict_sources": SOURCE_ACCESS,
    "extra_models": MODEL_ACCESS,
    "restrict_models": MODEL_ACCESS,
}
MEMBER = {"user_id": "u", "username": "n", "extra": 1}
GROUP = {
    "extra": 1,
    "source_access.extra": 1,
    "model_access.extra": 1,
    "members": [MEMBER],
}
PROJECT = {
    "extra": 1,
    "origin": "bogus",
    "members": [{**MEMBER, "granted_at": None}],
}
KEY = {
    "extra": 1,
    "origin": "bogus",
    "no_project": "bogus",
    "status": "bogus",
    "source_access": SOURCE_ACCESS,
    "model_access": MODEL_ACCESS,
}
RESULT = {"extra": 1, "body": 1, "result": "bogus"}
INSTANT = "2026-01-01T00:00:00.000000000Z"
USAGE = {"tokens": {"value": 1, "unit": "token", "source": "bogus", "extra": 1}}
MY_PROJECT = {
    "extra": 1,
    "origin": "bogus",
    "accounts": ["a"],
    "own_summary": {
        "from": INSTANT,
        "to": INSTANT,
        "calls": 1,
        "recovered": 0,
        "not_recovered": 0,
        "usage": USAGE,
        **OWN_COST,
        "display_rate_source": "bogus",
        "extra": 1,
    },
}
MY_ROW = {
    "extra": 1,
    "events": [],
    "cost_micros": 1,
    "outcome": "bogus",
    "segment": "bogus",
    "stop": "bogus",
    "usage": USAGE,
}


def under(prefix: str, edits: dict[str, Any]) -> dict[str, Any]:
    return {"extra": 1, **{f"{prefix}.0.{path}": v for path, v in edits.items()}}


BUDGET_TERMS = {
    "extra": 1,
    "unpriced": "bogus",
    "display_rate_source": "bogus",
    "token_weights.extra": "1",
}
BUDGET = {
    "extra": 1,
    "origin": "bogus",
    "managed_by": "bogus",
    "metric": "bogus",
    "cycle": "bogus",
    "problem": "bogus",
}
TEAM: dict[str, dict[str, Any]] = {
    "budgets": {
        **BUDGET_TERMS,
        "count_log.extra": 1,
        "count_log.storage": "bogus",
        "unpriced_models": [{"model": "m", "upstream_models": ["u"], "extra": 1}],
        **under("rules", BUDGET),
    },
    "my_budgets": {
        **BUDGET_TERMS,
        **under("own", BUDGET),
        **under("shared", BUDGET),
    },
    "team_users": under("users", USER),
    "team_user": USER,
    "disable_user": USER,
    "change_user_access": USER,
    "team_groups": under("groups", GROUP),
    "team_group": GROUP,
    "create_group": GROUP,
    "update_group": GROUP,
    "delete_group": RESULT,
    "team_projects": under("projects", PROJECT),
    "team_project": PROJECT,
    "create_project": PROJECT,
    "update_project": PROJECT,
    "delete_project": RESULT,
    "grant_project_member": RESULT,
    "revoke_project_member": RESULT,
    "team_keys": under("keys", KEY),
    "team_key": KEY,
    "disable_key": RESULT,
    "my_sources": {
        "summary.extra": 1,
        **under(
            "sources",
            {
                "extra": 1,
                "state": "bogus",
                "breaker_state": "bogus",
                "admission.extra": 1,
                "model_cooldowns": [
                    {"model": "m", "until": "2026-01-01T00:00:00.000Z", "extra": 1}
                ],
            },
        ),
    },
    "my_projects": under("projects", MY_PROJECT),
    "my_project": MY_PROJECT,
    "my_calls": {"window.extra": 1, **under("rows", MY_ROW)},
    "my_calls_stats": {
        "extra": 1,
        "total.extra": 1,
        "total.outcomes.bogus": 1,
        "total.waits.bogus": WAIT,
        "total.segments.bogus": 1,
        "groups.0.extra": 1,
    },
    "my_call": {
        **MY_ROW,
        "summaries": None,
        "sent_headers.X-Godwit-New": "x",
        "stats.extra": 1,
        "attempt_records.0.extra": 1,
        "attempt_records.0.error": "x",
        "attempt_records.0.end": "bogus",
        "attempt_records.0.category": "bogus",
        "attempt_records.0.marks": ["bogus"],
        "waits.0.stage": "bogus",
        "waits.0.extra": 1,
    },
    "my_keys": under("keys", {**KEY, "prefix": "gwk_12345678"}),
    "my_key": {**KEY, "prefix": "gwk_12345678"},
    "disable_my_key": RESULT,
}
UNKNOWN: list[Unknown] = [
    ("calls-success", "calls", {"extra": 1, "window.extra": 1}),
    ("calls-success", "calls", {f"rows.0.{path}": v for path, v in ROW.items()}),
    (
        "call_detail-success",
        "call",
        {
            **ROW,
            "stats.extra": 1,
            "attempt_records.0.extra": 1,
            "attempt_records.0.end": "bogus",
            "attempt_records.0.next": "bogus",
            "attempt_records.0.admission": "bogus",
            "attempt_records.0.breaker": "bogus",
            "attempt_records.0.category": "bogus",
            "attempt_records.0.marks": ["bogus"],
            "attempt_records.0.price_source": "bogus",
            "display_rate_source": "bogus",
            "attempt_records.0.cooled.extra": 1,
            "attempt_records.0.cooled.reason": "bogus",
            "waits.0.stage": "bogus",
            "waits.0.extra": 1,
            "skips.0.reason": "bogus",
            "skips.0.extra": 1,
            "summaries.extra": 1,
            "summaries.attempts.extra": 1,
            "summaries.attempts.buckets.0.extra": 1,
            "summaries.attempts.buckets.0.end": "bogus",
            "summaries.attempts.buckets.0.admission": "bogus",
            "summaries.attempts.buckets.0.marks": ["bogus"],
            "summaries.attempts.overflow.extra": 1,
            "summaries.attempts.triggers.0.extra": 1,
            "summaries.attempts.slowest.0.end": "bogus",
            "summaries.attempts.watchdog.0.extra": 1,
            "summaries.skips.buckets.0.reason": "bogus",
            "summaries.skips.overflow.extra": 1,
            "summaries.waits.buckets.0.stage": "bogus",
            "summaries.waits.overflow.extra": 1,
            "summaries.waits.overflow.stages.0.stage": "bogus",
            "summaries.waits.overflow.stages.0.extra": 1,
        },
    ),
    (
        "calls_stats-dimension",
        "calls_stats",
        {
            "extra": 1,
            "buckets.0.extra": 1,
            "total.extra": 1,
            "total.outcomes.bogus": 1,
            "total.blocked_by_category.bogus": 1,
            "total.waits.bogus": WAIT,
            "total.waits.round.extra": 1,
            "total.segments.bogus": 1,
            "total.usage.tokens.source": "bogus",
            "groups.0.extra": 1,
            "groups.0.outcomes.bogus": 1,
            "groups.0.blocked_by_category.bogus": 1,
            "groups.0.waits.bogus": WAIT,
        },
    ),
    (
        "events-success",
        "events",
        {
            "extra": 1,
            "events.0.extra": 1,
            "events.0.kind": "bogus",
            "events.0.recovery": "bogus",
            "events.0.account_spans.0.channel": "bogus",
            "events.0.account_spans.0.extra": 1,
            "events_config.extra": 1,
        },
    ),
    (
        "event_detail-success",
        "event",
        {
            "extra": 1,
            "event.kind": "bogus",
            "impacts.0.impact": "bogus",
            "impacts.0.filter.extra": "x",
            "impacts.0.filter.period": "bogus",
            "totals.extra": 1,
        },
    ),
    (
        "accounts-discovery",
        "accounts",
        {
            "extra": 1,
            "discovery_storage": "bogus",
            "accounts.0.extra": 1,
            "accounts.0.state": "bogus",
            "accounts.0.state_reason": "bogus",
            "accounts.0.admission.extra": 1,
            "accounts.0.breaker.state": "bogus",
            "accounts.0.discovery.extra": 1,
            "accounts.0.discovery.last_error": "bogus",
        },
    ),
    (
        "account-success",
        "account",
        {
            "extra": 1,
            "file_status": "bogus",
            "in_flight": 0,
            "state": "bogus",
            "state_reason": "bogus",
            "limits.extra": 1,
        },
    ),
    (
        "status-last-reload",
        "status",
        {
            "extra": 1,
            "accounts.extra": 1,
            "last_reload.extra": 1,
            "last_reload.results.0.result": "bogus",
        },
    ),
    (
        "config-success",
        "config",
        {
            "extra": 1,
            "keys_error": "bogus",
            "policies.0.table.retry_budget": "bogus",
            "policies.0.table.deadline": "bogus",
            "policies.0.table.on_full": "bogus",
            "projects.0.origin": "bogus",
            "projects.0.deadline": "bogus",
            "projects.0.extra": 1,
            "keys.0.no_project": "bogus",
            "keys.0.origin": "bogus",
            "keys.0.extra": 1,
        },
    ),
    ("plugins-success", "plugins", {"extra": 1, "slots.0.slot": "bogus"}),
    (
        "pricing-cross_rate",
        "pricing",
        {
            "conversion_rates.0.extra": 1,
            "conversion_rates.0.rate_source": "bogus",
        },
    ),
    (
        "pricing-success",
        "pricing",
        {
            "extra": 1,
            "display_rate_source": "bogus",
            "catalog_source": "bogus",
            "cost_log.storage": "bogus",
            "models.0.extra": 1,
            "models.0.accounts.0.price_source": "bogus",
            "models.0.accounts.0.price_origin": "bogus",
            "models.0.list_price_source": "bogus",
            "models.0.list_price_origin": "bogus",
            "overrides.0.extra": 1,
            "overrides.0.problem": "bogus",
            "account_rates.0.origin": "bogus",
        },
    ),
    (
        "capabilities-success",
        "capabilities",
        {
            "extra": 1,
            "features.bogus": True,
            "permissions.0": "bogus.manage",
            "actor.role": "bogus",
            "actor.extra": 1,
        },
    ),
    ("capabilities-uninitialized", "capabilities", {"extra": 1}),
    (
        "my-tokens-success",
        "my_tokens",
        {
            "extra": 1,
            "tokens.0.extra": 1,
            "tokens.0.permissions.0": "bogus.manage",
            "tokens.0.status": "bogus",
        },
    ),
    ("my-tokens-revoke-success", "revoke_my_token", {"extra": 1, "result": "bogus"}),
    (
        "clear_cooldown-success",
        "clear_cooldown",
        {
            "extra": 1,
            "cleared.extra": 1,
            "remaining.extra": 1,
            "remaining.breaker": "bogus",
        },
    ),
    (
        "reset_breaker-success",
        "reset_breaker",
        {"extra": 1, "breaker.extra": 1, "breaker.state": "bogus"},
    ),
    ("restore-success", "restore", {"extra": 1, "result": "bogus"}),
    (
        "refresh_models-success",
        "refresh_models",
        {
            "extra": 1,
            "result": "bogus",
            "discovery.extra": 1,
            "discovery.last_error": "bogus",
        },
    ),
    (
        "reload-mixed-invalid",
        "reload",
        {"extra": 1, "results.0.extra": 1, "results.0.result": "bogus"},
    ),
    (
        "create-success",
        "create_account",
        {"extra": 1, "result": "bogus", "reload.extra": 1},
    ),
    (
        "presets-success",
        "presets",
        {
            "presets.0.extra": 1,
            "presets.0.auth": "bogus",
            "presets.0.metering": "bogus",
            "presets.0.group": "bogus",
            "presets.5.low_balance.extra": 1,
        },
    ),
    ("login-relogin-success", "codex_login_relogin", {"extra": 1}),
    ("login-status-pending", "codex_login_status", {"status": "bogus", "extra": 1}),
    ("login-status-failed", "codex_login_status", {"error": "bogus"}),
    ("login-cancel-pending", "codex_login_cancel", {"plan_type": "plus"}),
]
UNKNOWN += [(SUCCESS[name]["id"], name, edits) for name, edits in TEAM.items()]
EACH = [
    (case, method, {path: value})
    for case, method, edits in UNKNOWN
    for path, value in edits.items()
]


def body_of(case: str) -> dict[str, Any]:
    body: dict[str, Any] = RICH.get(case, BY_ID[case]["expect"]["body"])
    return body


def mutated(case: str, edits: dict[str, Any]) -> dict[str, Any]:
    body = body_of(case)
    for path, value in edits.items():
        body = changed(body, path, value)
    return body


async def answer(make_client: Factory, method: str, body: Any) -> Any:
    h = make_client(lambda _: httpx.Response(200, json=body))
    if method in MANAGED:
        return await invoke(h.client, method)
    result = getattr(h.client.admin, method)(*ARGUMENTS.get(method, ()))
    return await result if inspect.isawaitable(result) else result


def wire(method: str, result: Any) -> Any:
    if method == "presets":
        return {"presets": [plain(preset.body) for preset in result]}
    return plain(getattr(result, "body", result))


@pytest.mark.parametrize(("case", "method", "edits"), UNKNOWN + EACH)
async def test_unknown_fields_and_enum_values_reach_the_caller(
    make_client: Factory, case: str, method: str, edits: dict[str, Any]
) -> None:
    body = mutated(case, edits)
    assert body != body_of(case)
    assert wire(method, await answer(make_client, method, body)) == body


@pytest.mark.parametrize(("case", "method", "edits"), EACH)
def test_the_contract_schema_stays_strict(
    case: str, method: str, edits: dict[str, Any]
) -> None:
    validator = response_validator(BY_ID[case])
    validator.validate(body_of(case))
    assert not validator.is_valid(mutated(case, edits))


def test_every_managed_answer_has_unknown_values() -> None:
    assert TEAM.keys() == MANAGED.keys()


@pytest.mark.parametrize("name", [name for name, e in TEAM.items() if e is RESULT])
async def test_result_objects_keep_unknown_values(
    make_client: Factory, name: str
) -> None:
    body = mutated(SUCCESS[name]["id"], RESULT)
    result = await answer(make_client, name, body)
    assert (result.result, result.body["extra"]) == ("bogus", 1)
    assert not hasattr(result, "extra")


async def test_unknown_values_keep_the_derived_results_safe(
    make_client: Factory,
) -> None:
    async def result(case: str, method: str, **edits: Any) -> Any:
        return await answer(make_client, method, mutated(case, edits))

    assert not (await result("restore-success", "restore", result="new")).restored
    revoked = await result("my-tokens-revoke-success", "revoke_my_token", result="new")
    assert not revoked.revoked
    reload = await result(
        "reload-mixed-invalid", "reload", **{"results.0.result": "new"}
    )
    assert not reload.ok
    login = await result("login-status-pending", "codex_login_status", status="new")
    assert login.terminal


@pytest.mark.parametrize(
    ("case", "method", "edits"),
    [
        ("capabilities-success", "capabilities", {"permissions": None}),
        ("capabilities-success", "capabilities", {"permissions.0": 1}),
        ("capabilities-success", "capabilities", {"features.ledger": "yes"}),
        ("capabilities-success", "capabilities", {"actor.role": None}),
        ("accounts-success", "accounts", {"accounts.0.state": 1}),
        ("events-success", "events", {"events.0.kind": 1}),
        ("restore-success", "restore", {"result": None}),
        ("pricing-success", "pricing", {"catalog_source": None}),
        ("pricing-success", "pricing", {"models.0.accounts.0.price_source": 1}),
        ("pricing-cross_rate", "pricing", {"conversion_rates.0.rate": 7.1}),
    ],
)
async def test_a_wrong_type_still_fails(
    make_client: Factory, case: str, method: str, edits: dict[str, Any]
) -> None:
    with pytest.raises(godwit.ResponseFormatError):
        await answer(make_client, method, mutated(case, edits))
