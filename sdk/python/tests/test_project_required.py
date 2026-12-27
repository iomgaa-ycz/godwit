from __future__ import annotations

import copy
import inspect
import json
from pathlib import Path
from typing import Any

import httpx
import pytest
from conftest import Factory, Harness

import godwit

MESSAGE = "this key must name a project in X-Godwit-Project"
CASES = Path(__file__).resolve().parents[3] / "api" / "admin" / "cases"
LIST: dict[str, Any] = json.loads((CASES / "calls-sources_project.json").read_text())[
    "expect"
]["body"]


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
                    "code": "project_required",
                }
            },
        )
    )


@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize("outcome", ["refused", None])
async def test_project_required_is_a_rejection_with_its_own_code(
    make_client: Factory, operation: str, outcome: str | None
) -> None:
    h = _client(make_client, operation, 400, outcome)
    with pytest.raises(godwit.RequestRejectedError) as caught:
        await h.call(operation)
    error = caught.value
    assert type(error) is godwit.RequestRejectedError
    assert error.status_code == 400
    assert error.outcome == outcome
    assert error.code == "project_required"
    assert error.call_id == "9012"
    assert "project_required" in error.body_text
    assert len(h.requests) == 1


@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize(
    ("status", "outcome"),
    [(400, "request_rejected"), (403, "refused"), (404, "refused")],
)
async def test_project_required_code_is_not_taken_in_other_cases(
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


async def test_a_call_row_with_an_unknown_source_is_a_malformed_answer(
    make_client: Factory,
) -> None:
    ok = make_client(lambda _: httpx.Response(200, json=LIST))
    result = ok.client.admin.calls(policy_source="project", deadline_source="project")
    if inspect.isawaitable(result):
        result = await result
    rows: Any = result["rows"]
    assert rows[0]["policy_source"] == "project"
    body = copy.deepcopy(LIST)
    body["rows"][0]["policy_source"] = "projectx"
    bad = make_client(lambda _: httpx.Response(200, json=body))
    with pytest.raises(godwit.ResponseFormatError):
        await bad.call("calls")
