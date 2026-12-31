package godwit

import "context"

// TeamUsers lists every user with groups, shared projects and personal access
// settings.
func (a *Admin) TeamUsers(ctx context.Context) (*TeamUsers, error) {
	return read[TeamUsers](ctx, a, "team_users", nil)
}

// TeamUser returns one user by ID.
func (a *Admin) TeamUser(ctx context.Context, id string) (*TeamUser, error) {
	return readOne[TeamUser](ctx, a, "team_user", id)
}

// DisableUser disables a user. It permanently revokes every management token and
// every key of the user.
func (a *Admin) DisableUser(ctx context.Context, id string) (*TeamUser, error) {
	return write[TeamUser](ctx, a, "disable_user", named{"id", id}, nil)
}

// ChangeUserAccess changes the personal access settings of a user. A field left out
// stays as it is and [Null] removes it. At least one setting must be given.
func (a *Admin) ChangeUserAccess(ctx context.Context, request UserAccessRequest) (*TeamUser, error) {
	settings := request
	settings.ID = ""
	return change[TeamUser](ctx, a, "change_user_access", named{"ID", request.ID}, request, settings)
}

// TeamGroups lists every group.
func (a *Admin) TeamGroups(ctx context.Context) (*TeamGroups, error) {
	return read[TeamGroups](ctx, a, "team_groups", nil)
}

// TeamGroup returns one group by name.
func (a *Admin) TeamGroup(ctx context.Context, name string) (*TeamGroup, error) {
	return readOne[TeamGroup](ctx, a, "team_group", name)
}

// CreateGroup creates a group. Without SourceAccess the group grants no source;
// without ModelAccess it grants every model.
func (a *Admin) CreateGroup(ctx context.Context, request CreateGroupRequest) (*TeamGroup, error) {
	return write[TeamGroup](ctx, a, "create_group", named{"Name", request.Name}, request)
}

// UpdateGroup changes a group. A nil field stays as it is; none of them can be
// removed. Members replaces the whole list, and an empty list that is not nil takes
// every member out. At least one field besides Name must be given.
func (a *Admin) UpdateGroup(ctx context.Context, request UpdateGroupRequest) (*TeamGroup, error) {
	settings := request
	settings.Name = ""
	return change[TeamGroup](ctx, a, "update_group", named{"Name", request.Name}, request, settings)
}

// DeleteGroup deletes a group. Its members lose what only this group granted.
func (a *Admin) DeleteGroup(ctx context.Context, name string) (*DeleteGroupResult, error) {
	return write[DeleteGroupResult](ctx, a, "delete_group", named{"name", name}, nil)
}

// TeamProjects lists the projects of the configuration file, the stored projects and
// the personal projects of active users.
func (a *Admin) TeamProjects(ctx context.Context) (*TeamProjects, error) {
	return read[TeamProjects](ctx, a, "team_projects", nil)
}

// TeamProject returns one project by name. The name may hold a slash.
func (a *Admin) TeamProject(ctx context.Context, name string) (*TeamProject, error) {
	return readOne[TeamProject](ctx, a, "team_project", name)
}

// CreateProject creates a stored project. A nil setting is not set.
func (a *Admin) CreateProject(ctx context.Context, request ProjectSettingsRequest) (*TeamProject, error) {
	return write[TeamProject](ctx, a, "create_project", named{"Name", request.Name}, request)
}

// UpdateProject changes a stored project or a personal one. A setting left out stays
// as it is and [Null] removes it. At least one setting must be given.
func (a *Admin) UpdateProject(ctx context.Context, request UpdateProjectRequest) (*TeamProject, error) {
	settings := request
	settings.Name = ""
	return change[TeamProject](ctx, a, "update_project", named{"Name", request.Name}, request, settings)
}

// DeleteProject deletes a stored project with its memberships.
func (a *Admin) DeleteProject(ctx context.Context, name string) (*DeleteProjectResult, error) {
	return write[DeleteProjectResult](ctx, a, "delete_project", named{"name", name}, nil)
}

// GrantProjectMember makes a user a member of a shared project. Granting an existing
// membership succeeds and changes nothing.
func (a *Admin) GrantProjectMember(ctx context.Context, request ProjectMemberRequest) (*GrantMemberResult, error) {
	return member[GrantMemberResult](ctx, a, "grant_project_member", request)
}

// RevokeProjectMember ends the membership of a user in a shared project.
func (a *Admin) RevokeProjectMember(ctx context.Context, request ProjectMemberRequest) (*RevokeMemberResult, error) {
	return member[RevokeMemberResult](ctx, a, "revoke_project_member", request)
}

// TeamKeys lists the stored keys of every user, never the key itself. A nil filter
// means every owner without the disabled keys.
func (a *Admin) TeamKeys(ctx context.Context, filter *TeamKeysParams) (*TeamKeys, error) {
	return read[TeamKeys](ctx, a, "team_keys", filter)
}

// TeamKey returns one stored key by ID.
func (a *Admin) TeamKey(ctx context.Context, id string) (*TeamKey, error) {
	return readOne[TeamKey](ctx, a, "team_key", id)
}

// DisableKey disables a stored key and its child keys at once. It cannot be enabled
// again.
func (a *Admin) DisableKey(ctx context.Context, id string) (*DisableKeyResult, error) {
	return write[DisableKeyResult](ctx, a, "disable_key", named{"id", id}, nil)
}

func member[T any](ctx context.Context, a *Admin, operation string, request ProjectMemberRequest) (*T, error) {
	if request.UserID == "" {
		return nil, argumentError("UserID is required")
	}
	return write[T](ctx, a, operation, named{"Project", request.Project}, request)
}

// Budgets lists every team budget with its use in the running cycle, the weights of
// the standard tokens and the models without a list price. The weights are decimal
// text, never floating point numbers.
func (a *Admin) Budgets(ctx context.Context) (*BudgetsAnswer, error) {
	return read[BudgetsAnswer](ctx, a, "budgets", nil)
}
