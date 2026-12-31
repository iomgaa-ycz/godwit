from __future__ import annotations

from typing import TYPE_CHECKING, cast

from ._budgets import MyBudgetsAnswer
from ._filters import filter_query
from ._models import JSONObject
from ._my import MyKey, MyKeysAnswer, MyProject, MyProjectsAnswer, MySourcesAnswer
from ._team import DisableKeyResult, nonempty

if TYPE_CHECKING:
    from ._client import AsyncClient, Client


class MyMethods:
    _client: Client

    def my_budgets(self) -> MyBudgetsAnswer:
        request = self._client._admin_request("my_budgets")
        return cast(MyBudgetsAnswer, self._client._send(request))

    def my_sources(self) -> MySourcesAnswer:
        request = self._client._admin_request("my_sources")
        return cast(MySourcesAnswer, self._client._send(request))

    def my_projects(self) -> MyProjectsAnswer:
        request = self._client._admin_request("my_projects")
        return cast(MyProjectsAnswer, self._client._send(request))

    def my_project(self, project: str) -> MyProject:
        request = self._client._admin_request(
            "my_project", path={"name": nonempty("project", project)}
        )
        return cast(MyProject, self._client._send(request))

    def my_calls(self, **filters: str | int | bool | None) -> JSONObject:
        request = self._client._admin_request(
            "my_calls", query=filter_query("my_calls", filters)
        )
        return cast(JSONObject, self._client._send(request))

    def my_calls_stats(self, **filters: str | int | bool | None) -> JSONObject:
        request = self._client._admin_request(
            "my_calls_stats", query=filter_query("my_calls_stats", filters)
        )
        return cast(JSONObject, self._client._send(request))

    def my_call(self, call: str) -> JSONObject:
        request = self._client._admin_request(
            "my_call", path={"id": nonempty("call", call)}
        )
        return cast(JSONObject, self._client._send(request))

    def my_keys(self, *, include_archived: bool | None = None) -> MyKeysAnswer:
        request = self._client._admin_request(
            "my_keys",
            query=filter_query("my_keys", {"include_archived": include_archived}),
        )
        return cast(MyKeysAnswer, self._client._send(request))

    def my_key(self, key_id: str) -> MyKey:
        request = self._client._admin_request(
            "my_key", path={"id": nonempty("key_id", key_id)}
        )
        return cast(MyKey, self._client._send(request))

    def disable_my_key(self, key_id: str) -> DisableKeyResult:
        request = self._client._admin_request(
            "disable_my_key", fields={"id": nonempty("key_id", key_id)}
        )
        return cast(DisableKeyResult, self._client._send(request))


class AsyncMyMethods:
    _client: AsyncClient

    async def my_budgets(self) -> MyBudgetsAnswer:
        request = self._client._admin_request("my_budgets")
        return cast(MyBudgetsAnswer, await self._client._send(request))

    async def my_sources(self) -> MySourcesAnswer:
        request = self._client._admin_request("my_sources")
        return cast(MySourcesAnswer, await self._client._send(request))

    async def my_projects(self) -> MyProjectsAnswer:
        request = self._client._admin_request("my_projects")
        return cast(MyProjectsAnswer, await self._client._send(request))

    async def my_project(self, project: str) -> MyProject:
        request = self._client._admin_request(
            "my_project", path={"name": nonempty("project", project)}
        )
        return cast(MyProject, await self._client._send(request))

    async def my_calls(self, **filters: str | int | bool | None) -> JSONObject:
        request = self._client._admin_request(
            "my_calls", query=filter_query("my_calls", filters)
        )
        return cast(JSONObject, await self._client._send(request))

    async def my_calls_stats(self, **filters: str | int | bool | None) -> JSONObject:
        request = self._client._admin_request(
            "my_calls_stats", query=filter_query("my_calls_stats", filters)
        )
        return cast(JSONObject, await self._client._send(request))

    async def my_call(self, call: str) -> JSONObject:
        request = self._client._admin_request(
            "my_call", path={"id": nonempty("call", call)}
        )
        return cast(JSONObject, await self._client._send(request))

    async def my_keys(self, *, include_archived: bool | None = None) -> MyKeysAnswer:
        request = self._client._admin_request(
            "my_keys",
            query=filter_query("my_keys", {"include_archived": include_archived}),
        )
        return cast(MyKeysAnswer, await self._client._send(request))

    async def my_key(self, key_id: str) -> MyKey:
        request = self._client._admin_request(
            "my_key", path={"id": nonempty("key_id", key_id)}
        )
        return cast(MyKey, await self._client._send(request))

    async def disable_my_key(self, key_id: str) -> DisableKeyResult:
        request = self._client._admin_request(
            "disable_my_key", fields={"id": nonempty("key_id", key_id)}
        )
        return cast(DisableKeyResult, await self._client._send(request))
