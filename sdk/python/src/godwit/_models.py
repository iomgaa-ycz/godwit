from __future__ import annotations

import json
import math
import re
from collections.abc import Callable, Mapping
from dataclasses import dataclass
from datetime import datetime
from decimal import Decimal
from types import MappingProxyType
from typing import Any, Literal, TypedDict, cast

import httpx

from .errors import Diagnostics, ResponseFormatError

type JSONValue = (
    None | bool | int | float | str | tuple[JSONValue, ...] | Mapping[str, JSONValue]
)
type JSONObject = Mapping[str, JSONValue]


def freeze(value: Any) -> JSONValue:
    if isinstance(value, dict):
        return MappingProxyType({k: freeze(v) for k, v in value.items()})
    if isinstance(value, list):
        return tuple(freeze(v) for v in value)
    return cast(JSONValue, value)


@dataclass(frozen=True)
class Identity:
    call_id: str | None
    policy: str | None
    gateway_model: str | None
    upstream_model: str | None
    account: str | None
    upstream_request_id: str | None


@dataclass(frozen=True)
class ChatResponse(Identity):
    text: str | None
    finish_reason: str | None
    input_tokens: int | None
    output_tokens: int | None
    cache_read_tokens: int | None
    model: str
    body: JSONObject
    attempts: int | None = None


@dataclass(frozen=True)
class SystemOneResponse(Identity):
    input_tokens: int | None
    output_tokens: int | None
    body: JSONObject
    attempts: int | None = None


@dataclass(frozen=True)
class ClearCooldownResult:
    account: str
    cleared: JSONObject
    remaining: JSONObject
    body: JSONObject


@dataclass(frozen=True)
class RestoreResult:
    account: str
    result: str
    quota: JSONObject | None
    body: JSONObject

    @property
    def restored(self) -> bool:
        return self.result == "restored"


@dataclass(frozen=True)
class RefreshModelsResult:
    account: str
    result: str
    discovery: JSONObject
    body: JSONObject


@dataclass(frozen=True)
class ReloadSource:
    source: str
    result: str
    reason: str | None


@dataclass(frozen=True)
class ReloadResult:
    results: tuple[ReloadSource, ...]
    watch_errors: tuple[str, ...]
    body: JSONObject

    @property
    def ok(self) -> bool:
        return not self.watch_errors and all(
            source.result == "applied" for source in self.results
        )

    @property
    def skipped(self) -> tuple[ReloadSource, ...]:
        return tuple(source for source in self.results if source.result == "skipped")


@dataclass(frozen=True)
class AccountWriteResult:
    account: str
    result: str
    reload: ReloadResult
    body: JSONObject


@dataclass(frozen=True)
class RevokeMyTokenResult:
    id: str
    result: str
    body: JSONObject

    @property
    def revoked(self) -> bool:
        return self.result == "revoked"


@dataclass(frozen=True)
class LowBalance:
    amount: str
    currency: str


@dataclass(frozen=True)
class Preset:
    id: str
    adapter: str
    description: str
    settings: JSONObject
    auth: str
    metering: str
    suggested_models: tuple[str, ...]
    top_up_url: str | None
    low_balance: LowBalance | None
    group: str


@dataclass(frozen=True)
class CodexLoginStarted:
    session: str
    verification_url: str
    user_code: str
    expires_at: str
    body: JSONObject


@dataclass(frozen=True)
class CodexLoginStatus:
    session: str
    status: str
    account: str
    plan_type: str | None
    error: str | None
    body: JSONObject

    @property
    def terminal(self) -> bool:
        return self.status not in ("pending", "writing")


def identity(response: httpx.Response) -> dict[str, str | None]:
    headers = response.headers
    request_id = headers.get("Request-Id") or headers.get("X-Request-Id")
    if request_id is None:
        request_id = next(
            (
                value
                for name, value in headers.items()
                if name.endswith("-request-id") and not name.startswith("x-godwit-")
            ),
            None,
        )
    return {
        "call_id": headers.get("X-Godwit-Call-Id"),
        "policy": headers.get("X-Godwit-Policy"),
        "gateway_model": headers.get("X-Godwit-Model"),
        "upstream_model": headers.get("X-Godwit-Upstream-Model"),
        "account": headers.get("X-Godwit-Account"),
        "upstream_request_id": request_id,
    }


def object_value(value: Any) -> dict[str, Any]:
    if not isinstance(value, dict):
        raise ValueError("expected object")
    return cast(dict[str, Any], value)


def string_value(value: Any) -> str:
    if type(value) is not str:
        raise ValueError("expected string")
    return value


def nullable_string(value: Any) -> str | None:
    return None if value is None else string_value(value)


def token_value(value: Any) -> int | None:
    if value is not None and (type(value) is not int or value < 0):
        raise ValueError("expected nonnegative token count")
    return value


DISCOVERY_ERRORS = (
    "timeout",
    "internal",
    "connection",
    "redirect",
    "http_status",
    "invalid_response",
    "empty",
    "no_valid_names",
)


_TIMESTAMP = re.compile(
    r"([0-9]{4})-([0-9]{2})-([0-9]{2})T([0-9]{2}):([0-9]{2}):([0-9]{2})(?:\.[0-9]+)?Z"
)
_MONTH_DAYS = (31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31)


_SNAPSHOT_FRACTION = re.compile(r".*\.[0-9]{9}Z", re.DOTALL)


def snapshot_value(value: Any) -> None:
    timestamp_value(value)
    if _SNAPSHOT_FRACTION.fullmatch(value) is None:
        raise ValueError("expected nine fractional digits")


def timestamp_value(value: Any) -> None:
    text = string_value(value)
    match = _TIMESTAMP.fullmatch(text)
    if match is None:
        raise ValueError("expected RFC 3339 UTC timestamp")
    year, month, day = int(match[1]), int(match[2]), int(match[3])
    hour, minute, second = int(match[4]), int(match[5]), int(match[6])
    days = _MONTH_DAYS[month - 1] if 1 <= month <= 12 else 0
    if month == 2 and year % 4 == 0 and (year % 100 != 0 or year % 400 == 0):
        days = 29
    if not 1 <= day <= days or hour > 23 or minute > 59 or second > 59:
        raise ValueError("expected RFC 3339 UTC timestamp")


class ExactNumber(str):
    pass


def exact_int(text: str) -> int | ExactNumber:
    return ExactNumber(text) if text.startswith("-0") else int(text)


def exact_body(response: httpx.Response) -> Any:
    try:
        return json.loads(
            response.content,
            parse_float=ExactNumber,
            parse_int=exact_int,
            parse_constant=reject_constant,
        )
    except ValueError as err:
        raise ValueError("invalid management response") from err


def integer_value(exact: Any) -> None:
    if type(exact) is int:
        exact = ExactNumber(str(exact))
    if not isinstance(exact, ExactNumber):
        raise ValueError("expected nonnegative integer")
    mantissa, _, exponent_text = exact.lower().partition("e")
    whole, _, fraction = mantissa.removeprefix("-").partition(".")
    digits = whole + fraction
    significant = digits.rstrip("0")
    if not significant:
        return
    if mantissa.startswith("-"):
        raise ValueError("expected nonnegative integer")
    required = len(fraction) - (len(digits) - len(significant))
    magnitude = exponent_text.lstrip("+-").lstrip("0")
    if not magnitude:
        exponent = 0
    elif len(magnitude) > 19:
        if exponent_text.startswith("-"):
            raise ValueError("expected nonnegative integer")
        return
    else:
        exponent = int(magnitude) * (-1 if exponent_text.startswith("-") else 1)
    if exponent < required:
        raise ValueError("expected nonnegative integer")


def signed_integer_value(exact: Any) -> None:
    if type(exact) is int:
        value = Decimal(exact)
    elif isinstance(exact, ExactNumber):
        value = Decimal(exact)
    else:
        raise ValueError("expected integer")
    if not value.is_finite() or value != value.to_integral_value():
        raise ValueError("expected integer")
    if not -(2**63) <= value < 2**63:
        raise ValueError("expected integer")


def status_value(exact: Any) -> None:
    if exact is None:
        return
    integer_value(exact)
    if float(exact) > 65535:
        raise ValueError("expected status code")


def nullable(check: Callable[[Any], Any]) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        if value is not None:
            check(value)

    return validate


def enum(choices: tuple[str, ...]) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        if value not in choices:
            raise ValueError("unknown value")

    return validate


def string_list(value: Any) -> None:
    if not isinstance(value, list) or any(type(name) is not str for name in value):
        raise ValueError("expected model list")


def boolean(value: Any) -> None:
    if type(value) is not bool:
        raise ValueError("expected boolean")


def number(value: Any) -> None:
    if type(value) is not int and not isinstance(value, ExactNumber):
        raise ValueError("expected number")
    if not math.isfinite(float(value)):
        raise ValueError("expected number")


def positive_number(value: Any) -> None:
    number(value)
    if float(value) <= 0:
        raise ValueError("expected positive number")


def object_fields(
    value: Any, spec: Mapping[str, Callable[[Any], Any]]
) -> dict[str, Any]:
    obj = object_value(value)
    if set(obj) != set(spec):
        raise ValueError("invalid fields")
    for name, check in spec.items():
        check(obj[name])
    return obj


def object_list(value: Any, spec: Mapping[str, Callable[[Any], Any]]) -> None:
    if not isinstance(value, list):
        raise ValueError("expected list")
    for item in value:
        object_fields(item, spec)


def quota_value(value: Any) -> None:
    quota = dict(object_value(value))
    if "balances" in quota:
        object_list(quota.pop("balances"), BALANCE_FIELDS)
    object_fields(quota, QUOTA_FIELDS)


DISCOVERY_FIELDS = {
    "models": nullable(string_list),
    "fetched_at": nullable(timestamp_value),
    "attempted_at": nullable(timestamp_value),
    "last_error": nullable(enum(DISCOVERY_ERRORS)),
    "last_error_status": status_value,
}
COOLDOWN_FIELDS = {"model": string_value, "until": nullable(timestamp_value)}
BREAKER_FIELDS = {
    "state": enum(("closed", "open", "half_open")),
    "open_until": nullable(timestamp_value),
    "consecutive_failures": integer_value,
    "samples": integer_value,
    "failures": integer_value,
    "health": nullable(number),
}
WINDOW_FIELDS = {
    "name": string_value,
    "used_percent": number,
    "resets_at": nullable(timestamp_value),
    "span_seconds": nullable(positive_number),
}
BALANCE_FIELDS = dict.fromkeys(
    ["currency", "total", "granted", "topped_up"], string_value
)
QUOTA_FIELDS = {
    "observed_at": nullable(timestamp_value),
    "windows": lambda value: object_list(value, WINDOW_FIELDS),
}
LIMITS_FIELDS = dict.fromkeys(
    ["max_concurrency", "queue_limit", "queue_wait_seconds", "max_rpm"], integer_value
)
ADMISSION_FIELDS = dict.fromkeys(["active", "queued"], integer_value)
ACCOUNT_STATES = (
    "locked",
    "balance_exhausted",
    "quota_exhausted",
    "breaker_open",
    "half_open",
    "cooling",
    "low_balance",
    "quota_tight",
    "normal",
)
STATE_REASONS = (
    "rate_limit",
    "quota",
    "source_dead",
    "translation",
    "model_unserved",
    "other",
    "credential_locked",
    "breaker",
    "balance_low",
    "balance_exhausted",
    "quota_tight",
    "quota_window",
)
ACCOUNT_FIELDS = {
    "id": string_value,
    "adapter": string_value,
    "models": string_list,
    "configured_models": string_list,
    "exclude_models": string_list,
    "auto_models": boolean,
    "discovery": nullable(lambda value: object_fields(value, DISCOVERY_FIELDS)),
    "generation": integer_value,
    "cooldown_until": nullable(timestamp_value),
    "credential_locked": boolean,
    "model_cooldowns": lambda value: object_list(value, COOLDOWN_FIELDS),
    "quota": nullable(quota_value),
    "breaker": lambda value: object_fields(value, BREAKER_FIELDS),
    "admission": lambda value: object_fields(value, ADMISSION_FIELDS),
    "limits": lambda value: object_fields(value, LIMITS_FIELDS),
    "weight": integer_value,
    "priority": signed_integer_value,
    "preset": nullable(string_value),
    "proxy_set": boolean,
    "state": enum(ACCOUNT_STATES),
    "state_reason": nullable(enum(STATE_REASONS)),
    "recovers_at": nullable(timestamp_value),
    "callable": boolean,
    "needs_person": boolean,
    "can_restore_quota": boolean,
}
ACCOUNT_DETAIL_FIELDS = {
    **ACCOUNT_FIELDS,
    "snapshot_at": snapshot_value,
    "file": nullable(object_value),
    "file_status": enum(("current", "changed", "missing", "unreadable", "invalid")),
}
ACCOUNTS_FIELDS = {
    "accounts": lambda value: object_list(value, ACCOUNT_FIELDS),
    "discovery_storage": enum(("file", "memory")),
    "snapshot_at": snapshot_value,
}
CALL_OUTCOMES = (
    "success",
    "request_rejected",
    "refused",
    "result_invalid",
    "exhausted",
    "deadline_exceeded",
    "stalled",
    "internal_error",
    "canceled",
)
CALL_CATEGORIES = ("transient", "source_dead", "request_rejected", "result_invalid")
CALL_MARKS = ("pushback", "unreached", "skip_adapter", "empty_reply", "refused")
CALL_NEXTS = (
    "answered",
    "sub_attempt",
    "continued",
    "next_candidate",
    "new_round",
    "ended",
)
CALL_WAIT_STAGES = (
    "admission",
    "rpm",
    "round",
    "quota_restore",
    "continuation",
    "project",
)
CALL_SKIPS = (
    "cooling",
    "model_cooling",
    "credential_locked",
    "breaker_open",
    "breaker_probing",
    "adapter_skipped",
    "adapter_missing",
    "adapter_failed",
    "translator_missing",
    "queue_full",
    "queue_wait",
    "rpm",
    "removed",
    "unusable",
    "breaker_gate",
)
CALL_ENDS = ("success", "failure", "stopped", "internal_error", "unsupported")
CALL_ADMISSIONS = ("immediate", "queued", "rpm", "none")
CALL_BREAKERS = ("opened", "closed", "probe_returned")
CALL_COOLDOWN_REASONS = (
    "rate_limit",
    "quota",
    "source_dead",
    "translation",
    "model_unserved",
    "other",
)


CALL_STOPS = (
    "answered",
    "cache_hit",
    "refused",
    "final_failure",
    "failure_limit",
    "retry_budget",
    "round_limit",
    "admission_full",
    "adapter_full",
    "wait_too_long",
    "no_candidates",
    "unsupported",
    "deadline",
    "stalled",
    "caller_gone",
    "internal_error",
)
_RECORD_FRACTION = re.compile(r"[^.]*\.[0-9]{3}Z")
_CALL_ID = re.compile(r"[0-9]{1,32}")
_INFINITY = Decimal("Infinity")


def record_value(value: Any) -> None:
    timestamp_value(value)
    if _RECORD_FRACTION.fullmatch(value) is None:
        raise ValueError("expected three fractional digits")


def call_id_value(value: Any) -> None:
    if _CALL_ID.fullmatch(string_value(value)) is None:
        raise ValueError("expected call id")


def integer_range(low: int, high: Decimal = _INFINITY) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        integer_value(value)
        try:
            inside = Decimal(low) <= Decimal(value) <= high
        except ArithmeticError:
            inside = False
        if not inside:
            raise ValueError("integer out of range")

    return validate


def listed(check: Callable[[Any], Any]) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        if not isinstance(value, list):
            raise ValueError("expected list")
        for item in value:
            check(item)

    return validate


def shape(spec: Mapping[str, Callable[[Any], Any]]) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        object_fields(value, spec)

    return validate


def string_map(value: Any) -> None:
    for entry in object_value(value).values():
        string_value(entry)


def call_marks(value: Any) -> None:
    listed(enum(CALL_MARKS))(value)


def call_usage(value: Any) -> None:
    entry = shape(
        {
            "value": number,
            "unit": nullable(string_value),
            "source": enum(("measured", "estimated", "unavailable")),
        }
    )
    for item in object_value(value).values():
        entry(item)


call_count = integer_value
call_text = nullable(string_value)
call_time = nullable(record_value)
call_optional = nullable(integer_value)
call_optional_min = nullable(integer_range(1))
call_status = nullable(integer_range(100, Decimal(599)))
call_category = nullable(enum(CALL_CATEGORIES))
call_next = nullable(enum(CALL_NEXTS))
call_end = nullable(enum(CALL_ENDS))
CALL_BREAKER = nullable(enum(CALL_BREAKERS))
CALL_STAGE = enum(CALL_WAIT_STAGES)
CALL_COOLING = nullable(
    shape(
        {
            "scope": enum(("account", "model", "until_credential_change")),
            "model": call_text,
            "reason": enum(CALL_COOLDOWN_REASONS),
            "until": call_time,
        }
    )
)
CALL_PATH_FIELDS = {
    "attempt": {
        "kind": enum(("attempt",)),
        "from": record_value,
        "to": record_value,
        "count": integer_range(1),
        "account": call_text,
        "model": call_text,
        "status": nullable(signed_integer_value),
        "category": call_category,
        "marks": call_marks,
        "effect": nullable(shape({"cooldown": CALL_COOLING, "breaker": CALL_BREAKER})),
        "next": call_next,
    },
    "wait": {
        "kind": enum(("wait",)),
        "stage": CALL_STAGE,
        "account": call_text,
        "start": record_value,
        "duration_ms": call_optional,
    },
    "skip": {
        "kind": enum(("skip",)),
        "round": call_count,
        "reason": enum(CALL_SKIPS),
        "cause": call_text,
        "until": call_time,
        "count": integer_range(1),
        "accounts": string_list,
    },
}


def call_path_item(value: Any) -> None:
    kind = object_value(value).get("kind")
    if kind not in CALL_PATH_FIELDS:
        raise ValueError("unknown path item")
    object_fields(value, CALL_PATH_FIELDS[kind])


def nullable_object_list(
    spec: Mapping[str, Callable[[Any], Any]],
) -> Callable[[Any], None]:
    return nullable(lambda value: object_list(value, spec))


CALL_SLOW_FIELDS = {
    "seq": call_count,
    "account": call_text,
    "model": call_text,
    "start": call_time,
    "first_event_ns": call_count,
    "end": call_end,
    "stop_reason": call_text,
    "truncated": boolean,
}
CALL_SUMMARIES = nullable(
    shape(
        {
            "attempts": shape(
                {
                    "buckets": listed(
                        shape(
                            {
                                "account": call_text,
                                "adapter": call_text,
                                "model": call_text,
                                "category": call_category,
                                "admission": nullable(enum(CALL_ADMISSIONS)),
                                "end": call_end,
                                "stop_reason": call_text,
                                "marks": call_marks,
                                "status": call_status,
                                "count": call_count,
                                "first_seq": call_count,
                                "last_seq": call_count,
                                "first_at": call_time,
                                "last_at": call_time,
                                "truncated": boolean,
                            }
                        )
                    ),
                    "overflow": shape(
                        {
                            "count": call_count,
                            "failed": call_count,
                            "first_at": call_time,
                            "last_at": call_time,
                        }
                    ),
                    "triggers": listed(
                        shape(
                            {
                                "seq": call_count,
                                "account": call_text,
                                "model": call_text,
                                "start": call_time,
                                "truncated": boolean,
                            }
                        )
                    ),
                    "trigger_overflow": call_count,
                    "slowest": listed(shape(CALL_SLOW_FIELDS)),
                    "slowest_overflow": call_count,
                    "slowest_dropped_max_ns": call_count,
                    "watchdog": listed(shape(CALL_SLOW_FIELDS)),
                    "watchdog_overflow": call_count,
                }
            ),
            "skips": shape(
                {
                    "buckets": listed(
                        shape(
                            {
                                "round": call_count,
                                "account": call_text,
                                "reason": nullable(enum(CALL_SKIPS)),
                                "cause": call_text,
                                "count": call_count,
                                "until_min": call_time,
                                "until_max": call_time,
                                "truncated": boolean,
                            }
                        )
                    ),
                    "overflow": shape(
                        {
                            "count": call_count,
                            "until_min": call_time,
                            "until_max": call_time,
                        }
                    ),
                }
            ),
            "waits": shape(
                {
                    "buckets": listed(
                        shape(
                            {
                                "stage": CALL_STAGE,
                                "account": call_text,
                                "count": call_count,
                                "total_ns": call_count,
                                "max_ns": call_count,
                                "first_at": call_time,
                                "last_at": call_time,
                                "truncated": boolean,
                            }
                        )
                    ),
                    "overflow": shape(
                        {
                            "stages": listed(
                                shape(
                                    {
                                        "stage": CALL_STAGE,
                                        "count": call_count,
                                        "total_ns": call_count,
                                        "max_ns": call_count,
                                    }
                                )
                            )
                        }
                    ),
                }
            ),
        }
    )
)
CALL_ROW_FIELDS: dict[str, Callable[[Any], Any]] = {
    "id": call_id_value,
    "process_start": snapshot_value,
    "started_at": record_value,
    "ended_at": call_time,
    "project": call_text,
    "declared_project": call_text,
    "key_id": call_text,
    "session": call_text,
    "call_kind": call_text,
    "protocol": call_text,
    "ingress": call_text,
    "stream": boolean,
    "cache_hit": boolean,
    "direct_key": boolean,
    "model": call_text,
    "served_model": call_text,
    "policy": call_text,
    "policy_source": nullable(enum(("header", "model", "standard", "project"))),
    "deadline_s": call_optional_min,
    "deadline_source": nullable(enum(("header", "policy", "kind", "project"))),
    "outcome": nullable(enum(CALL_OUTCOMES)),
    "reason": nullable(enum(("retry_exhausted", "no_sources"))),
    "code": call_text,
    "stop": nullable(enum(CALL_STOPS)),
    "status": call_status,
    "segment": nullable(
        enum(("first_try", "recovered", "not_recovered", "other", "undetermined"))
    ),
    "attempts": call_count,
    "failed_attempts": call_count,
    "blocked_failures": call_optional,
    "switches": call_count,
    "queued_ms": call_count,
    "waited_ms": call_count,
    "duration_ms": call_count,
    "usage": call_usage,
    "attempt_path": nullable(listed(call_path_item)),
    "account": call_text,
    "events": nullable_object_list({"id": string_value, "impact": string_value}),
    "phase": nullable(enum(("queued", "waiting", "attempting"))),
    "stage": nullable(CALL_STAGE),
    "phase_ms": call_optional,
    "next_attempt_at": call_time,
    "last_failure": nullable(
        shape(
            {
                "account": call_text,
                "model": call_text,
                "status": nullable(signed_integer_value),
                "category": call_category,
                "marks": call_marks,
                "at": call_time,
            }
        )
    ),
}
CALL_ATTEMPT_RECORD_FIELDS = {
    "seq": call_count,
    "round": call_count,
    "continues": call_count,
    "reasks": call_count,
    "sub": boolean,
    "sent": boolean,
    "probe": boolean,
    "account": call_text,
    "adapter": call_text,
    "model": call_text,
    "upstream_model": call_text,
    "admission": nullable(enum(CALL_ADMISSIONS)),
    "stop_reason": call_text,
    "category": call_category,
    "breaker": CALL_BREAKER,
    "judge": call_text,
    "status": call_status,
    "start": call_time,
    "end": call_end,
    "next": call_next,
    "marks": call_marks,
    "cooled": CALL_COOLING,
    "usage": call_usage,
    "admission_wait_ms": call_count,
    "first_event_ms": call_optional,
    "generation_ms": call_count,
    "error": call_text,
    "request_id": call_text,
}
CALL_DETAIL_FIELDS = {
    **CALL_ROW_FIELDS,
    "snapshot_at": snapshot_value,
    "message": call_text,
    "upstream_error_body": nullable(boolean),
    "sent_headers": nullable(string_map),
    "released_at": call_time,
    "keepalives": call_optional,
    "retry_after_s": call_optional_min,
    "attempt_records": nullable_object_list(CALL_ATTEMPT_RECORD_FIELDS),
    "waits": nullable_object_list(
        {
            "stage": CALL_STAGE,
            "account": call_text,
            "seq": call_count,
            "start": call_time,
            "duration_ms": call_optional,
        }
    ),
    "skips": nullable_object_list(
        {
            "round": call_count,
            "account": call_text,
            "model": call_text,
            "reason": nullable(enum(CALL_SKIPS)),
            "cause": call_text,
            "until": call_time,
        }
    ),
    "omitted_attempts": call_optional,
    "omitted_waits": call_optional,
    "omitted_skips": call_optional,
    "detail_available": boolean,
    "stats": nullable(
        shape(
            {
                "failed_attempts": call_count,
                "blocked_failures": call_optional,
                "switches": call_count,
                "queued_ms": call_count,
                "waited_ms": call_count,
            }
        )
    ),
    "summaries": CALL_SUMMARIES,
}
CALLS_FIELDS = {
    "snapshot_at": snapshot_value,
    "window": shape(
        {
            "from": snapshot_value,
            "to": snapshot_value,
            "requested_from": nullable(snapshot_value),
            "period": call_text,
            "clipped": boolean,
        }
    ),
    "total": call_count,
    "offset": call_count,
    "limit": integer_range(1, Decimal(500)),
    "rows": lambda value: object_list(value, CALL_ROW_FIELDS),
}
STATS_SEGMENTS = (
    "first_try",
    "recovered",
    "not_recovered",
    "other",
    "undetermined",
)


def positive_counts(keys: tuple[str, ...] | None) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        for name, entry in object_value(value).items():
            if keys is not None and name not in keys:
                raise ValueError("unknown key")
            integer_range(1)(entry)

    return validate


def call_hours(value: Any) -> None:
    number(value)
    if math.copysign(1.0, float(value)) < 0:
        raise ValueError("expected non-negative number")


STATS_SEGMENT_COUNTS = shape({name: call_count for name in STATS_SEGMENTS})
STATS_BUCKET = {
    "from": snapshot_value,
    "to": snapshot_value,
    "calls": integer_range(1),
    "segments": STATS_SEGMENT_COUNTS,
}
STATS_WAIT = shape(
    {
        "count": integer_range(1),
        "total_ms": call_count,
        "median_ms": call_optional,
        "p95_ms": call_optional,
        "max_ms": call_count,
    }
)


def stats_waits(value: Any) -> None:
    for name, entry in object_value(value).items():
        if name not in CALL_WAIT_STAGES:
            raise ValueError("unknown wait stage")
        STATS_WAIT(entry)


STATS_METRICS = {
    "calls": call_count,
    "segments": STATS_SEGMENT_COUNTS,
    "outcomes": positive_counts(CALL_OUTCOMES),
    "codes": positive_counts(None),
    "attempts": call_count,
    "failed_attempts": call_count,
    "blocked_failures": call_count,
    "blocked_by_category": positive_counts(CALL_CATEGORIES),
    "switches": call_count,
    "switched_calls": call_count,
    "queued_calls": call_count,
    "waited_calls": call_count,
    "call_hours": call_hours,
    "sessions": call_count,
    "usage": call_usage,
    "waits_partial": boolean,
    "last_call_at": call_time,
}
STATS_GROUP = {
    "key": call_text,
    "buckets": lambda value: object_list(value, STATS_BUCKET),
    **STATS_METRICS,
}
STATS_FIELDS = {
    "snapshot_at": snapshot_value,
    "window": CALLS_FIELDS["window"],
    "bucket_ms": integer_range(60000),
    "total": shape({**STATS_METRICS, "waits": stats_waits}),
    "buckets": lambda value: object_list(value, STATS_BUCKET),
}


def stats_group(value: Any) -> None:
    group = object_value(value)
    spec = dict(STATS_GROUP)
    if "waits" in group:
        spec["waits"] = stats_waits
    object_fields(group, spec)


def stats_answer(body: Any) -> None:
    rest = dict(object_value(body))
    if "groups" in rest:
        groups = rest.pop("groups")
        if not isinstance(groups, list):
            raise ValueError("expected list")
        for group in groups:
            stats_group(group)
    object_fields(rest, STATS_FIELDS)


REFRESH_FIELDS = {
    "account": string_value,
    "result": enum(("succeeded", "failed")),
    "discovery": lambda value: object_fields(value, DISCOVERY_FIELDS),
}


def reject_constant(value: str) -> None:
    raise ValueError("nonfinite JSON number")


def decode(response: httpx.Response) -> dict[str, Any]:
    try:
        body = json.loads(response.content, parse_constant=reject_constant)
    except ValueError as err:
        raise ValueError("invalid JSON response") from err
    return object_value(body)


def parse_model(
    response: httpx.Response, kind: str, diagnostics: Diagnostics
) -> ChatResponse | SystemOneResponse:
    try:
        body = decode(response)
        frozen = cast(JSONObject, freeze(body))
        usage = object_value(body.get("usage", {}))
        ids = identity(response)
        if kind == "systemone":
            object_value(body["answers"])
            string_value(body["model"])
            return SystemOneResponse(
                **ids,
                input_tokens=token_value(usage.get("input_tokens")),
                output_tokens=token_value(usage.get("output_tokens")),
                body=frozen,
                attempts=None,
            )
        model = string_value(body["model"])
        choices = body["choices"]
        if not isinstance(choices, list) or not choices:
            raise ValueError("missing choice")
        choice = object_value(choices[0])
        message = object_value(choice["message"])

        content = nullable_string(message.get("content"))
        details = object_value(usage.get("prompt_tokens_details", {}))
        return ChatResponse(
            **ids,
            text=content,
            finish_reason=nullable_string(choice["finish_reason"]),
            input_tokens=token_value(usage.get("prompt_tokens")),
            output_tokens=token_value(usage.get("completion_tokens")),
            cache_read_tokens=token_value(details.get("cached_tokens")),
            model=model,
            body=frozen,
            attempts=None,
        )
    except (ValueError, KeyError, TypeError, IndexError, UnicodeError, RecursionError):
        pass
    raise diagnostics.error(ResponseFormatError, response) from None


def parse_admin(
    response: httpx.Response, operation: str, diagnostics: Diagnostics
) -> (
    JSONObject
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
        body = decode(response)
        frozen = cast(JSONObject, freeze(body))
        if operation in ("codex_login_start", "codex_login_relogin"):
            if set(body) != {"session", "verification_url", "user_code", "expires_at"}:
                raise ValueError("invalid login start fields")
            values = [
                string_value(body[k])
                for k in ("session", "verification_url", "user_code", "expires_at")
            ]
            if not all(values):
                raise ValueError("empty login start field")
            if not values[3].endswith("Z"):
                raise ValueError("login expiry must be UTC")
            datetime.fromisoformat(values[3])
            return CodexLoginStarted(values[0], values[1], values[2], values[3], frozen)
        if operation in ("codex_login_status", "codex_login_cancel"):
            status = string_value(body["status"])
            fields = {"session", "account", "status"}
            if status == "done":
                fields.add("plan_type")
            if status == "failed":
                fields.add("error")
            if set(body) != fields or status not in (
                "pending",
                "writing",
                "done",
                "failed",
                "expired",
                "cancelled",
            ):
                raise ValueError("invalid login status")
            error = nullable_string(body.get("error"))
            if status == "failed" and error not in (
                "denied",
                "token_exchange_failed",
                "upstream_failed",
                "account_exists",
                "account_changed",
                "account_refused",
                "invalid_account",
                "adapter_unavailable",
                "account_write_failed",
                "write_uncertain",
                "internal_error",
                "account_mismatch",
            ):
                raise ValueError("invalid login error")
            if not string_value(body["session"]):
                raise ValueError("empty login session")
            plan = string_value(body["plan_type"]) if status == "done" else None
            return CodexLoginStatus(
                string_value(body["session"]),
                status,
                string_value(body["account"]),
                plan,
                error,
                frozen,
            )
        if operation == "presets":
            entries = body["presets"]
            if not isinstance(entries, list):
                raise ValueError("expected preset list")
            return [parse_preset(object_value(item)) for item in entries]
        if operation in ("create_account", "update_account", "delete_account"):
            if body["result"] != "applied":
                raise ValueError("unknown account write result")
            return AccountWriteResult(
                string_value(body["account"]),
                "applied",
                parse_reload(object_value(body["reload"])),
                frozen,
            )
        if operation == "accounts":
            object_fields(exact_body(response), ACCOUNTS_FIELDS)
            return frozen
        if operation == "account":
            object_fields(exact_body(response), ACCOUNT_DETAIL_FIELDS)
            return frozen
        if operation == "calls":
            object_fields(exact_body(response), CALLS_FIELDS)
            return frozen
        if operation == "calls_stats":
            stats_answer(exact_body(response))
            return frozen
        if operation == "call_detail":
            object_fields(exact_body(response), CALL_DETAIL_FIELDS)
            return frozen
        if operation in ("events", "event_detail"):
            from ._events import EVENT_DETAIL_FIELDS, EVENTS_FIELDS

            object_fields(
                exact_body(response),
                EVENTS_FIELDS if operation == "events" else EVENT_DETAIL_FIELDS,
            )
            return frozen
        if operation == "capabilities":
            from ._gateway import capabilities_answer

            capabilities_answer(exact_body(response))
            return frozen
        if operation == "my_tokens":
            from ._gateway import MY_TOKENS_FIELDS

            object_fields(body, MY_TOKENS_FIELDS)
            return frozen
        if operation == "revoke_my_token":
            from ._gateway import REVOKE_FIELDS

            object_fields(body, REVOKE_FIELDS)
            return RevokeMyTokenResult(body["id"], body["result"], frozen)
        if operation in ("status", "config", "plugins"):
            from ._gateway import GATEWAY_FIELDS

            object_fields(exact_body(response), GATEWAY_FIELDS[operation])
            return frozen
        if operation == "counters":
            entries = body[operation]
            if not isinstance(entries, list):
                raise ValueError("expected list")
            for entry in entries:
                object_value(entry)
            return frozen
        if operation == "clear_cooldown":
            account = string_value(body["account"])
            cleared = object_value(body["cleared"])
            remaining = object_value(body["remaining"])
            if type(cleared["account_cooldown"]) is not bool:
                raise ValueError("expected cooldown flag")
            count = cleared["model_cooldowns"]
            if type(count) is not int or count < 0:
                raise ValueError("expected cooldown count")
            if type(remaining["credential_locked"]) is not bool:
                raise ValueError("expected credential flag")
            if remaining["breaker"] not in ("closed", "open", "half_open"):
                raise ValueError("unknown breaker state")
            nullable_string(remaining["breaker_open_until"])
            return ClearCooldownResult(
                account,
                cast(JSONObject, frozen["cleared"]),
                cast(JSONObject, frozen["remaining"]),
                frozen,
            )
        if operation == "restore":
            account = string_value(body["account"])
            result = string_value(body["result"])
            if result not in (
                "restored",
                "not_restored",
                "uncertain",
                "adapter_error",
                "panic",
                "discarded",
                "timeout",
            ):
                raise ValueError("unknown restoration result")
            if body["quota"] is not None:
                object_value(body["quota"])
            return RestoreResult(
                account, result, cast(JSONObject | None, frozen["quota"]), frozen
            )
        if operation == "refresh_models":
            object_fields(exact_body(response), REFRESH_FIELDS)
            return RefreshModelsResult(
                string_value(body["account"]),
                string_value(body["result"]),
                cast(JSONObject, freeze(body["discovery"])),
                frozen,
            )
        return parse_reload(body)
    except (
        ValueError,
        KeyError,
        TypeError,
        IndexError,
        UnicodeError,
        RecursionError,
        ArithmeticError,
    ):
        pass
    raise diagnostics.error(ResponseFormatError, response) from None


def parse_reload(body: dict[str, Any]) -> ReloadResult:
    frozen = cast(JSONObject, freeze(body))
    results = body["results"]
    errors = body["watch_errors"]
    if not isinstance(results, list) or not isinstance(errors, list):
        raise ValueError("expected reload lists")
    sources: list[ReloadSource] = []
    for entry in results:
        entry = object_value(entry)
        result = string_value(entry["result"])
        if result not in ("applied", "invalid", "refused", "skipped", "failed"):
            raise ValueError("unknown source result")
        sources.append(
            ReloadSource(
                string_value(entry["source"]),
                result,
                nullable_string(entry["reason"]),
            )
        )
    return ReloadResult(tuple(sources), tuple(string_value(e) for e in errors), frozen)


PRESET_FIELDS = {
    "id",
    "adapter",
    "description",
    "settings",
    "auth",
    "metering",
    "suggested_models",
    "top_up_url",
    "low_balance",
    "group",
}


class CapabilitiesActor(TypedDict):
    id: str
    username: str
    role: Literal["admin", "member"]


class CapabilitiesFeatures(TypedDict, total=False):
    ledger: bool
    events: bool
    team: bool
    pricing: bool
    budgets: bool


class CapabilitiesUninitialized(TypedDict):
    initialized: Literal[False]


class CapabilitiesAuthenticated(TypedDict):
    initialized: Literal[True]
    authenticated: Literal[True]
    must_change_password: bool
    actor: CapabilitiesActor | None
    features: CapabilitiesFeatures
    permissions: tuple[str, ...]


type Capabilities = CapabilitiesUninitialized | CapabilitiesAuthenticated


class AdminTokenItem(TypedDict):
    id: str
    prefix: str
    name: str
    permissions: tuple[str, ...]
    created_at: str
    expires_at: str | None
    status: Literal["active", "revoked", "expired"]


class MyTokensAnswer(TypedDict):
    tokens: tuple[AdminTokenItem, ...]


def parse_preset(entry: dict[str, Any]) -> Preset:
    if set(entry) != PRESET_FIELDS:
        raise ValueError("invalid preset fields")
    enum(("key", "device_code"))(entry["auth"])
    enum(("quota", "balance", "none"))(entry["metering"])
    enum(("plan", "payg", "login"))(entry["group"])
    string_list(entry["suggested_models"])
    top_up = nullable_string(entry["top_up_url"])
    low = None
    if entry["low_balance"] is not None:
        raw = object_value(entry["low_balance"])
        if set(raw) != {"amount", "currency"}:
            raise ValueError("invalid low balance fields")
        low = LowBalance(string_value(raw["amount"]), string_value(raw["currency"]))
    return Preset(
        string_value(entry["id"]),
        string_value(entry["adapter"]),
        string_value(entry["description"]),
        cast(JSONObject, freeze(object_value(entry["settings"]))),
        entry["auth"],
        entry["metering"],
        tuple(entry["suggested_models"]),
        top_up,
        low,
        entry["group"],
    )
