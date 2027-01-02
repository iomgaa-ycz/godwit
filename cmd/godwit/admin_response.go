package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	admincontract "github.com/iomgaa-ycz/godwit/api/admin"
)

type adminCheck func(json.RawMessage) bool

type adminFields map[string]adminCheck

func (fields adminFields) validObject(value map[string]json.RawMessage) bool {
	if value == nil || len(value) != len(fields) {
		return false
	}
	for name, check := range fields {
		if !check(value[name]) {
			return false
		}
	}
	return true
}

func (fields adminFields) check(data json.RawMessage) bool {
	var value map[string]json.RawMessage
	return json.Unmarshal(data, &value) == nil && fields.validObject(value)
}

func adminScalar[T string | bool | float64 | uint64](data json.RawMessage) bool {
	var value T
	return !bytes.Equal(bytes.TrimSpace(data), []byte("null")) && json.Unmarshal(data, &value) == nil
}

func adminNullable(check adminCheck) adminCheck {
	return func(data json.RawMessage) bool {
		return bytes.Equal(bytes.TrimSpace(data), []byte("null")) || check(data)
	}
}

func adminList(check adminCheck) adminCheck {
	return func(data json.RawMessage) bool {
		var entries []json.RawMessage
		if json.Unmarshal(data, &entries) != nil || entries == nil {
			return false
		}
		for _, entry := range entries {
			if !check(entry) {
				return false
			}
		}
		return true
	}
}

func adminEnum(choices ...string) adminCheck {
	return func(data json.RawMessage) bool {
		var text string
		return json.Unmarshal(data, &text) == nil && slices.Contains(choices, text)
	}
}

func adminStatus(data json.RawMessage) bool {
	if !adminInteger(data) {
		return false
	}
	var number json.Number
	if json.Unmarshal(data, &number) != nil {
		return false
	}
	value, err := strconv.ParseFloat(string(number), 64)
	return err == nil && value <= 65535
}

var adminTimeShape = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?Z$`)

func adminTimestamp(data json.RawMessage) bool {
	var text string
	if json.Unmarshal(data, &text) != nil || !adminTimeShape.MatchString(text) {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, text)
	return err == nil
}

var adminSnapshotShape = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{9}Z$`)

func adminSnapshotAt(data json.RawMessage) bool {
	var text string
	if json.Unmarshal(data, &text) != nil || !adminSnapshotShape.MatchString(text) {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, text)
	return err == nil
}

func adminInteger(data json.RawMessage) bool {
	data = bytes.TrimSpace(data)
	var number json.Number
	if len(data) == 0 || data[0] == '"' || json.Unmarshal(data, &number) != nil || bytes.Equal(data, []byte("null")) {
		return false
	}
	text := string(number)
	mantissa, exponentText, hasExponent := strings.Cut(strings.ToLower(text), "e")
	negative := strings.HasPrefix(mantissa, "-")
	mantissa = strings.TrimPrefix(mantissa, "-")
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits := whole + fraction
	significant := strings.TrimRight(digits, "0")
	if significant == "" {
		return true
	}
	if negative {
		return false
	}
	exponent := 0
	if hasExponent {
		var err error
		exponent, err = strconv.Atoi(exponentText)
		if err != nil {
			return !strings.HasPrefix(exponentText, "-")
		}
	}
	required := len(fraction) - (len(digits) - len(significant))
	return exponent >= required
}

func adminSignedInteger(data json.RawMessage) bool {
	data = bytes.TrimSpace(data)
	var number json.Number
	if len(data) == 0 || data[0] == '"' || bytes.Equal(data, []byte("null")) || json.Unmarshal(data, &number) != nil {
		return false
	}
	_, err := strconv.ParseInt(string(number), 10, 64)
	return err == nil
}

func adminObject(data json.RawMessage) bool {
	var value map[string]json.RawMessage
	return json.Unmarshal(data, &value) == nil && value != nil
}

func adminStringList(data json.RawMessage) bool {
	return adminList(adminScalar[string])(data)
}

func adminQuota(data json.RawMessage) bool {
	var value map[string]json.RawMessage
	if json.Unmarshal(data, &value) != nil || value == nil {
		return false
	}
	if b, ok := value["balances"]; ok {
		if !adminList(adminFields{"currency": adminScalar[string], "total": adminScalar[string], "granted": adminScalar[string], "topped_up": adminScalar[string]}.check)(b) {
			return false
		}
		delete(value, "balances")
	}
	return adminQuotaFields.validObject(value)
}

var (
	adminErrorReasons, adminReasonsError = admincontract.ErrorReasons()

	adminTime        = adminNullable(adminTimestamp)
	adminQuotaFields = adminFields{
		"observed_at": adminTime,
		"windows": adminList(adminFields{
			"name": adminScalar[string], "used_percent": adminScalar[float64], "resets_at": adminTime,
			"span_seconds": adminNullable(func(data json.RawMessage) bool {
				var span float64
				return json.Unmarshal(data, &span) == nil && span > 0
			}),
		}.check),
	}
	adminBreakerState  = adminEnum("closed", "open", "half_open")
	adminBreakerFields = adminFields{
		"state": adminBreakerState, "open_until": adminTime,
		"consecutive_failures": adminInteger, "samples": adminInteger, "failures": adminInteger,
		"health": adminNullable(adminScalar[float64]),
	}
	adminDiscoveryFields = adminFields{
		"models":       adminNullable(adminList(adminScalar[string])),
		"fetched_at":   adminTime,
		"attempted_at": adminTime,
		"last_error": adminNullable(adminEnum("timeout", "internal", "connection", "redirect",
			"http_status", "invalid_response", "empty", "no_valid_names")),
		"last_error_status": adminNullable(adminStatus),
	}
	adminAccountFields = adminFields{
		"id": adminScalar[string], "adapter": adminScalar[string], "source_tags": adminList(adminSourceTag), "models": adminList(adminScalar[string]),
		"configured_models": adminList(adminScalar[string]),
		"auto_models":       adminScalar[bool],
		"exclude_models":    adminList(adminScalar[string]),
		"discovery":         adminNullable(adminDiscoveryFields.check),
		"generation":        adminInteger, "cooldown_until": adminTime, "credential_locked": adminScalar[bool],
		"model_cooldowns": adminList(adminFields{"model": adminScalar[string], "until": adminTime}.check),
		"quota":           adminNullable(adminQuota),
		"breaker":         adminBreakerFields.check,
		"admission":       adminFields{"active": adminInteger, "queued": adminInteger}.check,
		"limits": adminFields{
			"max_concurrency": adminInteger, "queue_limit": adminInteger, "queue_wait_seconds": adminInteger, "max_rpm": adminInteger,
		}.check,
		"weight": adminInteger, "priority": adminSignedInteger,
		"preset":    adminNullable(adminScalar[string]),
		"proxy_set": adminScalar[bool],
		"state": adminEnum("locked", "balance_exhausted", "quota_exhausted", "breaker_open", "half_open",
			"cooling", "low_balance", "quota_tight", "normal"),
		"state_reason": adminNullable(adminEnum("rate_limit", "quota", "source_dead", "translation", "model_unserved", "other",
			"credential_locked", "breaker", "balance_low", "balance_exhausted", "quota_tight", "quota_window")),
		"recovers_at": adminTime,
		"callable":    adminScalar[bool], "needs_person": adminScalar[bool], "can_restore_quota": adminScalar[bool],
	}
	adminDetailFields = adminAccountDetailFields()
	adminReloadSource = adminFields{
		"source": adminScalar[string], "result": adminEnum("applied", "skipped", "invalid", "refused", "failed"),
		"reason": adminNullable(func(data json.RawMessage) bool {
			var text string
			return adminScalar[string](data) && json.Unmarshal(data, &text) == nil && utf8.RuneCountInString(text) <= 512
		}),
	}.check
	adminReloadFields = adminFields{
		"results":      adminList(adminReloadSource),
		"watch_errors": adminList(adminScalar[string]),
	}
	adminWriteFields    = adminFields{"account": adminScalar[string], "result": adminEnum("applied"), "reload": adminReloadFields.check}
	adminErrorFields    = adminFields{"error": adminFields{"code": adminScalar[string], "message": adminScalar[string]}.check}
	adminLoginStarted   = adminFields{"session": adminScalar[string], "verification_url": adminScalar[string], "user_code": adminScalar[string], "expires_at": adminTimestamp}
	adminResponseFields = map[string]adminFields{
		"codex_login_start":   adminLoginStarted,
		"codex_login_relogin": adminLoginStarted,
		"create_account":      adminWriteFields,
		"update_account":      adminWriteFields,
		"delete_account":      adminWriteFields,
		"presets": {"presets": adminList(adminFields{
			"id": adminScalar[string], "adapter": adminScalar[string], "description": adminScalar[string], "settings": adminObject,
			"auth": adminEnum("key", "device_code"), "metering": adminEnum("quota", "balance", "none"),
			"suggested_models": adminStringList, "top_up_url": adminNullable(adminScalar[string]),
			"low_balance": adminNullable(adminFields{"amount": adminScalar[string], "currency": adminScalar[string]}.check),
			"group":       adminEnum("plan", "payg", "login"),
		}.check)},
		"accounts":     {"accounts": adminList(adminAccountFields.check), "discovery_storage": adminEnum("file", "memory"), "snapshot_at": adminSnapshotAt},
		"account":      adminDetailFields,
		"calls":        adminCallsFields,
		"calls_stats":  adminStats.answer(),
		"call_detail":  adminCallDetailFields,
		"events":       adminEventsFields,
		"event_detail": adminEventDetailFields,
		"refresh_models": {
			"account":   adminScalar[string],
			"result":    adminEnum("succeeded", "failed"),
			"discovery": adminDiscoveryFields.check,
		},
		"counters": {"counters": adminList(adminFields{
			"slot": adminScalar[string], "plugin": adminScalar[string], "event": adminScalar[string], "count": adminInteger,
		}.check)},
		"clear_cooldown": {
			"account":   adminScalar[string],
			"cleared":   adminFields{"account_cooldown": adminScalar[bool], "model_cooldowns": adminInteger}.check,
			"remaining": adminFields{"credential_locked": adminScalar[bool], "breaker": adminBreakerState, "breaker_open_until": adminTime}.check,
		},
		"reset_breaker": {
			"account": adminScalar[string], "reset": adminScalar[bool], "breaker": adminBreakerFields.check,
		},
		"restore": {
			"account": adminScalar[string],
			"result":  adminEnum("restored", "not_restored", "discarded", "uncertain", "adapter_error", "panic", "timeout"),
			"quota":   adminNullable(adminQuota),
		},
		"reload":       adminReloadFields,
		"status":       adminStatusFields,
		"config":       adminConfigFields,
		"plugins":      adminPluginsFields,
		"pricing":      adminPricingFields,
		"budgets":      adminBudgetsFields,
		"capabilities": adminCapabilitiesFields,
		"my_tokens": {"tokens": adminList(adminFields{
			"id": teamText, "prefix": adminTextBetween(12, 12), "name": adminTextBetween(1, 128),
			"permissions": adminList(adminCapabilityPermission),
			"created_at":  adminTimestamp, "expires_at": adminTime,
			"status": adminEnum("active", "revoked", "expired"),
		}.check)},
		"revoke_my_token":       {"id": adminScalar[string], "result": adminEnum("revoked")},
		"team_users":            {"users": adminList(teamUserFields.check)},
		"team_user":             teamUserFields,
		"disable_user":          teamUserFields,
		"change_user_access":    teamUserFields,
		"team_groups":           {"groups": adminList(teamGroupFields.check)},
		"team_group":            teamGroupFields,
		"create_group":          teamGroupFields,
		"update_group":          teamGroupFields,
		"delete_group":          teamDeletedFields,
		"team_projects":         {"projects": adminList(teamProjectFields.check)},
		"team_project":          teamProjectFields,
		"create_project":        teamProjectFields,
		"update_project":        teamProjectFields,
		"delete_project":        teamDeletedFields,
		"grant_project_member":  teamMembershipFields("granted"),
		"revoke_project_member": teamMembershipFields("revoked"),
		"team_keys":             {"keys": adminList(teamKeyFields.check)},
		"team_key":              teamKeyFields,
		"disable_key":           keyDisabledFields,
		"my_sources":            mySourcesFields,
		"my_projects":           {"projects": adminList(myProjectFields.check)},
		"my_project":            myProjectFields,
		"my_calls":              myCallsFields,
		"my_calls_stats":        memberStats.answer(),
		"my_call":               myCallDetailFields,
		"my_keys":               {"keys": adminList(myKeyFields.check)},
		"my_key":                myKeyFields,
		"my_budgets":            myBudgetsFields,
		"disable_my_key":        keyDisabledFields,
	}
)

func adminAccountDetailFields() adminFields {
	fields := adminFields{
		"snapshot_at": adminSnapshotAt,
		"file":        adminNullable(adminObject),
		"file_status": adminEnum("current", "changed", "missing", "unreadable", "invalid"),
	}
	for name, check := range adminAccountFields {
		fields[name] = check
	}
	return fields
}
