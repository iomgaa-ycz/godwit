from __future__ import annotations

import inspect
from typing import Any

import httpx
import pytest
from conftest import CHAT, Factory

import godwit


@pytest.mark.parametrize("status", [301, 302, 303, 307, 308])
@pytest.mark.parametrize("operation", ["chat", "systemone", "accounts", "reload"])
async def test_redirect_does_not_send_keys_to_another_address(
    make_client: Factory, status: int, operation: str
) -> None:
    h = make_client(
        lambda _: httpx.Response(
            status, headers={"Location": "https://other.invalid/stolen"}
        )
    )
    expected = (
        godwit.AdminError
        if operation in ("accounts", "reload")
        else godwit.RequestRejectedError
    )
    with pytest.raises(expected):
        await h.call(operation)
    assert len(h.requests) == 1
    assert h.requests[0].url.host == "gateway.test"
    assert not h.client._http.follow_redirects


@pytest.mark.parametrize("status", [429, 500, 503, 504])
async def test_failures_are_never_retried(make_client: Factory, status: int) -> None:
    h = make_client(lambda _: httpx.Response(status, headers={"Retry-After": "0"}))
    with pytest.raises(godwit.GodwitError):
        await h.call()
    assert len(h.requests) == 1


async def test_environment_proxy_is_not_consulted_with_default_transport(
    make_client: Factory, monkeypatch: pytest.MonkeyPatch
) -> None:
    sent: list[httpx.Request] = []
    constructors: list[dict[str, Any]] = []

    def handle(request: httpx.Request) -> httpx.Response:
        sent.append(request)
        return httpx.Response(200, json=CHAT)

    def transport(**kwargs: Any) -> httpx.MockTransport:
        constructors.append(kwargs)
        return httpx.MockTransport(handle)

    def forbidden_environment_read() -> dict[str, str | None]:
        raise AssertionError("httpx consulted environment proxies")

    monkeypatch.setenv("HTTP_PROXY", "http://proxy.invalid:12345")
    monkeypatch.setenv("HTTPS_PROXY", "http://proxy.invalid:12345")
    monkeypatch.setenv("ALL_PROXY", "http://proxy.invalid:12345")
    monkeypatch.setenv("NO_PROXY", "")
    monkeypatch.setattr("httpx._client.HTTPTransport", transport)
    monkeypatch.setattr("httpx._client.AsyncHTTPTransport", transport)
    monkeypatch.setattr(
        "httpx._client.get_environment_proxies", forbidden_environment_read
    )
    h = make_client(transport=None)
    assert not h.client._http._trust_env
    assert not h.client._http._mounts
    assert len(constructors) == 1 and constructors[0]["trust_env"] is False
    assert (await h.call()).text == "answer"
    assert len(sent) == 1 and sent[0].url.host == "gateway.test"


async def test_context_manager_closes_http_client(make_client: Factory) -> None:
    h = make_client()
    if isinstance(h.client, godwit.AsyncClient):
        async with h.client as client:
            assert client is h.client
            await h.call()
    else:
        with h.client as client:
            assert client is h.client
            await h.call()
    assert h.client._http.is_closed


async def test_public_signatures_match() -> None:
    for method in ("chat", "systemone"):
        assert inspect.signature(getattr(godwit.Client, method)) == inspect.signature(
            getattr(godwit.AsyncClient, method)
        )
    sync = inspect.signature(godwit.Client)
    asynchronous = inspect.signature(godwit.AsyncClient)
    assert sync.parameters.keys() == asynchronous.parameters.keys()
    for name in sync.parameters.keys() - {"transport"}:
        assert sync.parameters[name] == asynchronous.parameters[name]
