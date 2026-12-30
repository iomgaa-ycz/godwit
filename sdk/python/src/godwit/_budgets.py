from __future__ import annotations

from collections.abc import Callable
from typing import Any, TypedDict

from ._gateway import sized_text
from ._models import (
    RATE_FIELDS,
    boolean,
    call_optional,
    call_time,
    integer_value,
    listed,
    nullable,
    nullable_string,
    record_value,
    shape,
    snapshot_value,
    string_value,
)


class TokenWeights(TypedDict):
    input: str
    output: str
    cache_read: str
    cache_write: str
    cache_write_1h: str


class BudgetCountLog(TypedDict):
    storage: str
    write_errors: int
    last_error_at: str | None
    failing_since: str | None


class UnpricedModel(TypedDict):
    model: str
    upstream_models: tuple[str, ...]


class _BudgetUse(TypedDict):
    id: str
    origin: str
    managed_by: str
    project: str | None
    model_pattern: str | None
    matched_models: tuple[str, ...] | None
    matched_model_count: int | None
    metric: str
    cap: int
    cap_currency: str | None
    cycle: str
    cycle_hours: int | None
    enforce: bool
    cycle_start: str
    cycle_end: str | None
    counted_since: str
    used: int
    reserved: int
    estimated: int
    cap_reached: bool
    problem: str | None


class _BudgetRecord(_BudgetUse):
    key_id: str | None
    target_missing: bool
    created_at: str | None
    updated_at: str | None
    unpriced_attempts: int
    would_reject_calls: int
    backfilling: bool


class Budget(_BudgetRecord):
    user_id: str | None
    username: str | None
    uncovered_aliases: tuple[str, ...] | None
    note: str


class MyOwnBudget(_BudgetRecord):
    editable: bool
    note: str | None


class MySharedBudget(_BudgetUse):
    editable: bool


class _BudgetTerms(TypedDict):
    snapshot_at: str
    currency: str | None
    display_currency: str | None
    display_rate: str | None
    display_rate_source: str | None
    display_rate_at: str | None
    display_rate_stale: bool | None
    timezone: str
    unpriced: str
    token_weights: TokenWeights


class BudgetsAnswer(_BudgetTerms):
    count_log: BudgetCountLog
    unpriced_models: tuple[UnpricedModel, ...]
    rules: tuple[Budget, ...]


class MyBudgetsAnswer(_BudgetTerms):
    own: tuple[MyOwnBudget, ...]
    shared: tuple[MySharedBudget, ...]


type Checks = dict[str, Callable[[Any], Any]]

_names = listed(sized_text(1))
_USE: Checks = {
    "id": sized_text(1),
    "origin": string_value,
    "managed_by": string_value,
    "project": nullable_string,
    "model_pattern": nullable_string,
    "matched_models": nullable(_names),
    "matched_model_count": call_optional,
    "metric": string_value,
    "cap": integer_value,
    "cap_currency": nullable_string,
    "cycle": string_value,
    "cycle_hours": call_optional,
    "enforce": boolean,
    "cycle_start": record_value,
    "cycle_end": call_time,
    "counted_since": record_value,
    "used": integer_value,
    "reserved": integer_value,
    "estimated": integer_value,
    "cap_reached": boolean,
    "problem": nullable_string,
}
_RECORD: Checks = {
    **_USE,
    "key_id": nullable_string,
    "target_missing": boolean,
    "created_at": call_time,
    "updated_at": call_time,
    "unpriced_attempts": integer_value,
    "would_reject_calls": integer_value,
    "backfilling": boolean,
}
_TERMS: Checks = {
    **RATE_FIELDS,
    "snapshot_at": snapshot_value,
    "timezone": sized_text(1),
    "unpriced": string_value,
    "token_weights": shape(dict.fromkeys(TokenWeights.__required_keys__, string_value)),
}
budgets_answer = shape(
    {
        **_TERMS,
        "count_log": shape(
            {
                "storage": string_value,
                "write_errors": integer_value,
                "last_error_at": call_time,
                "failing_since": call_time,
            }
        ),
        "unpriced_models": listed(
            shape({"model": sized_text(1), "upstream_models": _names})
        ),
        "rules": listed(
            shape(
                {
                    **_RECORD,
                    "user_id": nullable_string,
                    "username": nullable_string,
                    "uncovered_aliases": nullable(_names),
                    "note": string_value,
                }
            )
        ),
    }
)
my_budgets_answer = shape(
    {
        **_TERMS,
        "own": listed(shape({**_RECORD, "editable": boolean, "note": nullable_string})),
        "shared": listed(shape({**_USE, "editable": boolean})),
    }
)
