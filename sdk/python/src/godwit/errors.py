from __future__ import annotations

import json
import math
from datetime import UTC, datetime
from email.utils import parsedate_to_datetime
from urllib.parse import quote

import httpx

_REASON_OUTCOMES = {
    "no_sources": "exhausted",
    "retry_exhausted": "exhausted",
    "stalled": "stalled",
    "deadline_exceeded": "deadline_exceeded",
    "result_invalid": "result_invalid",
    "internal_error": "internal_error",
}

ADMIN_REASON_CODES = (
    "account_changed",
    "account_exists",
    "account_not_found",
    "account_refused",
    "account_write_failed",
    "adapter_unavailable",
    "admin_uninitialized",
    "bad_request",
    "banned",
    "call_not_found",
    "config_read_only",
    "cross_origin",
    "discovery_in_progress",
    "discovery_unavailable",
    "discovery_unsupported",
    "event_not_found",
    "forbidden",
    "generation_changed",
    "insecure_transport",
    "internal_error",
    "invalid_account",
    "last_admin_protected",
    "ledger_failed",
    "ledger_not_ready",
    "ledger_unavailable",
    "login_in_progress",
    "login_session_not_found",
    "login_sessions_full",
    "login_upstream_failed",
    "method_not_allowed",
    "name_conflict",
    "not_found",
    "password_change_required",
    "pricing_unavailable",
    "reload_timeout",
    "reload_unavailable",
    "remote_disabled",
    "restore_in_progress",
    "restore_unavailable",
    "restore_unsupported",
    "template_account",
    "unauthorized",
    "unknown_preset",
)

_MODEL_NOT_FOUND = "model_not_found"
_KERNEL_REFUSALS = {"project_required": 400, "model_not_allowed": 403}
_PROJECT_FULL = "project_full"


class GodwitError(Exception):
    def __init__(
        self,
        message: str,
        *,
        status_code: int | None = None,
        outcome: str | None = None,
        code: str | None = None,
        call_id: str | None = None,
        body_text: str = "",
        attempts: int | None = None,
    ) -> None:
        super().__init__(message)
        self.status_code = status_code
        self.outcome = outcome
        self.code = code
        self.call_id = call_id
        self.body_text = body_text
        self.attempts = attempts


class GatewayUnavailableError(GodwitError):
    reason: str | None = None
    retry_after_s: float | None = None


class CallDeadlineExceeded(GodwitError):
    pass


class ResultInvalidError(GodwitError):
    pass


class GatewayInternalError(GodwitError):
    pass


class AuthenticationError(GodwitError):
    pass


class PermissionDeniedError(GodwitError):
    pass


class RequestRejectedError(GodwitError):
    pass


class ModelNotFoundError(RequestRejectedError):
    pass


class ProjectFullError(RequestRejectedError):
    retry_after_s: float | None = None


class GodwitTransportError(GodwitError):
    pass


class ResponseFormatError(GodwitError):
    pass


class AdminError(GodwitError):
    pass


class Diagnostics:
    def __init__(self, *secrets: str | None) -> None:
        variants: set[str] = set()
        for secret in secrets:
            if secret:
                variants.update(
                    (secret, json.dumps(secret)[1:-1], quote(secret, safe=""))
                )
        self._secrets = tuple(sorted(variants, key=len, reverse=True))

    def redact(self, text: str | None) -> str | None:
        if text is None:
            return None
        for secret in self._secrets:
            text = text.replace(secret, "[REDACTED]")
        return text

    def redact_body(self, text: str) -> str:
        changed = False

        def clean(value: object) -> object:
            nonlocal changed
            if isinstance(value, str):
                safe = self.redact(value)
                changed = changed or safe != value
                return safe
            if isinstance(value, list):
                return [clean(item) for item in value]
            if isinstance(value, dict):
                return {str(clean(key)): clean(item) for key, item in value.items()}
            return value

        def pairs(items: list[tuple[str, object]]) -> dict[str, object]:
            return {str(clean(key)): clean(value) for key, value in items}

        try:
            safe = clean(json.loads(text, object_pairs_hook=pairs))
            if changed:
                text = json.dumps(safe, ensure_ascii=False)
        except (ValueError, RecursionError):
            pass
        return self.redact(text) or ""

    def error(
        self,
        cls: type[GodwitError],
        response: httpx.Response | None = None,
        *,
        code: str | None = None,
    ) -> GodwitError:
        status = response.status_code if response is not None else None
        outcome = call_id = None
        body = ""
        if response is not None:
            outcome = self.redact(response.headers.get("X-Godwit-Outcome"))
            call_id = self.redact(response.headers.get("X-Godwit-Call-Id"))
            body = self.redact_body(response.text)
            if len(body) > 2048:
                body = body[:1022] + "\n…\n" + body[-1023:]
        return cls(
            cls.__name__ + (f" (HTTP {status})" if status is not None else ""),
            status_code=status,
            outcome=outcome,
            code=self.redact(code),
            call_id=call_id,
            body_text=body,
        )


def error_code(response: httpx.Response, *, admin: bool = False) -> str | None:
    try:
        body = response.json()
    except (ValueError, RecursionError):
        return None
    if not isinstance(body, dict):
        return None
    for field in ("error",) if admin else ("error", "detail"):
        detail = body.get(field)
        if isinstance(detail, dict) and isinstance(detail.get("code"), str):
            if not admin or isinstance(detail.get("message"), str):
                code = str(detail["code"])
                return code if admin or code in _REASON_OUTCOMES else None
    return None


def body_code(response: httpx.Response) -> str | None:
    try:
        body = response.json()
    except (ValueError, RecursionError):
        return None
    if not isinstance(body, dict):
        return None
    for field in ("error", "detail"):
        detail = body.get(field)
        if isinstance(detail, dict) and isinstance(detail.get("code"), str):
            return str(detail["code"])
    return None


def retry_after(response: httpx.Response) -> float | None:
    value = response.headers.get("Retry-After")
    if value is None:
        return None
    try:
        seconds = float(value)
        return seconds if math.isfinite(seconds) and seconds >= 0 else None
    except ValueError:
        try:
            when = parsedate_to_datetime(value)
            if when.tzinfo is None:
                return None
            return float(max(0.0, (when - datetime.now(UTC)).total_seconds()))
        except (ValueError, TypeError, OverflowError):
            return None


def model_error(response: httpx.Response, diagnostics: Diagnostics) -> GodwitError:
    outcome = response.headers.get("X-Godwit-Outcome")
    code = error_code(response)
    unserved = (
        outcome in (None, "refused")
        and response.status_code == 404
        and body_code(response) == _MODEL_NOT_FOUND
    )
    refusal = body_code(response)
    full = (
        outcome in (None, "refused")
        and response.status_code == 429
        and body_code(response) == _PROJECT_FULL
    )
    if (
        outcome in (None, "refused")
        and refusal is not None
        and _KERNEL_REFUSALS.get(refusal) == response.status_code
    ):
        code = refusal
    kind = outcome
    if outcome is None:
        kind = _REASON_OUTCOMES.get(code or "")
    cls: type[GodwitError]
    if unserved:
        cls = ModelNotFoundError
        code = _MODEL_NOT_FOUND
    elif full:
        cls = ProjectFullError
        code = _PROJECT_FULL
    elif kind in ("exhausted", "stalled"):
        cls = GatewayUnavailableError
    elif kind == "deadline_exceeded":
        cls = CallDeadlineExceeded
    elif kind == "result_invalid":
        cls = ResultInvalidError
    elif kind == "internal_error":
        cls = GatewayInternalError
    elif kind in ("refused", "request_rejected"):
        cls = rejected_class(response.status_code)
    elif outcome is not None:
        cls = GodwitError
    elif response.status_code == 503:
        cls = GatewayUnavailableError
    elif response.status_code >= 500:
        cls = GatewayInternalError
    else:
        cls = rejected_class(response.status_code)
    error = diagnostics.error(cls, response, code=code)
    if isinstance(error, GatewayUnavailableError):
        error.reason = diagnostics.redact(code if code is not None else outcome)
    if isinstance(error, GatewayUnavailableError | ProjectFullError):
        error.retry_after_s = retry_after(response)
    return error


def rejected_class(status: int) -> type[GodwitError]:
    if status == 401:
        return AuthenticationError
    if status == 403:
        return PermissionDeniedError
    return RequestRejectedError
