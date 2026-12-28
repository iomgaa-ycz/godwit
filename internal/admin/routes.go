package admin

import "net/http"

func defaultRoutes() []route {
	read := func(pattern string, handle routeHandler, query ...queryParam) route {
		return route{Method: http.MethodGet, Pattern: routePrefix + pattern, Query: query, Handle: handle}
	}
	post := func(pattern string, handle routeHandler) route {
		return route{Method: http.MethodPost, Pattern: routePrefix + pattern, Handle: handle}
	}
	return []route{
		read("status", (*Handler).readStatus),
		read("config", (*Handler).readConfig),
		read("plugins", (*Handler).readPlugins),
		read("capabilities", (*Handler).readCapabilities),
		read("accounts", (*Handler).readAccounts),
		read("accounts/{id}", (*Handler).readAccount),
		read("counters", (*Handler).readCounters),
		read("presets", (*Handler).readPresets),
		read("calls", (*Handler).readCalls, callListParams()...),
		read("calls/stats", (*Handler).readCallStats, callStatsParams()...),
		read("calls/{id}", (*Handler).readCall),
		read("events", (*Handler).readEvents, eventListParams()...),
		read("events/{id}", (*Handler).readEvent),
		post("accounts/clear-cooldown", (*Handler).write),
		post("accounts/restore", (*Handler).write),
		post("accounts/refresh-models", (*Handler).write),
		post("accounts/create", (*Handler).write),
		post("accounts/update", (*Handler).write),
		post("accounts/delete", (*Handler).write),
		post("reload", (*Handler).write),
		post("codex/login/start", (*Handler).write),
		post("codex/login/relogin", (*Handler).write),
		post("codex/login/status", (*Handler).write),
		post("codex/login/cancel", (*Handler).write),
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
