from __future__ import annotations

from typing import TYPE_CHECKING, Unpack, cast

from ._budgets import BudgetsAnswer
from ._filters import filter_query
from ._team import (
    DeleteGroupResult,
    DeleteProjectResult,
    DisableKeyResult,
    GrantMemberResult,
    GroupChanges,
    GroupSettings,
    ProjectSettings,
    RevokeMemberResult,
    TeamGroup,
    TeamGroups,
    TeamKey,
    TeamKeys,
    TeamProject,
    TeamProjects,
    TeamUser,
    TeamUsers,
    UserAccessChanges,
    create_group_body,
    create_project_body,
    member_body,
    nonempty,
    update_group_body,
    update_project_body,
    user_access_body,
)

if TYPE_CHECKING:
    from ._client import AsyncClient, Client


class TeamMethods:
    _client: Client

    def budgets(self) -> BudgetsAnswer:
        request = self._client._admin_request("budgets")
        return cast(BudgetsAnswer, self._client._send(request))

    def team_users(self) -> TeamUsers:
        request = self._client._admin_request("team_users")
        return cast(TeamUsers, self._client._send(request))

    def team_user(self, user_id: str) -> TeamUser:
        request = self._client._admin_request(
            "team_user", path={"id": nonempty("user_id", user_id)}
        )
        return cast(TeamUser, self._client._send(request))

    def disable_user(self, user_id: str) -> TeamUser:
        request = self._client._admin_request(
            "disable_user", fields={"id": nonempty("user_id", user_id)}
        )
        return cast(TeamUser, self._client._send(request))

    def change_user_access(
        self, user_id: str, **changes: Unpack[UserAccessChanges]
    ) -> TeamUser:
        request = self._client._admin_request(
            "change_user_access", fields=user_access_body(user_id, changes)
        )
        return cast(TeamUser, self._client._send(request))

    def team_groups(self) -> TeamGroups:
        request = self._client._admin_request("team_groups")
        return cast(TeamGroups, self._client._send(request))

    def team_group(self, group: str) -> TeamGroup:
        request = self._client._admin_request(
            "team_group", path={"name": nonempty("group", group)}
        )
        return cast(TeamGroup, self._client._send(request))

    def create_group(self, group: str, **settings: Unpack[GroupSettings]) -> TeamGroup:
        request = self._client._admin_request(
            "create_group", fields=create_group_body(group, settings)
        )
        return cast(TeamGroup, self._client._send(request))

    def update_group(self, group: str, **changes: Unpack[GroupChanges]) -> TeamGroup:
        request = self._client._admin_request(
            "update_group", fields=update_group_body(group, changes)
        )
        return cast(TeamGroup, self._client._send(request))

    def delete_group(self, group: str) -> DeleteGroupResult:
        request = self._client._admin_request(
            "delete_group", fields={"name": nonempty("group", group)}
        )
        return cast(DeleteGroupResult, self._client._send(request))

    def team_projects(self) -> TeamProjects:
        request = self._client._admin_request("team_projects")
        return cast(TeamProjects, self._client._send(request))

    def team_project(self, project: str) -> TeamProject:
        request = self._client._admin_request(
            "team_project", path={"name": nonempty("project", project)}
        )
        return cast(TeamProject, self._client._send(request))

    def create_project(
        self, project: str, **settings: Unpack[ProjectSettings]
    ) -> TeamProject:
        request = self._client._admin_request(
            "create_project", fields=create_project_body(project, settings)
        )
        return cast(TeamProject, self._client._send(request))

    def update_project(
        self, project: str, **changes: Unpack[ProjectSettings]
    ) -> TeamProject:
        request = self._client._admin_request(
            "update_project", fields=update_project_body(project, changes)
        )
        return cast(TeamProject, self._client._send(request))

    def delete_project(self, project: str) -> DeleteProjectResult:
        request = self._client._admin_request(
            "delete_project", fields={"name": nonempty("project", project)}
        )
        return cast(DeleteProjectResult, self._client._send(request))

    def grant_project_member(self, user_id: str, project: str) -> GrantMemberResult:
        request = self._client._admin_request(
            "grant_project_member", fields=member_body(user_id, project)
        )
        return cast(GrantMemberResult, self._client._send(request))

    def revoke_project_member(self, user_id: str, project: str) -> RevokeMemberResult:
        request = self._client._admin_request(
            "revoke_project_member", fields=member_body(user_id, project)
        )
        return cast(RevokeMemberResult, self._client._send(request))

    def team_keys(
        self, *, owner: str | None = None, include_archived: bool | None = None
    ) -> TeamKeys:
        request = self._client._admin_request(
            "team_keys",
            query=filter_query(
                "team_keys", {"owner": owner, "include_archived": include_archived}
            ),
        )
        return cast(TeamKeys, self._client._send(request))

    def team_key(self, key_id: str) -> TeamKey:
        request = self._client._admin_request(
            "team_key", path={"id": nonempty("key_id", key_id)}
        )
        return cast(TeamKey, self._client._send(request))

    def disable_key(self, key_id: str) -> DisableKeyResult:
        request = self._client._admin_request(
            "disable_key", fields={"id": nonempty("key_id", key_id)}
        )
        return cast(DisableKeyResult, self._client._send(request))


class AsyncTeamMethods:
    _client: AsyncClient

    async def budgets(self) -> BudgetsAnswer:
        request = self._client._admin_request("budgets")
        return cast(BudgetsAnswer, await self._client._send(request))

    async def team_users(self) -> TeamUsers:
        request = self._client._admin_request("team_users")
        return cast(TeamUsers, await self._client._send(request))

    async def team_user(self, user_id: str) -> TeamUser:
        request = self._client._admin_request(
            "team_user", path={"id": nonempty("user_id", user_id)}
        )
        return cast(TeamUser, await self._client._send(request))

    async def disable_user(self, user_id: str) -> TeamUser:
        request = self._client._admin_request(
            "disable_user", fields={"id": nonempty("user_id", user_id)}
        )
        return cast(TeamUser, await self._client._send(request))

    async def change_user_access(
        self, user_id: str, **changes: Unpack[UserAccessChanges]
    ) -> TeamUser:
        request = self._client._admin_request(
            "change_user_access", fields=user_access_body(user_id, changes)
        )
        return cast(TeamUser, await self._client._send(request))

    async def team_groups(self) -> TeamGroups:
        request = self._client._admin_request("team_groups")
        return cast(TeamGroups, await self._client._send(request))

    async def team_group(self, group: str) -> TeamGroup:
        request = self._client._admin_request(
            "team_group", path={"name": nonempty("group", group)}
        )
        return cast(TeamGroup, await self._client._send(request))

    async def create_group(
        self, group: str, **settings: Unpack[GroupSettings]
    ) -> TeamGroup:
        request = self._client._admin_request(
            "create_group", fields=create_group_body(group, settings)
        )
        return cast(TeamGroup, await self._client._send(request))

    async def update_group(
        self, group: str, **changes: Unpack[GroupChanges]
    ) -> TeamGroup:
        request = self._client._admin_request(
            "update_group", fields=update_group_body(group, changes)
        )
        return cast(TeamGroup, await self._client._send(request))

    async def delete_group(self, group: str) -> DeleteGroupResult:
        request = self._client._admin_request(
            "delete_group", fields={"name": nonempty("group", group)}
        )
        return cast(DeleteGroupResult, await self._client._send(request))

    async def team_projects(self) -> TeamProjects:
        request = self._client._admin_request("team_projects")
        return cast(TeamProjects, await self._client._send(request))

    async def team_project(self, project: str) -> TeamProject:
        request = self._client._admin_request(
            "team_project", path={"name": nonempty("project", project)}
        )
        return cast(TeamProject, await self._client._send(request))

    async def create_project(
        self, project: str, **settings: Unpack[ProjectSettings]
    ) -> TeamProject:
        request = self._client._admin_request(
            "create_project", fields=create_project_body(project, settings)
        )
        return cast(TeamProject, await self._client._send(request))

    async def update_project(
        self, project: str, **changes: Unpack[ProjectSettings]
    ) -> TeamProject:
        request = self._client._admin_request(
            "update_project", fields=update_project_body(project, changes)
        )
        return cast(TeamProject, await self._client._send(request))

    async def delete_project(self, project: str) -> DeleteProjectResult:
        request = self._client._admin_request(
            "delete_project", fields={"name": nonempty("project", project)}
        )
        return cast(DeleteProjectResult, await self._client._send(request))

    async def grant_project_member(
        self, user_id: str, project: str
    ) -> GrantMemberResult:
        request = self._client._admin_request(
            "grant_project_member", fields=member_body(user_id, project)
        )
        return cast(GrantMemberResult, await self._client._send(request))

    async def revoke_project_member(
        self, user_id: str, project: str
    ) -> RevokeMemberResult:
        request = self._client._admin_request(
            "revoke_project_member", fields=member_body(user_id, project)
        )
        return cast(RevokeMemberResult, await self._client._send(request))

    async def team_keys(
        self, *, owner: str | None = None, include_archived: bool | None = None
    ) -> TeamKeys:
        request = self._client._admin_request(
            "team_keys",
            query=filter_query(
                "team_keys", {"owner": owner, "include_archived": include_archived}
            ),
        )
        return cast(TeamKeys, await self._client._send(request))

    async def team_key(self, key_id: str) -> TeamKey:
        request = self._client._admin_request(
            "team_key", path={"id": nonempty("key_id", key_id)}
        )
        return cast(TeamKey, await self._client._send(request))

    async def disable_key(self, key_id: str) -> DisableKeyResult:
        request = self._client._admin_request(
            "disable_key", fields={"id": nonempty("key_id", key_id)}
        )
        return cast(DisableKeyResult, await self._client._send(request))
