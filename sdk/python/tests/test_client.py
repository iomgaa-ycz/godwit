from __future__ import annotations

import copy
import dataclasses
import json
from collections.abc import Mapping
from typing import Any

import httpx
import pytest
from conftest import CHAT, SYSTEMONE, Factory

import godwit


@pytest.mark.parametrize("operation", ["chat", "systemone"])
async def test_requests_defaults_overrides_and_no_cache(
    make_client: Factory, operation: str
) -> None:
    h = make_client(project=" default ", policy=" fast ", deadline_s=3)
    kwargs = {"temperature": 0.7, "response_format": {"type": "json_object"}}
    await h.call(operation, **(kwargs if operation == "chat" else {}))
    req = h.requests[0]
    assert req.method == "POST"
    expected = (
        {"model": "alias", "messages": [], **kwargs}
        if operation == "chat"
        else {"model": "alias", "state": {}, "questions": {"q": "text"}}
    )
    assert json.loads(req.content) == expected
    assert req.headers["Authorization"] == f"Bearer {h.api_key}"
    assert h.admin_token not in str(req.headers)
    assert req.headers["X-Godwit-Project"] == "default"
    assert req.headers["X-Godwit-Policy"] == "fast"
    assert float(req.headers["X-Godwit-Deadline"]) == 3
    assert req.extensions["timeout"] == {
        "connect": 10,
        "read": 33,
        "write": 10,
        "pool": 10,
    }
    assert not any("cache" in key or "direct-key" in key for key in req.headers)
    await h.call(operation, project=" override ", policy="careful", deadline_s=0.5)
    req = h.requests[-1]
    assert req.headers["X-Godwit-Project"] == "override"
    assert req.headers["X-Godwit-Policy"] == "careful"
    assert req.extensions["timeout"]["read"] == 30.5
    await h.call(operation)
    assert h.requests[-1].headers["X-Godwit-Policy"] == "fast"
    assert len(h.requests) == 3


@pytest.mark.parametrize("operation", ["chat", "systemone"])
async def test_absent_defaults_unlimited_read(
    make_client: Factory, operation: str
) -> None:
    h = make_client()
    await h.call(operation)
    assert h.requests[0].extensions["timeout"]["read"] is None
    assert not any(key.startswith("x-godwit-") for key in h.requests[0].headers)


@pytest.mark.parametrize("value", [None, False, True, 0, "false"])
async def test_any_stream_keyword_rejected(make_client: Factory, value: Any) -> None:
    h = make_client()
    with pytest.raises(ValueError, match="stream"):
        await h.call(stream=value)
    assert not h.requests


@pytest.mark.parametrize("field", ["policy", "project"])
@pytest.mark.parametrize(
    "value",
    [
        "",
        " \t\n",
        "a\r\nb",
        "a\x00b",
        "a\x7fb",
        "\x1cname",
        "name\x1f",
        "\ud800",
        [],
        1,
    ],
)
@pytest.mark.parametrize("constructor", [True, False])
async def test_invalid_control_headers(
    make_client: Factory, field: str, value: Any, constructor: bool
) -> None:
    if constructor:
        with pytest.raises(ValueError):
            make_client(**{field: value})
    else:
        h = make_client()
        with pytest.raises(ValueError):
            await h.call(**{field: value})
        assert not h.requests


@pytest.mark.parametrize(
    "value",
    [
        0,
        -1,
        float("nan"),
        float("inf"),
        -float("inf"),
        True,
        "1",
        1e-10,
        9223372037,
        10**400,
    ],
)
@pytest.mark.parametrize("constructor", [True, False])
async def test_deadline_duration_invalid(
    make_client: Factory, value: Any, constructor: bool
) -> None:
    if constructor:
        with pytest.raises(ValueError):
            make_client(deadline_s=value)
    else:
        h = make_client()
        with pytest.raises(ValueError):
            await h.call(deadline_s=value)
        assert not h.requests


@pytest.mark.parametrize("value", [1e-9, 1.9e-9, 0.1, 2, 1e3, 9223372036])
async def test_deadline_duration_valid(make_client: Factory, value: float) -> None:
    h = make_client(deadline_s=value)
    await h.call()
    assert float(h.requests[0].headers["X-Godwit-Deadline"]) == value
    assert h.requests[0].extensions["timeout"]["read"] == value + 30


@pytest.mark.parametrize("operation", ["chat", "systemone"])
async def test_results_and_recursive_immutability(
    make_client: Factory, operation: str
) -> None:
    headers = {
        "x-godwit-call-id": "1001",
        "x-godwit-policy": "chosen",
        "x-godwit-model": "fallback",
        "x-godwit-upstream-model": "provider-id",
        "x-godwit-account": "account",
        "x-typesafe-request-id": "provider-call",
    }
    body = CHAT if operation == "chat" else SYSTEMONE
    h = make_client(lambda _: httpx.Response(200, json=body, headers=headers))
    response = await h.call(operation)
    assert response.call_id == "1001"
    assert response.policy == "chosen"
    assert response.gateway_model == "fallback"
    assert response.upstream_model == "provider-id"
    assert response.account == "account"
    assert response.upstream_request_id == "provider-call"
    if operation == "chat":
        assert response.text == "answer"
        assert response.finish_reason == "stop"
        assert (
            response.input_tokens,
            response.output_tokens,
            response.cache_read_tokens,
        ) == (
            12,
            4,
            3,
        )

        assert response.model == "provider-version"
        assert isinstance(response.body["choices"], tuple)
        with pytest.raises(TypeError):
            response.body["extra"]["nested"][0]["value"] = False
    else:
        assert (response.input_tokens, response.output_tokens) == (20, 2)
        with pytest.raises(TypeError):
            response.body["answers"]["positive"]["noul"] = 0
    with pytest.raises(dataclasses.FrozenInstanceError):
        response.call_id = "changed"
    with pytest.raises(TypeError):
        response.body["model"] = "changed"


@pytest.mark.parametrize("operation", ["chat", "systemone"])
async def test_missing_identity_and_usage(make_client: Factory, operation: str) -> None:
    body = copy.deepcopy(CHAT if operation == "chat" else SYSTEMONE)
    del body["usage"]
    h = make_client(lambda _: httpx.Response(200, json=body))
    result = await h.call(operation)
    assert result.input_tokens is None and result.output_tokens is None
    if operation == "chat":
        assert result.cache_read_tokens is None
    for field in (
        "call_id",
        "policy",
        "gateway_model",
        "upstream_model",
        "account",
        "upstream_request_id",
    ):
        assert getattr(result, field) is None
    assert result.account is None


@pytest.mark.parametrize(
    ("headers", "expected"),
    [
        ({"Request-Id": "one", "X-Request-Id": "two"}, "one"),
        ({"X-Request-Id": "two"}, "two"),
        ({"X-Vendor-Request-Id": "three"}, "three"),
        ({"X-Typesafe-Request-Id": "four"}, "four"),
        ({"X-Godwit-Fake-Request-Id": "ignore"}, None),
    ],
)
async def test_upstream_request_id(
    make_client: Factory, headers: dict[str, str], expected: str | None
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=CHAT, headers=headers))
    assert (await h.call()).upstream_request_id == expected


@pytest.mark.parametrize(
    ("body", "operation"),
    [
        ({}, "chat"),
        ({"choices": []}, "chat"),
        ({**CHAT, "choices": []}, "chat"),
        ({**CHAT, "choices": [None]}, "chat"),
        ({**CHAT, "choices": [{"message": {}}]}, "chat"),
        (
            {**CHAT, "choices": [{"message": {"content": 3}, "finish_reason": "stop"}]},
            "chat",
        ),
        ({**CHAT, "choices": [{"message": None, "finish_reason": "stop"}]}, "chat"),
        (
            {
                **CHAT,
                "choices": [{"message": {"content": []}, "finish_reason": "stop"}],
            },
            "chat",
        ),
        (
            {
                **CHAT,
                "choices": [{"message": {"content": {}}, "finish_reason": "stop"}],
            },
            "chat",
        ),
        (
            {
                **CHAT,
                "choices": [{"message": {"content": True}, "finish_reason": "stop"}],
            },
            "chat",
        ),
        (
            {**CHAT, "choices": [{"message": {"content": "answer"}}]},
            "chat",
        ),
        (
            {**CHAT, "choices": [{"message": {"content": None}, "finish_reason": 3}]},
            "chat",
        ),
        ({**CHAT, "model": None}, "chat"),
        ({**CHAT, "usage": {"prompt_tokens": -1}}, "chat"),
        ({**CHAT, "usage": {"completion_tokens": True}}, "chat"),
        ({**CHAT, "usage": {"prompt_tokens_details": {"cached_tokens": "3"}}}, "chat"),
        ({**CHAT, "usage": [1]}, "chat"),
        ({}, "systemone"),
        ({**SYSTEMONE, "answers": []}, "systemone"),
        ({**SYSTEMONE, "model": 1}, "systemone"),
        ({**SYSTEMONE, "usage": {"input_tokens": -1}}, "systemone"),
        ({**SYSTEMONE, "usage": {"output_tokens": "2"}}, "systemone"),
        ([], "chat"),
        (None, "systemone"),
    ],
)
async def test_malformed_success_shapes(
    make_client: Factory, body: Any, operation: str
) -> None:
    h = make_client(lambda _: httpx.Response(200, content=json.dumps(body)))
    with pytest.raises(godwit.ResponseFormatError) as exc:
        await h.call(operation)
    assert exc.value.status_code == 200


@pytest.mark.parametrize("status", [200, 201, 204, 206, 299])
@pytest.mark.parametrize("operation", ["chat", "systemone"])
@pytest.mark.parametrize("content", [b"", b"not JSON", b'{"model":NaN}', b'"\xff"'])
async def test_invalid_2xx_json(
    make_client: Factory, status: int, operation: str, content: bytes
) -> None:
    h = make_client(lambda _: httpx.Response(status, content=content))
    with pytest.raises(godwit.ResponseFormatError) as exc:
        await h.call(operation)
    assert exc.value.status_code == status


@pytest.mark.parametrize("include_content", [False, True], ids=["omitted", "null"])
async def test_tool_call_optional_content_and_finish_reason(
    make_client: Factory, include_content: bool
) -> None:
    message: dict[str, Any] = {
        "role": "assistant",
        "tool_calls": [
            {
                "id": "call_lookup",
                "type": "function",
                "function": {"name": "lookup", "arguments": '{"query":"value"}'},
            }
        ],
    }
    if include_content:
        message["content"] = None
    body = {
        **CHAT,
        "choices": [{"index": 0, "message": message, "finish_reason": "tool_calls"}],
    }
    h = make_client(lambda _: httpx.Response(200, json=body))
    tools = [{"type": "function", "function": {"name": "lookup"}}]
    response = await h.call(tools=tools)
    assert response.text is None
    assert response.finish_reason == "tool_calls"
    assert response.model == CHAT["model"]
    assert (response.input_tokens, response.output_tokens) == (12, 4)
    assert isinstance(response.body, Mapping)
    result_message = response.body["choices"][0]["message"]
    assert ("content" in result_message) is include_content
    assert result_message.get("content") is None
    assert result_message["tool_calls"][0] == message["tool_calls"][0]
    with pytest.raises(TypeError):
        result_message["tool_calls"][0]["function"]["arguments"] = "changed"
    assert len(h.requests) == 1
    assert json.loads(h.requests[0].content)["tools"] == tools


@pytest.mark.parametrize("include_content", [False, True], ids=["omitted", "null"])
async def test_refusal_optional_content(
    make_client: Factory, include_content: bool
) -> None:
    message: dict[str, Any] = {"role": "assistant", "refusal": "Cannot answer"}
    if include_content:
        message["content"] = None
    body = {
        **CHAT,
        "choices": [{"message": message, "finish_reason": "stop"}],
    }
    h = make_client(lambda _: httpx.Response(200, json=body))
    response = await h.call()
    assert response.text is None
    assert response.finish_reason == "stop"
    assert response.body["choices"][0]["message"]["refusal"] == "Cannot answer"


@pytest.mark.parametrize("content_form", ["omitted", "null", "empty_string"])
@pytest.mark.parametrize("reasoning_field", ["reasoning_content", "reasoning", "other"])
@pytest.mark.parametrize("output_tokens", [None, 0, 3])
async def test_nontext_output_success(
    make_client: Factory,
    content_form: str,
    reasoning_field: str,
    output_tokens: int | None,
) -> None:
    message: dict[str, Any] = {"role": "assistant", reasoning_field: "Synthetic output"}
    if content_form != "omitted":
        message["content"] = None if content_form == "null" else ""
    usage = {"prompt_tokens": 2}
    if output_tokens is not None:
        usage["completion_tokens"] = output_tokens
    body = {
        **CHAT,
        "usage": usage,
        "choices": [{"message": message, "finish_reason": "stop"}],
    }
    h = make_client(lambda _: httpx.Response(200, json=body))
    response = await h.call()
    assert response.text == ("" if content_form == "empty_string" else None)
    assert response.finish_reason == "stop"
    assert response.model == CHAT["model"]
    assert (response.input_tokens, response.output_tokens) == (2, output_tokens)
    result_message = response.body["choices"][0]["message"]
    assert dict(result_message) == message
    assert dict(response.body["usage"]) == body["usage"]
    with pytest.raises(TypeError):
        result_message[reasoning_field] = "changed"
    assert len(h.requests) == 1


@pytest.mark.parametrize("content_form", ["omitted", "null", "empty_string"])
@pytest.mark.parametrize("empty_answer", [{}, {"tool_calls": []}, {"refusal": ""}])
async def test_billed_empty_success(
    make_client: Factory, content_form: str, empty_answer: dict[str, Any]
) -> None:
    message = {"role": "assistant", **empty_answer}
    if content_form != "omitted":
        message["content"] = None if content_form == "null" else ""
    body = {
        **CHAT,
        "choices": [{"message": message, "finish_reason": "stop"}],
    }
    h = make_client(lambda _: httpx.Response(200, json=body))
    response = await h.call()
    assert response.text == ("" if content_form == "empty_string" else None)
    assert response.finish_reason == "stop"
    assert (response.input_tokens, response.output_tokens) == (12, 4)
    result_message = response.body["choices"][0]["message"]
    assert dict(result_message) == {
        key: () if value == [] else value for key, value in message.items()
    }
    assert response.body["usage"]["completion_tokens"] == 4
    with pytest.raises(TypeError):
        result_message["role"] = "changed"
    assert len(h.requests) == 1


@pytest.mark.parametrize("operation", ["chat", "systemone"])
async def test_missing_api_key(make_client: Factory, operation: str) -> None:
    h = make_client(api_key=None)
    with pytest.raises(ValueError, match="api_key"):
        await h.call(operation)
    assert not h.requests


@pytest.mark.parametrize("field", ["api_key", "admin_token"])
@pytest.mark.parametrize("value", ["", " a", "a\nb", "中文", 1])
async def test_key_validation(make_client: Factory, field: str, value: Any) -> None:
    with pytest.raises(ValueError) as exc:
        make_client(**{field: value})
    assert str(value) not in str(exc.value) or value == ""


@pytest.mark.parametrize(
    "url",
    [
        "relative",
        "ftp://gateway.test",
        "https://user:password@gateway.test",
        "https://gateway.test?key=x",
        "https://gateway.test/#secret",
    ],
)
async def test_unsafe_base_url(make_client: Factory, url: str) -> None:
    with pytest.raises(ValueError) as exc:
        make_client(base_url=url)
    assert url not in str(exc.value)


@pytest.mark.parametrize("field", ["project", "policy"])
@pytest.mark.parametrize(
    ("value", "expected"),
    [
        (" 项目 ", "项目"),
        ("a\tb", "a\tb"),
        ("\u0085\u3000命名\u00a0\u202f", "命名"),
        (" \v\f\nname\r\t", "name"),
        ("name\u200b", "name\u200b"),
    ],
)
@pytest.mark.parametrize("constructor", [True, False])
async def test_control_headers_use_go_trimspace_and_utf8_bytes(
    make_client: Factory, field: str, value: str, expected: str, constructor: bool
) -> None:
    h = make_client(**({field: value} if constructor else {}))
    await h.call(**({} if constructor else {field: value}))
    raw_headers = {name.lower(): value for name, value in h.requests[0].headers.raw}
    assert raw_headers[f"x-godwit-{field}".encode("ascii")] == expected.encode("utf-8")


async def test_identical_success_calls_are_not_cached(make_client: Factory) -> None:
    calls = 0

    def handle(request: httpx.Request) -> httpx.Response:
        nonlocal calls
        calls += 1
        body = {
            **CHAT,
            "choices": [{"message": {"content": str(calls)}, "finish_reason": "stop"}],
        }
        return httpx.Response(200, json=body)

    h = make_client(handle)
    assert (await h.call()).text == "1"
    assert (await h.call()).text == "2"
    assert len(h.requests) == calls == 2
