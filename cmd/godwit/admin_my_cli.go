package main

var (
	mySourcesTable = adminTableShape{list: "sources", tail: []string{"summary"}, columns: []adminColumn{
		{header: "ID", field: "id"},
		{header: "PRESET", field: "preset"},
		{header: "SOURCE TAGS", field: "matched_source_tags"},
		{header: "MODELS", field: "models"},
		{header: "STATE", field: "state"},
		{header: "CALLABLE", field: "scoped_callable"},
		{header: "COOLDOWN", field: "cooldown_until"},
		{header: "BREAKER", field: "breaker_state"},
		{header: "ADMISSION ACTIVE", field: "admission.active"},
		{header: "ADMISSION QUEUED", field: "admission.queued"},
	}}
	myProjectsTable = adminTableShape{list: "projects", columns: []adminColumn{
		{header: "NAME", field: "name"},
		{header: "ORIGIN", field: "origin"},
		{header: "PERSONAL", field: "is_personal"},
		{header: "POLICY", field: "policy"},
		{header: "DEADLINE", field: "deadline"},
		{header: "MODELS", field: "models"},
		{header: "CONCURRENCY", field: "max_concurrency"},
		{header: "QUEUE LIMIT", field: "queue_limit"},
		{header: "QUEUE WAIT", field: "queue_wait_s"},
		{header: "CALLS", field: "own_summary.calls"},
		{header: "RECOVERED", field: "own_summary.recovered"},
		{header: "NOT RECOVERED", field: "own_summary.not_recovered"},
		{header: "LIST COST MICROS", field: "own_summary.list_cost_micros"},
	}}
	myCallsTable = adminTableShape{list: "rows", columns: []adminColumn{
		{header: "ID", field: "id"},
		{header: "STARTED", field: "started_at"},
		{header: "PROJECT", field: "project"},
		{header: "KEY", field: "key_id"},
		{header: "MODEL", field: "model"},
		{header: "ACCOUNT", field: "account"},
		{header: "OUTCOME", cell: outcomeCell},
		{header: "SEGMENT", field: "segment"},
		{header: "ATTEMPTS", field: "attempts"},
		{header: "DURATION", field: "duration_ms"},
		{header: "LIST COST MICROS", field: "list_cost_micros"},
	}}
	myKeysTable = adminTableShape{list: "keys", columns: []adminColumn{
		{header: "ID", field: "id"},
		{header: "NAME", field: "name"},
		{header: "PARENT", field: "parent_id"},
		{header: "BOUND PROJECT", field: "bound_project"},
		{header: "PROJECTS", field: "projects"},
		{header: "NO PROJECT", field: "no_project"},
		{header: "SOURCES", cell: accessCell("source_access")},
		{header: "MODELS", cell: accessCell("model_access")},
		{header: "REVOKED ENTRIES", field: "has_revoked_entries"},
		{header: "STATUS", field: "status"},
		{header: "EXPIRES", field: "expires_at"},
	}}
)
