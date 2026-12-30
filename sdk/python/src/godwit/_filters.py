from __future__ import annotations

from collections.abc import Mapping
from typing import Any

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
        "pricing_status",
        "cost_missing",
        "list_unpriced",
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


MY_CALL_FILTERS = CALL_FILTERS - {
    "account",
    "adapter",
    "skip_reason",
    "event",
    "event_impact",
    "pricing_status",
}
MY_CALL_STATS_FILTERS = MY_CALL_FILTERS - {
    "phase",
    "measure",
    "sort_by",
    "order",
    "offset",
    "limit",
} | {"dimension"}


ADMIN_FILTERS = {
    "calls": ("call filter", CALL_FILTERS),
    "calls_stats": ("call statistics filter", CALL_STATS_FILTERS),
    "events": ("event filter", EVENT_FILTERS),
    "team_keys": ("key filter", frozenset({"owner", "include_archived"})),
    "my_calls": ("own call filter", MY_CALL_FILTERS),
    "my_calls_stats": ("own call statistics filter", MY_CALL_STATS_FILTERS),
    "my_keys": ("own key filter", frozenset({"include_archived"})),
}


def filter_query(operation: str, filters: Mapping[str, Any]) -> dict[str, Any]:
    label, known = ADMIN_FILTERS[operation]
    unknown = set(filters) - known
    if unknown:
        raise ValueError(f"unknown {label}: {', '.join(sorted(unknown))}")
    return dict(filters)
