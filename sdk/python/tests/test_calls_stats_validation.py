from __future__ import annotations

import copy
import inspect
import json
from pathlib import Path
from typing import Any

import httpx
import pytest
from conftest import Factory

from godwit._models import exact_body, stats_answer

CASES = Path(__file__).resolve().parents[3] / "api" / "admin" / "cases"
Edit = tuple[str, Any]

MUTATIONS: list[Edit] = [
    ("total.outcomes.bogus", 1),
    ("total.outcomes.success", 0),
    ("total.blocked_by_category.bogus", 1),
    ("total.blocked_by_category.transient", 0),
    ("total.codes.upstream_unavailable", 0),
    (
        "total.waits.bogus",
        {"count": 1, "total_ms": 1, "median_ms": 1, "p95_ms": 1, "max_ms": 1},
    ),
    ("total.waits.round.count", 0),
    ("total.waits.round.median_ms", -1),
    ("total.waits.round.extra", 1),
    ("total.call_hours", -0.5),
    ("total.call_hours", "1"),
    ("total.calls", -1),
    ("total.segments.bogus", 1),
    ("total.segments.first_try", -1),
    ("total.waits_partial", None),
    ("total.last_call_at", "2026-01-01T23:00:00.4Z"),
    ("total.usage.tokens.source", "guessed"),
    ("total.extra", 1),
    ("buckets.0.calls", 0),
    ("buckets.0.from", "2026-01-01T00:00:00.000Z"),
    ("buckets.0.extra", 1),
    ("bucket_ms", 59999),
    ("bucket_ms", 1.5),
    ("extra", 1),
    ("groups", None),
    ("groups", [1]),
    ("groups.0.outcomes.bogus", 1),
    ("groups.0.outcomes.success", 0),
    ("groups.0.blocked_by_category.bogus", 1),
    (
        "groups.0.waits.bogus",
        {"count": 1, "total_ms": 1, "median_ms": 1, "p95_ms": 1, "max_ms": 1},
    ),
    ("groups.1.waits.round.count", 0),
    ("groups.0.call_hours", -1),
    ("groups.0.buckets.0.calls", 0),
    ("groups.0.key", 1),
    ("groups.0.extra", 1),
]


def case_body(name: str) -> dict[str, Any]:
    case = json.loads((CASES / f"{name}.json").read_text())
    body: dict[str, Any] = case["expect"]["body"]
    return body


def edited(body: dict[str, Any], path: str, value: Any) -> dict[str, Any]:
    root = copy.deepcopy(body)
    *steps, last = path.split(".")
    current: Any = root
    for step in steps:
        current = current[int(step)] if isinstance(current, list) else current[step]
    if isinstance(current, list):
        current[int(last)] = value
    else:
        current[last] = value
    return root


def dropped(body: dict[str, Any], path: str) -> dict[str, Any]:
    root = copy.deepcopy(body)
    *steps, last = path.split(".")
    current: Any = root
    for step in steps:
        current = current[int(step)] if isinstance(current, list) else current[step]
    del current[last]
    return root


def check(body: dict[str, Any]) -> None:
    response = httpx.Response(200, content=json.dumps(body).encode())
    stats_answer(exact_body(response))


@pytest.mark.parametrize(
    "name",
    [
        "calls_stats-success",
        "calls_stats-dimension",
        "calls_stats-category",
        "calls_stats-adapter",
        "calls_stats-codes",
        "calls_stats-empty",
        "calls_stats-empty_groups",
    ],
)
def test_shared_bodies_are_accepted(name: str) -> None:
    check(case_body(name))


def test_free_code_keys_and_zero_hours_are_accepted() -> None:
    body = case_body("calls_stats-dimension")
    check(edited(body, "total.codes.any-free_key", 2))
    check(edited(body, "groups.0.codes.free", 1))
    check(edited(body, "total.call_hours", 0))
    check(dropped(body, "groups.0.waits"))


@pytest.mark.parametrize("path,value", MUTATIONS)
def test_mutated_bodies_are_rejected(path: str, value: Any) -> None:
    with pytest.raises(ValueError):
        check(edited(case_body("calls_stats-dimension"), path, value))


@pytest.mark.parametrize(
    "path",
    [
        "total.waits",
        "total.calls",
        "total.waits_partial",
        "groups.0.key",
        "groups.0.calls",
        "bucket_ms",
        "buckets",
    ],
)
def test_missing_fields_are_rejected(path: str) -> None:
    with pytest.raises(ValueError):
        check(dropped(case_body("calls_stats-dimension"), path))


def hours_check(where: str, literal: str) -> None:
    body = case_body("calls_stats-dimension")
    body = edited(body, f"{where}.call_hours", "__HOURS__")
    text = json.dumps(body).replace('"__HOURS__"', literal)
    stats_answer(exact_body(httpx.Response(200, content=text.encode())))


@pytest.mark.parametrize("where", ["total", "groups.0"])
@pytest.mark.parametrize("literal", ["-1e-400", "-0", "-0.0", "-0e0", "-0.5", "-1"])
def test_negative_call_hours_are_rejected_on_the_raw_literal(
    where: str, literal: str
) -> None:
    with pytest.raises(ValueError):
        hours_check(where, literal)


@pytest.mark.parametrize("where", ["total", "groups.0"])
@pytest.mark.parametrize("literal", ["0", "0.0", "1e-400", "2.5", "1e2"])
def test_zero_and_positive_call_hours_are_accepted(where: str, literal: str) -> None:
    hours_check(where, literal)


STATS: dict[str, Any] = case_body("calls_stats-dimension")


async def run(client: Any, **kwargs: Any) -> Any:
    result = client.admin.calls_stats(**kwargs)
    return await result if inspect.isawaitable(result) else result


@pytest.mark.parametrize(
    "name", ["limit", "offset", "phase", "measure", "sort_by", "order", "nope"]
)
async def test_calls_stats_rejects_names_the_route_does_not_take(
    make_client: Factory, name: str
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=STATS))
    with pytest.raises(ValueError, match="unknown call statistics filter"):
        await run(h.client, **{name: 1})
    assert h.requests == []


async def test_calls_stats_sends_given_filters_sorted_and_skips_none(
    make_client: Factory,
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=STATS))
    await run(
        h.client,
        project="alpha",
        dimension="project",
        stream=False,
        failed=True,
        code=None,
    )
    assert h.requests[0].url.path == "/admin/v1/calls/stats"
    assert h.requests[0].url.query.decode() == (
        "dimension=project&failed=true&project=alpha&stream=false"
    )
