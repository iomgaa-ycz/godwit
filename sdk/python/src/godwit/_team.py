from __future__ import annotations

from collections.abc import Callable, Mapping, Sequence
from dataclasses import dataclass
from decimal import Decimal
from typing import Any, TypedDict

from ._budgets import budgets_answer
from ._gateway import sized_text
from ._models import (
    JSONObject,
    boolean,
    integer_range,
    listed,
    nullable,
    nullable_string,
    record_value,
    shape,
    source_tags,
    string_list,
    string_value,
    tag_name,
)

TEAM_ROUTES = {
    "budgets": ("GET", "/admin/v1/budgets"),
    "team_users": ("GET", "/admin/v1/users"),
    "team_user": ("GET", "/admin/v1/users/{id}"),
    "disable_user": ("POST", "/admin/v1/users/disable"),
    "change_user_access": ("POST", "/admin/v1/users/access"),
    "team_groups": ("GET", "/admin/v1/groups"),
    "team_group": ("GET", "/admin/v1/groups/{name}"),
    "create_group": ("POST", "/admin/v1/groups/create"),
    "update_group": ("POST", "/admin/v1/groups/update"),
    "delete_group": ("POST", "/admin/v1/groups/delete"),
    "team_projects": ("GET", "/admin/v1/projects"),
    "team_project": ("GET", "/admin/v1/projects/{name}"),
    "create_project": ("POST", "/admin/v1/projects/create"),
    "update_project": ("POST", "/admin/v1/projects/update"),
    "delete_project": ("POST", "/admin/v1/projects/delete"),
    "grant_project_member": ("POST", "/admin/v1/projects/members/grant"),
    "revoke_project_member": ("POST", "/admin/v1/projects/members/revoke"),
    "team_keys": ("GET", "/admin/v1/keys"),
    "team_key": ("GET", "/admin/v1/keys/{id}"),
    "disable_key": ("POST", "/admin/v1/keys/disable"),
}


class SourceAccess(TypedDict):
    all: bool
    source_tags: tuple[str, ...]
    accounts: tuple[str, ...]


class ModelAccess(TypedDict):
    all: bool
    models: tuple[str, ...]


class SourceAccessRequest(TypedDict, total=False):
    all: bool
    source_tags: Sequence[str]
    accounts: Sequence[str]


class ModelAccessRequest(TypedDict, total=False):
    all: bool
    models: Sequence[str]


class UserAccessChanges(TypedDict, total=False):
    extra_sources: SourceAccess | SourceAccessRequest | None
    restrict_sources: SourceAccess | SourceAccessRequest | None
    extra_models: ModelAccess | ModelAccessRequest | None
    restrict_models: ModelAccess | ModelAccessRequest | None


class GroupSettings(TypedDict, total=False):
    description: str
    source_access: SourceAccess | SourceAccessRequest
    model_access: ModelAccess | ModelAccessRequest
    members: Sequence[str]


class GroupChanges(GroupSettings, total=False):
    new_name: str


class ProjectSettings(TypedDict, total=False):
    policy: str | None
    deadline: str | None
    models: Sequence[str] | None
    accounts: Sequence[str] | None
    max_concurrency: int | None
    queue_limit: int | None
    queue_wait_s: int | None


class TeamUser(TypedDict):
    id: str
    username: str
    role: str
    status: str
    must_change_password: bool
    groups: tuple[str, ...]
    projects: tuple[str, ...]
    extra_sources: SourceAccess | None
    restrict_sources: SourceAccess | None
    extra_models: ModelAccess | None
    restrict_models: ModelAccess | None
    created_at: str
    updated_at: str


class TeamUsers(TypedDict):
    users: tuple[TeamUser, ...]


class TeamGroupMember(TypedDict):
    user_id: str
    username: str


class TeamGroup(TypedDict):
    name: str
    description: str
    source_access: SourceAccess
    model_access: ModelAccess
    members: tuple[TeamGroupMember, ...]
    created_at: str
    updated_at: str


class TeamGroups(TypedDict):
    groups: tuple[TeamGroup, ...]


class TeamProjectMember(TypedDict):
    user_id: str
    username: str
    granted_at: str | None


class TeamProject(TypedDict):
    name: str
    origin: str
    is_personal: bool
    policy: str | None
    deadline: str | None
    models: tuple[str, ...] | None
    accounts: tuple[str, ...] | None
    max_concurrency: int | None
    queue_limit: int | None
    queue_wait_s: int | None
    members: tuple[TeamProjectMember, ...]
    created_at: str | None
    updated_at: str | None


class TeamProjects(TypedDict):
    projects: tuple[TeamProject, ...]


class TeamKey(TypedDict):
    id: str
    prefix: str
    name: str
    owner_id: str
    owner_username: str
    parent_id: str | None
    origin: str
    bound_project: str | None
    projects: tuple[str, ...]
    no_project: str | None
    model_access: ModelAccess | None
    source_access: SourceAccess | None
    allowed_cidrs: tuple[str, ...]
    status: str
    created_at: str
    updated_at: str
    expires_at: str | None
    archived_at: str | None


class TeamKeys(TypedDict):
    keys: tuple[TeamKey, ...]


@dataclass(frozen=True)
class DeleteGroupResult:
    name: str
    result: str
    body: JSONObject


@dataclass(frozen=True)
class DeleteProjectResult:
    name: str
    result: str
    body: JSONObject


@dataclass(frozen=True)
class GrantMemberResult:
    user_id: str
    project: str
    result: str
    body: JSONObject


@dataclass(frozen=True)
class RevokeMemberResult:
    user_id: str
    project: str
    result: str
    body: JSONObject


@dataclass(frozen=True)
class DisableKeyResult:
    id: str
    result: str
    body: JSONObject


def nonempty(name: str, value: str) -> str:
    if not value:
        raise ValueError(f"{name} is required")
    return value


def request_value(value: Any) -> Any:
    if isinstance(value, Mapping):
        return {key: request_value(item) for key, item in value.items()}
    if isinstance(value, list | tuple):
        return [request_value(item) for item in value]
    return value


def request_fields(
    kind: str,
    allowed: frozenset[str],
    fields: Mapping[str, Any],
    *,
    change: bool = False,
) -> dict[str, Any]:
    unknown = set(fields) - allowed
    if unknown:
        raise ValueError(f"unknown {kind} field: {', '.join(sorted(unknown))}")
    if change and not fields:
        raise ValueError(f"at least one {kind} field is required")
    return {name: request_value(value) for name, value in fields.items()}


def user_access_body(user_id: str, changes: Mapping[str, Any]) -> dict[str, Any]:
    allowed = UserAccessChanges.__optional_keys__
    return {
        "id": nonempty("user_id", user_id),
        **request_fields("user access", allowed, changes, change=True),
    }


def create_group_body(group: str, settings: Mapping[str, Any]) -> dict[str, Any]:
    allowed = GroupSettings.__optional_keys__
    return {
        "name": nonempty("group", group),
        **request_fields("group", allowed, settings),
    }


def update_group_body(group: str, changes: Mapping[str, Any]) -> dict[str, Any]:
    allowed = GroupChanges.__optional_keys__
    return {
        "name": nonempty("group", group),
        **request_fields("group", allowed, changes, change=True),
    }


def create_project_body(project: str, settings: Mapping[str, Any]) -> dict[str, Any]:
    allowed = ProjectSettings.__optional_keys__
    return {
        "name": nonempty("project", project),
        **request_fields("project", allowed, settings),
    }


def update_project_body(project: str, changes: Mapping[str, Any]) -> dict[str, Any]:
    allowed = ProjectSettings.__optional_keys__
    return {
        "name": nonempty("project", project),
        **request_fields("project", allowed, changes, change=True),
    }


def member_body(user_id: str, project: str) -> dict[str, Any]:
    return {
        "user_id": nonempty("user_id", user_id),
        "project": nonempty("project", project),
    }


def unique_source_tags(value: Any) -> None:
    source_tags(value)
    if len(set(value)) != len(value):
        raise ValueError("expected different source tags")


def chosen_names(value: Any) -> None:
    names(value)
    if not value:
        raise ValueError("expected at least one name")


identifier = sized_text(1)
names = listed(identifier)
instant = nullable(record_value)
source_access = shape(
    {"all": boolean, "source_tags": unique_source_tags, "accounts": names}
)
model_access = shape({"all": boolean, "models": names})
PROJECT_LIMIT_FIELDS = {
    "max_concurrency": nullable(integer_range(0, Decimal(1000))),
    "queue_limit": nullable(integer_range(0, Decimal(10000))),
    "queue_wait_s": nullable(integer_range(0, Decimal(3600))),
}
KEY_FIELDS = {
    "id": identifier,
    "name": sized_text(1, 128),
    "owner_id": identifier,
    "parent_id": nullable_string,
    "origin": string_value,
    "bound_project": nullable_string,
    "projects": names,
    "no_project": nullable_string,
    "model_access": nullable(model_access),
    "source_access": nullable(source_access),
    "allowed_cidrs": names,
    "status": string_value,
    "created_at": record_value,
    "expires_at": instant,
    "archived_at": instant,
}
_user = shape(
    {
        "id": identifier,
        "username": string_value,
        "role": string_value,
        "status": string_value,
        "must_change_password": boolean,
        "groups": string_list,
        "projects": string_list,
        "extra_sources": nullable(source_access),
        "restrict_sources": nullable(source_access),
        "extra_models": nullable(model_access),
        "restrict_models": nullable(model_access),
        "created_at": record_value,
        "updated_at": record_value,
    }
)
_group = shape(
    {
        "name": tag_name,
        "description": sized_text(0, 512),
        "source_access": source_access,
        "model_access": model_access,
        "members": listed(shape({"user_id": identifier, "username": string_value})),
        "created_at": record_value,
        "updated_at": record_value,
    }
)
_project = shape(
    {
        "name": identifier,
        "origin": string_value,
        "is_personal": boolean,
        "policy": nullable_string,
        "deadline": nullable_string,
        "models": nullable(chosen_names),
        "accounts": nullable(chosen_names),
        **PROJECT_LIMIT_FIELDS,
        "members": listed(
            shape(
                {
                    "user_id": identifier,
                    "username": string_value,
                    "granted_at": instant,
                }
            )
        ),
        "created_at": instant,
        "updated_at": instant,
    }
)
_key = shape(
    {
        **KEY_FIELDS,
        "prefix": sized_text(12, 12),
        "owner_username": string_value,
        "updated_at": record_value,
    }
)
_deleted = shape({"name": string_value, "result": string_value})
_membership = shape(
    {"user_id": string_value, "project": string_value, "result": string_value}
)
key_disabled = shape({"id": string_value, "result": string_value})
TEAM_ANSWERS: dict[str, Callable[[Any], None]] = {
    "budgets": budgets_answer,
    "team_users": shape({"users": listed(_user)}),
    "team_user": _user,
    "disable_user": _user,
    "change_user_access": _user,
    "team_groups": shape({"groups": listed(_group)}),
    "team_group": _group,
    "create_group": _group,
    "update_group": _group,
    "delete_group": _deleted,
    "team_projects": shape({"projects": listed(_project)}),
    "team_project": _project,
    "create_project": _project,
    "update_project": _project,
    "delete_project": _deleted,
    "grant_project_member": _membership,
    "revoke_project_member": _membership,
    "team_keys": shape({"keys": listed(_key)}),
    "team_key": _key,
    "disable_key": key_disabled,
}
type TeamResult = (
    DeleteGroupResult
    | DeleteProjectResult
    | GrantMemberResult
    | RevokeMemberResult
    | DisableKeyResult
)
TEAM_RESULTS: dict[str, type[TeamResult]] = {
    "delete_group": DeleteGroupResult,
    "delete_project": DeleteProjectResult,
    "grant_project_member": GrantMemberResult,
    "revoke_project_member": RevokeMemberResult,
    "disable_key": DisableKeyResult,
}
