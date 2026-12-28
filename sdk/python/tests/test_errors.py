from __future__ import annotations

import logging
import secrets
import traceback
from datetime import UTC, datetime, timedelta
from email.utils import format_datetime
from urllib.parse import quote

import httpx
import pytest
from conftest import Clock, Factory

import godwit

MAPPINGS = [
    (503, "exhausted", "no_sources", godwit.GatewayUnavailableError),
    (503, "exhausted", "retry_exhausted", godwit.GatewayUnavailableError),
    (503, "stalled", "stalled", godwit.GatewayUnavailableError),
    (504, "deadline_exceeded", "deadline_exceeded", godwit.CallDeadlineExceeded),
    (422, "result_invalid", "result_invalid", godwit.ResultInvalidError),
    (500, "internal_error", "internal_error", godwit.GatewayInternalError),
    (401, "refused", None, godwit.AuthenticationError),
    (401, "request_rejected", None, godwit.AuthenticationError),
    (403, "refused", None, godwit.PermissionDeniedError),
    (403, "request_rejected", None, godwit.PermissionDeniedError),
    (400, "refused", None, godwit.RequestRejectedError),
    (422, "request_rejected", None, godwit.RequestRejectedError),
    (503, "request_rejected", "no_sources", godwit.RequestRejectedError),
    (500, "refused", "internal_error", godwit.RequestRejectedError),
    (504, "request_rejected", "deadline_exceeded", godwit.RequestRejectedError),
    (422, "request_rejected", "result_invalid", godwit.RequestRejectedError),
    (401, "exhausted", "result_invalid", godwit.GatewayUnavailableError),
    (503, "deadline_exceeded", "no_sources", godwit.CallDeadlineExceeded),
    (503, "result_invalid", "no_sources", godwit.ResultInvalidError),
    (422, "internal_error", "result_invalid", godwit.GatewayInternalError),
    (503, None, "no_sources", godwit.GatewayUnavailableError),
    (400, None, "retry_exhausted", godwit.GatewayUnavailableError),
    (401, None, "stalled", godwit.GatewayUnavailableError),
    (500, None, "deadline_exceeded", godwit.CallDeadlineExceeded),
    (503, None, "result_invalid", godwit.ResultInvalidError),
    (422, None, "internal_error", godwit.GatewayInternalError),
    (503, None, None, godwit.GatewayUnavailableError),
    (500, None, None, godwit.GatewayInternalError),
    (504, None, None, godwit.GatewayInternalError),
    (599, None, None, godwit.GatewayInternalError),
    (401, None, None, godwit.AuthenticationError),
    (403, None, None, godwit.PermissionDeniedError),
    (400, None, None, godwit.RequestRejectedError),
    (422, None, None, godwit.RequestRejectedError),
    (429, None, None, godwit.RequestRejectedError),
    (400, None, "vendor_code", godwit.RequestRejectedError),
    (503, "future_outcome", "no_sources", godwit.GodwitError),
    (503, "no_sources", "no_sources", godwit.GodwitError),
    (503, None, "refused", godwit.GatewayUnavailableError),
    (503, None, "exhausted", godwit.GatewayUnavailableError),
]


@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize(("status", "outcome", "code", "expected"), MAPPINGS)
async def test_adr_mapping_and_priority(
    make_client: Factory,
    operation: str,
    status: int,
    outcome: str | None,
    code: str | None,
    expected: type[godwit.GodwitError],
) -> None:
    headers = {"X-Godwit-Call-Id": "5678"}
    if outcome is not None:
        headers["X-Godwit-Outcome"] = outcome
    detail: dict[str, str] = {"message": "failed"}
    if code is not None:
        detail["code"] = code
    h = make_client(
        lambda _: httpx.Response(
            status,
            headers=headers,
            json={"error" if operation == "chat" else "detail": detail},
        )
    )
    with pytest.raises(expected) as caught:
        await h.call(operation)
    error = caught.value
    assert type(error) is expected
    assert isinstance(error, godwit.GodwitError)
    assert error.status_code == status
    assert error.outcome == outcome
    expected_code = (
        code
        if code
        in (
            "no_sources",
            "retry_exhausted",
            "stalled",
            "deadline_exceeded",
            "result_invalid",
            "internal_error",
        )
        else None
    )
    assert error.code == expected_code
    assert error.call_id == "5678"
    assert "failed" in error.body_text
    if isinstance(error, godwit.GatewayUnavailableError):
        assert error.reason == (expected_code if expected_code is not None else outcome)
        assert error.retry_after_s is None
    assert len(h.requests) == 1


@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize("outcome", [None, "exhausted", "stalled"])
@pytest.mark.parametrize(
    "vendor_code",
    [
        "server_overloaded",
        "rate_limit_exceeded",
        "exhausted",
        "refused",
        "",
        "NO_SOURCES",
    ],
)
async def test_vendor_code_is_not_a_gateway_reason(
    make_client: Factory, operation: str, outcome: str | None, vendor_code: str
) -> None:
    headers = {} if outcome is None else {"X-Godwit-Outcome": outcome}
    h = make_client(
        lambda _: httpx.Response(
            503,
            headers=headers,
            json={
                "error" if operation == "chat" else "detail": {
                    "code": vendor_code,
                    "message": "failed",
                }
            },
        )
    )
    with pytest.raises(godwit.GatewayUnavailableError) as caught:
        await h.call(operation)
    assert type(caught.value) is godwit.GatewayUnavailableError
    assert caught.value.code is None
    assert caught.value.reason == outcome
    assert caught.value.outcome == outcome
    assert len(h.requests) == 1


@pytest.mark.parametrize(
    ("header", "expected"),
    [
        (None, None),
        ("0", 0.0),
        ("12", 12.0),
        ("0.25", 0.25),
        ("-1", None),
        ("NaN", None),
        ("inf", None),
        ("invalid", None),
        ("", None),
    ],
)
async def test_retry_after_missing_invalid_and_zero(
    make_client: Factory, header: str | None, expected: float | None
) -> None:
    headers = {} if header is None else {"Retry-After": header}
    h = make_client(lambda _: httpx.Response(503, headers=headers))
    with pytest.raises(godwit.GatewayUnavailableError) as caught:
        await h.call()
    assert caught.value.retry_after_s == expected
    assert caught.value.reason is None


async def test_retry_after_http_date(make_client: Factory) -> None:
    when = datetime.now(UTC) + timedelta(seconds=120)
    h = make_client(
        lambda _: httpx.Response(503, headers={"Retry-After": format_datetime(when)})
    )
    with pytest.raises(godwit.GatewayUnavailableError) as caught:
        await h.call()
    value = caught.value.retry_after_s
    assert value is not None and 115 <= value <= 120


@pytest.mark.parametrize("outcome", ["exhausted", "stalled"])
async def test_reason_falls_back_to_outcome(make_client: Factory, outcome: str) -> None:
    h = make_client(
        lambda _: httpx.Response(503, headers={"X-Godwit-Outcome": outcome})
    )
    with pytest.raises(godwit.GatewayUnavailableError) as caught:
        await h.call()
    assert caught.value.reason == outcome


@pytest.mark.parametrize(
    "body",
    ["not json", "[]", '{"error":null}', '{"error":{"code":42}}', '{"detail":"bad"}'],
)
async def test_unstructured_error_status_fallback(
    make_client: Factory, body: str
) -> None:
    h = make_client(lambda _: httpx.Response(422, text=body))
    with pytest.raises(godwit.RequestRejectedError) as caught:
        await h.call()
    assert caught.value.code is None


@pytest.mark.parametrize(
    ("operation", "requests"),
    [("chat", 3), ("systemone", 3), ("accounts", 3), ("restore", 1), ("reload", 1)],
)
@pytest.mark.parametrize("failure", [httpx.ConnectError, httpx.ReadTimeout])
async def test_transport_retry_or_secret_exception_context(
    make_client: Factory,
    operation: str,
    requests: int,
    failure: type[httpx.RequestError],
    caplog: pytest.LogCaptureFixture,
) -> None:
    h = make_client()

    def fail(req: httpx.Request) -> httpx.Response:
        raise failure(f"private {h.api_key} {h.admin_token}", request=req)

    h = make_client(fail)
    h.client._timing = Clock().timing()
    caplog.set_level(logging.DEBUG)
    with pytest.raises(godwit.GodwitTransportError) as caught:
        await h.call(operation)
    error = caught.value
    assert error.status_code is None
    assert error.outcome is error.code is error.call_id is None
    assert error.body_text == ""
    assert error.__cause__ is None
    assert error.__context__ is None
    assert error.__suppress_context__
    text = "".join(traceback.format_exception(error)) + repr(vars(error)) + caplog.text
    assert h.api_key not in text and h.admin_token not in text
    assert len(h.requests) == error.attempts == requests


@pytest.mark.parametrize("status", [200, 400, 500])
@pytest.mark.parametrize("operation", ["chat", "systemone", "accounts", "reload"])
async def test_reflected_keys_redacted_from_all_exception_surfaces(
    make_client: Factory, status: int, operation: str, caplog: pytest.LogCaptureFixture
) -> None:
    api_key = secrets.token_urlsafe(20) + '"/\\'
    admin_token = secrets.token_urlsafe(20) + '/"\\'
    reflected = api_key + " " + admin_token + " " + quote(api_key, safe="")
    h = make_client(
        lambda _: httpx.Response(
            status,
            json={"error": {"code": admin_token, "message": reflected}},
            headers={"X-Godwit-Call-Id": api_key, "X-Godwit-Outcome": admin_token},
        ),
        api_key=api_key,
        admin_token=admin_token,
    )
    caplog.set_level(logging.DEBUG)
    with pytest.raises(godwit.GodwitError) as caught:
        await h.call(operation)
    error = caught.value
    assert error.__context__ is None
    text = "".join(traceback.format_exception(error)) + repr(vars(error)) + caplog.text
    assert api_key not in text and admin_token not in text
    assert quote(api_key, safe="") not in text
    assert "[REDACTED]" in error.body_text


@pytest.mark.parametrize("length", [0, 2000, 2048, 2049, 10000])
async def test_error_body_bounded_keeps_head_and_tail(
    make_client: Factory, length: int
) -> None:
    body = "首" + "x" * length + "尾"
    h = make_client(lambda _: httpx.Response(500, text=body))
    with pytest.raises(godwit.GatewayInternalError) as caught:
        await h.call()
    text = caught.value.body_text
    assert len(text) <= 2048
    assert text.startswith("首") and text.endswith("尾")
    if len(body) <= 2048:
        assert text == body


async def test_redaction_precedes_truncation(make_client: Factory) -> None:
    key = secrets.token_urlsafe(32)
    body = "x" * 1010 + key + "y" * 5000 + key + "z" * 1010
    h = make_client(lambda _: httpx.Response(503, text=body), api_key=key)
    with pytest.raises(godwit.GatewayUnavailableError) as caught:
        await h.call()
    assert key not in caught.value.body_text
    assert key[:12] not in caught.value.body_text
    assert key[-12:] not in caught.value.body_text
    assert len(caught.value.body_text) <= 2048


@pytest.mark.parametrize("duplicate", [True, False])
async def test_json_unicode_escaped_key_reflection_is_removed(
    make_client: Factory, duplicate: bool
) -> None:
    key = secrets.token_urlsafe(32)
    encoded = "".join(f"\\u{ord(c):04x}" for c in key)
    body = '{"message":"' + encoded + '"'
    if duplicate:
        body += ',"message":"overwritten"'
    body += "}"
    h = make_client(lambda _: httpx.Response(503, text=body), api_key=key)
    with pytest.raises(godwit.GatewayUnavailableError) as caught:
        await h.call()
    assert key not in caught.value.body_text
    assert encoded not in caught.value.body_text


async def test_deeply_nested_error_is_still_a_godwit_error(
    make_client: Factory,
) -> None:
    body = "[" * 2000 + "0" + "]" * 2000
    h = make_client(lambda _: httpx.Response(500, text=body))
    with pytest.raises(godwit.GatewayInternalError) as caught:
        await h.call()
    assert len(caught.value.body_text) <= 2048
