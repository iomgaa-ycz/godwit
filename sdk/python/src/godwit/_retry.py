from __future__ import annotations

import asyncio
import logging
import random
import time
from collections.abc import AsyncIterator, Awaitable, Callable, Iterator
from dataclasses import dataclass
from decimal import Decimal
from typing import TYPE_CHECKING, cast

import httpx

from ._controls import Controls

if TYPE_CHECKING:
    from ._client import Request

BASE = 2.0
MAX = 30.0
EXPONENT_CAP = 5
LOCAL_MARGIN_S = 30.0
ATTEMPT_KEY = "godwit.attempt"
DEADLINE_HEADER = "X-Godwit-Deadline"
RETRYABLE = (httpx.TimeoutException, httpx.NetworkError, httpx.RemoteProtocolError)
log = logging.getLogger("godwit")


@dataclass
class Timing:
    clock: Callable[[], float] = time.monotonic
    sleep: Callable[[float], None] = time.sleep
    asleep: Callable[[float], Awaitable[None]] = asyncio.sleep
    rand: Callable[[], float] = random.random
    timer: Callable[[float | None], asyncio.Timeout] = asyncio.timeout


@dataclass
class Attempt:
    headers: bool = False
    incomplete: bool = False


def backoff_delay(retry: int, rand: Callable[[], float]) -> float:
    return min(BASE * 2.0 ** min(retry - 1, EXPONENT_CAP), MAX) * (0.5 + rand())


def clamp_timeout(timeout: httpx.Timeout, limit: float) -> httpx.Timeout:
    def clamp(value: float | None) -> float:
        return limit if value is None else min(value, limit)

    return httpx.Timeout(
        connect=clamp(timeout.connect),
        read=clamp(timeout.read),
        write=clamp(timeout.write),
        pool=clamp(timeout.pool),
    )


def declared_length(response: httpx.Response) -> str | None:
    if response.status_code in (204, 304):
        return "0"
    if "Transfer-Encoding" in response.headers:
        return None
    value = response.headers.get("Content-Length", "")
    if value.isascii() and value.isdigit():
        return value.lstrip("0") or "0"
    return None


def short_of(count: int, declared: str | None) -> bool:
    if declared is None:
        return True
    text = str(count)
    return (len(text), text) < (len(declared), declared)


class SyncWatch(httpx.SyncByteStream):
    def __init__(
        self, inner: httpx.SyncByteStream, attempt: Attempt, declared: str | None
    ) -> None:
        self._inner = inner
        self._attempt = attempt
        self._declared = declared
        self._count = 0

    def __iter__(self) -> Iterator[bytes]:
        try:
            for chunk in self._inner:
                self._count += len(chunk)
                yield chunk
        except Exception:
            if short_of(self._count, self._declared):
                self._attempt.incomplete = True
            raise

    def close(self) -> None:
        self._inner.close()


class AsyncWatch(httpx.AsyncByteStream):
    def __init__(
        self, inner: httpx.AsyncByteStream, attempt: Attempt, declared: str | None
    ) -> None:
        self._inner = inner
        self._attempt = attempt
        self._declared = declared
        self._count = 0

    async def __aiter__(self) -> AsyncIterator[bytes]:
        try:
            async for chunk in self._inner:
                self._count += len(chunk)
                yield chunk
        except Exception:
            if short_of(self._count, self._declared):
                self._attempt.incomplete = True
            raise

    async def aclose(self) -> None:
        await self._inner.aclose()


def observe(response: httpx.Response) -> None:
    attempt: Attempt = response.request.extensions[ATTEMPT_KEY]
    attempt.headers = True
    inner = cast(httpx.SyncByteStream, response.stream)
    response.stream = SyncWatch(inner, attempt, declared_length(response))


async def aobserve(response: httpx.Response) -> None:
    attempt: Attempt = response.request.extensions[ATTEMPT_KEY]
    attempt.headers = True
    inner = cast(httpx.AsyncByteStream, response.stream)
    response.stream = AsyncWatch(inner, attempt, declared_length(response))


class Call:
    def __init__(
        self,
        http: httpx.Client | httpx.AsyncClient,
        timing: Timing,
        request: Request,
        max_attempts: int,
    ) -> None:
        self.timing = timing
        self.request = request
        self.max_attempts = max_attempts
        self.start = timing.clock()
        self.attempts = 0
        self.record = Attempt()
        self.expired: Callable[[], bool] = lambda: False
        self.sent = http.build_request(
            request.method,
            request.path,
            json=request.body,
            params=request.params,
            headers=request.headers,
            timeout=self.timeout(self.start),
            extensions={ATTEMPT_KEY: self.record},
        )
        self.method = self.sent.method
        self.url = self.sent.url
        self.headers = list(self.sent.headers.raw)
        self.content = self.sent.content
        self.extensions = dict(self.sent.extensions)

    def timeout(self, now: float) -> httpx.Timeout:
        deadline_s = self.request.deadline_s
        if deadline_s is None:
            return self.request.timeout
        return clamp_timeout(
            self.request.timeout, deadline_s + LOCAL_MARGIN_S - (now - self.start)
        )

    def first(self) -> httpx.Request:
        self.attempts = 1
        return self.sent

    def delay(self, exc: httpx.HTTPError) -> float | None:
        if (
            not self.request.retryable
            or self.expired()
            or not isinstance(exc, RETRYABLE)
            or (self.record.headers and not self.record.incomplete)
            or self.attempts >= self.max_attempts
        ):
            return None
        wait = backoff_delay(self.attempts, self.timing.rand)
        deadline_s = self.request.deadline_s
        if (
            deadline_s is not None
            and deadline_s - (self.timing.clock() - self.start) - wait <= 0
        ):
            return None
        log.warning(
            "%s attempt %d of %s failed with %s; retrying in %.3f s",
            self.request.operation,
            self.attempts,
            Decimal(self.max_attempts),
            type(exc).__name__,
            wait,
        )
        return wait

    def retry(self) -> httpx.Request | None:
        if self.expired():
            return None
        now = self.timing.clock()
        headers = httpx.Headers(self.headers)
        deadline_s = self.request.deadline_s
        if deadline_s is not None:
            try:
                controls = Controls.validate(
                    None, None, deadline_s - (now - self.start)
                )
            except ValueError:
                return None
            value = controls.headers()[DEADLINE_HEADER.encode("ascii")]
            headers[DEADLINE_HEADER] = value.decode("ascii")
        self.record = Attempt()
        self.attempts += 1
        return httpx.Request(
            self.method,
            self.url,
            headers=headers,
            content=self.content,
            extensions={
                **self.extensions,
                "timeout": self.timeout(now).as_dict(),
                ATTEMPT_KEY: self.record,
            },
        )
