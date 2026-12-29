from __future__ import annotations

import re
from collections.abc import Callable, Mapping
from decimal import Decimal
from typing import Any

from ._models import (
    boolean,
    integer_value,
    nullable,
    nullable_string,
    object_fields,
    object_list,
    object_value,
    snapshot_value,
    string_list,
    string_value,
    timestamp_value,
)

_RECORD_TIME = re.compile(
    r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{3}Z"
)
_DURATION = re.compile(r"(?:[0-9]+(?:\.[0-9]+)?(?:ns|µs|ms|s|m|h))+")


def _pattern(shape: re.Pattern[str]) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        if type(value) is not str or shape.fullmatch(value) is None:
            raise ValueError("unexpected text form")

    return validate


def _at_least(floor: int) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        integer_value(value)
        if Decimal(value) < floor:
            raise ValueError("integer below its minimum")

    return validate


_positive = _at_least(1)


def _record_time(value: Any) -> None:
    timestamp_value(value)
    if _RECORD_TIME.fullmatch(value) is None:
        raise ValueError("expected three fractional digits")


duration = _pattern(_DURATION)
FAILURE_RULE = {"retry": boolean, "count": boolean, "max_failures": string_value}
RELOAD_SOURCE = {
    "source": string_value,
    "result": string_value,
    "reason": nullable_string,
}
POLICY_TABLE = {
    "retry_budget": nullable_string,
    "max_rounds": nullable_string,
    "backoff_base": nullable(duration),
    "backoff_max": nullable(duration),
    "round_wait_max": nullable_string,
    "stall": nullable(duration),
    "deadline": nullable_string,
    "fallback": nullable(boolean),
    "on_full": nullable_string,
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
            "strategy": nullable_string,
            "fallback": string_list,
            "policy": string_value,
            "policies": nullable(string_list),
        },
    ),
    "policies": lambda value: object_list(
        value,
        {
            "name": string_value,
            "base": nullable_string,
            "builtin": boolean,
            "plugin": nullable_string,
            "table": lambda table: object_fields(table, POLICY_TABLE),
        },
    ),
    "projects": lambda value: object_list(
        value,
        {
            "name": string_value,
            "origin": string_value,
            "policy": nullable_string,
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
            "no_project": nullable_string,
            "source": string_value,
            "origin": string_value,
        },
    ),
    "auth_plugins": string_list,
    "keys_listed": boolean,
    "keys_complete": boolean,
    "keys_error": nullable_string,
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
            "slot": string_value,
            "on_path": boolean,
            "plugins": lambda items: object_list(
                items, {"id": string_value, "builtin": boolean, "enabled": boolean}
            ),
        },
    )
}


def _exactly(expected: bool) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        if value is not expected:
            raise ValueError("unexpected value")

    return validate


def sized_text(shortest: int, longest: int | None = None) -> Callable[[Any], None]:
    def validate(value: Any) -> None:
        size = len(string_value(value))
        if size < shortest or (longest is not None and size > longest):
            raise ValueError("unexpected text length")

    return validate


CAPABILITY_FEATURES = dict.fromkeys(
    ("ledger", "events", "team", "pricing", "budgets"), boolean
)


def _features(value: Any) -> None:
    if object_value(value).keys() & CAPABILITY_FEATURES.keys():
        object_fields(value, CAPABILITY_FEATURES)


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
                "role": string_value,
            },
        )
    ),
    "features": _features,
    "permissions": string_list,
}


def capabilities_answer(value: Any) -> None:
    if object_value(value).get("initialized") is not False:
        object_fields(value, CAPABILITIES_AUTHENTICATED_FIELDS)


MY_TOKENS_FIELDS = {
    "tokens": lambda value: object_list(
        value,
        {
            "id": sized_text(1),
            "prefix": sized_text(4, 16),
            "name": sized_text(1, 128),
            "permissions": string_list,
            "created_at": timestamp_value,
            "expires_at": nullable(timestamp_value),
            "status": string_value,
        },
    )
}
REVOKE_FIELDS = {"id": sized_text(1), "result": string_value}
GATEWAY_FIELDS: dict[str, Mapping[str, Callable[[Any], Any]]] = {
    "status": STATUS_FIELDS,
    "config": CONFIG_FIELDS,
    "plugins": PLUGINS_FIELDS,
}
