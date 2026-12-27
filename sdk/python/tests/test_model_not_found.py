from __future__ import annotations

import httpx
import pytest
from conftest import Factory, Harness

import godwit

MESSAGE = 'model "minimax-m3.1-flsh" is not served by this gateway'


def _client(
    make_client: Factory, operation: str, status: int, outcome: str | None, code: str
) -> Harness:
    headers = {"X-Godwit-Call-Id": "5678"}
    if outcome is not None:
        headers["X-Godwit-Outcome"] = outcome
    return make_client(
        lambda _: httpx.Response(
            status,
            headers=headers,
            json={
                "error" if operation == "chat" else "detail": {
                    "message": MESSAGE,
                    "code": code,
                }
            },
        )
    )


@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize("outcome", ["refused", None])
async def test_model_not_found_raises_its_own_error(
    make_client: Factory, operation: str, outcome: str | None
) -> None:
    h = _client(make_client, operation, 404, outcome, "model_not_found")
    with pytest.raises(godwit.ModelNotFoundError) as caught:
        await h.call(operation)
    error = caught.value
    assert type(error) is godwit.ModelNotFoundError
    assert isinstance(error, godwit.RequestRejectedError)
    assert isinstance(error, godwit.GodwitError)
    assert error.status_code == 404
    assert error.outcome == outcome
    assert error.code == "model_not_found"
    assert error.call_id == "5678"
    assert "is not served by this gateway" in error.body_text
    assert "model_not_found" in error.body_text
    assert not hasattr(error, "reason")
    assert not hasattr(error, "retry_after_s")
    assert len(h.requests) == 1


@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize(
    ("status", "outcome"),
    [
        (404, "request_rejected"),
        (404, "exhausted"),
        (404, "stalled"),
        (404, "success"),
        (400, "refused"),
        (403, "refused"),
        (503, "refused"),
        (500, None),
    ],
)
async def test_model_not_found_code_is_not_taken_in_other_cases(
    make_client: Factory, operation: str, status: int, outcome: str | None
) -> None:
    h = _client(make_client, operation, status, outcome, "model_not_found")
    with pytest.raises(godwit.GodwitError) as caught:
        await h.call(operation)
    error = caught.value
    assert type(error) is not godwit.ModelNotFoundError
    assert error.code is None
    assert error.status_code == status
    assert error.outcome == outcome
    assert len(h.requests) == 1


@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize("outcome", ["refused", None])
async def test_a_404_without_the_model_not_found_code_stays_a_request_rejection(
    make_client: Factory, operation: str, outcome: str | None
) -> None:
    h = _client(make_client, operation, 404, outcome, "vendor_code")
    with pytest.raises(godwit.RequestRejectedError) as caught:
        await h.call(operation)
    error = caught.value
    assert type(error) is godwit.RequestRejectedError
    assert error.code is None
    assert error.status_code == 404
