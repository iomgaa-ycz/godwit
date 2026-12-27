from __future__ import annotations

import httpx
import pytest
from conftest import Factory, Harness

import godwit

MESSAGE = 'model "m" is not allowed for project "eval"'


def _client(
    make_client: Factory, operation: str, status: int, outcome: str | None
) -> Harness:
    headers = {"X-Godwit-Call-Id": "9012"}
    if outcome is not None:
        headers["X-Godwit-Outcome"] = outcome
    return make_client(
        lambda _: httpx.Response(
            status,
            headers=headers,
            json={
                "error" if operation == "chat" else "detail": {
                    "message": MESSAGE,
                    "code": "model_not_allowed",
                }
            },
        )
    )


@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize("outcome", ["refused", None])
async def test_model_not_allowed_is_a_permission_error_with_its_own_code(
    make_client: Factory, operation: str, outcome: str | None
) -> None:
    h = _client(make_client, operation, 403, outcome)
    with pytest.raises(godwit.PermissionDeniedError) as caught:
        await h.call(operation)
    error = caught.value
    assert type(error) is godwit.PermissionDeniedError
    assert error.status_code == 403
    assert error.outcome == outcome
    assert error.code == "model_not_allowed"
    assert error.call_id == "9012"
    assert len(h.requests) == 1


@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize(
    ("status", "outcome"),
    [(403, "request_rejected"), (400, "refused"), (404, "refused")],
)
async def test_model_not_allowed_code_is_not_taken_in_other_cases(
    make_client: Factory, operation: str, status: int, outcome: str
) -> None:
    h = _client(make_client, operation, status, outcome)
    with pytest.raises(godwit.GodwitError) as caught:
        await h.call(operation)
    error = caught.value
    assert error.code is None
    assert error.status_code == status
    assert error.outcome == outcome
    assert len(h.requests) == 1
