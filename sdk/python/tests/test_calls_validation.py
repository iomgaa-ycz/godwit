from __future__ import annotations

import copy
import json
from pathlib import Path
from typing import Any

import httpx
import pytest

from godwit._models import (
    CALL_DETAIL_FIELDS,
    CALLS_FIELDS,
    exact_body,
    object_fields,
)

CASES = Path(__file__).resolve().parents[3] / "api" / "admin" / "cases"
MOMENT = '"2026-01-01T23:00:00.010Z"'
SIX = '"2026-01-01T23:00:00.010000Z"'

Edit = tuple[str, str]

ROW_PATCH: list[Edit] = [
    (
        "attempt_path",
        '[{"kind":"attempt","from":@,"to":@,"count":1,"account":"a1","model":"m","status":429,"category":"transient","marks":["pushback"],"effect":{"cooldown":{"scope":"model","model":"m","reason":"rate_limit","until":@},"breaker":"opened"},"next":"next_candidate"},{"kind":"wait","stage":"rpm","account":"a1","start":@,"duration_ms":50},{"kind":"skip","round":0,"reason":"cooling","cause":"c","until":@,"count":2,"accounts":["a1","a2"]}]',
    ),
    (
        "last_failure",
        '{"account":"a1","model":"m","status":429,"category":"transient","marks":["pushback"],"at":@}',
    ),
]
DETAIL_PATCH: list[Edit] = [
    (
        "waits",
        '[{"stage":"rpm","account":"a1","seq":1,"start":@,"duration_ms":50}]',
    ),
    (
        "skips",
        '[{"round":0,"account":"a1","model":"m","reason":"cooling","cause":"c","until":@}]',
    ),
    (
        "attempt_records.0.cooled",
        '{"scope":"account","model":null,"reason":"quota","until":@}',
    ),
    (
        "summaries",
        '{"attempts":{"buckets":[{"account":"a1","adapter":"up","model":"m","category":"transient","admission":"immediate","end":"failure","stop_reason":null,"marks":["pushback"],"status":429,"count":2,"first_seq":1,"last_seq":2,"first_at":@,"last_at":@,"truncated":false}],"overflow":{"count":0,"failed":0,"first_at":null,"last_at":null},"triggers":[{"seq":1,"account":"a1","model":"m","start":@,"truncated":false}],"trigger_overflow":0,"slowest":[{"seq":1,"account":"a1","model":"m","start":@,"first_event_ns":5,"end":"success","stop_reason":null,"truncated":false}],"slowest_overflow":0,"slowest_dropped_max_ns":0,"watchdog":[{"seq":1,"account":"a1","model":"m","start":@,"first_event_ns":5,"end":"success","stop_reason":null,"truncated":false}],"watchdog_overflow":0},"skips":{"buckets":[{"round":0,"account":"a1","reason":"cooling","cause":null,"count":1,"until_min":@,"until_max":@,"truncated":false}],"overflow":{"count":0,"until_min":null,"until_max":null}},"waits":{"buckets":[{"stage":"rpm","account":"a1","count":1,"total_ns":5,"max_ns":5,"first_at":@,"last_at":@,"truncated":false}],"overflow":{"stages":[{"stage":"rpm","count":1,"total_ns":5,"max_ns":5}]}}}',
    ),
]
ROW_MUTATIONS: list[Edit] = [
    ("id", "null"),
    ("id", '"abc"'),
    ("id", "17"),
    ("stream", '"yes"'),
    ("stream", "null"),
    ("extra", "1"),
    ("usage", '{"x":1}'),
    ("stop", '"bogus"'),
    ("stop", "1"),
    ("status", "700"),
    ("status", "99"),
    ("status", "600"),
    ("status", '"200"'),
    ("started_at", '"2026-01-01T23:00:00.000000Z"'),
    ("started_at", '"2026-01-01T23:00:00Z"'),
    ("ended_at", '"2026-01-01T23:00:01.8Z"'),
    ("process_start", '"2026-01-01T22:00:00.123Z"'),
    ("attempts", "-1"),
    ("attempts", "1.5"),
    ("queued_ms", '"5"'),
    ("deadline_s", "0"),
    ("segment", '"bogus"'),
    ("outcome", '"bogus"'),
    ("phase", '"bogus"'),
    ("stage", '"bogus"'),
    ("phase_ms", "-1"),
    ("next_attempt_at", '"2026-01-01T23:00:00.1234Z"'),
    ("events", '[{"id":"a"}]'),
    ("events", '[{"id":"a","impact":"b","extra":1}]'),
    ("events", "{}"),
    ("usage.tokens.source", '"guessed"'),
    ("usage.tokens.value", '"42"'),
    ("usage.tokens.extra", "1"),
    ("usage.tokens.unit", "1"),
    ("attempt_path.0.extra", "1"),
    ("attempt_path.0.kind", '"bogus"'),
    ("attempt_path.0.count", "0"),
    ("attempt_path.0.count", "1.5"),
    ("attempt_path.0.from", SIX),
    ("attempt_path.0.to", "null"),
    ("attempt_path.0.status", '"429"'),
    ("attempt_path.0.category", '"bogus"'),
    ("attempt_path.0.next", '"bogus"'),
    ("attempt_path.0.marks", '["bogus"]'),
    ("attempt_path.0.marks", "null"),
    ("attempt_path.0.effect.extra", "1"),
    ("attempt_path.0.effect.breaker", '"bogus"'),
    ("attempt_path.0.effect.cooldown.scope", '"bogus"'),
    ("attempt_path.0.effect.cooldown.reason", '"bogus"'),
    ("attempt_path.0.effect.cooldown.until", '"2026-01-01T23:00:00Z"'),
    ("attempt_path.1.stage", '"bogus"'),
    ("attempt_path.1.extra", "1"),
    ("attempt_path.1.start", SIX),
    ("attempt_path.1.duration_ms", "-1"),
    ("attempt_path.2.reason", '"bogus"'),
    ("attempt_path.2.extra", "1"),
    ("attempt_path.2.count", "0"),
    ("attempt_path.2.round", "-1"),
    ("attempt_path.2.until", SIX),
    ("attempt_path.2.accounts", "[1]"),
    ("attempt_path.2.accounts", "null"),
    ("last_failure.at", SIX),
    ("last_failure.extra", "1"),
    ("last_failure.marks", '["bogus"]'),
    ("last_failure.category", '"bogus"'),
    ("last_failure.status", '"429"'),
]
DETAIL_MUTATIONS: list[Edit] = [
    ("snapshot_at", '"2026-01-02T00:00:00.000Z"'),
    ("extra", "1"),
    ("detail_available", "null"),
    ("upstream_error_body", '"x"'),
    ("message", "1"),
    ("sent_headers", '{"X-Godwit-Test":99}'),
    ("sent_headers", "[]"),
    ("sent_headers", '{"X-Godwit-Test":null}'),
    ("retry_after_s", "0"),
    ("retry_after_s", "1.5"),
    ("keepalives", "-1"),
    ("released_at", SIX),
    ("omitted_attempts", "1.5"),
    ("omitted_waits", "-1"),
    ("omitted_skips", '"1"'),
    ("stats", "{}"),
    ("stats.extra", "1"),
    ("stats.switches", "-1"),
    ("attempt_records.0.extra", "1"),
    ("attempt_records.0.end", '"bogus"'),
    ("attempt_records.0.next", '"bogus"'),
    ("attempt_records.0.admission", '"bogus"'),
    ("attempt_records.0.breaker", '"bogus"'),
    ("attempt_records.0.category", '"bogus"'),
    ("attempt_records.0.status", "99"),
    ("attempt_records.0.status", "600"),
    ("attempt_records.0.start", SIX),
    ("attempt_records.0.first_event_ms", "1.5"),
    ("attempt_records.0.seq", "-1"),
    ("attempt_records.0.sub", "null"),
    ("attempt_records.0.marks", '["bogus"]'),
    ("attempt_records.0.usage", "null"),
    ("attempt_records.0.cooled.extra", "1"),
    ("attempt_records.0.cooled.reason", '"bogus"'),
    ("attempt_records.0.cooled.until", '"x"'),
    ("waits.0.stage", '"bogus"'),
    ("waits.0.extra", "1"),
    ("waits.0.seq", "-1"),
    ("waits.0.start", SIX),
    ("waits.0.duration_ms", "-1"),
    ("skips.0.reason", '"bogus"'),
    ("skips.0.extra", "1"),
    ("skips.0.until", SIX),
    ("skips.0.round", "-1"),
    ("summaries", '{"bogus":1}'),
    ("summaries", "{}"),
    ("summaries.extra", "1"),
    ("summaries.skips", "null"),
    ("summaries.attempts.extra", "1"),
    ("summaries.attempts.buckets", "null"),
    ("summaries.attempts.buckets.0.extra", "1"),
    ("summaries.attempts.buckets.0.status", "99"),
    ("summaries.attempts.buckets.0.status", "600"),
    ("summaries.attempts.buckets.0.count", "-1"),
    ("summaries.attempts.buckets.0.end", '"bogus"'),
    ("summaries.attempts.buckets.0.admission", '"bogus"'),
    ("summaries.attempts.buckets.0.marks", '["bogus"]'),
    ("summaries.attempts.buckets.0.truncated", "null"),
    ("summaries.attempts.buckets.0.first_at", SIX),
    ("summaries.attempts.overflow.extra", "1"),
    ("summaries.attempts.overflow.failed", "1.5"),
    ("summaries.attempts.triggers.0.start", '"x"'),
    ("summaries.attempts.triggers.0.extra", "1"),
    ("summaries.attempts.trigger_overflow", "-1"),
    ("summaries.attempts.slowest.0.end", '"bogus"'),
    ("summaries.attempts.slowest.0.first_event_ns", "-1"),
    ("summaries.attempts.watchdog.0.extra", "1"),
    ("summaries.attempts.slowest_dropped_max_ns", "null"),
    ("summaries.skips.buckets.0.reason", '"bogus"'),
    ("summaries.skips.buckets.0.until_min", SIX),
    ("summaries.skips.overflow.extra", "1"),
    ("summaries.waits.buckets.0.stage", '"bogus"'),
    ("summaries.waits.buckets.0.total_ns", "-1"),
    ("summaries.waits.overflow.extra", "1"),
    ("summaries.waits.overflow.stages.0.stage", '"bogus"'),
    ("summaries.waits.overflow.stages.0.count", "-1"),
    ("summaries.waits.overflow.stages.0.extra", "1"),
]
LIST_MUTATIONS: list[Edit] = [
    ("snapshot_at", '"2026-01-02T00:00:00.000Z"'),
    ("extra", "1"),
    ("total", "-1"),
    ("offset", "1.5"),
    ("limit", "0"),
    ("limit", "501"),
    ("rows", "null"),
    ("rows.0", "1"),
    ("window.extra", "1"),
    ("window.from", '"2025-12-26T00:00:00.000Z"'),
    ("window.period", "1"),
    ("window.clipped", "null"),
    ("window.requested_from", '"x"'),
]


def load(name: str) -> dict[str, Any]:
    body: dict[str, Any] = json.loads((CASES / f"{name}.json").read_text())["expect"][
        "body"
    ]
    return body


def edited(body: dict[str, Any], prefix: str, *edits: Edit) -> dict[str, Any]:
    out = copy.deepcopy(body)
    for path, raw in edits:
        steps = (prefix + path).split(".")
        target: Any = out
        for step in steps[:-1]:
            target = target[int(step)] if isinstance(target, list) else target[step]
        value = json.loads(raw.replace("@", MOMENT))
        if isinstance(target, list):
            target[int(steps[-1])] = value
        else:
            target[steps[-1]] = value
    return out


def accepts(spec: Any, body: dict[str, Any]) -> bool:
    try:
        object_fields(exact_body(httpx.Response(200, json=body)), spec)
    except (ValueError, KeyError, TypeError):
        return False
    return True


DETAIL = edited(load("call_detail-success"), "", *ROW_PATCH, *DETAIL_PATCH)
LIST = edited(load("calls-success"), "rows.0.", *ROW_PATCH)


def test_shared_and_rich_bodies_are_accepted() -> None:
    assert accepts(CALL_DETAIL_FIELDS, load("call_detail-success"))
    assert accepts(CALL_DETAIL_FIELDS, DETAIL)
    assert accepts(CALLS_FIELDS, load("calls-success"))
    assert accepts(CALLS_FIELDS, LIST)


@pytest.mark.parametrize(("path", "raw"), ROW_MUTATIONS + DETAIL_MUTATIONS)
def test_detail_mutation_is_rejected(path: str, raw: str) -> None:
    assert not accepts(CALL_DETAIL_FIELDS, edited(DETAIL, "", (path, raw)))


@pytest.mark.parametrize(("path", "raw"), ROW_MUTATIONS)
def test_list_row_mutation_is_rejected(path: str, raw: str) -> None:
    assert not accepts(CALLS_FIELDS, edited(LIST, "rows.0.", (path, raw)))


@pytest.mark.parametrize(("path", "raw"), LIST_MUTATIONS)
def test_list_mutation_is_rejected(path: str, raw: str) -> None:
    assert not accepts(CALLS_FIELDS, edited(LIST, "", (path, raw)))
