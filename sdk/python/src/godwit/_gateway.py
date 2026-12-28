from __future__ import annotations

import re
from collections.abc import Callable, Mapping
from decimal import Decimal
from typing import Any

from ._models import (
    boolean,
    enum,
    integer_value,
    nullable,
    object_fields,
    object_list,
    snapshot_value,
    string_list,
    string_value,
    timestamp_value,
)

_RECORD_TIME = re.compile(
    r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{3}Z"
)
_DURATION = re.compile(r"(?:[0-9]+(?:\.[0-9]+)?(?:ns|µs|ms|s|m|h))+")
_LIMIT = re.compile(r"unlimited|[0-9]+")


def _pattern(shape: re.Pattern[str]) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        if type(value) is not str or shape.fullmatch(value) is None:
            raise ValueError("unexpected text form")

    return validate


def _one_of(*checks: Callable[[Any], Any]) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        for check in checks:
            try:
                check(value)
            except ValueError:
                continue
            return
        raise ValueError("unexpected value")

    return validate


def _literal(text: str) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        if value != text or type(value) is not str:
            raise ValueError("unexpected value")

    return validate


def _at_least(floor: int) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        integer_value(value)
        if Decimal(value) < floor:
            raise ValueError("integer below its minimum")

    return validate


_positive = _at_least(1)
SLOTS = (
    "ingress",
    "kind",
    "auth",
    "transform",
    "cache",
    "meter",
    "strategy",
    "upstream",
    "translator",
    "policy",
    "observer",
    "sink",
    "store",
    "api",
)


def _record_time(value: Any) -> None:
    timestamp_value(value)
    if _RECORD_TIME.fullmatch(value) is None:
        raise ValueError("expected three fractional digits")


duration = _pattern(_DURATION)
limit = _pattern(_LIMIT)
FAILURE_RULE = {"retry": boolean, "count": boolean, "max_failures": limit}
RELOAD_SOURCE = {
    "source": string_value,
    "result": enum(("applied", "skipped", "invalid", "refused", "failed")),
    "reason": nullable(string_value),
}
POLICY_TABLE = {
    "retry_budget": nullable(limit),
    "max_rounds": nullable(limit),
    "backoff_base": nullable(duration),
    "backoff_max": nullable(duration),
    "round_wait_max": nullable(_one_of(duration, _literal("stall"))),
    "stall": nullable(duration),
    "deadline": nullable(_one_of(duration, _literal("none"))),
    "fallback": nullable(boolean),
    "on_full": nullable(enum(("end", "wait"))),
    **dict.fromkeys(
        ("pushback", "unreached", "transient", "source_dead", "request_rejected"),
        nullable(lambda value: object_fields(value, FAILURE_RULE)),
    ),
}
BUDGET = dict.fromkeys(
    (
        "records",
        "fragments",
        "associations",
        "summaries",
        "inflight",
        "detail_items",
        "edges",
        "hits",
        "groups",
        "output_bytes",
    ),
    _positive,
)
STATUS_FIELDS = {
    "version": string_value,
    "process_start": snapshot_value,
    "snapshot_at": snapshot_value,
    "in_flight": integer_value,
    "queued": integer_value,
    "accounts": lambda value: object_fields(
        value,
        {
            "total": integer_value,
            "callable": integer_value,
            "needs_person": string_list,
        },
    ),
    "models_without_callable": string_list,
    "running_projects": string_list,
    "last_reload": nullable(
        lambda value: object_fields(
            value,
            {
                "results": lambda items: object_list(items, RELOAD_SOURCE),
                "watch_errors": string_list,
                "at": _record_time,
            },
        )
    ),
}
CONFIG_FIELDS = {
    "config_path": string_value,
    "accounts_dir": string_value,
    "listen": string_value,
    "models": lambda value: object_list(
        value,
        {
            "model": string_value,
            "strategy": nullable(string_value),
            "fallback": string_list,
            "policy": string_value,
            "policies": nullable(string_list),
        },
    ),
    "policies": lambda value: object_list(
        value,
        {
            "name": string_value,
            "base": nullable(string_value),
            "builtin": boolean,
            "plugin": nullable(string_value),
            "table": lambda table: object_fields(table, POLICY_TABLE),
        },
    ),
    "projects": lambda value: object_list(
        value,
        {
            "name": string_value,
            "source": enum(("config",)),
            "policy": nullable(string_value),
            "deadline": POLICY_TABLE["deadline"],
            "models": nullable(string_list),
            "max_concurrency": nullable(integer_value),
            "queue_limit": nullable(integer_value),
            "queue_wait_s": nullable(integer_value),
            "accounts": nullable(string_list),
        },
    ),
    "keys": lambda value: object_list(
        value,
        {
            "id": string_value,
            "projects": string_list,
            "byok": boolean,
            "no_project": nullable(enum(("allow", "reject"))),
            "source": string_value,
        },
    ),
    "auth_plugins": string_list,
    "keys_listed": boolean,
    "keys_complete": boolean,
    "keys_error": nullable(enum(("no_service", "interface_mismatch", "failed"))),
    "byok": boolean,
    "proxy_set": boolean,
    "forward_all_headers": boolean,
    "expose_account_headers": boolean,
    "records": lambda value: object_fields(value, {"detail_limit": _at_least(2)}),
    "events": lambda value: object_fields(
        value,
        {
            "slow_first_token": lambda item: object_fields(
                item, {"enabled": boolean, "threshold": duration}
            ),
            "merge_gap": duration,
            "running": boolean,
            "budget": lambda item: object_fields(item, BUDGET),
        },
    ),
}
PLUGINS_FIELDS = {
    "slots": lambda value: object_list(
        value,
        {
            "slot": enum(SLOTS),
            "on_path": boolean,
            "plugins": lambda items: object_list(
                items, {"id": string_value, "builtin": boolean, "enabled": boolean}
            ),
        },
    )
}
CAPABILITY_PERMISSIONS = (
    "accounts.manage",
    "accounts.read_all",
    "auth.change_own_password",
    "auth.manage_own_tokens",
    "calls.read_all",
    "calls.read_own",
    "gateway.read",
    "gateway.reload",
    "keys.manage_all",
    "keys.manage_own",
    "projects.manage",
    "projects.read_all",
    "projects.read_own",
    "sources.read_scoped",
    "team.manage",
)


def _permission_list(value: Any) -> None:
    if not isinstance(value, list):
        raise ValueError("expected permission list")
    check = enum(CAPABILITY_PERMISSIONS)
    for item in value:
        check(item)


def _exactly(expected: bool) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        if value is not expected:
            raise ValueError("unexpected value")

    return validate


def _text(shortest: int, longest: int | None = None) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        size = len(string_value(value))
        if size < shortest or (longest is not None and size > longest):
            raise ValueError("unexpected text length")

    return validate


CAPABILITIES_UNINITIALIZED_FIELDS = {"initialized": _exactly(False)}
CAPABILITIES_AUTHENTICATED_FIELDS = {
    "initialized": _exactly(True),
    "authenticated": _exactly(True),
    "must_change_password": boolean,
    "actor": nullable(
        lambda value: object_fields(
            value,
            {
                "id": string_value,
                "username": string_value,
                "role": enum(("admin", "member")),
            },
        )
    ),
    "features": _one_of(
        lambda value: object_fields(
            value,
            {
                "ledger": boolean,
                "events": boolean,
                "team": boolean,
                "pricing": boolean,
                "budgets": boolean,
            },
        ),
        lambda value: object_fields(value, {}),
    ),
    "permissions": _permission_list,
}
capabilities_answer = _one_of(
    lambda value: object_fields(value, CAPABILITIES_AUTHENTICATED_FIELDS),
    lambda value: object_fields(value, CAPABILITIES_UNINITIALIZED_FIELDS),
)
MY_TOKENS_FIELDS = {
    "tokens": lambda value: object_list(
        value,
        {
            "id": _text(1),
            "prefix": _text(4, 16),
            "name": _text(1, 128),
            "permissions": _permission_list,
            "created_at": timestamp_value,
            "expires_at": nullable(timestamp_value),
            "status": enum(("active", "revoked", "expired")),
        },
    )
}
REVOKE_FIELDS = {"id": _text(1), "result": _literal("revoked")}
GATEWAY_FIELDS: dict[str, Mapping[str, Callable[[Any], Any]]] = {
    "status": STATUS_FIELDS,
    "config": CONFIG_FIELDS,
    "plugins": PLUGINS_FIELDS,
}
