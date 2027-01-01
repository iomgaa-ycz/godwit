package admin

import (
	"net/http"
	"slices"
)

func defaultRoutes() []route {
	return slices.Concat([]route{
		get("gateway.read", "status", (*Handler).readStatus),
		get("gateway.read", "config", (*Handler).readConfig),
		get("gateway.read", "plugins", (*Handler).readPlugins),
		{Method: http.MethodGet, Pattern: capabilitiesPath, Handle: (*Handler).readCapabilities, Open: true},
		get("accounts.read_all", "accounts", (*Handler).readAccounts),
		get("accounts.read_all", "accounts/{id}", (*Handler).readAccount),
		get("gateway.read", "counters", (*Handler).readCounters),
		get("gateway.read", "presets", (*Handler).readPresets),
		get("gateway.read", "pricing", (*Handler).readPricing),
		get("calls.read_all", "calls", (*Handler).readCalls, callListParams()...),
		get("calls.read_all", "calls/stats", (*Handler).readCallStats, callStatsParams()...),
		get("calls.read_all", "calls/{id}", (*Handler).readCall),
		browserGet("calls.read_all", "live/stream", (*Handler).readLiveStream),
		get("accounts.read_all", "events", (*Handler).readEvents, eventListParams()...),
		get("accounts.read_all", "events/{id}", (*Handler).readEvent),
		postAction("accounts.manage", "accounts/clear-cooldown", (*Handler).write),
		postAction("accounts.manage", "accounts/reset-breaker", (*Handler).write),
		postAction("accounts.manage", "accounts/restore", (*Handler).write),
		postAction("accounts.manage", "accounts/refresh-models", (*Handler).write),
		postAction("accounts.manage", "accounts/create", (*Handler).write),
		postAction("accounts.manage", "accounts/update", (*Handler).write),
		postAction("accounts.manage", "accounts/delete", (*Handler).write),
		postAction("gateway.reload", "reload", (*Handler).write),
		postAction("accounts.manage", "codex/login/start", (*Handler).write),
		postAction("accounts.manage", "codex/login/relogin", (*Handler).write),
		postAction("accounts.manage", "codex/login/status", (*Handler).write),
		postAction("accounts.manage", "codex/login/cancel", (*Handler).write),
		{Method: http.MethodPost, Pattern: myPasswordPath, Handle: (*Handler).changeMyPassword, Permission: "auth.change_own_password", BrowserOnly: true},
		get("auth.manage_own_tokens", "my/tokens", (*Handler).readMyTokens),
		{Method: http.MethodPost, Pattern: myTokensPath, Handle: (*Handler).createMyToken, Permission: "auth.manage_own_tokens", BrowserOnly: true},
		postAction("auth.manage_own_tokens", "my/tokens/revoke", (*Handler).revokeMyToken),
	}, teamRoutes(), memberRoutes())
}

var defaultTable = mustRouteTable(defaultRoutes())

func mustRouteTable(routes []route) *routeTable {
	table, err := newRouteTable(routes)
	if err != nil {
		panic("management route table is invalid")
	}
	return table
}
