from __future__ import annotations

import re
from decimal import Decimal
from typing import Any

from ._gateway import CONFIG_FIELDS
from ._models import (
    CALLS_FIELDS,
    boolean,
    call_count,
    call_text,
    call_time,
    enum,
    integer_range,
    listed,
    object_value,
    record_value,
    shape,
    snapshot_value,
    string_list,
    string_value,
)

EVENT_KINDS = (
    "quota_exhausted",
    "rate_limited",
    "upstream_down",
    "credential_locked",
    "slow_first_token",
)
EVENT_CHANNELS = ("cooldown", "breaker", "credential")
EVENT_IMPACTS = ("absorbed", "waited", "unsaved", "other", "moved", "still_waiting")
EVENT_RECOVERIES = ("over", "open", "person")
_EVENT_ID = re.compile(r"ev-[a-z_]+-[0-9]{13}-[0-9a-f]{32}")


def event_id_value(value: Any) -> None:
    if _EVENT_ID.fullmatch(string_value(value)) is None:
        raise ValueError("expected event id")


def policy_value(value: Any) -> None:
    if not string_value(value):
        raise ValueError("expected policy name")


EVENT_FIELDS = {
    "id": event_id_value,
    "kind": enum(EVENT_KINDS),
    "started_at": record_value,
    "ended_at": call_time,
    "accounts": string_list,
    "models": string_list,
    "account_spans": listed(
        shape(
            {
                "account": string_value,
                "channel": enum(EVENT_CHANNELS),
                "started_at": record_value,
                "ended_at": call_time,
            }
        )
    ),
    "policies": string_list,
    "projects": string_list,
    "affected_calls": call_count,
    "recovery": enum(EVENT_RECOVERIES),
    "recovers_at": call_time,
}
_FILTER_REQUIRED = {
    "event": string_value,
    "event_impact": enum(EVENT_IMPACTS),
    "project": string_value,
    "policy": string_value,
}
_FILTER_OPTIONAL = {
    "code": string_value,
    "code_missing": enum(("true",)),
    "period": enum(("all",)),
    "segment": enum(("running",)),
}


def event_filter(value: Any) -> None:
    obj = object_value(value)
    if (
        not set(_FILTER_REQUIRED)
        <= set(obj)
        <= set(_FILTER_REQUIRED) | set(_FILTER_OPTIONAL)
    ):
        raise ValueError("invalid filter fields")
    for name, check in (_FILTER_REQUIRED | _FILTER_OPTIONAL).items():
        if name in obj:
            check(obj[name])


EVENT_HEADER = {
    "snapshot_at": snapshot_value,
    "window": CALLS_FIELDS["window"],
    "partial": boolean,
    "events_config": CONFIG_FIELDS["events"],
}
EVENTS_FIELDS = {
    **EVENT_HEADER,
    "total": call_count,
    "offset": call_count,
    "limit": integer_range(1, Decimal(500)),
    "events": listed(shape(EVENT_FIELDS)),
}
EVENT_DETAIL_FIELDS = {
    **EVENT_HEADER,
    "event": shape(EVENT_FIELDS),
    "impacts": listed(
        shape(
            {
                "project": string_value,
                "impact": enum(EVENT_IMPACTS),
                "code": call_text,
                "policy": policy_value,
                "calls": integer_range(1),
                "filter": event_filter,
            }
        )
    ),
    "totals": shape(
        dict.fromkeys(
            (*EVENT_IMPACTS, "affected_calls"),
            call_count,
        )
    ),
}
