from __future__ import annotations

import inspect
import json
import logging
import os
import subprocess
import traceback
from collections.abc import Callable, Iterator
from pathlib import Path
from typing import Any

import httpx
import pytest
from conftest import Clock, Factory
from parity import shared
from test_contract import plain

import godwit

ROOT = Path(__file__).resolve().parents[3]
SCENARIOS = ROOT / "api" / "sdk" / "scenarios"
ALL = [json.loads(path.read_text()) for path in sorted(SCENARIOS.glob("*.json"))]
IDENTITY = (
    "call_id",
    "policy",
    "gateway_model",
    "upstream_model",
    "account",
    "upstream_request_id",
)
TOKENS = ("input_tokens", "output_tokens")
LOGIN = ("status", "terminal", "plan_type", "error")
RESULTS = {
    "chat": (
        "text",
        "finish_reason",
        *TOKENS,
        "cache_read_tokens",
        "model",
        *IDENTITY,
    ),
    "systemone": (*TOKENS, *IDENTITY),
    "restore": ("restored",),
    "reload": ("ok",),
    "revoke_my_token": ("revoked",),
    "codex_login_status": LOGIN,
    "codex_login_cancel": LOGIN,
    "codex_login_wait": LOGIN,
}
ERROR = (
    "status_code",
    "outcome",
    "code",
    "call_id",
    "body_text",
    "reason",
    "retry_after_s",
)


class Paced(httpx.BaseTransport, httpx.AsyncBaseTransport):
    def __init__(self, clock: Clock, durations: list[float]) -> None:
        self.clock = clock
        self.durations = list(durations)
        self.plain = httpx.HTTPTransport(trust_env=False)
        self.asynchronous = httpx.AsyncHTTPTransport(trust_env=False)

    def advance(self) -> None:
        if self.durations:
            self.clock.now += self.durations.pop(0)

    def handle_request(self, request: httpx.Request) -> httpx.Response:
        try:
            return self.plain.handle_request(request)
        finally:
            self.advance()

    async def handle_async_request(self, request: httpx.Request) -> httpx.Response:
        try:
            return await self.asynchronous.handle_async_request(request)
        finally:
            self.advance()

    def close(self) -> None:
        self.plain.close()

    async def aclose(self) -> None:
        await self.asynchronous.aclose()


type Post = Callable[[str, Any], Any]


@pytest.fixture(scope="session")
def stub(tmp_path_factory: pytest.TempPathFactory) -> Iterator[Post]:
    binary = tmp_path_factory.mktemp("sdkstub") / "sdkstub"
    go = os.environ.get("GO", "go")
    subprocess.run(
        [go, "build", "-o", str(binary), "./tools/sdkstub"], cwd=ROOT, check=True
    )
    with (
        subprocess.Popen(
            [str(binary), "-scenarios", str(SCENARIOS)],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
        ) as process,
        httpx.Client(trust_env=False, timeout=60) as control,
    ):
        assert process.stdin is not None and process.stdout is not None
        address = json.loads(process.stdout.readline())["control_url"]

        def post(path: str, value: Any) -> Any:
            answer = control.post(address + path, json=value)
            assert answer.status_code == 200, answer.text
            return answer.json()

        yield post
        process.stdin.close()
        assert process.wait(30) == 0


def invoke(client: Any, operation: str, args: dict[str, Any]) -> Any:
    args = dict(args)
    admin = client.admin
    match operation:
        case "chat":
            params = args.pop("params", {})
            return client.chat(**args, **params)
        case "systemone":
            return client.systemone(**args)
        case "account" | "call_detail" | "event_detail":
            name = {"call_detail": "call", "event_detail": "event"}.get(operation)
            return getattr(admin, name or operation)(args["id"])
        case "calls" | "calls_stats" | "events":
            return getattr(admin, operation)(**args.get("query", {}))
        case "revoke_my_token":
            return admin.revoke_my_token(args["id"])
        case "codex_login_wait":
            return admin.codex_login_wait(args["session"], interval=args["interval_s"])
        case _:
            return getattr(admin, operation)(**args)


def result_fields(operation: str, result: Any) -> dict[str, Any]:
    seen = {name: getattr(result, name) for name in RESULTS.get(operation, ())}
    if operation == "reload":
        seen["skipped"] = [source.source for source in result.skipped]
    return {**seen, "body": plain(getattr(result, "body", result))}


def error_fields(error: godwit.GodwitError) -> dict[str, Any]:
    kinds = [
        cls.__name__
        for cls in type(error).__mro__
        if issubclass(cls, godwit.GodwitError)
    ]
    return {"kinds": kinds, **{name: getattr(error, name, None) for name in ERROR}}


def surfaces(error: Exception) -> str:
    return "".join(traceback.format_exception(error)) + repr(vars(error))


async def observe(
    make_client: Factory, clock: Clock, scenario: dict[str, Any], base_url: str
) -> dict[str, Any]:
    seen: dict[str, Any] = {}
    operation = scenario["call"]["operation"]
    try:
        client = make_client(
            base_url=base_url,
            transport=Paced(clock, scenario.get("attempt_s", [])),
            **scenario["client"],
        ).client
        client._timing = clock.timing()
        result = invoke(client, operation, scenario["call"]["args"])
        if inspect.isawaitable(result):
            result = await result
        seen["result"] = result_fields(operation, result)
        seen["attempts"] = getattr(result, "attempts", None)
    except godwit.GodwitError as error:
        seen["error"] = error_fields(error)
        seen["attempts"] = error.attempts
        seen["text"] = surfaces(error)
    except ValueError as error:
        seen["invalid_argument"] = True
        seen["text"] = surfaces(error)
    return seen


@pytest.mark.parametrize("scenario", [shared("scenario", item) for item in ALL])
async def test_shared_scenario(
    make_client: Factory,
    clock: Clock,
    stub: Post,
    caplog: pytest.LogCaptureFixture,
    scenario: dict[str, Any],
) -> None:
    caplog.set_level(logging.DEBUG, "godwit")
    clock.draws = scenario.get("random", clock.draws)
    clock.lag = scenario.get("sleep_lag_s", 0.0)
    run = stub(f"/scenarios/{scenario['id']}/runs", {})
    seen = await observe(make_client, clock, scenario, run["base_url"])
    logged = [r.getMessage() for r in caplog.records if r.name == "godwit"]
    seen["text"] = "\n".join([seen.get("text", ""), *logged])
    seen["sleeps_s"] = clock.sleeps
    verdict = stub(f"/runs/{run['run']}/verify", seen)
    assert verdict["ok"], "\n".join(verdict["failures"])


def test_the_stub_verdict_can_fail(stub: Post) -> None:
    run = stub("/scenarios/chat-success/runs", {})
    verdict = stub(f"/runs/{run['run']}/verify", {"invalid_argument": True})
    assert not verdict["ok"] and verdict["failures"]
