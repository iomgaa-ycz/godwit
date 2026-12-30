from __future__ import annotations

from collections.abc import Callable
from typing import Any, TypedDict

from ._budgets import my_budgets_answer
from ._models import (
    ADMISSION_FIELDS,
    BREAKER_FIELDS,
    CALL_ATTEMPT_RECORD_FIELDS,
    CALL_DETAIL_FIELDS,
    CALL_ROW_FIELDS,
    CALLS_FIELDS,
    RATE_FIELDS,
    JSONObject,
    boolean,
    call_optional,
    call_usage,
    integer_value,
    listed,
    my_stats_answer,
    nullable,
    nullable_object_list,
    nullable_string,
    record_value,
    shape,
    snapshot_value,
    string_list,
    string_map,
    string_value,
)
from ._team import (
    KEY_FIELDS,
    PROJECT_LIMIT_FIELDS,
    DisableKeyResult,
    ModelAccess,
    SourceAccess,
    TeamResult,
    identifier,
    instant,
    key_disabled,
)

MY_ROUTES = {
    "my_budgets": ("GET", "/admin/v1/my/budgets"),
    "my_sources": ("GET", "/admin/v1/my/sources"),
    "my_projects": ("GET", "/admin/v1/my/projects"),
    "my_project": ("GET", "/admin/v1/my/projects/{name}"),
    "my_calls": ("GET", "/admin/v1/my/calls"),
    "my_calls_stats": ("GET", "/admin/v1/my/calls/stats"),
    "my_call": ("GET", "/admin/v1/my/calls/{id}"),
    "my_keys": ("GET", "/admin/v1/my/keys"),
    "my_key": ("GET", "/admin/v1/my/keys/{id}"),
    "disable_my_key": ("POST", "/admin/v1/my/keys/disable"),
}


class MyModelCooldown(TypedDict):
    model: str
    until: str


class MySourceAdmission(TypedDict):
    active: int
    queued: int


class MySource(TypedDict):
    id: str
    preset: str | None
    matched_source_tags: tuple[str, ...]
    models: tuple[str, ...]
    state: str
    scoped_callable: bool
    cooldown_until: str | None
    model_cooldowns: tuple[MyModelCooldown, ...]
    breaker_state: str
    admission: MySourceAdmission


class MySourcesSummary(TypedDict):
    total: int
    scoped_callable: int


class MySourcesAnswer(TypedDict):
    snapshot_at: str
    summary: MySourcesSummary
    sources: tuple[MySource, ...]


MyProjectSummary = TypedDict(
    "MyProjectSummary",
    {
        "from": str,
        "to": str,
        "calls": int,
        "recovered": int,
        "not_recovered": int,
        "usage": JSONObject,
        "list_cost_micros": int | None,
        "list_unpriced_calls": int | None,
        "cost_missing_calls": int | None,
        "currency": str | None,
        "display_currency": str | None,
        "display_rate": str | None,
        "display_rate_source": str | None,
        "display_rate_at": str | None,
        "display_rate_stale": bool | None,
    },
)


class MyProject(TypedDict):
    name: str
    is_personal: bool
    origin: str
    policy: str | None
    deadline: str | None
    max_concurrency: int | None
    queue_limit: int | None
    queue_wait_s: int | None
    models: tuple[str, ...] | None
    own_summary: MyProjectSummary | None


class MyProjectsAnswer(TypedDict):
    projects: tuple[MyProject, ...]


class MyKey(TypedDict):
    id: str
    name: str
    owner_id: str
    parent_id: str | None
    origin: str
    bound_project: str | None
    projects: tuple[str, ...]
    no_project: str | None
    model_access: ModelAccess | None
    source_access: SourceAccess | None
    has_revoked_entries: bool
    allowed_cidrs: tuple[str, ...]
    status: str
    created_at: str
    expires_at: str | None
    archived_at: str | None


class MyKeysAnswer(TypedDict):
    keys: tuple[MyKey, ...]


_source = shape(
    {
        "id": identifier,
        "preset": nullable_string,
        "matched_source_tags": string_list,
        "models": string_list,
        "state": string_value,
        "scoped_callable": boolean,
        "cooldown_until": instant,
        "model_cooldowns": listed(
            shape({"model": string_value, "until": record_value})
        ),
        "breaker_state": BREAKER_FIELDS["state"],
        "admission": shape(ADMISSION_FIELDS),
    }
)
_project = shape(
    {
        "name": identifier,
        "is_personal": boolean,
        "origin": string_value,
        "policy": nullable_string,
        "deadline": nullable_string,
        **PROJECT_LIMIT_FIELDS,
        "models": nullable(string_list),
        "own_summary": nullable(
            shape(
                {
                    "from": snapshot_value,
                    "to": snapshot_value,
                    "calls": integer_value,
                    "recovered": integer_value,
                    "not_recovered": integer_value,
                    "usage": call_usage,
                    "list_cost_micros": call_optional,
                    "list_unpriced_calls": call_optional,
                    "cost_missing_calls": call_optional,
                    **RATE_FIELDS,
                }
            )
        ),
    }
)
_key = shape({**KEY_FIELDS, "has_revoked_entries": boolean})
_ROW_FIELDS = {
    name: check
    for name, check in CALL_ROW_FIELDS.items()
    if name
    not in (
        "events",
        "attempt_path",
        "cost_micros",
        "failed_cost_micros",
        "blocked_cost_micros",
        "pricing_status",
    )
}
_ATTEMPT_FIELDS = {
    name: check
    for name, check in CALL_ATTEMPT_RECORD_FIELDS.items()
    if name not in ("adapter", "error", "request_id", "cost_micros", "price_source")
}
_call = shape(
    {
        **_ROW_FIELDS,
        **RATE_FIELDS,
        **{
            name: CALL_DETAIL_FIELDS[name]
            for name in (
                "snapshot_at",
                "released_at",
                "keepalives",
                "retry_after_s",
                "waits",
                "omitted_attempts",
                "omitted_waits",
                "detail_available",
                "stats",
            )
        },
        "sent_headers": nullable(string_map),
        "attempt_records": nullable_object_list(_ATTEMPT_FIELDS),
    }
)
MY_ANSWERS: dict[str, Callable[[Any], None]] = {
    "my_budgets": my_budgets_answer,
    "my_sources": shape(
        {
            "snapshot_at": snapshot_value,
            "summary": shape(
                {"total": integer_value, "scoped_callable": integer_value}
            ),
            "sources": listed(_source),
        }
    ),
    "my_projects": shape({"projects": listed(_project)}),
    "my_project": _project,
    "my_calls": shape({**CALLS_FIELDS, "rows": listed(shape(_ROW_FIELDS))}),
    "my_calls_stats": my_stats_answer,
    "my_call": _call,
    "my_keys": shape({"keys": listed(_key)}),
    "my_key": _key,
    "disable_my_key": key_disabled,
}
MY_RESULTS: dict[str, type[TeamResult]] = {"disable_my_key": DisableKeyResult}
