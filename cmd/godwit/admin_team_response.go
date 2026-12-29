package main

import (
	"encoding/json"
	"math"
	"regexp"
	"unicode/utf8"
)

var teamTagShape = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func adminTextBetween(low, high int) adminCheck {
	return func(data json.RawMessage) bool {
		var text string
		if !adminScalar[string](data) || json.Unmarshal(data, &text) != nil {
			return false
		}
		length := utf8.RuneCountInString(text)
		return length >= low && length <= high
	}
}

func adminListOfAtLeast(floor int, check adminCheck) adminCheck {
	return func(data json.RawMessage) bool {
		var entries []json.RawMessage
		return adminList(check)(data) && json.Unmarshal(data, &entries) == nil && len(entries) >= floor
	}
}

func teamTags(data json.RawMessage) bool {
	var tags []string
	if !adminList(adminSourceTag)(data) || json.Unmarshal(data, &tags) != nil {
		return false
	}
	seen := map[string]bool{}
	for _, tag := range tags {
		if seen[tag] {
			return false
		}
		seen[tag] = true
	}
	return true
}

func teamMembershipFields(result string) adminFields {
	return adminFields{"user_id": adminScalar[string], "project": adminScalar[string], "result": adminEnum(result)}
}

var (
	adminOrigin    = adminEnum("config", "store")
	adminSourceTag = adminPattern(teamTagShape)

	teamText        = adminTextBetween(1, math.MaxInt)
	teamTexts       = adminList(teamText)
	teamNames       = adminNullable(adminListOfAtLeast(1, teamText))
	teamConcurrency = adminNullable(callInteger(0, 1000))
	teamQueueLimit  = adminNullable(callInteger(0, 10000))
	teamQueueWait   = adminNullable(callInteger(0, 3600))

	teamSourceAccess = adminFields{"all": adminScalar[bool], "source_tags": teamTags, "accounts": teamTexts}
	teamModelAccess  = adminFields{"all": adminScalar[bool], "models": teamTexts}

	teamDeletedFields = adminFields{"name": adminScalar[string], "result": adminEnum("deleted")}

	teamUserFields = adminFields{
		"id": teamText, "username": adminScalar[string], "role": adminEnum("admin", "member"), "status": adminEnum("active", "disabled"),
		"must_change_password": adminScalar[bool], "groups": adminStringList, "projects": adminStringList,
		"extra_sources": adminNullable(teamSourceAccess.check), "restrict_sources": adminNullable(teamSourceAccess.check),
		"extra_models": adminNullable(teamModelAccess.check), "restrict_models": adminNullable(teamModelAccess.check),
		"created_at": callRecordTime, "updated_at": callRecordTime,
	}
	teamGroupFields = adminFields{
		"name": adminPattern(teamTagShape), "description": adminTextBetween(0, 512),
		"source_access": teamSourceAccess.check, "model_access": teamModelAccess.check,
		"members":    adminList(adminFields{"user_id": teamText, "username": adminScalar[string]}.check),
		"created_at": callRecordTime, "updated_at": callRecordTime,
	}
	teamProjectFields = adminFields{
		"name": teamText, "origin": adminOrigin, "is_personal": adminScalar[bool],
		"policy": callText, "deadline": callText, "models": teamNames, "accounts": teamNames,
		"max_concurrency": teamConcurrency, "queue_limit": teamQueueLimit, "queue_wait_s": teamQueueWait,
		"members":    adminList(adminFields{"user_id": teamText, "username": adminScalar[string], "granted_at": callTimeOrNull}.check),
		"created_at": callTimeOrNull, "updated_at": callTimeOrNull,
	}

	keyNoProject   = adminNullable(adminEnum("allow", "reject", "personal"))
	keyBasicFields = adminFields{
		"id": teamText, "name": adminTextBetween(1, 128), "owner_id": teamText, "parent_id": callText, "origin": adminEnum("store"),
		"bound_project": callText, "projects": teamTexts, "no_project": keyNoProject,
		"model_access": adminNullable(teamModelAccess.check), "source_access": adminNullable(teamSourceAccess.check),
		"allowed_cidrs": teamTexts, "status": adminEnum("active", "disabled", "expired"),
		"created_at": callRecordTime, "expires_at": callTimeOrNull, "archived_at": callTimeOrNull,
	}
	teamKeyFields = eventFields(keyBasicFields, adminFields{
		"prefix": adminTextBetween(12, 12), "owner_username": adminScalar[string], "updated_at": callRecordTime,
	})
	keyDisabledFields = adminFields{"id": adminScalar[string], "result": adminEnum("disabled")}
)
