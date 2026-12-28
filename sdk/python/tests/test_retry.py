from __future__ import annotations

import ast
import asyncio
import contextlib
import dataclasses
import inspect
import json
import logging
import tomllib
import traceback
from collections.abc import AsyncIterator, Callable
from pathlib import Path
from typing import Any

import httpx
import pytest
from conftest import (
    ACCOUNTS,
    CHAT,
    SYSTEMONE,
    Broken,
    Clock,
    Factory,
    Harness,
    Loopback,
    Script,
    Step,
    World,
    fail,
    limited_hang,
    loop_client,
    outcome,
    reply,
    torn,
)
from test_account_read import DETAIL

import godwit
from godwit import _client
from godwit._retry import Timing, backoff_delay, clamp_timeout

OPS = ["chat", "systemone", "accounts"]
TRANSPORT = godwit.GodwitTransportError
RETRY_7 = {"Retry-After": "7"}
EXHAUSTED = {**RETRY_7, "X-Godwit-Outcome": "exhausted"}
CHUNKED = {"Transfer-Encoding": "chunked"}
EXTENSIONS = {"connect": 10, "write": 10, "pool": 10}


def lost(error: type[Exception]) -> Callable[[], Exception]:
    return lambda: error("boom")


async def invoke(target: Any, name: str, *args: Any, **kwargs: Any) -> Any:
    try:
        result = getattr(target, name)(*args, **kwargs)
        return await result if inspect.isawaitable(result) else result
    except Exception as exc:
        return exc


def succeeded(result: Any, operation: str, count: int) -> None:
    if operation == "accounts":
        assert result == dict(ACCOUNTS, accounts=())
    elif operation == "chat":
        assert type(result) is godwit.ChatResponse and result.text == "answer"
        assert result.attempts == count
    else:
        assert type(result) is godwit.SystemOneResponse and result.body == SYSTEMONE
        assert result.attempts == count


def deadline(script: Script, index: int) -> float | None:
    found = {k.lower(): v for k, v in script.seen[index].headers}
    value = found.get(b"x-godwit-deadline")
    return None if value is None else float(value)


def stripped(script: Script, index: int) -> list[tuple[bytes, bytes]]:
    seen = script.seen[index]
    return [(k, v) for k, v in seen.headers if k.lower() != b"x-godwit-deadline"]


def timeout(read: float | None) -> dict[str, float | None]:
    return {**EXTENSIONS, "read": read}


def is_async(h: Harness | None) -> bool:
    return isinstance(h and h.client, godwit.AsyncClient)


BEFORE = {
    "ConnectError": (httpx.ConnectError, ""),
    "ConnectTimeout": (httpx.ConnectTimeout, ""),
    "PoolTimeout": (httpx.PoolTimeout, ""),
    "WriteError": (httpx.WriteError, ""),
    "WriteTimeout": (httpx.WriteTimeout, ""),
    "ReadTimeout": (httpx.ReadTimeout, ""),
    "RemoteProtocolError-disconnected": (
        httpx.RemoteProtocolError,
        "Server disconnected without sending a response.",
    ),
    "RemoteProtocolError-illegal-status-line": (
        httpx.RemoteProtocolError,
        "illegal status line",
    ),
}


@pytest.mark.parametrize("operation", OPS)
@pytest.mark.parametrize(("exc", "text"), BEFORE.values(), ids=list(BEFORE))
async def test_ac01_failure_before_headers_then_success(
    world: World, operation: str, exc: type[Exception], text: str
) -> None:
    script, result = await world.go(fail(exc, text), reply(), operation=operation)
    assert len(script.seen) == 2 and world.clock.sleeps == [1.5]
    assert world.warns() == [
        f"{operation} attempt 1 of 3 failed with {exc.__name__}; retrying in 1.500 s"
    ]
    succeeded(result, operation, 2)
    if is_async(world.h):
        assert not world.clock.slept
    else:
        assert not world.clock.aslept and not world.clock.limits


@pytest.mark.parametrize("operation", OPS)
@pytest.mark.parametrize("exc", [httpx.ConnectError, httpx.PoolTimeout])
async def test_ac01_two_failures_then_success(
    world: World, operation: str, exc: type[Exception]
) -> None:
    script, result = await world.go(fail(exc), fail(exc), reply(), operation=operation)
    assert len(script.seen) == 3 and world.clock.sleeps == [1.5, 3.0]
    succeeded(result, operation, 3)


RPE = lost(httpx.RemoteProtocolError)
READ = lost(httpx.ReadError)
TORN = {
    "200-rpe": ({"error": RPE}, "RemoteProtocolError"),
    "400-rpe": ({"status": 400}, "RemoteProtocolError"),
    "429-rpe": ({"status": 429, "headers": RETRY_7}, "RemoteProtocolError"),
    "503-rpe": ({"status": 503, "headers": EXHAUSTED}, "RemoteProtocolError"),
    "200-read-error": ({"error": READ}, "ReadError"),
    "200-read-timeout": ({"error": lost(httpx.ReadTimeout)}, "ReadTimeout"),
    "short-by-one": ({"length": "3", "error": READ}, "ReadError"),
    "no-length": ({"length": None, "error": READ}, "ReadError"),
    "chunked-with-length": (
        {"length": "2", "headers": CHUNKED, "error": READ},
        "ReadError",
    ),
    "cl-huge": ({"length": "1" + "0" * 5000, "error": READ}, "ReadError"),
}


@pytest.mark.parametrize("operation", OPS)
@pytest.mark.parametrize(("kwargs", "name"), TORN.values(), ids=list(TORN))
async def test_ac02_torn_body_then_success(
    world: World, operation: str, kwargs: dict[str, Any], name: str
) -> None:
    script, result = await world.go(torn(**kwargs), reply(), operation=operation)
    assert len(script.seen) == 2 and world.clock.sleeps == [1.5]
    assert world.warns() == [
        f"{operation} attempt 1 of 3 failed with {name}; retrying in 1.500 s"
    ]
    succeeded(result, operation, 2)


@pytest.mark.parametrize("operation", OPS)
@pytest.mark.parametrize("value", ["\u0662", "\u00b2", ""])
async def test_ac02_length_that_is_not_ascii_digits_counts_as_torn(
    world: World, operation: str, value: str
) -> None:
    def odd(script: Script, req: httpx.Request) -> httpx.Response:
        broken = Broken((b"0123456789",), READ)
        script.streams.append(broken)
        headers = [(b"Content-Length", value.encode())]
        return httpx.Response(200, headers=headers, stream=broken)

    script, result = await world.go(odd, reply(), operation=operation)
    assert len(script.seen) == 2
    succeeded(result, operation, 2)


@pytest.mark.parametrize("operation", OPS)
async def test_ac02_close_error_after_a_torn_body_is_retried(
    world: World, operation: str
) -> None:
    close = lost(httpx.CloseError)
    script, result = await world.go(
        torn(error=READ, close_error=close), reply(), operation=operation
    )
    assert len(script.seen) == 2
    succeeded(result, operation, 2)
    assert world.warns() == [
        f"{operation} attempt 1 of 3 failed with CloseError; retrying in 1.500 s"
    ]


BAD_LOCATION = reply(302, b"", {"Location": "http://example.invalid:bad/"})
GZIP = {"Content-Encoding": "gzip"}
FORMAT = godwit.ResponseFormatError
NO_RETRY: dict[str, tuple[Step, type[godwit.GodwitError]]] = {
    "1-bad-location": (BAD_LOCATION, TRANSPORT),
    "2-close-error": (
        torn(503, None, "2", close_error=lost(httpx.CloseError)),
        TRANSPORT,
    ),
    "3-bad-gzip": (
        reply(200, headers=GZIP, stream=lambda: Broken((b"not gzip",))),
        TRANSPORT,
    ),
    "4-bad-json": (reply(200, stream=lambda: Broken((b"not json",))), FORMAT),
    "5-after-complete-error": (torn(503, READ, "2"), TRANSPORT),
    "5-after-complete-timeout": (torn(503, lost(httpx.ReadTimeout), "2"), TRANSPORT),
    "6-zero-length": (torn(200, READ, "0", chunks=()), TRANSPORT),
    "8-204": (torn(204, READ, None, chunks=()), TRANSPORT),
    "8-304": (torn(304, READ, "123", chunks=()), TRANSPORT),
    "8-204-te": (torn(204, READ, None, CHUNKED, ()), TRANSPORT),
    "8-304-te": (torn(304, READ, None, CHUNKED, ()), TRANSPORT),
    "10-multi-chunk": (torn(503, READ, "2", chunks=(b"{", b"}")), TRANSPORT),
    "9-cl-leading-zeros": (torn(503, READ, "0" * 5000 + "2"), TRANSPORT),
}


@pytest.mark.parametrize("operation", OPS)
@pytest.mark.parametrize(("step", "kind"), NO_RETRY.values(), ids=list(NO_RETRY))
async def test_ac03_stage_guard(
    world: World, operation: str, step: Step, kind: type[godwit.GodwitError]
) -> None:
    script, error = await world.go(step, operation=operation)
    assert world.idle(script)
    assert isinstance(error, kind) and error.attempts == 1


@pytest.mark.parametrize("operation", OPS)
async def test_ac03_attempts_are_judged_independently(
    world: World, operation: str
) -> None:
    script, error = await world.go(torn(), BAD_LOCATION, operation=operation)
    assert len(script.seen) == 2 and world.clock.sleeps == [1.5]
    assert len(world.warns()) == 1
    assert isinstance(error, TRANSPORT) and error.attempts == 2


REJECTED = godwit.RequestRejectedError
ANSWERS: dict[str, tuple[Any, dict[str, str], type[godwit.GodwitError]]] = {
    "400": ({}, {}, REJECTED),
    "401": ({}, {}, godwit.AuthenticationError),
    "403": ({}, {}, godwit.PermissionDeniedError),
    "404": ({"error": {"code": "model_not_found"}}, {}, godwit.ModelNotFoundError),
    "408": ({}, {}, REJECTED),
    "409": ({}, {}, REJECTED),
    "422": ({}, {}, REJECTED),
    "422-result-invalid": (
        {"error": {"code": "result_invalid"}},
        {},
        godwit.ResultInvalidError,
    ),
    "429": ({}, {"Retry-After": "5"}, REJECTED),
    "500": ({}, {}, godwit.GatewayInternalError),
    "502": ({}, {}, godwit.GatewayInternalError),
    "503": ({}, EXHAUSTED, godwit.GatewayUnavailableError),
    "504": ({}, {}, godwit.GatewayInternalError),
    "504-deadline": (
        {},
        {"X-Godwit-Outcome": "deadline_exceeded"},
        godwit.CallDeadlineExceeded,
    ),
    "302": ({}, {"Location": "https://gateway.test/elsewhere"}, REJECTED),
    "200-bad-json": (b"not json", {}, FORMAT),
}


@pytest.mark.parametrize("operation", ["chat", "systemone", "accounts", "reload"])
@pytest.mark.parametrize("key", ANSWERS)
async def test_ac04_complete_answers_are_never_resent(
    world: World, operation: str, key: str
) -> None:
    body, headers, kind = ANSWERS[key]
    modelled = operation in ("chat", "systemone")
    if not modelled and key != "200-bad-json":
        kind = godwit.AdminError
    script, error = await world.go(
        reply(int(key[:3]), body, headers), operation=operation
    )
    assert world.idle(script)
    assert isinstance(error, kind) and error.attempts == 1
    if key == "503" and modelled:
        assert getattr(error, "retry_after_s", None) == 7.0


@pytest.mark.parametrize(
    ("second", "kind"),
    [
        (reply(503, {}, EXHAUSTED), godwit.GatewayUnavailableError),
        (reply(200, b"not json"), FORMAT),
    ],
    ids=["503-retry-after", "200-bad-json"],
)
async def test_ac04_ac15_complete_answer_after_failure(
    world: World, second: Step, kind: type[godwit.GodwitError]
) -> None:
    script, error = await world.go(fail(), second)
    assert len(script.seen) == 2
    assert isinstance(error, kind) and error.attempts == 2
    assert error.__context__ is None
    assert getattr(error, "retry_after_s", 7.0) == 7.0


@pytest.mark.parametrize("operation", ["chat", "accounts"])
@pytest.mark.parametrize(
    "exc",
    [
        httpx.LocalProtocolError,
        httpx.UnsupportedProtocol,
        httpx.ProxyError,
        httpx.DecodingError,
    ],
)
async def test_ac05_other_httpx_errors_are_not_retried(
    world: World, operation: str, exc: type[Exception]
) -> None:
    script, error = await world.go(fail(exc), operation=operation)
    assert world.idle(script)
    assert isinstance(error, TRANSPORT) and error.attempts == 1


@pytest.mark.parametrize("operation", ["chat", "accounts"])
async def test_ac05_non_httpx_errors_propagate(world: World, operation: str) -> None:
    script, error = await world.go(fail(RuntimeError), operation=operation)
    assert world.idle(script) and isinstance(error, RuntimeError)


ROUTES = [(name, method) for name, (method, _) in _client.ADMIN_ROUTES.items()]


@pytest.mark.parametrize("failure", ["connect", "torn"])
@pytest.mark.parametrize(("route", "method"), ROUTES, ids=[r for r, _ in ROUTES])
async def test_ac06_routes_follow_their_http_method(
    world: World, route: str, method: str, failure: str
) -> None:
    script = Script(world.clock, fail() if failure == "connect" else torn())
    h = world.make(script)
    path = {"id": "x"} if "{" in _client.ADMIN_ROUTES[route][1] else None
    request = h.client._admin_request(route, "a", {"s": "s"}, path=path)
    error = await invoke(h.client, "_send", request)
    count = 3 if method == "GET" else 1
    assert len(script.seen) == count and len(world.clock.sleeps) == count - 1
    assert len(world.warns()) == count - 1
    assert isinstance(error, TRANSPORT) and error.attempts == count


def test_ac06_both_route_groups_exist() -> None:
    assert {method for _, method in ROUTES} == {"GET", "POST"}


@pytest.mark.parametrize(
    ("name", "args", "body"),
    [("accounts", (), None), ("account", ("a",), DETAIL)],
)
async def test_ac06_get_methods_retry(
    world: World, name: str, args: tuple[Any, ...], body: Any
) -> None:
    script = Script(world.clock, fail(), reply(body=body))
    result = await invoke(world.make(script).client.admin, name, *args)
    other = Script(world.clock, reply(body=body))
    direct = await invoke(world.make(other).client.admin, name, *args)
    assert len(script.seen) == 2
    assert result == direct and not hasattr(result, "attempts")


@pytest.mark.parametrize(
    ("name", "args"),
    [
        ("restore", ("a",)),
        ("reload", ()),
        ("create_account", ("a", {})),
        ("codex_login_status", ("s",)),
        ("codex_login_wait", ("s",)),
    ],
)
async def test_ac06_write_methods_do_not_retry(
    world: World, name: str, args: tuple[Any, ...]
) -> None:
    script = Script(world.clock, fail())
    error = await invoke(world.make(script).client.admin, name, *args)
    assert world.idle(script)
    assert isinstance(error, TRANSPORT) and error.attempts == 1


def test_ac08_signature_position_and_default() -> None:
    sync = inspect.signature(godwit.Client).parameters
    asynchronous = inspect.signature(godwit.AsyncClient).parameters
    for params in (sync, asynchronous):
        names = list(params)
        assert names.index("max_attempts") == names.index("deadline_s") + 1
        assert names.index("transport") == names.index("max_attempts") + 1
        assert params["max_attempts"].default == 3
    assert sync["max_attempts"] == asynchronous["max_attempts"]


@pytest.mark.parametrize("operation", ["chat", "accounts"])
async def test_ac08_one_attempt_disables_retry(world: World, operation: str) -> None:
    script, error = await world.go(fail(), operation=operation, max_attempts=1)
    assert world.idle(script)
    assert isinstance(error, TRANSPORT) and error.attempts == 1


async def test_ac08_five_attempts(world: World) -> None:
    script, error = await world.go(fail(), max_attempts=5)
    assert len(script.seen) == 5 and error.attempts == 5
    assert world.clock.sleeps == [1.5, 3.0, 6.0, 12.0] and len(world.warns()) == 4


async def test_ac08_large_count_builds_without_sending(world: World) -> None:
    script = Script(world.clock, fail())
    world.make(script, max_attempts=1000)
    assert not script.seen


@pytest.mark.parametrize("value", [0, -1, True, False, 2.0, "3", None])
async def test_ac08_invalid_counts_are_rejected(
    make_client: Factory, clock: Clock, value: Any
) -> None:
    script = Script(clock, fail())
    with pytest.raises(ValueError, match="max_attempts"):
        make_client(script, max_attempts=value)
    assert not script.seen


@pytest.mark.parametrize("count", [pytest.param(10**5000, id="huge")])
async def test_ac08_huge_count_is_logged_in_full(world: World, count: int) -> None:
    script, result = await world.go(fail(), reply(), max_attempts=count)
    assert len(script.seen) == 2 and world.clock.sleeps == [1.5]
    succeeded(result, "chat", 2)
    records = [r for r in world.caplog.records if r.name == "godwit"]
    assert len(records) == 1
    assert records[0].getMessage() == (
        "chat attempt 1 of 1" + "0" * 5000 + " failed with ConnectError; "
        "retrying in 1.500 s"
    )


@pytest.mark.parametrize("limit", [1, 2, 3, 6])
@pytest.mark.parametrize("operation", ["chat", "accounts"])
async def test_ac09_attempts_run_out(world: World, limit: int, operation: str) -> None:
    script, error = await world.go(fail(), operation=operation, max_attempts=limit)
    assert len(script.seen) == limit
    assert len(world.clock.sleeps) == len(world.warns()) == limit - 1
    assert isinstance(error, TRANSPORT) and error.attempts == limit
    if limit == 6:
        assert world.clock.sleeps == [1.5, 3.0, 6.0, 12.0, 22.5]
    assert not (world.clock.aslept if not is_async(world.h) else world.clock.slept)


@pytest.mark.parametrize("rand", [0.0, 0.25, 0.5, 0.999])
@pytest.mark.parametrize("retry", [1, 2, 3, 4, 5, 6, 1025, 10**6])
def test_ac10_backoff_formula(retry: int, rand: float) -> None:
    expected = min(2 * 2 ** min(retry - 1, 5), 30) * (0.5 + rand)
    assert backoff_delay(retry, lambda: rand) == expected


async def test_ac10_jitter_comes_from_the_source(world: World) -> None:
    world.clock.draws = [0.25, 0.75]
    await world.go(fail(), max_attempts=3)
    assert world.clock.sleeps == [1.5, 5.0] and world.clock.drawn == 2


async def test_ac10_real_random_stays_in_range(world: World) -> None:
    clock = world.clock
    script = Script(clock, fail())
    h = world.make(script)
    h.client._timing = Timing(
        clock.read, clock.sleep, clock.asleep, Timing().rand, clock.timer
    )
    await outcome(h)
    assert 1 <= clock.sleeps[0] <= 3 and 2 <= clock.sleeps[1] <= 6


def clamped(read: float | None, limit: float) -> dict[str, float | None]:
    return clamp_timeout(httpx.Timeout(10, read=read), limit).as_dict()


async def test_ac11_retry_carries_the_remaining_time(world: World) -> None:
    script, _ = await world.go(fail(advance=3), reply(), deadline_s=10)
    assert world.clock.sleeps == [1.5]
    assert (deadline(script, 0), deadline(script, 1)) == (10, 5.5)
    assert script.seen[0].timeout == timeout(40)
    assert script.seen[1].timeout == timeout(35.5)
    assert stripped(script, 0) == stripped(script, 1)


@pytest.mark.parametrize(
    ("limit", "advance", "exc"),
    [
        (4, 3, httpx.ConnectError),
        (4.5, 3, httpx.ConnectError),
        (10, 40, httpx.ReadTimeout),
    ],
    ids=["short", "exact", "spent"],
)
async def test_ac11_no_retry_without_budget(
    world: World, limit: float, advance: float, exc: type[Exception]
) -> None:
    script, error = await world.go(
        fail(exc, advance=advance), reply(), deadline_s=limit
    )
    assert world.idle(script)
    assert isinstance(error, TRANSPORT) and error.attempts == 1


async def test_ac11_budget_is_rechecked_after_the_wait(world: World) -> None:
    world.clock.lag = 10
    script, error = await world.go(fail(advance=3), reply(), deadline_s=10)
    assert len(script.seen) == 1 and len(world.warns()) == 1
    assert isinstance(error, TRANSPORT) and error.attempts == 1


async def test_ac11_elapsed_time_decides_not_the_exception_type(
    world: World,
) -> None:
    script, _ = await world.go(
        fail(httpx.ReadTimeout, advance=3), reply(), deadline_s=10
    )
    assert len(script.seen) == 2 and deadline(script, 1) == 5.5


@pytest.mark.parametrize("operation", ["chat", "accounts"])
async def test_ac11_without_deadline_the_retry_has_none(
    world: World, operation: str
) -> None:
    script, _ = await world.go(fail(), reply(), operation=operation)
    assert deadline(script, 1) is None and not world.clock.limits
    assert script.seen[1].timeout == timeout(None if operation == "chat" else 150)


async def test_ac11_call_deadline_overrides_the_default(world: World) -> None:
    script, _ = await world.go(
        fail(advance=3), reply(), deadline_s=100, call={"deadline_s": 10}
    )
    assert (deadline(script, 0), deadline(script, 1)) == (10, 5.5)
    assert world.clock.limits == ([40] if is_async(world.h) else [])


async def test_ac11_the_timer_is_made_before_the_first_request(world: World) -> None:
    seen: list[int] = []

    def probe(script: Script, req: httpx.Request) -> Any:
        seen.append(len(world.clock.limits))
        return reply()(script, req)

    await world.go(probe, deadline_s=7)
    expected = ([1], [37]) if is_async(world.h) else ([0], [])
    assert (seen, world.clock.limits) == expected


async def test_ac11_sub_nanosecond_remainder_is_not_sent(world: World) -> None:
    script, error = await world.go(fail(advance=3), reply(), deadline_s=4.5000000005)
    assert len(script.seen) == 1 and len(world.warns()) == 1
    assert isinstance(error, TRANSPORT) and error.attempts == 1


async def test_ac11_elapsed_time_accumulates_from_the_first_send(
    world: World,
) -> None:
    script, error = await world.go(
        fail(advance=3), fail(advance=3), reply(), deadline_s=10
    )
    assert len(script.seen) == 2 and world.clock.sleeps == [1.5]
    assert deadline(script, 1) == 5.5 and len(world.warns()) == 1
    assert isinstance(error, TRANSPORT) and error.attempts == 2


async def test_ac11_third_send_has_its_own_remaining_time(world: World) -> None:
    script, result = await world.go(
        fail(advance=3), fail(advance=3), reply(), deadline_s=20
    )
    assert world.clock.sleeps == [1.5, 3.0] and len(world.warns()) == 2
    succeeded(result, "chat", 3)
    assert [deadline(script, i) for i in range(3)] == [20, 15.5, 9.5]
    assert script.seen[1].timeout == timeout(45.5)
    assert script.seen[2].timeout == timeout(39.5)


async def test_ac11_each_attempt_reads_the_clock_once(world: World) -> None:
    world.clock.tick = 0.25
    script, _ = await world.go(fail(advance=3), reply(), deadline_s=10)
    assert world.clock.reads == 3 and world.clock.sleeps == [1.5]
    assert (deadline(script, 0), deadline(script, 1)) == (10, 5.0)
    assert script.seen[0].timeout == timeout(40)
    assert script.seen[1].timeout == timeout(35.0)


def test_ac11_clamp_timeout() -> None:
    assert clamped(40, 5.5) == dict.fromkeys(EXTENSIONS | {"read": 0}, 5.5)
    assert clamped(None, 5.5) == clamped(40, 5.5)
    assert clamped(40, 35.5) == timeout(35.5)


limited = pytest.mark.parametrize("make_client", ["async"], indirect=True)


def hang(error: Exception | None = None) -> Step:
    async def step(script: Script, req: httpx.Request) -> Any:
        try:
            await limited_hang()
        except asyncio.CancelledError:
            script.cancelled += 1
            if error is not None:
                raise error from None
            raise

    return step


async def bounded(world: World, *steps: Step, **options: Any) -> tuple[Script, Any]:
    return await asyncio.wait_for(world.go(*steps, deadline_s=3, **options), 1)


@limited
async def test_ac12_local_limit_cancels_the_request(world: World) -> None:
    world.clock.limit = 0
    script, error = await bounded(world, hang())
    assert world.clock.limits == [33] and script.cancelled == 1
    assert isinstance(error, TRANSPORT) and error.attempts == 1
    assert error.__cause__ is None and error.__context__ is None


@limited
async def test_ac12_local_limit_cancels_a_retry(world: World) -> None:
    world.clock.limit = 0
    script, error = await bounded(world, fail(), hang())
    assert len(script.seen) == 2 and script.cancelled == 1
    assert len(world.warns()) == 1 and error.attempts == 2
    assert isinstance(error, TRANSPORT) and error.__cause__ is None
    assert error.__context__ is None


@limited
async def test_ac12_no_retry_when_the_limit_fired_during_the_failure(
    world: World,
) -> None:
    world.clock.limit = 0
    script, error = await bounded(world, hang(httpx.ReadError("cleanup")), reply())
    assert world.idle(script) and script.cancelled == 1
    assert isinstance(error, TRANSPORT) and error.attempts == 1
    assert error.__cause__ is None and error.__context__ is None


@limited
async def test_ac12_no_send_when_the_limit_fired_during_the_wait(
    world: World,
) -> None:
    async def ignore_cancel() -> None:
        with contextlib.suppress(asyncio.CancelledError):
            await limited_hang()

    world.clock.limit = 0
    world.clock.hang = ignore_cancel
    script, error = await bounded(world, fail(), reply())
    assert len(script.seen) == 1 and world.clock.sleeps == [1.5]
    assert len(world.warns()) == 1
    assert isinstance(error, TRANSPORT) and error.attempts == 1
    assert error.__cause__ is None and error.__context__ is None


@limited
async def test_ac12_inner_timeout_error_passes_through(world: World) -> None:
    script, error = await bounded(world, fail(TimeoutError))
    assert len(script.seen) == 1 and type(error) is TimeoutError


@limited
async def test_ac12_timeout_error_raised_during_cleanup_passes_through(
    world: World,
) -> None:
    world.clock.limit = 0
    _, error = await bounded(world, hang(TimeoutError("cleanup")))
    assert type(error) is TimeoutError and error.args == ("cleanup",)


@limited
async def test_ac12_outer_cancellation_is_not_converted(world: World) -> None:
    reached = asyncio.Event()

    async def hold() -> None:
        reached.set()
        await asyncio.Event().wait()

    world.clock.hang = hold
    task = asyncio.ensure_future(bounded(world, fail(), reply()))
    try:
        await asyncio.wait_for(reached.wait(), 1)
    finally:
        task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await task
    assert world.h is not None and len(world.h.requests) == 1
    assert len(world.warns()) == 1


@limited
async def test_ac12_local_limit_cuts_the_wait(world: World) -> None:
    world.clock.limit = 0
    world.clock.hang = limited_hang
    script, error = await bounded(world, fail(), reply())
    assert len(script.seen) == 1 and world.clock.sleeps == [1.5]
    assert len(world.warns()) == 1
    assert isinstance(error, TRANSPORT) and error.attempts == 1
    assert error.__cause__ is None and error.__context__ is None


async def test_ac13_mutating_the_input_does_not_change_the_retry(
    world: World,
) -> None:
    messages = [{"role": "user", "content": "ZQX7 hello"}]

    def first(script: Script, req: httpx.Request) -> Any:
        messages[0]["content"] = "changed"
        return fail()(script, req)

    script = Script(world.clock, first, reply())
    await invoke(world.make(script).client, "chat", "alias", messages)
    assert len(script.seen) == 2
    assert script.seen[0].content == script.seen[1].content
    assert b"ZQX7 hello" in script.seen[1].content


async def test_ac13_the_retry_ignores_what_the_transport_did_to_the_first_request(
    world: World,
) -> None:
    def meddle(script: Script, req: httpx.Request) -> Any:
        req.headers["X-Trace"] = "first"
        req.method = "PUT"
        req.url = req.url.copy_with(path="/local-only")
        req.extensions["trace"] = 1
        return fail()(script, req)

    traced: list[bool] = []

    def second(script: Script, req: httpx.Request) -> Any:
        traced.append("trace" in req.extensions)
        return reply()(script, req)

    script, _ = await world.go(meddle, second)
    assert len(script.seen) == 2 and script.seen[1] == script.seen[0]
    assert traced == [False]


async def test_ac13_cookies_set_by_the_torn_answer_are_not_replayed(
    world: World,
) -> None:
    script, _ = await world.go(torn(429, headers={"Set-Cookie": "marker=1"}), reply())
    assert len(script.seen) == 2
    assert script.seen[0].headers == script.seen[1].headers
    assert not any(k.lower() == b"cookie" for k, _ in script.seen[1].headers)


async def test_ac13_the_query_string_is_kept(world: World) -> None:
    script = Script(world.clock, fail(), reply())
    await invoke(world.make(script).client.admin, "calls", project="p1", model="m1")
    first, second = script.seen
    assert second.method == "GET" and second.content == b""
    assert second.raw_path == first.raw_path and b"?" in second.raw_path
    assert first.headers == second.headers


async def test_ac13_only_the_deadline_header_and_timeout_change(
    world: World,
) -> None:
    script, _ = await world.go(
        fail(advance=3), reply(), project="p", policy="q", deadline_s=10
    )
    first, second = script.seen
    pairs = list(zip(first.headers, second.headers, strict=True))
    assert [a[0] for a, _ in pairs] == [b[0] for _, b in pairs]
    assert [a[0].lower() for a, b in pairs if a != b] == [b"x-godwit-deadline"]
    assert first.raw_path == second.raw_path and first.content == second.content


async def test_ac14_log_records_carry_only_the_agreed_fields(world: World) -> None:
    script, _ = await world.go(fail(httpx.ReadTimeout), fail(), reply())
    records = [r for r in world.caplog.records if r.name == "godwit"]
    assert [r.getMessage() for r in records] == [
        "chat attempt 1 of 3 failed with ReadTimeout; retrying in 1.500 s",
        "chat attempt 2 of 3 failed with ConnectError; retrying in 3.000 s",
    ]
    assert all(r.levelno == logging.WARNING for r in records)
    assert all(not r.exc_info and not r.stack_info for r in records)
    assert world.h is not None
    keys = (world.h.api_key, world.h.admin_token, "ZQX7", "gateway.test", "/v1/")
    banned = [*keys, "/admin/", "Authorization"]
    assert not [text for text in banned if text in world.caplog.text]


async def test_ac14_admin_reads_use_the_route_name(world: World) -> None:
    script = Script(world.clock, fail(), reply(body=DETAIL))
    await invoke(world.make(script).client.admin, "account", "a")
    assert world.warns() == [
        "account attempt 1 of 3 failed with ConnectError; retrying in 1.500 s"
    ]


@pytest.mark.parametrize(
    "step", [reply(), reply(400, {}), fail(RuntimeError)], ids=["ok", "400", "other"]
)
async def test_ac14_nothing_is_logged_without_a_retry(world: World, step: Step) -> None:
    await world.go(step)
    assert not world.warns()


async def test_ac14_the_final_failure_is_not_logged_again(world: World) -> None:
    await world.go(fail(), max_attempts=2)
    assert len(world.warns()) == 1


@pytest.mark.parametrize("operation", ["chat", "systemone"])
async def test_ac15_results_carry_the_attempt_count(
    world: World, operation: str
) -> None:
    _, first = await world.go(reply(), operation=operation)
    _, later = await world.go(fail(), reply(), operation=operation)
    succeeded(first, operation, 1)
    succeeded(later, operation, 2)
    assert "attempts" in {f.name for f in dataclasses.fields(first)}
    with pytest.raises(dataclasses.FrozenInstanceError):
        first.attempts = 5


def test_ac15_directly_built_objects_have_no_count() -> None:
    chat = godwit.ChatResponse(
        None, None, None, None, None, None, None, None, None, None, None, "m", {}
    )
    assert chat.attempts is None and godwit.GodwitError("x").attempts is None


@pytest.mark.parametrize("operation", ["chat", "accounts"])
async def test_ac15_exhausted_retries_raise_a_clean_transport_error(
    world: World, operation: str
) -> None:
    _, error = await world.go(fail(), operation=operation)
    assert isinstance(error, TRANSPORT) and error.attempts == 3
    assert error.status_code is None and error.body_text == ""
    assert error.outcome is error.code is error.call_id is None
    assert error.__cause__ is None and error.__context__ is None
    assert error.__suppress_context__ and world.h is not None
    text = traceback.format_exception(error), repr(vars(error)), world.caplog.text
    flat = "".join("".join(part) for part in text)
    for secret in (world.h.api_key, world.h.admin_token, "ZQX7"):
        assert secret not in flat


async def test_ac04_ac15_complete_answer_after_failure_has_no_context(
    world: World,
) -> None:
    _, error = await world.go(fail(), reply(500), operation="accounts")
    assert isinstance(error, godwit.AdminError) and error.attempts == 2
    assert error.__context__ is None


SOURCES = Path(__file__).resolve().parents[1] / "src" / "godwit"
CLOCKS = {
    ("time", "sleep"),
    ("asyncio", "sleep"),
    ("time", "monotonic"),
    ("random", "random"),
    ("asyncio", "timeout"),
}


PATCHERS = {
    "setattr",
    "setitem",
    "delattr",
    "delitem",
    "patch",
    "multiple",
    "object",
    "dict",
}
CLOCK_MODULES = {"time", "asyncio", "random"}


def words(node: ast.AST) -> set[str]:
    found: set[str] = set()
    for part in ast.walk(node):
        if isinstance(part, ast.Name):
            found.add(part.id)
        elif isinstance(part, ast.Attribute):
            found.add(part.attr)
        elif isinstance(part, ast.Constant) and isinstance(part.value, str):
            found.update(part.value.split("."))
    return found


def uses(path: Path) -> list[tuple[tuple[str, str], list[str], ast.AST]]:
    tree = ast.parse(path.read_text())
    parents = {c: n for n in ast.walk(tree) for c in ast.iter_child_nodes(n)}
    defs = (ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef)
    found = []
    for node in ast.walk(tree):
        if (
            isinstance(node, ast.Attribute)
            and isinstance(node.value, ast.Name)
            and (node.value.id, node.attr) in CLOCKS
        ):
            owners: list[str] = []
            current: ast.AST = node
            while current in parents:
                current = parents[current]
                if isinstance(current, defs):
                    owners.append(current.name)
            found.append(((node.value.id, node.attr), owners, parents[node]))
    return found


def test_ac16_clock_sources_are_used_only_at_the_injection_point() -> None:
    retry = uses(SOURCES / "_retry.py")
    assert sorted(name for name, _, _ in retry) == sorted(CLOCKS)
    assert all(o[0] == "Timing" and not isinstance(p, ast.Call) for _, o, p in retry)
    client = [(name, owners[:2]) for name, owners, _ in uses(SOURCES / "_client.py")]
    assert sorted(client) == [
        (("asyncio", "sleep"), ["_send", "AsyncClient"]),
        (("asyncio", "sleep"), ["codex_login_wait", "AsyncAdmin"]),
        (("time", "sleep"), ["codex_login_wait", "Admin"]),
    ]
    tree = ast.parse((SOURCES / "_client.py").read_text())
    cls = next(n for n in tree.body if getattr(n, "name", "") == "AsyncClient")
    send = next(n for n in ast.walk(cls) if getattr(n, "name", "") == "_send")
    zero = ast.dump(ast.parse("await asyncio.sleep(0)", mode="eval").body)
    assert [ast.dump(n) for n in ast.walk(send)].count(zero) == 1
    modules = [SOURCES / "_retry.py", SOURCES / "_client.py"]
    tests = [
        Path(__file__),
        Path(__file__).with_name("test_errors.py"),
        Path(__file__).with_name("conftest.py"),
    ]
    for path in [*modules, *tests]:
        for node in ast.walk(ast.parse(path.read_text())):
            if isinstance(node, ast.ImportFrom) and path in modules:
                assert node.module not in ("time", "asyncio", "random")
            if isinstance(node, ast.Call) and path in tests:
                if getattr(node.func, "attr", getattr(node.func, "id", "")) in PATCHERS:
                    assert not {*CLOCK_MODULES} & words(node)


class Recorder(httpx.MockTransport):
    def __init__(self, handler: Callable[[httpx.Request], httpx.Response]) -> None:
        super().__init__(handler)
        self.events: list[Any] = []

    def __enter__(self) -> Recorder:
        self.events.append("enter")
        return self

    def __exit__(self, exc_type: Any = None, *_: Any) -> None:
        self.events.append(("exit", exc_type and exc_type.__name__))

    def close(self) -> None:
        self.events.append("close")

    async def __aenter__(self) -> Recorder:
        self.events.append("aenter")
        return self

    async def __aexit__(self, exc_type: Any = None, *_: Any) -> None:
        self.events.append(("aexit", exc_type and exc_type.__name__))

    async def aclose(self) -> None:
        self.events.append("aclose")


def direct(kind: str, script: Script) -> tuple[Any, Recorder]:
    transport = Recorder(script)
    cls = godwit.Client if kind == "sync" else godwit.AsyncClient
    client = cls("https://gateway.test", api_key="test-key", transport=transport)
    client._timing = script.clock.timing()
    return client, transport


async def call_once(client: Any) -> None:
    result = client.chat("alias", [])
    if inspect.isawaitable(result):
        await result


async def shut(client: Any) -> None:
    if isinstance(client, godwit.Client):
        client.close()
    else:
        await client.aclose()


@contextlib.asynccontextmanager
async def entered(client: Any) -> AsyncIterator[None]:
    if isinstance(client, godwit.Client):
        with client:
            yield
    else:
        async with client:
            yield


@pytest.mark.parametrize("kind", ["sync", "async"])
@pytest.mark.parametrize("mode", ["normal", "raises", "closed"])
async def test_ac23_lifecycle_calls_reach_the_transport_unchanged(
    clock: Clock, kind: str, mode: str
) -> None:
    client, transport = direct(kind, Script(clock, reply()))
    prefix = "a" if kind == "async" else ""
    if mode == "closed":
        await call_once(client)
        await shut(client)
        assert transport.events == [f"{prefix}close"]
        return
    boom = RuntimeError("boom")
    returned: list[bool] = []
    caught: list[RuntimeError] = []
    try:
        async with entered(client):
            await call_once(client)
            returned.append(True)
            if mode == "raises":
                raise boom
    except RuntimeError as exc:
        caught.append(exc)
    assert returned == [True] and caught == ([boom] if mode == "raises" else [])
    name = None if mode == "normal" else "RuntimeError"
    assert transport.events == [f"{prefix}enter", (f"{prefix}exit", name)]


@pytest.mark.parametrize("kind", ["sync", "async"])
async def test_ac23_response_streams_close_once_and_transport_stays_open(
    clock: Clock, kind: str
) -> None:
    good = reply(stream=lambda: Broken((json.dumps(CHAT).encode(),)))
    closing = torn(503, None, "2", close_error=lost(httpx.CloseError))
    script = Script(clock, good, torn(), good, closing)
    client, transport = direct(kind, script)
    await call_once(client)
    await call_once(client)
    with pytest.raises(TRANSPORT):
        await call_once(client)
    assert [s.closed for s in script.streams] == [1, 1, 1, 1]
    assert transport.events == []
    await shut(client)
    assert transport.events == ["aclose" if kind == "async" else "close"]


def rewriting(
    error: type[httpx.RequestError],
    reached: asyncio.Event,
    absorb: bool = False,
) -> Step:
    async def step(script: Script, req: httpx.Request) -> Any:
        reached.set()
        try:
            await limited_hang()
        except asyncio.CancelledError:
            if absorb:
                with contextlib.suppress(asyncio.CancelledError):
                    await asyncio.sleep(0)
            raise error("cleanup", request=req) from None

    return step


async def cancelled_from_outside(
    world: World, script: Script, reached: asyncio.Event, operation: str, **options: Any
) -> asyncio.CancelledError:
    task = asyncio.ensure_future(world.make(script, **options).call(operation))
    await asyncio.wait_for(reached.wait(), 10)
    task.cancel()
    with pytest.raises(asyncio.CancelledError) as info:
        await task
    assert task.cancelling() == 1
    assert info.value.__cause__ is None and info.value.__context__ is None
    assert info.value.args == ()
    return info.value


@limited
@pytest.mark.parametrize(
    "error", [httpx.ReadError, httpx.ReadTimeout, httpx.LocalProtocolError]
)
@pytest.mark.parametrize(
    ("operation", "options"),
    [("chat", {}), ("chat", {"deadline_s": 3}), ("accounts", {})],
)
async def test_cancel_01_rewritten_external_cancel_is_not_resent(
    world: World, error: type[httpx.RequestError], operation: str, options: Any
) -> None:
    reached = asyncio.Event()
    script = Script(world.clock, rewriting(error, reached), reply())
    await cancelled_from_outside(world, script, reached, operation, **options)
    assert world.idle(script)


@limited
@pytest.mark.parametrize(
    ("operation", "options"), [("reload", {}), ("chat", {"max_attempts": 1})]
)
async def test_cancel_02_calls_without_retries_propagate_the_cancel(
    world: World, operation: str, options: Any
) -> None:
    reached = asyncio.Event()
    script = Script(world.clock, rewriting(httpx.ReadError, reached), reply())
    await cancelled_from_outside(world, script, reached, operation, **options)
    assert world.idle(script)


@limited
@pytest.mark.parametrize("options", [{}, {"deadline_s": 3}])
async def test_cancel_03_cancel_delivered_during_the_wait(
    world: World, options: Any
) -> None:
    reached = asyncio.Event()

    async def swallow() -> None:
        reached.set()
        with contextlib.suppress(asyncio.CancelledError):
            await limited_hang()

    world.clock.hang = swallow
    script = Script(world.clock, fail(), reply())
    await cancelled_from_outside(world, script, reached, "chat", **options)
    assert len(script.seen) == 1 and world.clock.sleeps == [1.5]
    assert len(world.warns()) == 1


@limited
async def test_cancel_04_local_limit_alone_is_a_transport_error(
    world: World,
) -> None:
    world.clock.limit = 0
    step = rewriting(httpx.ReadTimeout, asyncio.Event())
    script, error = await bounded(world, step, reply())
    assert world.idle(script)
    assert isinstance(error, TRANSPORT) and error.attempts == 1
    assert error.__cause__ is None and error.__context__ is None


@limited
async def test_cancel_04_external_cancel_beats_the_local_limit(
    world: World,
) -> None:
    world.clock.limit = 0
    reached = asyncio.Event()
    script = Script(world.clock, rewriting(httpx.ReadError, reached, True), reply())
    await cancelled_from_outside(world, script, reached, "chat", deadline_s=3)
    assert world.idle(script)


@limited
async def test_cancel_05_raised_count_on_entry_is_not_a_cancel(
    world: World,
) -> None:
    task = asyncio.current_task()
    assert task is not None
    task.cancel()
    with contextlib.suppress(asyncio.CancelledError):
        await asyncio.sleep(0)
    assert task.cancelling() == 1
    script, result = await world.go(fail(httpx.ReadError), fail(), reply())
    task.uncancel()
    assert isinstance(result, godwit.ChatResponse)
    assert result.attempts == 3 and len(script.seen) == 3
    assert world.clock.sleeps == [1.5, 3.0] and len(world.warns()) == 2


@pytest.mark.parametrize("deadline_s", [None, 30])
async def test_cancel_06_loopback_resets_are_retried(
    loopback: Loopback,
    clock: Clock,
    caplog: pytest.LogCaptureFixture,
    deadline_s: float | None,
) -> None:
    loopback.plan = ["close", "close", "ok"]
    client = loop_client(loopback, clock, deadline_s)
    try:
        result = await asyncio.wait_for(client.chat("alias", []), 10)
    finally:
        await client.aclose()
    assert isinstance(result, godwit.ChatResponse) and result.attempts == 3
    assert (loopback.requests, loopback.connections) == (3, 3)
    assert clock.sleeps == [1.5, 3.0]
    warned = [
        r.getMessage()
        for r in caplog.records
        if r.name == "godwit" and r.levelno == logging.WARNING
    ]
    assert len(warned) == 2 and all("RemoteProtocolError" in w for w in warned)


@pytest.mark.parametrize(
    ("plan", "attempts", "sleeps"),
    [(["wait"], 1, []), (["close", "wait"], 2, [1.5])],
)
async def test_cancel_07_loopback_local_limit_on_a_new_connection(
    loopback: Loopback,
    clock: Clock,
    caplog: pytest.LogCaptureFixture,
    plan: list[str],
    attempts: int,
    sleeps: list[float],
) -> None:
    timers: list[asyncio.Timeout] = []

    def timer(seconds: float | None) -> asyncio.Timeout:
        timers.append(asyncio.timeout(None))
        return timers[-1]

    loopback.plan = plan
    loopback.after = lambda n: (
        timers[0].reschedule(asyncio.get_running_loop().time())
        if n == attempts
        else None
    )
    client = loop_client(loopback, clock, 3)
    client._timing = dataclasses.replace(clock.timing(), timer=timer)
    try:
        with pytest.raises(TRANSPORT) as info:
            await asyncio.wait_for(client.chat("alias", []), 10)
    finally:
        await client.aclose()
    assert info.value.attempts == attempts and loopback.requests == attempts
    assert info.value.__cause__ is None and info.value.__context__ is None
    assert len(timers) == 1 and timers[0].expired()
    assert clock.sleeps == sleeps
    warned = [r for r in caplog.records if r.name == "godwit"]
    assert [r.levelno for r in warned] == [logging.WARNING] * len(sleeps)


def test_cancel_09_the_dependency_floor_is_declared() -> None:
    path = Path(__file__).resolve().parents[1] / "pyproject.toml"
    declared = tomllib.loads(path.read_text())["project"]["dependencies"]
    assert declared == ["httpx>=0.28,<1", "anyio>=4.4"]


def request_cancel(how: str) -> None:
    task = asyncio.current_task()
    assert task is not None
    if how == "self":
        task.cancel()
        return
    loop = asyncio.get_running_loop()
    old = loop.get_task_factory()
    loop.set_task_factory(asyncio.eager_task_factory)
    try:

        async def other() -> None:
            task.cancel()

        assert asyncio.create_task(other()).done()
    finally:
        loop.set_task_factory(old)


@limited
@pytest.mark.parametrize("deadline_s", [None, 3, "limit0"])
@pytest.mark.parametrize("how", ["eager", "self"])
async def test_cancel_14_cancel_requested_before_the_call_sends_nothing(
    world: World, how: str, deadline_s: Any
) -> None:
    if deadline_s == "limit0":
        world.clock.limit = 0
        deadline_s = 3
    task = asyncio.current_task()
    assert task is not None
    script = Script(world.clock, rewriting(httpx.ReadError, asyncio.Event()), reply())
    harness = world.make(script, deadline_s=deadline_s)
    request_cancel(how)
    with pytest.raises(asyncio.CancelledError) as info:
        await harness.call("chat")
    assert task.cancelling() == 1
    task.uncancel()
    assert script.seen == [] and world.clock.sleeps == [] and world.warns() == []
    assert info.value.__cause__ is None and info.value.__context__ is None
    assert info.value.args == ()


@limited
@pytest.mark.parametrize("deadline_s", [None, 3])
async def test_cancel_14_no_extra_yield_without_a_raised_count(
    world: World, deadline_s: Any
) -> None:
    ticks: list[int] = []
    asyncio.get_running_loop().call_soon(ticks.append, 1)
    _, result = await world.go(reply(), deadline_s=deadline_s)
    assert isinstance(result, godwit.ChatResponse) and ticks == []
    await asyncio.sleep(0)
    assert ticks == [1]


@limited
async def test_cancel_15_cancel_during_the_callers_exception_handler(
    world: World,
) -> None:
    reached = asyncio.Event()
    cleanup = httpx.ReadError("cleanup")
    me = asyncio.current_task()
    assert me is not None

    async def step(script: Script, req: httpx.Request) -> Any:
        reached.set()
        try:
            await limited_hang()
        except asyncio.CancelledError:
            cleanup.request = req
            raise cleanup from None

    async def cancel_when_reached() -> None:
        await reached.wait()
        me.cancel()

    script = Script(world.clock, step, reply())
    harness = world.make(script)
    canceller = asyncio.ensure_future(cancel_when_reached())
    parent = httpx.ReadError("caller")
    try:
        raise parent
    except httpx.ReadError:
        with pytest.raises(asyncio.CancelledError) as info:
            await harness.call("chat")
    await canceller
    chain: list[BaseException] = []
    node: BaseException | None = info.value
    while node is not None:
        chain.append(node)
        node = node.__cause__ or node.__context__
    assert me.cancelling() == 1
    me.uncancel()
    assert all(n is not cleanup for n in chain)
    assert info.value.__cause__ is None and info.value.__context__ in (None, parent)
    assert world.idle(script)
