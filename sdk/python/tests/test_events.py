from __future__ import annotations

import copy
import inspect
import json
from pathlib import Path
from typing import Any

import httpx
import pytest
from conftest import Factory

import godwit
from godwit._client import Admin, AsyncAdmin
from godwit._events import EVENT_DETAIL_FIELDS, EVENTS_FIELDS
from godwit._models import exact_body, object_fields

CASES = Path(__file__).resolve().parents[3] / "api" / "admin" / "cases"
EVENT_ID = "ev-rate_limited-1767308400000-0123456789abcdef0123456789abcdef"


def load(name: str) -> dict[str, Any]:
    body: dict[str, Any] = json.loads((CASES / f"{name}.json").read_text())["expect"][
        "body"
    ]
    return body


LIST = load("events-success")
DETAIL = load("event_detail-success")


async def run(client: Any, name: str, *args: Any, **kwargs: Any) -> Any:
    result = getattr(client.admin, name)(*args, **kwargs)
    return await result if inspect.isawaitable(result) else result


def accepts(spec: Any, body: dict[str, Any]) -> bool:
    try:
        object_fields(exact_body(httpx.Response(200, json=body)), spec)
    except (ValueError, KeyError, TypeError):
        return False
    return True


def changed(body: dict[str, Any], path: str, value: Any) -> dict[str, Any]:
    out = copy.deepcopy(body)
    target: Any = out
    steps = path.split(".")
    for step in steps[:-1]:
        target = target[int(step)] if isinstance(target, list) else target[step]
    key: Any = int(steps[-1]) if isinstance(target, list) else steps[-1]
    target[key] = value
    return out


async def test_events_sends_the_filters_and_decodes_the_body(
    make_client: Factory,
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=LIST))
    result = await run(
        h.client,
        "events",
        kind="rate_limited,quota_exhausted",
        ongoing=False,
        limit=5,
        project="alpha",
        account=None,
    )
    assert result["total"] == LIST["total"]
    sent = h.requests[0]
    assert sent.method == "GET"
    assert sent.url.raw_path.decode() == (
        "/admin/v1/events?kind=rate_limited%2Cquota_exhausted&limit=5"
        "&ongoing=false&project=alpha"
    )
    assert sent.content == b""
    await run(h.client, "events")
    assert h.requests[1].url.raw_path.decode() == "/admin/v1/events"


async def test_events_rejects_unknown_filters_and_needs_the_admin_token(
    make_client: Factory,
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=LIST))
    with pytest.raises(ValueError, match="unknown event filter: nope"):
        await run(h.client, "events", nope=1)
    with pytest.raises(ValueError, match="unknown event filter"):
        await run(h.client, "events", failed=True)
    keyless = make_client(admin_token=None)
    with pytest.raises(ValueError, match="admin_token"):
        await run(keyless.client, "events")
    with pytest.raises(ValueError, match="admin_token"):
        await run(keyless.client, "event", EVENT_ID)
    assert not h.requests
    assert not keyless.requests


async def test_event_needs_an_id_and_sends_it_as_one_segment(
    make_client: Factory,
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=DETAIL))
    with pytest.raises(ValueError, match="event is required"):
        await run(h.client, "event", "")
    assert not h.requests
    result = await run(h.client, "event", EVENT_ID)
    assert result["event"]["id"] == EVENT_ID
    assert h.requests[0].url.raw_path.decode() == f"/admin/v1/events/{EVENT_ID}"
    await run(h.client, "event", "a/b")
    raw = h.requests[1].url.raw_path.decode()
    assert raw == "/admin/v1/events/a%2Fb"


async def test_a_kind_string_is_sent_verbatim(make_client: Factory) -> None:
    h = make_client(lambda _: httpx.Response(200, json=LIST))
    await run(h.client, "events", kind="rate_limited,,bogus")
    assert h.requests[0].url.raw_path.decode() == (
        "/admin/v1/events?kind=rate_limited%2C%2Cbogus"
    )


def test_sync_and_async_signatures_are_equal() -> None:
    for name in ("events", "event"):
        sync = inspect.signature(getattr(Admin, name))
        asynchronous = inspect.signature(getattr(AsyncAdmin, name))
        assert list(sync.parameters) == list(asynchronous.parameters)
        assert [p.kind for p in sync.parameters.values()] == [
            p.kind for p in asynchronous.parameters.values()
        ]


@pytest.mark.parametrize(
    ("operation", "body", "path", "value"),
    [
        ("events", LIST, "extra", 1),
        ("events", LIST, "total", -1),
        ("events", LIST, "limit", 501),
        ("events", LIST, "events.0.extra", 1),
        ("events", LIST, "events.0.id", "ev-bogus"),
        ("events", LIST, "events.0.kind", "bogus"),
        ("events", LIST, "events.0.started_at", "2026-01-01T23:00:00.000000000Z"),
        ("events", LIST, "events.0.recovery", "bogus"),
        ("events", LIST, "events.0.account_spans.0.channel", "bogus"),
        ("events", LIST, "events.0.account_spans.0.extra", 1),
        ("events", LIST, "snapshot_at", "2026-01-02T00:00:00.000Z"),
        ("events", LIST, "partial", "no"),
        ("events", LIST, "events_config.extra", 1),
        ("event_detail", DETAIL, "extra", 1),
        ("event_detail", DETAIL, "event.started_at", "2026-01-01T23:00:00.000000Z"),
        ("event_detail", DETAIL, "impacts.0.impact", "bogus"),
        ("event_detail", DETAIL, "impacts.0.calls", 0),
        ("event_detail", DETAIL, "impacts.0.policy", ""),
        ("event_detail", DETAIL, "impacts.0.filter.extra", "x"),
        ("event_detail", DETAIL, "impacts.0.filter.period", "bogus"),
        ("event_detail", DETAIL, "totals.extra", 1),
        ("event_detail", DETAIL, "totals.absorbed", -1),
    ],
)
def test_a_malformed_body_is_rejected(
    operation: str, body: dict[str, Any], path: str, value: Any
) -> None:
    spec = EVENTS_FIELDS if operation == "events" else EVENT_DETAIL_FIELDS
    assert accepts(spec, body)
    mutated = changed(body, path, value)
    assert not accepts(spec, mutated)


async def test_a_malformed_response_raises_the_format_error(
    make_client: Factory,
) -> None:
    broken = changed(DETAIL, "event.started_at", "2026-01-01T23:00:00.000000000Z")
    h = make_client(lambda _: httpx.Response(200, json=broken))
    with pytest.raises(godwit.ResponseFormatError):
        await run(h.client, "event", EVENT_ID)
    extra = changed(LIST, "unexpected", 1)
    h = make_client(lambda _: httpx.Response(200, json=extra))
    with pytest.raises(godwit.ResponseFormatError):
        await run(h.client, "events")
