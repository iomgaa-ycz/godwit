from __future__ import annotations

import json
from typing import Any

import httpx
import pytest
from conftest import Factory
from test_contract import CASES
from test_team import BODIES, DROP, answering, changed, invoke, run

import godwit

EXAMPLES = {case["id"]: case["expect"]["body"] for case in CASES}
SOURCES = BODIES["my_sources"]
OWN_COST = {
    "list_cost_micros": 7,
    "list_unpriced_calls": 0,
    "cost_missing_calls": None,
    "currency": "USD",
    "display_currency": "CNY",
    "display_rate": "7.1",
    "display_rate_source": "live",
    "display_rate_at": "2026-01-01T00:00:00.000Z",
    "display_rate_stale": False,
}
PROJECT = {
    **BODIES["my_project"],
    "own_summary": {
        "from": "2026-01-01T00:00:00.000000000Z",
        "to": "2026-01-02T00:00:00.000000000Z",
        "calls": 2,
        "recovered": 1,
        "not_recovered": 1,
        "usage": {"tokens": {"value": 42, "unit": "token", "source": "measured"}},
        **OWN_COST,
    },
}
CALLS = EXAMPLES["my-calls-success"]
CALL = EXAMPLES["my-calls-show-success"]
RUNNING = EXAMPLES["my-calls-show-success-running"]
STATS = EXAMPLES["my-calls-stats-success-by-project"]
KEY = BODIES["my_key"]


@pytest.mark.parametrize(
    ("name", "filters", "answer", "raw_path"),
    [
        (
            "my_calls",
            {"stream": True, "key_id": "k", "limit": 5, "project": None},
            CALLS,
            "/admin/v1/my/calls?key_id=k&limit=5&stream=true",
        ),
        ("my_calls", {}, CALLS, "/admin/v1/my/calls"),
        (
            "my_calls_stats",
            {"dimension": "key_id", "failed": False},
            STATS,
            "/admin/v1/my/calls/stats?dimension=key_id&failed=false",
        ),
    ],
)
async def test_own_call_filters_are_sent_sorted(
    make_client: Factory,
    name: str,
    filters: dict[str, Any],
    answer: dict[str, Any],
    raw_path: str,
) -> None:
    h = make_client(answering(answer))
    result = await run(h.client, name, **filters)
    assert h.requests[0].url.raw_path.decode() == raw_path
    assert result["snapshot_at"] == answer["snapshot_at"]


@pytest.mark.parametrize(
    ("name", "message", "fields"),
    [
        (
            "my_calls",
            "unknown own call filter: ",
            ("account", "adapter", "skip_reason", "event", "event_impact")
            + ("pricing_status", "while_full", "dimension"),
        ),
        (
            "my_calls_stats",
            "unknown own call statistics filter: ",
            ("account", "adapter", "skip_reason", "event", "event_impact")
            + (
                "pricing_status",
                "while_full",
                "phase",
                "measure",
                "sort_by",
                "order",
                "limit",
            ),
        ),
    ],
)
async def test_own_call_filters_refuse_what_only_administrators_may_use(
    make_client: Factory, name: str, message: str, fields: tuple[str, ...]
) -> None:
    h = make_client()
    for field in fields:
        with pytest.raises(ValueError, match=f"^{message}{field}$"):
            await run(h.client, name, **{field: "x"})
    assert not h.requests


@pytest.mark.parametrize(
    ("name", "body"),
    [
        ("my_sources", changed(SOURCES, ["summary", "total"], -1)),
        ("my_sources", changed(SOURCES, ["summary"], {"total": 1})),
        ("my_sources", changed(SOURCES, ["snapshot_at"], "2026-01-01T00:00:00.000Z")),
        ("my_sources", changed(SOURCES, ["sources", 0, "state"], None)),
        ("my_sources", changed(SOURCES, ["sources", 0, "breaker_state"], None)),
        ("my_sources", changed(SOURCES, ["sources", 0, "admission", "active"], "1")),
        (
            "my_sources",
            changed(
                SOURCES,
                ["sources", 0, "model_cooldowns"],
                [{"model": "m", "until": None}],
            ),
        ),
        ("my_project", changed(PROJECT, ["max_concurrency"], 1.5)),
        ("my_project", changed(PROJECT, ["models"], "m")),
        ("my_project", changed(PROJECT, ["own_summary", "calls"], None)),
        ("my_project", changed(PROJECT, ["own_summary", "from"], DROP)),
        (
            "my_project",
            changed(PROJECT, ["own_summary", "usage"], {"tokens": {"value": 1}}),
        ),
        *(
            ("my_project", changed(PROJECT, ["own_summary", name], DROP))
            for name in OWN_COST
        ),
        ("my_calls", changed(CALLS, ["display_rate"], DROP)),
        ("my_calls", changed(CALLS, ["rows", 0, "list_cost_micros"], -1)),
        ("my_calls", changed(CALLS, ["rows", 0, "list_unpriced"], "no")),
        ("my_call", changed(CALL, ["display_rate_stale"], 1)),
        ("my_call", changed(CALL, ["attempt_records", 0, "list_cost_micros"], DROP)),
        ("my_calls_stats", changed(STATS, ["currency"], 1)),
        ("my_calls_stats", changed(STATS, ["total", "list_unpriced_calls"], DROP)),
        (
            "my_calls_stats",
            changed(STATS, ["groups", 0, "buckets", 0, "list_cost_micros"], 0.5),
        ),
        ("my_calls", changed(CALLS, ["limit"], 501)),
        ("my_calls", changed(CALLS, ["rows", 0, "segment"], 1)),
        ("my_call", changed(CALL, ["sent_headers", "X-Godwit-Call-Id"], 17)),
        ("my_call", changed(CALL, ["attempt_records", 0, "category"], 1)),
        ("my_call", changed(CALL, ["retry_after_s"], 0)),
        ("my_calls_stats", changed(STATS, ["bucket_ms"], 1)),
        ("my_calls_stats", changed(STATS, ["total", "waits"], DROP)),
        ("my_calls_stats", changed(STATS, ["groups", 0, "calls"], DROP)),
        ("my_key", changed(KEY, ["has_revoked_entries"], None)),
        ("my_key", changed(KEY, ["status"], None)),
        ("disable_my_key", {"id": "k", "result": None}),
    ],
)
async def test_malformed_own_answers_are_rejected(
    make_client: Factory, name: str, body: dict[str, Any]
) -> None:
    h = make_client(answering(body))
    with pytest.raises(godwit.ResponseFormatError):
        await invoke(h.client, name)


async def test_own_answers_accept_every_null_of_the_contract(
    make_client: Factory,
) -> None:
    h = make_client(answering(PROJECT))
    project = await run(h.client, "my_project", "p")
    assert project["own_summary"]["from"] == "2026-01-01T00:00:00.000000000Z"
    without = {**PROJECT, "own_summary": None, "models": None}
    h = make_client(answering(without))
    project = await run(h.client, "my_project", "p")
    assert project["own_summary"] is project["models"] is None
    h = make_client(answering(RUNNING))
    call = await run(h.client, "my_call", "21")
    assert call["sent_headers"] is call["ended_at"] is None


async def test_integers_are_read_from_their_decimal_spelling(
    make_client: Factory,
) -> None:
    raw = json.dumps({**PROJECT, "queue_limit": 777}).replace("777", "7.0e1")
    h = make_client(
        lambda _: httpx.Response(
            200, content=raw.encode(), headers={"content-type": "application/json"}
        )
    )
    assert (await run(h.client, "my_project", "p"))["queue_limit"] == 70


async def test_what_the_member_may_not_see_is_not_found(make_client: Factory) -> None:
    h = make_client(
        lambda _: httpx.Response(
            404, json={"error": {"code": "not_found", "message": "Not Found"}}
        )
    )
    for name, args in (("my_project", ("hidden",)), ("my_key", ("k",))):
        with pytest.raises(godwit.AdminError) as caught:
            await run(h.client, name, *args)
        assert (caught.value.status_code, caught.value.code) == (404, "not_found")
