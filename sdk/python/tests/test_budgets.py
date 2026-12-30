from __future__ import annotations

from typing import Any

import httpx
import pytest
from conftest import Factory, Harness
from test_team import BODIES, answering, changed, run

import godwit

MESSAGE = 'budget "all-month-spend" has reached its cap'


def _client(
    make_client: Factory,
    operation: str,
    code: str,
    status: int,
    outcome: str | None,
    retry: str | None = "30",
) -> Harness:
    headers = {"X-Godwit-Call-Id": "9014"}
    if outcome is not None:
        headers["X-Godwit-Outcome"] = outcome
    if retry is not None:
        headers["Retry-After"] = retry
    field = "error" if operation == "chat" else "detail"
    body = {field: {"message": MESSAGE, "code": code}}
    return make_client(lambda _: httpx.Response(status, headers=headers, json=body))


@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize("outcome", ["refused", None])
@pytest.mark.parametrize(
    ("code", "status", "kind"),
    [
        ("budget_exceeded", 429, godwit.BudgetExceededError),
        ("model_unpriced", 403, godwit.PermissionDeniedError),
        ("budget_log_unwritable", 503, godwit.GatewayUnavailableError),
    ],
)
async def test_budget_refusals_keep_their_code(
    make_client: Factory,
    operation: str,
    outcome: str | None,
    code: str,
    status: int,
    kind: type[godwit.GodwitError],
) -> None:
    h = _client(make_client, operation, code, status, outcome)
    with pytest.raises(godwit.GodwitError) as caught:
        await h.call(operation)
    error = caught.value
    assert type(error) is kind
    assert (error.code, error.status_code, error.call_id) == (code, status, "9014")
    assert len(h.requests) == 1
    if isinstance(error, godwit.GatewayUnavailableError):
        assert error.reason == code
    if isinstance(error, godwit.BudgetExceededError | godwit.GatewayUnavailableError):
        assert error.retry_after_s == 30


def test_an_exceeded_budget_is_a_rejected_request() -> None:
    assert issubclass(godwit.BudgetExceededError, godwit.RequestRejectedError)
    assert godwit.BudgetExceededError("x").retry_after_s is None


@pytest.mark.parametrize("retry", [None, "soon", "-1"])
async def test_an_exceeded_budget_without_a_usable_retry_after(
    make_client: Factory, retry: str | None
) -> None:
    h = _client(make_client, "chat", "budget_exceeded", 429, "refused", retry)
    with pytest.raises(godwit.BudgetExceededError) as caught:
        await h.call("chat")
    assert caught.value.retry_after_s is None


@pytest.mark.parametrize(
    ("code", "status", "outcome"),
    [
        ("budget_exceeded", 429, "request_rejected"),
        ("budget_exceeded", 503, None),
        ("budget_exceeded", 403, "refused"),
        ("model_unpriced", 429, "refused"),
        ("model_unpriced", 403, "request_rejected"),
        ("budget_log_unwritable", 429, "refused"),
        ("budget_log_unwritable", 503, "exhausted"),
    ],
)
async def test_budget_codes_are_not_taken_in_other_cases(
    make_client: Factory, code: str, status: int, outcome: str | None
) -> None:
    h = _client(make_client, "chat", code, status, outcome)
    with pytest.raises(godwit.GodwitError) as caught:
        await h.call("chat")
    assert not isinstance(caught.value, godwit.BudgetExceededError)
    assert caught.value.code is None


@pytest.mark.parametrize("name", ["budgets", "my_budgets"])
async def test_token_weights_stay_text(make_client: Factory, name: str) -> None:
    body: dict[str, Any] = BODIES[name]
    result = await run(make_client(answering(body)).client, name)
    assert dict(result["token_weights"]) == body["token_weights"]
    assert all(type(weight) is str for weight in result["token_weights"].values())
    for wrong in (5, 1.25, None):
        broken = changed(body, ["token_weights", "output"], wrong)
        with pytest.raises(godwit.ResponseFormatError):
            await run(make_client(answering(broken)).client, name)


@pytest.mark.parametrize(
    ("name", "path", "value"),
    [
        ("budgets", ["rules", 0, "cap"], "5"),
        ("budgets", ["rules", 0, "cycle_start"], None),
        ("budgets", ["rules", 0, "note"], None),
        ("budgets", ["count_log", "write_errors"], None),
        ("my_budgets", ["own", 0, "editable"], "yes"),
        ("my_budgets", ["shared", 0, "used"], -1),
        ("my_budgets", ["shared", 0, "matched_models"], "m"),
    ],
)
async def test_mistyped_budget_fields_are_refused(
    make_client: Factory, name: str, path: list[Any], value: Any
) -> None:
    broken = changed(BODIES[name], path, value)
    with pytest.raises(godwit.ResponseFormatError):
        await run(make_client(answering(broken)).client, name)
