from __future__ import annotations

import inspect

import httpx
import pytest
from conftest import Factory, Harness

import godwit

MESSAGE = 'project "eval" is at its concurrency limit and its queue is full'


def _client(
    make_client: Factory,
    operation: str,
    status: int,
    outcome: str | None,
    retry: str | None = "1",
) -> Harness:
    headers = {"X-Godwit-Call-Id": "9013"}
    if outcome is not None:
        headers["X-Godwit-Outcome"] = outcome
    if retry is not None:
        headers["Retry-After"] = retry
    return make_client(
        lambda _: httpx.Response(
            status,
            headers=headers,
            json={
                "error" if operation == "chat" else "detail": {
                    "message": MESSAGE,
                    "code": "project_full",
                }
            },
        )
    )


@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize("outcome", ["refused", None])
async def test_project_full_raises_its_own_rejection(
    make_client: Factory, operation: str, outcome: str | None
) -> None:
    h = _client(make_client, operation, 429, outcome)
    with pytest.raises(godwit.ProjectFullError) as caught:
        await h.call(operation)
    error = caught.value
    assert isinstance(error, godwit.RequestRejectedError)
    assert error.code == "project_full"
    assert error.retry_after_s == 1
    assert error.status_code == 429
    assert error.call_id == "9013"
    assert len(h.requests) == 1


async def test_project_full_without_retry_after(make_client: Factory) -> None:
    h = _client(make_client, "chat", 429, "refused", retry=None)
    with pytest.raises(godwit.ProjectFullError) as caught:
        await h.call("chat")
    assert caught.value.retry_after_s is None


@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize(
    ("status", "outcome"),
    [(429, "request_rejected"), (400, "refused"), (503, None)],
)
async def test_project_full_code_is_not_taken_in_other_cases(
    make_client: Factory, operation: str, status: int, outcome: str | None
) -> None:
    h = _client(make_client, operation, status, outcome)
    with pytest.raises(godwit.GodwitError) as caught:
        await h.call(operation)
    assert not isinstance(caught.value, godwit.ProjectFullError)
    assert caught.value.code is None


async def test_while_full_is_a_statistics_filter_only(make_client: Factory) -> None:
    seen: list[str] = []

    def answer(request: httpx.Request) -> httpx.Response:
        seen.append(str(request.url.params))
        return httpx.Response(500)

    h = make_client(answer)
    with pytest.raises(godwit.AdminError):
        result = h.client.admin.calls_stats(while_full="eval")
        if inspect.isawaitable(result):
            await result
    assert seen == ["while_full=eval"]
    with pytest.raises(ValueError, match="unknown call filter: while_full"):
        result = h.client.admin.calls(while_full="eval")
        if inspect.isawaitable(result):
            await result
