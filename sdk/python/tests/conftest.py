from __future__ import annotations

import asyncio
import contextlib
import inspect
import json
import logging
import secrets
from collections.abc import AsyncIterator, Awaitable, Callable, Iterator
from dataclasses import dataclass, field
from typing import Any, NamedTuple

import httpx
import pytest
from parity import Recorder

import godwit
from godwit._retry import Timing


def pytest_configure(config: pytest.Config) -> None:
    config.pluginmanager.register(Recorder())


CHAT = {
    "model": "provider-version",
    "choices": [{"message": {"content": "answer"}, "finish_reason": "stop"}],
    "usage": {
        "prompt_tokens": 12,
        "completion_tokens": 4,
        "prompt_tokens_details": {"cached_tokens": 3},
    },
    "extra": {"nested": [{"value": True}]},
}
SYSTEMONE = {
    "model": "provider-version",
    "answers": {"positive": {"type": "noul", "noul": 0.98}},
    "usage": {"input_tokens": 20, "output_tokens": 2},
}


@dataclass
class Harness:
    client: godwit.Client | godwit.AsyncClient
    api_key: str
    admin_token: str
    requests: list[httpx.Request] = field(default_factory=list)

    async def call(self, operation: str = "chat", **kwargs: Any) -> Any:
        target: Any = self.client
        args: tuple[Any, ...]
        if operation in ("chat", "systemone"):
            args = (
                ("alias", []) if operation == "chat" else ("alias", {}, {"q": "text"})
            )
        else:
            target = self.client.admin
            args = (
                ("account",)
                if operation
                in ("restore", "clear_cooldown", "reset_breaker", "refresh_models")
                else ()
            )
        result = getattr(target, operation)(*args, **kwargs)
        return await result if inspect.isawaitable(result) else result


type Factory = Callable[..., Harness]


@pytest.fixture(params=["sync", "async"])
async def make_client(request: pytest.FixtureRequest) -> AsyncIterator[Factory]:
    harnesses: list[Harness] = []

    def create(
        handler: Callable[[httpx.Request], httpx.Response] | None = None, **kwargs: Any
    ) -> Harness:
        requests: list[httpx.Request] = []

        def capture(req: httpx.Request) -> httpx.Response:
            requests.append(req)
            if handler is not None:
                return handler(req)
            return httpx.Response(
                200, json=SYSTEMONE if req.url.path == "/v1/systemone" else CHAT
            )

        api_key = secrets.token_urlsafe(32)
        admin_token = secrets.token_urlsafe(32)
        options = {
            "base_url": "https://gateway.test",
            "api_key": api_key,
            "admin_token": admin_token,
            "transport": httpx.MockTransport(capture),
            **kwargs,
        }
        cls = godwit.Client if request.param == "sync" else godwit.AsyncClient
        harness = Harness(cls(**options), api_key, admin_token, requests)
        harnesses.append(harness)
        return harness

    yield create
    for harness in harnesses:
        if isinstance(harness.client, godwit.AsyncClient):
            await harness.client.aclose()
        else:
            harness.client.close()


ACCOUNTS = {
    "accounts": [],
    "discovery_storage": "memory",
    "snapshot_at": "2026-01-01T00:00:00.000000000Z",
}


class Seen(NamedTuple):
    method: str
    raw_path: bytes
    headers: list[tuple[bytes, bytes]]
    content: bytes
    timeout: dict[str, float | None]


@dataclass
class Clock:
    now: float = 0.0
    draws: list[float] = field(default_factory=lambda: [0.25])
    drawn: int = 0
    slept: list[float] = field(default_factory=list)
    aslept: list[float] = field(default_factory=list)
    limits: list[float | None] = field(default_factory=list)
    limit: float | None = None
    hang: Callable[[], Awaitable[Any]] | None = None
    lag: float = 0.0
    tick: float = 0.0
    reads: int = 0

    @property
    def sleeps(self) -> list[float]:
        return self.slept + self.aslept

    def read(self) -> float:
        self.reads += 1
        value = self.now
        self.now += self.tick
        return value

    def sleep(self, seconds: float) -> None:
        self.slept.append(seconds)
        self.now += seconds + self.lag

    async def asleep(self, seconds: float) -> None:
        self.aslept.append(seconds)
        if self.hang is not None:
            await self.hang()
        self.now += seconds + self.lag

    def rand(self) -> float:
        self.drawn += 1
        return self.draws[min(self.drawn, len(self.draws)) - 1]

    def timer(self, seconds: float | None) -> asyncio.Timeout:
        self.limits.append(seconds)
        return asyncio.timeout(self.limit)

    def timing(self) -> Timing:
        return Timing(self.read, self.sleep, self.asleep, self.rand, self.timer)


async def limited_hang() -> None:
    for _ in range(100):
        await asyncio.sleep(0)
    raise AssertionError("not cancelled by the local limit")


class Broken(httpx.SyncByteStream, httpx.AsyncByteStream):
    def __init__(
        self,
        chunks: tuple[bytes, ...],
        error: Callable[[], Exception] | None = None,
        close_error: Callable[[], Exception] | None = None,
    ) -> None:
        self.chunks = chunks
        self.error = error
        self.close_error = close_error
        self.closed = 0

    def __iter__(self) -> Iterator[bytes]:
        yield from self.chunks
        if self.error is not None:
            raise self.error()

    async def __aiter__(self) -> AsyncIterator[bytes]:
        for chunk in self.chunks:
            yield chunk
        if self.error is not None:
            raise self.error()

    def close(self) -> None:
        self.closed += 1
        if self.close_error is not None:
            raise self.close_error()

    async def aclose(self) -> None:
        self.close()


type Step = Callable[[Script, httpx.Request], Any]


class Script:
    def __init__(self, clock: Clock, *steps: Step) -> None:
        self.clock = clock
        self.steps = list(steps)
        self.seen: list[Seen] = []
        self.streams: list[Broken] = []
        self.cancelled = 0
        self.secret = ""

    def __call__(self, req: httpx.Request) -> Any:
        timeout: dict[str, float | None] = req.extensions["timeout"]
        self.seen.append(
            Seen(
                req.method,
                req.url.raw_path,
                list(req.headers.raw),
                req.content,
                timeout,
            )
        )
        step = self.steps.pop(0) if len(self.steps) > 1 else self.steps[0]
        return step(self, req)


def fail(
    exc: type[Exception] = httpx.ConnectError, text: str = "", advance: float = 0.0
) -> Step:
    def step(script: Script, req: httpx.Request) -> httpx.Response:
        script.clock.now += advance
        message = f"{text} {script.secret} ZQX7"
        if issubclass(exc, httpx.RequestError):
            raise exc(message, request=req)
        raise exc(message)

    return step


def reply(
    status: int = 200,
    body: Any = None,
    headers: dict[str, str] | None = None,
    stream: Callable[[], Broken] | None = None,
) -> Step:
    def step(script: Script, req: httpx.Request) -> httpx.Response:
        if stream is not None:
            broken = stream()
            script.streams.append(broken)
            return httpx.Response(status, headers=headers, stream=broken)
        if isinstance(body, bytes):
            return httpx.Response(status, headers=headers, content=body)
        path = req.url.path
        found = {"/v1/systemone": SYSTEMONE, "/admin/v1/accounts": ACCOUNTS}.get(
            path, CHAT if path.startswith("/v1/") else {}
        )
        return httpx.Response(
            status, headers=headers, json=found if body is None else body
        )

    return step


def torn(
    status: int = 200,
    error: Callable[[], Exception] | None = lambda: httpx.RemoteProtocolError("torn"),
    length: str | None = "10",
    headers: dict[str, str] | None = None,
    chunks: tuple[bytes, ...] = (b"{}",),
    close_error: Callable[[], Exception] | None = None,
) -> Step:
    sized = {} if length is None else {"Content-Length": length}
    return reply(
        status,
        headers={**sized, **(headers or {})},
        stream=lambda: Broken(chunks, error, close_error),
    )


async def outcome(h: Harness, operation: str = "chat", **kwargs: Any) -> Any:
    try:
        return await h.call(operation, **kwargs)
    except Exception as exc:
        return exc


@dataclass
class World:
    clock: Clock
    factory: Factory
    caplog: pytest.LogCaptureFixture
    h: Harness | None = None

    def make(self, script: Script, **options: Any) -> Harness:
        self.h = self.factory(script, **options)
        self.h.client._timing = self.clock.timing()
        script.secret = f"{self.h.api_key} {self.h.admin_token}"
        return self.h

    async def go(
        self,
        *steps: Step,
        operation: str = "chat",
        call: dict[str, Any] | None = None,
        **options: Any,
    ) -> tuple[Script, Any]:
        script = Script(self.clock, *steps)
        return script, await outcome(
            self.make(script, **options), operation, **(call or {})
        )

    def warns(self) -> list[str]:
        return [
            r.getMessage()
            for r in self.caplog.records
            if r.name == "godwit" and r.levelno == logging.WARNING
        ]

    def idle(self, script: Script) -> bool:
        return len(script.seen) == 1 and not self.clock.sleeps and not self.warns()


@pytest.fixture
def clock() -> Clock:
    return Clock()


@pytest.fixture
def world(
    make_client: Factory, clock: Clock, caplog: pytest.LogCaptureFixture
) -> World:
    return World(clock, make_client, caplog)


@dataclass
class Loopback:
    plan: list[str]
    after: Callable[[int], None] | None = None
    port: int = 0
    requests: int = 0
    connections: int = 0

    async def handle(
        self, reader: asyncio.StreamReader, writer: asyncio.StreamWriter
    ) -> None:
        self.connections += 1
        head = await reader.readuntil(b"\r\n\r\n")
        fields = {
            k.lower(): v
            for k, _, v in (x.partition(b": ") for x in head.split(b"\r\n"))
        }
        await reader.readexactly(int(fields[b"content-length"]))
        self.requests += 1
        mode = self.plan[min(self.requests, len(self.plan)) - 1]
        if self.after is not None:
            self.after(self.requests)
        if mode == "ok":
            body = json.dumps(CHAT).encode()
            writer.write(
                b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"
                b"Content-Length: %d\r\nConnection: close\r\n\r\n%b" % (len(body), body)
            )
        if mode == "wait":
            await reader.read()
        writer.close()
        with contextlib.suppress(ConnectionError):
            await writer.wait_closed()


@pytest.fixture
async def loopback() -> AsyncIterator[Loopback]:
    state = Loopback([])
    server = await asyncio.start_server(state.handle, "127.0.0.1", 0)
    state.port = server.sockets[0].getsockname()[1]
    yield state
    server.close()
    await asyncio.wait_for(server.wait_closed(), 10)


def loop_client(
    server: Loopback, clock: Clock, deadline_s: float | None
) -> godwit.AsyncClient:
    client = godwit.AsyncClient(
        f"http://127.0.0.1:{server.port}",
        api_key=secrets.token_urlsafe(32),
        transport=httpx.AsyncHTTPTransport(trust_env=False),
        deadline_s=deadline_s,
    )
    client._timing = clock.timing()
    return client
