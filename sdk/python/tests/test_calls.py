from __future__ import annotations

import copy
import inspect
import json
from pathlib import Path
from typing import Any
from urllib.parse import unquote

import httpx
import pytest
from conftest import Factory

import godwit

CASES = Path(__file__).resolve().parents[3] / "api" / "admin" / "cases"
LIST: dict[str, Any] = json.loads((CASES / "calls-success.json").read_text())["expect"][
    "body"
]
DETAIL: dict[str, Any] = json.loads((CASES / "call_detail-success.json").read_text())[
    "expect"
]["body"]
RUNNING: dict[str, Any] = json.loads((CASES / "call_detail-running.json").read_text())[
    "expect"
]["body"]


async def run(client: Any, name: str, *args: Any, **kwargs: Any) -> Any:
    result = getattr(client.admin, name)(*args, **kwargs)
    return await result if inspect.isawaitable(result) else result


async def test_calls_sends_only_given_filters_sorted(make_client: Factory) -> None:
    h = make_client(lambda _: httpx.Response(200, json=LIST))
    result = await run(
        h.client,
        "calls",
        project="alpha",
        stream=False,
        failed=True,
        limit=5,
        account=None,
        sort_by="duration",
    )
    assert result["total"] == 3
    sent = h.requests[0]
    assert sent.method == "GET"
    assert sent.url.raw_path.decode() == (
        "/admin/v1/calls?failed=true&limit=5&project=alpha&sort_by=duration&stream=false"
    )
    assert sent.content == b""
    await run(h.client, "calls")
    assert h.requests[1].url.raw_path.decode() == "/admin/v1/calls"


async def test_calls_rejects_unknown_filters_and_needs_the_admin_token(
    make_client: Factory,
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=LIST))
    with pytest.raises(ValueError, match="unknown call filter: nope"):
        await run(h.client, "calls", nope=1)
    with pytest.raises(ValueError, match="unknown call filter"):
        await run(h.client, "calls", failed_attempts=True)
    keyless = make_client(admin_token=None)
    with pytest.raises(ValueError, match="admin_token"):
        await run(keyless.client, "calls")
    assert not h.requests
    assert not keyless.requests


@pytest.mark.parametrize(
    ("call", "decoded"),
    [
        ("17", "17"),
        ("17@2026-01-01T22:00:00.123456789Z", "17@2026-01-01T22:00:00.123456789Z"),
        ("a/b", "a/b"),
        ("..", ".."),
    ],
)
async def test_call_path_is_one_segment_whose_decoded_value_is_the_argument(
    make_client: Factory, call: str, decoded: str
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=DETAIL))
    await run(h.client, "call", call)
    raw = h.requests[0].url.raw_path.decode()
    prefix = "/admin/v1/calls/"
    assert raw.startswith(prefix)
    segment = raw[len(prefix) :]
    assert "/" not in segment
    assert unquote(segment) == decoded
    assert h.requests[0].content == b""


async def test_call_requires_an_id(make_client: Factory) -> None:
    h = make_client(lambda _: httpx.Response(200, json=DETAIL))
    with pytest.raises(ValueError, match="call is required"):
        await run(h.client, "call", "")
    assert not h.requests


def mutated(body: dict[str, Any], path: tuple[Any, ...], value: Any) -> dict[str, Any]:
    out = copy.deepcopy(body)
    target: Any = out
    for key in path[:-1]:
        target = target[key]
    if value is KeyError:
        del target[path[-1]]
    else:
        target[path[-1]] = value
    return out


@pytest.mark.parametrize(
    "body",
    [
        {**LIST, "extra": 1},
        mutated(LIST, ("rows", 0, "usage"), KeyError),
        mutated(LIST, ("rows", 0, "segment"), "nope"),
        mutated(LIST, ("rows", 0, "attempts"), "2"),
        mutated(LIST, ("rows", 0, "attempts"), -1),
        mutated(LIST, ("rows", 0, "started_at"), "2026-01-01"),
        mutated(LIST, ("rows", 0, "process_start"), "2026-01-01T00:00:00Z"),
        mutated(LIST, ("rows", 0, "attempt_path", 0, "kind"), "other"),
        mutated(LIST, ("rows", 0, "attempt_path", 0, "count"), None),
        mutated(LIST, ("window", "clipped"), None),
        mutated(LIST, ("rows", 0, "usage", "tokens", "source"), "guessed"),
        mutated(LIST, ("snapshot_at",), "2026-01-02T00:00:00.123Z"),
    ],
)
async def test_calls_list_format_is_strict(
    make_client: Factory, body: dict[str, Any]
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=body))
    with pytest.raises(godwit.ResponseFormatError):
        await run(h.client, "calls")


@pytest.mark.parametrize(
    "body",
    [
        {**DETAIL, "extra": 1},
        mutated(DETAIL, ("stats",), KeyError),
        mutated(DETAIL, ("stats", "switches"), "1"),
        mutated(DETAIL, ("attempt_records", 0, "end"), "done"),
        mutated(DETAIL, ("attempt_records", 0, "marks"), None),
        mutated(DETAIL, ("attempt_records",), {}),
        mutated(DETAIL, ("detail_available",), None),
        mutated(DETAIL, ("sent_headers",), []),
        mutated(DETAIL, ("waits",), [{"stage": "round"}]),
    ],
)
async def test_call_detail_format_is_strict(
    make_client: Factory, body: dict[str, Any]
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=body))
    with pytest.raises(godwit.ResponseFormatError):
        await run(h.client, "call", "17")


async def test_null_and_empty_are_kept_apart(make_client: Factory) -> None:
    h = make_client(lambda _: httpx.Response(200, json=LIST))
    rows = (await run(h.client, "calls"))["rows"]
    assert rows[0]["declared_project"] is None
    assert rows[0]["events"] is None
    assert len(rows[1]["usage"]) == 0
    running = mutated(RUNNING, ("events",), None)
    h = make_client(lambda _: httpx.Response(200, json=running))
    detail = await run(h.client, "call", "21")
    assert detail["events"] is None
    assert detail["ended_at"] is None
    h = make_client(lambda _: httpx.Response(200, json=RUNNING))
    detail = await run(h.client, "call", "21")
    assert tuple(detail["events"]) == ()
    assert detail["blocked_failures"] is None
    assert detail["stats"]["blocked_failures"] is None


async def test_call_not_found_is_an_admin_error(make_client: Factory) -> None:
    body = {"error": {"code": "call_not_found", "message": "Not Found"}}
    h = make_client(lambda _: httpx.Response(404, json=body))
    with pytest.raises(godwit.AdminError) as caught:
        await run(h.client, "call", "99")
    assert caught.value.code == "call_not_found"
    assert caught.value.status_code == 404
