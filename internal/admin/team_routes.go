package admin

import "net/http"

func teamRoutes() []route {
	access := []string{"extra_sources", "restrict_sources", "extra_models", "restrict_models"}
	group := []string{"description", "source_access", "model_access", "members"}
	project := []string{"policy", "deadline", "models", "accounts", "max_concurrency", "queue_limit", "queue_wait_s"}
	archived := spec("include_archived", queryBool)
	return []route{
		get("team.manage", "users", (*Handler).readUsers),
		get("team.manage", "users/{id}", (*Handler).readUser),
		browserPost("team.manage", "users", teamWrite("create_user", []string{"username", "role", "password"}, nil, (*Handler).createUser)),
		browserPost("team.manage", "users/role", teamWrite("change_user_role", []string{"id", "role"}, nil, (*Handler).changeUserRole)),
		browserPost("team.manage", "users/reset-password", teamWrite("reset_user_password", []string{"id", "password"}, nil, (*Handler).resetUserPassword)),
		browserPost("team.manage", "users/enable", teamWrite("enable_user", []string{"id", "password"}, nil, (*Handler).enableUser)),
		postAction("team.manage", "users/disable", teamWrite("disable_user", []string{"id"}, nil, (*Handler).disableUser)),
		postAction("team.manage", "users/access", teamWrite("change_user_access", []string{"id"}, access, (*Handler).changeUserAccess)),

		get("team.manage", "groups", (*Handler).readGroups),
		get("team.manage", "groups/{name}", (*Handler).readGroup),
		postAction("team.manage", "groups/create", teamWrite("create_group", []string{"name"}, group, (*Handler).createGroup)),
		postAction("team.manage", "groups/update", teamWrite("update_group", []string{"name"}, append([]string{"new_name"}, group...), (*Handler).updateGroup)),
		postAction("team.manage", "groups/delete", teamWrite("delete_group", []string{"name"}, nil, (*Handler).deleteGroup)),

		get("projects.read_all", "projects", (*Handler).readProjects),
		slashValues(get("projects.read_all", "projects/{name}", (*Handler).readProject)),
		postAction("projects.manage", "projects/create", teamWrite("create_project", []string{"name"}, project, (*Handler).createProject)),
		postAction("projects.manage", "projects/update", teamWrite("update_project", []string{"name"}, project, (*Handler).updateProject)),
		postAction("projects.manage", "projects/delete", teamWrite("delete_project", []string{"name"}, nil, (*Handler).deleteProject)),
		postAction("projects.manage", "projects/members/grant", teamWrite("grant_project_member", []string{"user_id", "project"}, nil, (*Handler).grantProject)),
		postAction("projects.manage", "projects/members/revoke", teamWrite("revoke_project_member", []string{"user_id", "project"}, nil, (*Handler).revokeProject)),

		get("keys.manage_all", "keys", (*Handler).readTeamKeys, spec("owner", queryString), archived),
		get("keys.manage_all", "keys/{id}", (*Handler).readTeamKey),
		browserPost("keys.manage_all", "keys", teamWrite("create_key", []string{"owner_id", "name"}, keyAccessFields, (*Handler).createTeamKey)),
		browserPost("keys.manage_all", "keys/derive", teamWrite("derive_key", []string{"parent_id", "name"}, keyAccessFields, (*Handler).deriveTeamKey)),
		browserPost("keys.manage_all", "keys/rotate", teamWrite("rotate_key", []string{"id"}, nil, (*Handler).rotateTeamKey)),
		browserPost("keys.manage_all", "keys/access", teamWrite("change_key_access", []string{"id"}, keyAccessFields, (*Handler).changeTeamKeyAccess)),
		postAction("keys.manage_all", "keys/disable", teamWrite("disable_key", []string{"id"}, nil, (*Handler).disableTeamKey)),
	}
}

func memberRoutes() []route {
	return []route{
		get("sources.read_scoped", "my/sources", (*Handler).readMySources),
		get("projects.read_own", "my/projects", (*Handler).readMyProjects),
		slashValues(get("projects.read_own", "my/projects/{name}", (*Handler).readMyProject)),
		get("calls.read_own", "my/calls", (*Handler).readMyCalls, myCallListParams()...),
		get("calls.read_own", "my/calls/stats", (*Handler).readMyCallStats, myCallStatsParams()...),
		get("calls.read_own", "my/calls/{id}", (*Handler).readMyCall),
		get("keys.manage_own", "my/keys", (*Handler).readMyKeys, spec("include_archived", queryBool)),
		get("keys.manage_own", "my/keys/{id}", (*Handler).readMyKey),
		browserPost("keys.manage_own", "my/keys", teamWrite("create_my_key", []string{"name"}, keyAccessFields, (*Handler).createMyKey)),
		browserPost("keys.manage_own", "my/keys/derive", teamWrite("derive_my_key", []string{"parent_id", "name"}, keyAccessFields, (*Handler).deriveMyKey)),
		browserPost("keys.manage_own", "my/keys/rotate", teamWrite("rotate_my_key", []string{"id"}, nil, (*Handler).rotateMyKey)),
		browserPost("keys.manage_own", "my/keys/narrow", teamWrite("narrow_my_key", []string{"id"}, keyAccessFields, (*Handler).narrowMyKey)),
		postAction("keys.manage_own", "my/keys/disable", teamWrite("disable_my_key", []string{"id"}, nil, (*Handler).disableMyKey)),
	}
}

func get(permission, pattern string, handle routeHandler, query ...queryParam) route {
	return route{Method: http.MethodGet, Pattern: routePrefix + pattern, Query: query, Handle: handle, Permission: permission}
}

func slashValues(r route) route {
	r.SlashValues = true
	return r
}

func postAction(permission, pattern string, handle routeHandler) route {
	return route{Method: http.MethodPost, Pattern: routePrefix + pattern, Handle: handle, Permission: permission}
}

func browserPost(permission, pattern string, handle routeHandler) route {
	return route{Method: http.MethodPost, Pattern: routePrefix + pattern, Handle: handle, Permission: permission, BrowserOnly: true}
}
