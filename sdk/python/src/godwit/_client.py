from __future__ import annotations

import asyncio
import math
import re
import time
from collections.abc import Mapping, Sequence
from dataclasses import dataclass, replace
from typing import Any, cast
from urllib.parse import quote

import httpx

from ._controls import Controls
from ._models import (
    AccountWriteResult,
    Capabilities,
    ChatResponse,
    ClearCooldownResult,
    CodexLoginStarted,
    CodexLoginStatus,
    JSONObject,
    MyTokensAnswer,
    Preset,
    RefreshModelsResult,
    ReloadResult,
    RestoreResult,
    RevokeMyTokenResult,
    SystemOneResponse,
    parse_admin,
    parse_model,
)
from ._retry import (
    LOCAL_MARGIN_S,
    Call,
    Timing,
    aobserve,
    observe,
)
from .errors import (
    AdminError,
    Diagnostics,
    GodwitError,
    GodwitTransportError,
    error_code,
    model_error,
)


@dataclass(frozen=True)
class Request:
    method: str
    path: str
    body: dict[str, Any] | None
    headers: dict[bytes, bytes]
    timeout: httpx.Timeout
    operation: str
    admin: bool = False
    params: tuple[tuple[str, str], ...] = ()
    deadline_s: float | None = None
    retryable: bool = False


class _Base:
    def __init__(
        self,
        base_url: str,
        api_key: str | None,
        admin_token: str | None,
        project: str | None,
        policy: str | None,
        deadline_s: float | None,
        max_attempts: int,
    ) -> None:
        try:
            url = httpx.URL(base_url)
        except (httpx.InvalidURL, TypeError):
            raise ValueError("base_url must be an absolute HTTP(S) URL") from None
        if (
            url.scheme not in ("http", "https")
            or not url.host
            or url.userinfo
            or url.query
            or url.fragment
        ):
            raise ValueError(
                "base_url must be HTTP(S) without credentials/query/fragment"
            )
        for name, key in (("api_key", api_key), ("admin_token", admin_token)):
            if key is not None and (
                not isinstance(key, str)
                or not key
                or any(ord(c) < 33 or ord(c) > 126 for c in key)
            ):
                raise ValueError(f"{name} must be nonempty printable ASCII")
        if (
            isinstance(max_attempts, bool)
            or not isinstance(max_attempts, int)
            or max_attempts < 1
        ):
            raise ValueError("max_attempts must be a positive integer")
        self._max_attempts = max_attempts
        self._timing = Timing()
        self._base_url = url
        self._api_key = api_key
        self._admin_token = admin_token
        self._defaults = Controls.validate(project, policy, deadline_s)
        self._diagnostics = Diagnostics(api_key, admin_token)

    def _model_request(
        self,
        operation: str,
        body: dict[str, Any],
        project: str | None,
        policy: str | None,
        deadline_s: float | None,
    ) -> Request:
        if not self._api_key:
            raise ValueError("api_key is required for model calls")
        controls = self._defaults.override(project, policy, deadline_s)
        headers = controls.headers()
        headers[b"Authorization"] = f"Bearer {self._api_key}".encode("ascii")
        read = (
            None
            if controls.deadline_s is None
            else controls.deadline_s + LOCAL_MARGIN_S
        )
        return Request(
            "POST",
            "/v1/chat/completions" if operation == "chat" else "/v1/systemone",
            body,
            headers,
            httpx.Timeout(10, read=read),
            operation,
            deadline_s=controls.deadline_s,
            retryable=True,
        )

    def _admin_request(
        self,
        operation: str,
        account: str | None = None,
        fields: dict[str, Any] | None = None,
        *,
        path: Mapping[str, str] | None = None,
        query: Mapping[str, Any] | None = None,
    ) -> Request:
        if not self._admin_token:
            raise ValueError("admin_token is required for management operations")
        method, pattern = ADMIN_ROUTES[operation]
        body = (
            (fields or None)
            if account is None
            else {"account": account, **(fields or {})}
        )
        if method == "GET":
            body = None
        return Request(
            method,
            admin_path(pattern, path or {}),
            body,
            {b"Authorization": f"Bearer {self._admin_token}".encode("ascii")},
            httpx.Timeout(10, read=150),
            operation,
            admin=True,
            params=admin_query(query or {}),
            retryable=method == "GET",
        )

    def _transport_error(self, attempts: int) -> GodwitError:
        error = self._diagnostics.error(GodwitTransportError)
        error.attempts = attempts
        return error

    def _complete(
        self, response: httpx.Response, request: Request, attempts: int
    ) -> (
        ChatResponse
        | SystemOneResponse
        | JSONObject
        | ClearCooldownResult
        | RestoreResult
        | RefreshModelsResult
        | ReloadResult
        | AccountWriteResult
        | CodexLoginStarted
        | CodexLoginStatus
        | RevokeMyTokenResult
        | list[Preset]
    ):
        try:
            result = self._handle(response, request)
        except GodwitError as error:
            error.attempts = attempts
            raise
        if isinstance(result, ChatResponse | SystemOneResponse):
            return replace(result, attempts=attempts)
        return result

    def _handle(
        self, response: httpx.Response, request: Request
    ) -> (
        ChatResponse
        | SystemOneResponse
        | JSONObject
        | ClearCooldownResult
        | RestoreResult
        | RefreshModelsResult
        | ReloadResult
        | AccountWriteResult
        | CodexLoginStarted
        | CodexLoginStatus
        | RevokeMyTokenResult
        | list[Preset]
    ):
        diagnostics = self._diagnostics
        if request.admin and request.body is not None:
            proxy = request.body.get("proxy")
            secrets: list[str] = [proxy] if isinstance(proxy, str) else []
            for field in ("definition", "patch"):
                value = request.body.get(field)
                if isinstance(value, dict):
                    secrets.extend(
                        v
                        for k, v in value.items()
                        if k.lower() in ("credential", "proxy") and isinstance(v, str)
                    )
            diagnostics = Diagnostics(self._api_key, self._admin_token, *secrets)
        if not response.is_success:
            if request.admin:
                raise diagnostics.error(
                    AdminError, response, code=error_code(response, admin=True)
                )
            raise model_error(response, self._diagnostics)
        if request.admin:
            return parse_admin(response, request.operation, diagnostics)
        return parse_model(response, request.operation, self._diagnostics)


ADMIN_ROUTES: dict[str, tuple[str, str]] = {
    "codex_login_start": ("POST", "/admin/v1/codex/login/start"),
    "codex_login_relogin": ("POST", "/admin/v1/codex/login/relogin"),
    "codex_login_status": ("POST", "/admin/v1/codex/login/status"),
    "codex_login_cancel": ("POST", "/admin/v1/codex/login/cancel"),
    "create_account": ("POST", "/admin/v1/accounts/create"),
    "update_account": ("POST", "/admin/v1/accounts/update"),
    "delete_account": ("POST", "/admin/v1/accounts/delete"),
    "presets": ("GET", "/admin/v1/presets"),
    "accounts": ("GET", "/admin/v1/accounts"),
    "account": ("GET", "/admin/v1/accounts/{id}"),
    "calls": ("GET", "/admin/v1/calls"),
    "calls_stats": ("GET", "/admin/v1/calls/stats"),
    "call_detail": ("GET", "/admin/v1/calls/{id}"),
    "events": ("GET", "/admin/v1/events"),
    "event_detail": ("GET", "/admin/v1/events/{id}"),
    "counters": ("GET", "/admin/v1/counters"),
    "status": ("GET", "/admin/v1/status"),
    "config": ("GET", "/admin/v1/config"),
    "plugins": ("GET", "/admin/v1/plugins"),
    "capabilities": ("GET", "/admin/v1/capabilities"),
    "my_tokens": ("GET", "/admin/v1/my/tokens"),
    "revoke_my_token": ("POST", "/admin/v1/my/tokens/revoke"),
    "clear_cooldown": ("POST", "/admin/v1/accounts/clear-cooldown"),
    "restore": ("POST", "/admin/v1/accounts/restore"),
    "refresh_models": ("POST", "/admin/v1/accounts/refresh-models"),
    "reload": ("POST", "/admin/v1/reload"),
}


def path_segment(value: str) -> str:
    encoded = quote(value, safe="$&+=:@")
    return encoded.replace(".", "%2E") if encoded in (".", "..") else encoded


def admin_path(pattern: str, values: Mapping[str, str]) -> str:
    names = re.findall(r"\{([^{}]+)\}", pattern)
    if set(names) != set(values):
        raise ValueError("path parameters do not match the route")
    result = pattern
    for name in names:
        value = values[name]
        if not value:
            raise ValueError(f"{name} is required")
        result = result.replace("{" + name + "}", path_segment(value))
    return result


def admin_query(values: Mapping[str, Any]) -> tuple[tuple[str, str], ...]:
    pairs: list[tuple[str, str]] = []
    for name, value in values.items():
        if value is None:
            continue
        if isinstance(value, bool):
            pairs.append((name, "true" if value else "false"))
        else:
            pairs.append((name, str(value)))
    return tuple(sorted(pairs))


CALL_FILTERS = frozenset(
    {
        "period",
        "start_time",
        "end_time",
        "call_id",
        "project",
        "declared_project",
        "key_id",
        "session",
        "call_kind",
        "protocol",
        "ingress",
        "policy",
        "policy_source",
        "deadline_source",
        "model",
        "candidate_model",
        "account",
        "adapter",
        "outcome",
        "reason",
        "code",
        "stop",
        "category",
        "mark",
        "admission",
        "skip_reason",
        "segment",
        "phase",
        "status",
        "upstream_status",
        "stream",
        "cache_hit",
        "direct_key",
        "queued",
        "waited",
        "failed",
        "switched",
        "code_missing",
        "event",
        "event_impact",
        "measure",
        "sort_by",
        "order",
        "offset",
        "limit",
    }
)


CALL_STATS_FILTERS = CALL_FILTERS - {
    "phase",
    "measure",
    "sort_by",
    "order",
    "offset",
    "limit",
} | {"dimension", "while_full"}


def call_stats_query(filters: Mapping[str, Any]) -> dict[str, Any]:
    unknown = set(filters) - CALL_STATS_FILTERS
    if unknown:
        raise ValueError(
            f"unknown call statistics filter: {', '.join(sorted(unknown))}"
        )
    return dict(filters)


EVENT_FILTERS = frozenset(
    {
        "account",
        "model",
        "project",
        "ongoing",
        "kind",
        "period",
        "start_time",
        "end_time",
        "sort_by",
        "order",
        "offset",
        "limit",
    }
)


def event_query(filters: Mapping[str, Any]) -> dict[str, Any]:
    unknown = set(filters) - EVENT_FILTERS
    if unknown:
        raise ValueError(f"unknown event filter: {', '.join(sorted(unknown))}")
    return dict(filters)


def call_query(filters: Mapping[str, Any]) -> dict[str, Any]:
    unknown = set(filters) - CALL_FILTERS
    if unknown:
        raise ValueError(f"unknown call filter: {', '.join(sorted(unknown))}")
    return dict(filters)


def cancelling() -> int:
    task = asyncio.current_task()
    return 0 if task is None else task.cancelling()


def chat_body(
    model: str, messages: Sequence[Mapping[str, Any]], params: dict[str, Any]
) -> dict[str, Any]:
    if "stream" in params:
        raise ValueError("stream is not supported")
    return {"model": model, "messages": list(messages), **params}


class Client(_Base):
    def __init__(
        self,
        base_url: str,
        *,
        api_key: str | None = None,
        admin_token: str | None = None,
        project: str | None = None,
        policy: str | None = None,
        deadline_s: float | None = None,
        max_attempts: int = 3,
        transport: httpx.BaseTransport | None = None,
    ) -> None:
        super().__init__(
            base_url, api_key, admin_token, project, policy, deadline_s, max_attempts
        )
        self._http = httpx.Client(
            base_url=self._base_url,
            transport=transport,
            trust_env=False,
            follow_redirects=False,
            event_hooks={"response": [observe]},
        )
        self.admin = Admin(self)

    def chat(
        self,
        model: str,
        messages: Sequence[Mapping[str, Any]],
        *,
        project: str | None = None,
        policy: str | None = None,
        deadline_s: float | None = None,
        **params: Any,
    ) -> ChatResponse:
        request = self._model_request(
            "chat", chat_body(model, messages, params), project, policy, deadline_s
        )
        return cast(ChatResponse, self._send(request))

    def systemone(
        self,
        model: str,
        state: Any,
        questions: Any,
        *,
        project: str | None = None,
        policy: str | None = None,
        deadline_s: float | None = None,
    ) -> SystemOneResponse:
        request = self._model_request(
            "systemone",
            {"model": model, "state": state, "questions": questions},
            project,
            policy,
            deadline_s,
        )
        return cast(SystemOneResponse, self._send(request))

    def _send(
        self, request: Request
    ) -> (
        ChatResponse
        | SystemOneResponse
        | JSONObject
        | ClearCooldownResult
        | RestoreResult
        | RefreshModelsResult
        | ReloadResult
        | AccountWriteResult
        | CodexLoginStarted
        | CodexLoginStatus
        | RevokeMyTokenResult
        | list[Preset]
    ):
        call = Call(self._http, self._timing, request, self._max_attempts)
        outgoing: httpx.Request | None = call.first()
        while outgoing is not None:
            try:
                response = self._http.send(outgoing)
            except httpx.HTTPError as exc:
                wait = call.delay(exc)
            else:
                return self._complete(response, request, call.attempts)
            if wait is None:
                break
            self._timing.sleep(wait)
            outgoing = call.retry()
        raise self._transport_error(call.attempts) from None

    def close(self) -> None:
        self._http.close()

    def __enter__(self) -> Client:
        self._http.__enter__()
        return self

    def __exit__(self, *exc_info: Any) -> None:
        self._http.__exit__(*exc_info)


class Admin:
    def __init__(self, client: Client) -> None:
        self._client = client

    def codex_login_start(
        self,
        account: str,
        models: Sequence[str | Mapping[str, str]] | None = None,
        *,
        auto_models: bool | None = None,
        exclude_models: Sequence[str] | None = None,
        proxy: str | None = None,
        settings: Mapping[str, Any] | None = None,
    ) -> CodexLoginStarted:
        fields: dict[str, Any] = {}
        if models is not None:
            fields["models"] = list(models)
        if auto_models is not None:
            fields["auto_models"] = auto_models
        if exclude_models is not None:
            fields["exclude_models"] = list(exclude_models)
        if proxy is not None:
            fields["proxy"] = proxy
        if settings is not None:
            fields["settings"] = dict(settings)
        request = self._client._admin_request("codex_login_start", account, fields)
        return cast(CodexLoginStarted, self._client._send(request))

    def codex_login_relogin(self, account: str) -> CodexLoginStarted:
        request = self._client._admin_request("codex_login_relogin", account)
        return cast(CodexLoginStarted, self._client._send(request))

    def codex_login_status(self, session: str) -> CodexLoginStatus:
        request = self._client._admin_request(
            "codex_login_status", fields={"session": session}
        )
        return cast(CodexLoginStatus, self._client._send(request))

    def codex_login_cancel(self, session: str) -> CodexLoginStatus:
        request = self._client._admin_request(
            "codex_login_cancel", fields={"session": session}
        )
        return cast(CodexLoginStatus, self._client._send(request))

    def codex_login_wait(
        self, session: str, *, interval: float = 5
    ) -> CodexLoginStatus:
        if not math.isfinite(interval) or interval <= 0:
            raise ValueError("interval must be positive finite seconds")
        while True:
            result = self.codex_login_status(session)
            if result.terminal:
                return result
            time.sleep(interval)

    def accounts(self) -> JSONObject:
        request = self._client._admin_request("accounts")
        return cast(JSONObject, self._client._send(request))

    def account(self, account: str) -> JSONObject:
        if not account:
            raise ValueError("account is required")
        request = self._client._admin_request("account", path={"id": account})
        return cast(JSONObject, self._client._send(request))

    def calls(self, **filters: str | int | bool | None) -> JSONObject:
        request = self._client._admin_request("calls", query=call_query(filters))
        return cast(JSONObject, self._client._send(request))

    def calls_stats(self, **filters: str | int | bool | None) -> JSONObject:
        request = self._client._admin_request(
            "calls_stats", query=call_stats_query(filters)
        )
        return cast(JSONObject, self._client._send(request))

    def call(self, call: str) -> JSONObject:
        if not call:
            raise ValueError("call is required")
        request = self._client._admin_request("call_detail", path={"id": call})
        return cast(JSONObject, self._client._send(request))

    def events(self, **filters: str | int | bool | None) -> JSONObject:
        request = self._client._admin_request("events", query=event_query(filters))
        return cast(JSONObject, self._client._send(request))

    def event(self, event: str) -> JSONObject:
        if not event:
            raise ValueError("event is required")
        request = self._client._admin_request("event_detail", path={"id": event})
        return cast(JSONObject, self._client._send(request))

    def counters(self) -> JSONObject:
        request = self._client._admin_request("counters")
        return cast(JSONObject, self._client._send(request))

    def status(self) -> JSONObject:
        request = self._client._admin_request("status")
        return cast(JSONObject, self._client._send(request))

    def config(self) -> JSONObject:
        request = self._client._admin_request("config")
        return cast(JSONObject, self._client._send(request))

    def plugins(self) -> JSONObject:
        request = self._client._admin_request("plugins")
        return cast(JSONObject, self._client._send(request))

    def capabilities(self) -> Capabilities:
        request = self._client._admin_request("capabilities")
        return cast(Capabilities, self._client._send(request))

    def my_tokens(self) -> MyTokensAnswer:
        request = self._client._admin_request("my_tokens")
        return cast(MyTokensAnswer, self._client._send(request))

    def revoke_my_token(self, token_id: str) -> RevokeMyTokenResult:
        if not token_id:
            raise ValueError("token_id is required")
        request = self._client._admin_request(
            "revoke_my_token", fields={"id": token_id}
        )
        return cast(RevokeMyTokenResult, self._client._send(request))

    def clear_cooldown(self, account: str) -> ClearCooldownResult:
        request = self._client._admin_request("clear_cooldown", account)
        return cast(ClearCooldownResult, self._client._send(request))

    def restore(self, account: str) -> RestoreResult:
        request = self._client._admin_request("restore", account)
        return cast(RestoreResult, self._client._send(request))

    def refresh_models(self, account: str) -> RefreshModelsResult:
        request = self._client._admin_request("refresh_models", account)
        return cast(RefreshModelsResult, self._client._send(request))

    def create_account(
        self, account: str, definition: Mapping[str, Any], *, preset: str | None = None
    ) -> AccountWriteResult:
        fields: dict[str, Any] = {"definition": dict(definition)}
        if preset is not None:
            fields["preset"] = preset
        request = self._client._admin_request("create_account", account, fields)
        return cast(AccountWriteResult, self._client._send(request))

    def update_account(
        self, account: str, patch: Mapping[str, Any]
    ) -> AccountWriteResult:
        request = self._client._admin_request(
            "update_account", account, {"patch": dict(patch)}
        )
        return cast(AccountWriteResult, self._client._send(request))

    def delete_account(self, account: str) -> AccountWriteResult:
        request = self._client._admin_request("delete_account", account)
        return cast(AccountWriteResult, self._client._send(request))

    def presets(self) -> list[Preset]:
        request = self._client._admin_request("presets")
        return cast(list[Preset], self._client._send(request))

    def reload(self) -> ReloadResult:
        request = self._client._admin_request("reload")
        return cast(ReloadResult, self._client._send(request))


class AsyncClient(_Base):
    def __init__(
        self,
        base_url: str,
        *,
        api_key: str | None = None,
        admin_token: str | None = None,
        project: str | None = None,
        policy: str | None = None,
        deadline_s: float | None = None,
        max_attempts: int = 3,
        transport: httpx.AsyncBaseTransport | None = None,
    ) -> None:
        super().__init__(
            base_url, api_key, admin_token, project, policy, deadline_s, max_attempts
        )
        self._http = httpx.AsyncClient(
            base_url=self._base_url,
            transport=transport,
            trust_env=False,
            follow_redirects=False,
            event_hooks={"response": [aobserve]},
        )
        self.admin = AsyncAdmin(self)

    async def chat(
        self,
        model: str,
        messages: Sequence[Mapping[str, Any]],
        *,
        project: str | None = None,
        policy: str | None = None,
        deadline_s: float | None = None,
        **params: Any,
    ) -> ChatResponse:
        request = self._model_request(
            "chat", chat_body(model, messages, params), project, policy, deadline_s
        )
        return cast(ChatResponse, await self._send(request))

    async def systemone(
        self,
        model: str,
        state: Any,
        questions: Any,
        *,
        project: str | None = None,
        policy: str | None = None,
        deadline_s: float | None = None,
    ) -> SystemOneResponse:
        request = self._model_request(
            "systemone",
            {"model": model, "state": state, "questions": questions},
            project,
            policy,
            deadline_s,
        )
        return cast(SystemOneResponse, await self._send(request))

    async def _send(
        self, request: Request
    ) -> (
        ChatResponse
        | SystemOneResponse
        | JSONObject
        | ClearCooldownResult
        | RestoreResult
        | RefreshModelsResult
        | ReloadResult
        | AccountWriteResult
        | CodexLoginStarted
        | CodexLoginStatus
        | RevokeMyTokenResult
        | list[Preset]
    ):
        base = cancelling()
        if base:
            await asyncio.sleep(0)
        call = Call(self._http, self._timing, request, self._max_attempts)
        if request.deadline_s is None:
            return await self._attempt(call, request, base)
        limit = self._timing.timer(request.deadline_s + LOCAL_MARGIN_S)
        call.expired = limit.expired
        inner: TimeoutError | None = None
        try:
            async with limit:
                try:
                    return await self._attempt(call, request, base)
                except TimeoutError as exc:
                    inner = exc
                    raise
        except TimeoutError as exc:
            if exc is inner or not limit.expired():
                raise
        raise self._transport_error(call.attempts) from None

    async def _attempt(
        self, call: Call, request: Request, base: int
    ) -> (
        ChatResponse
        | SystemOneResponse
        | JSONObject
        | ClearCooldownResult
        | RestoreResult
        | RefreshModelsResult
        | ReloadResult
        | AccountWriteResult
        | CodexLoginStarted
        | CodexLoginStatus
        | RevokeMyTokenResult
        | list[Preset]
    ):
        outgoing: httpx.Request | None = call.first()
        while outgoing is not None:
            try:
                response = await self._http.send(outgoing)
            except httpx.HTTPError as exc:
                stop = cancelling() - base - call.expired() > 0
                wait = None if stop else call.delay(exc)
            else:
                return self._complete(response, request, call.attempts)
            if stop:
                raise asyncio.CancelledError
            if wait is None:
                break
            await self._timing.asleep(wait)
            if cancelling() - base - call.expired() > 0:
                raise asyncio.CancelledError
            outgoing = call.retry()
        raise self._transport_error(call.attempts) from None

    async def aclose(self) -> None:
        await self._http.aclose()

    async def __aenter__(self) -> AsyncClient:
        await self._http.__aenter__()
        return self

    async def __aexit__(self, *exc_info: Any) -> None:
        await self._http.__aexit__(*exc_info)


class AsyncAdmin:
    def __init__(self, client: AsyncClient) -> None:
        self._client = client

    async def codex_login_start(
        self,
        account: str,
        models: Sequence[str | Mapping[str, str]] | None = None,
        *,
        auto_models: bool | None = None,
        exclude_models: Sequence[str] | None = None,
        proxy: str | None = None,
        settings: Mapping[str, Any] | None = None,
    ) -> CodexLoginStarted:
        fields: dict[str, Any] = {}
        if models is not None:
            fields["models"] = list(models)
        if auto_models is not None:
            fields["auto_models"] = auto_models
        if exclude_models is not None:
            fields["exclude_models"] = list(exclude_models)
        if proxy is not None:
            fields["proxy"] = proxy
        if settings is not None:
            fields["settings"] = dict(settings)
        request = self._client._admin_request("codex_login_start", account, fields)
        return cast(CodexLoginStarted, await self._client._send(request))

    async def codex_login_relogin(self, account: str) -> CodexLoginStarted:
        request = self._client._admin_request("codex_login_relogin", account)
        return cast(CodexLoginStarted, await self._client._send(request))

    async def codex_login_status(self, session: str) -> CodexLoginStatus:
        request = self._client._admin_request(
            "codex_login_status", fields={"session": session}
        )
        return cast(CodexLoginStatus, await self._client._send(request))

    async def codex_login_cancel(self, session: str) -> CodexLoginStatus:
        request = self._client._admin_request(
            "codex_login_cancel", fields={"session": session}
        )
        return cast(CodexLoginStatus, await self._client._send(request))

    async def codex_login_wait(
        self, session: str, *, interval: float = 5
    ) -> CodexLoginStatus:
        if not math.isfinite(interval) or interval <= 0:
            raise ValueError("interval must be positive finite seconds")
        while True:
            result = await self.codex_login_status(session)
            if result.terminal:
                return result
            await asyncio.sleep(interval)

    async def accounts(self) -> JSONObject:
        request = self._client._admin_request("accounts")
        return cast(JSONObject, await self._client._send(request))

    async def account(self, account: str) -> JSONObject:
        if not account:
            raise ValueError("account is required")
        request = self._client._admin_request("account", path={"id": account})
        return cast(JSONObject, await self._client._send(request))

    async def calls(self, **filters: str | int | bool | None) -> JSONObject:
        request = self._client._admin_request("calls", query=call_query(filters))
        return cast(JSONObject, await self._client._send(request))

    async def calls_stats(self, **filters: str | int | bool | None) -> JSONObject:
        request = self._client._admin_request(
            "calls_stats", query=call_stats_query(filters)
        )
        return cast(JSONObject, await self._client._send(request))

    async def call(self, call: str) -> JSONObject:
        if not call:
            raise ValueError("call is required")
        request = self._client._admin_request("call_detail", path={"id": call})
        return cast(JSONObject, await self._client._send(request))

    async def events(self, **filters: str | int | bool | None) -> JSONObject:
        request = self._client._admin_request("events", query=event_query(filters))
        return cast(JSONObject, await self._client._send(request))

    async def event(self, event: str) -> JSONObject:
        if not event:
            raise ValueError("event is required")
        request = self._client._admin_request("event_detail", path={"id": event})
        return cast(JSONObject, await self._client._send(request))

    async def counters(self) -> JSONObject:
        request = self._client._admin_request("counters")
        return cast(JSONObject, await self._client._send(request))

    async def status(self) -> JSONObject:
        request = self._client._admin_request("status")
        return cast(JSONObject, await self._client._send(request))

    async def config(self) -> JSONObject:
        request = self._client._admin_request("config")
        return cast(JSONObject, await self._client._send(request))

    async def plugins(self) -> JSONObject:
        request = self._client._admin_request("plugins")
        return cast(JSONObject, await self._client._send(request))

    async def capabilities(self) -> Capabilities:
        request = self._client._admin_request("capabilities")
        return cast(Capabilities, await self._client._send(request))

    async def my_tokens(self) -> MyTokensAnswer:
        request = self._client._admin_request("my_tokens")
        return cast(MyTokensAnswer, await self._client._send(request))

    async def revoke_my_token(self, token_id: str) -> RevokeMyTokenResult:
        if not token_id:
            raise ValueError("token_id is required")
        request = self._client._admin_request(
            "revoke_my_token", fields={"id": token_id}
        )
        return cast(RevokeMyTokenResult, await self._client._send(request))

    async def clear_cooldown(self, account: str) -> ClearCooldownResult:
        request = self._client._admin_request("clear_cooldown", account)
        return cast(ClearCooldownResult, await self._client._send(request))

    async def restore(self, account: str) -> RestoreResult:
        request = self._client._admin_request("restore", account)
        return cast(RestoreResult, await self._client._send(request))

    async def refresh_models(self, account: str) -> RefreshModelsResult:
        request = self._client._admin_request("refresh_models", account)
        return cast(RefreshModelsResult, await self._client._send(request))

    async def create_account(
        self, account: str, definition: Mapping[str, Any], *, preset: str | None = None
    ) -> AccountWriteResult:
        fields: dict[str, Any] = {"definition": dict(definition)}
        if preset is not None:
            fields["preset"] = preset
        request = self._client._admin_request("create_account", account, fields)
        return cast(AccountWriteResult, await self._client._send(request))

    async def update_account(
        self, account: str, patch: Mapping[str, Any]
    ) -> AccountWriteResult:
        request = self._client._admin_request(
            "update_account", account, {"patch": dict(patch)}
        )
        return cast(AccountWriteResult, await self._client._send(request))

    async def delete_account(self, account: str) -> AccountWriteResult:
        request = self._client._admin_request("delete_account", account)
        return cast(AccountWriteResult, await self._client._send(request))

    async def presets(self) -> list[Preset]:
        request = self._client._admin_request("presets")
        return cast(list[Preset], await self._client._send(request))

    async def reload(self) -> ReloadResult:
        request = self._client._admin_request("reload")
        return cast(ReloadResult, await self._client._send(request))
