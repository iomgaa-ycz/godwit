package admin

import "net/http"

func defaultRoutes() []route {
	read := func(permission, pattern string, handle routeHandler, query ...queryParam) route {
		return route{Method: http.MethodGet, Pattern: routePrefix + pattern, Query: query, Handle: handle, Permission: permission}
	}
	post := func(permission, pattern string, handle routeHandler) route {
		return route{Method: http.MethodPost, Pattern: routePrefix + pattern, Handle: handle, Permission: permission}
	}
	return []route{
		read("gateway.read", "status", (*Handler).readStatus),
		read("gateway.read", "config", (*Handler).readConfig),
		read("gateway.read", "plugins", (*Handler).readPlugins),
		{Method: http.MethodGet, Pattern: capabilitiesPath, Handle: (*Handler).readCapabilities, Open: true},
		read("accounts.read_all", "accounts", (*Handler).readAccounts),
		read("accounts.read_all", "accounts/{id}", (*Handler).readAccount),
		read("gateway.read", "counters", (*Handler).readCounters),
		read("gateway.read", "presets", (*Handler).readPresets),
		read("calls.read_all", "calls", (*Handler).readCalls, callListParams()...),
		read("calls.read_all", "calls/stats", (*Handler).readCallStats, callStatsParams()...),
		read("calls.read_all", "calls/{id}", (*Handler).readCall),
		read("accounts.read_all", "events", (*Handler).readEvents, eventListParams()...),
		read("accounts.read_all", "events/{id}", (*Handler).readEvent),
		post("accounts.manage", "accounts/clear-cooldown", (*Handler).write),
		post("accounts.manage", "accounts/restore", (*Handler).write),
		post("accounts.manage", "accounts/refresh-models", (*Handler).write),
		post("accounts.manage", "accounts/create", (*Handler).write),
		post("accounts.manage", "accounts/update", (*Handler).write),
		post("accounts.manage", "accounts/delete", (*Handler).write),
		post("gateway.reload", "reload", (*Handler).write),
		post("accounts.manage", "codex/login/start", (*Handler).write),
		post("accounts.manage", "codex/login/relogin", (*Handler).write),
		post("accounts.manage", "codex/login/status", (*Handler).write),
		post("accounts.manage", "codex/login/cancel", (*Handler).write),
		{Method: http.MethodPost, Pattern: myPasswordPath, Handle: (*Handler).changeMyPassword, Permission: "auth.change_own_password", BrowserOnly: true},
		read("auth.manage_own_tokens", "my/tokens", (*Handler).readMyTokens),
		{Method: http.MethodPost, Pattern: myTokensPath, Handle: (*Handler).createMyToken, Permission: "auth.manage_own_tokens", BrowserOnly: true},
		post("auth.manage_own_tokens", "my/tokens/revoke", (*Handler).revokeMyToken),
	}
}

var defaultTable = mustRouteTable(defaultRoutes())

func mustRouteTable(routes []route) *routeTable {
	table, err := newRouteTable(routes)
	if err != nil {
		panic("management route table is invalid")
	}
	return table
}
