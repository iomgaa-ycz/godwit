package main

import (
	"bytes"
	"encoding/json"
	"regexp"
)

func adminPattern(shape *regexp.Regexp) adminCheck {
	return func(data json.RawMessage) bool {
		var text string
		return json.Unmarshal(data, &text) == nil && shape.MatchString(text)
	}
}

func adminAtLeast(floor uint64) adminCheck {
	return func(data json.RawMessage) bool {
		var value uint64
		return adminInteger(data) && json.Unmarshal(data, &value) == nil && value >= floor
	}
}

var (
	adminPositive = adminAtLeast(1)
	adminSlot     = adminEnum("ingress", "kind", "auth", "transform", "cache", "meter", "strategy", "upstream", "translator", "policy", "observer", "sink", "store", "api")
)

var (
	adminDurationShape = regexp.MustCompile(`^([0-9]+(\.[0-9]+)?(ns|µs|ms|s|m|h))+$`)
	adminLimitShape    = regexp.MustCompile(`^(unlimited|[0-9]+)$`)
	adminDuration      = adminPattern(adminDurationShape)
	adminLimit         = adminPattern(adminLimitShape)
	adminDeadline      = adminNullable(func(data json.RawMessage) bool {
		return adminDuration(data) || bytes.Equal(bytes.TrimSpace(data), []byte(`"none"`))
	})
	adminFailureRule = adminNullable(adminFields{"retry": adminScalar[bool], "count": adminScalar[bool], "max_failures": adminLimit}.check)
	adminPolicyTable = adminFields{
		"retry_budget": adminNullable(adminLimit), "max_rounds": adminNullable(adminLimit),
		"backoff_base": adminNullable(adminDuration), "backoff_max": adminNullable(adminDuration),
		"round_wait_max": adminNullable(func(data json.RawMessage) bool {
			return adminDuration(data) || bytes.Equal(bytes.TrimSpace(data), []byte(`"stall"`))
		}),
		"stall":    adminNullable(adminDuration),
		"deadline": adminDeadline,
		"fallback": adminNullable(adminScalar[bool]),
		"on_full":  adminNullable(adminEnum("end", "wait")),
		"pushback": adminFailureRule, "unreached": adminFailureRule, "transient": adminFailureRule,
		"source_dead": adminFailureRule, "request_rejected": adminFailureRule,
	}
	adminBudgetFields = adminFields{
		"records": adminPositive, "fragments": adminPositive, "associations": adminPositive, "summaries": adminPositive,
		"inflight": adminPositive, "detail_items": adminPositive, "edges": adminPositive, "hits": adminPositive,
		"groups": adminPositive, "output_bytes": adminPositive,
	}
	adminLastReload = adminNullable(adminFields{
		"results":      adminList(adminReloadSource),
		"watch_errors": adminList(adminScalar[string]),
		"at":           callRecordTime,
	}.check)
)

var (
	adminStatusFields = adminFields{
		"version": adminScalar[string], "process_start": adminSnapshotAt, "snapshot_at": adminSnapshotAt,
		"in_flight": adminInteger, "queued": adminInteger,
		"accounts": adminFields{
			"total": adminInteger, "callable": adminInteger, "needs_person": adminStringList,
		}.check,
		"models_without_callable": adminStringList, "running_projects": adminStringList,
		"last_reload": adminLastReload,
	}
	adminConfigFields = adminFields{
		"config_path": adminScalar[string], "accounts_dir": adminScalar[string], "listen": adminScalar[string],
		"models": adminList(adminFields{
			"model": adminScalar[string], "strategy": adminNullable(adminScalar[string]), "fallback": adminStringList,
			"policy": adminScalar[string], "policies": adminNullable(adminStringList),
		}.check),
		"policies": adminList(adminFields{
			"name": adminScalar[string], "base": adminNullable(adminScalar[string]), "builtin": adminScalar[bool],
			"plugin": adminNullable(adminScalar[string]), "table": adminPolicyTable.check,
		}.check),
		"projects": adminList(adminFields{
			"name": adminScalar[string], "source": adminEnum("config"), "policy": adminNullable(adminScalar[string]), "deadline": adminDeadline,
			"models":          adminNullable(adminStringList),
			"max_concurrency": adminNullable(adminInteger), "queue_limit": adminNullable(adminInteger), "queue_wait_s": adminNullable(adminInteger),
			"accounts": adminNullable(adminStringList),
		}.check),
		"keys": adminList(adminFields{
			"id": adminScalar[string], "projects": adminStringList, "byok": adminScalar[bool],
			"no_project": adminNullable(adminEnum("allow", "reject")), "source": adminScalar[string],
		}.check),
		"auth_plugins": adminStringList, "keys_listed": adminScalar[bool], "keys_complete": adminScalar[bool],
		"keys_error": adminNullable(adminEnum("no_service", "interface_mismatch", "failed")),
		"byok":       adminScalar[bool], "proxy_set": adminScalar[bool], "forward_all_headers": adminScalar[bool],
		"expose_account_headers": adminScalar[bool],
		"records":                adminFields{"detail_limit": adminAtLeast(2)}.check,
		"events": adminFields{
			"slow_first_token": adminFields{"enabled": adminScalar[bool], "threshold": adminDuration}.check,
			"merge_gap":        adminDuration, "running": adminScalar[bool], "budget": adminBudgetFields.check,
		}.check,
	}
	adminPluginsFields = adminFields{"slots": adminList(adminFields{
		"slot": adminSlot, "on_path": adminScalar[bool],
		"plugins": adminList(adminFields{"id": adminScalar[string], "builtin": adminScalar[bool], "enabled": adminScalar[bool]}.check),
	}.check)}
	adminCapabilityPermission = adminEnum(
		"accounts.manage", "accounts.read_all", "auth.change_own_password", "auth.manage_own_tokens",
		"calls.read_all", "calls.read_own", "gateway.read", "gateway.reload",
		"keys.manage_all", "keys.manage_own", "projects.manage", "projects.read_all",
		"projects.read_own", "sources.read_scoped", "team.manage",
	)
	adminCapabilitiesFields = adminFields{
		"initialized":          adminScalar[bool],
		"authenticated":        adminScalar[bool],
		"must_change_password": adminScalar[bool],
		"actor": adminNullable(adminFields{
			"id": adminScalar[string], "username": adminScalar[string], "role": adminEnum("admin", "member"),
		}.check),
		"features": adminFields{
			"ledger": adminScalar[bool], "events": adminScalar[bool], "team": adminScalar[bool],
			"pricing": adminScalar[bool], "budgets": adminScalar[bool],
		}.check,
		"permissions": adminList(adminCapabilityPermission),
	}
)
