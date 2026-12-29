package main

import (
	"encoding/json"
	"maps"
	"slices"
)

func adminWithout(fields adminFields, names ...string) adminFields {
	out := maps.Clone(fields)
	for _, name := range names {
		delete(out, name)
	}
	return out
}

var mySentHeaders = []string{
	"X-Godwit-Call-Id", "X-Godwit-Outcome", "X-Godwit-Policy", "X-Godwit-Model",
	"X-Godwit-Upstream-Model", "X-Godwit-Project", "X-Godwit-Account",
}

func myHeaders(data json.RawMessage) bool {
	var values map[string]json.RawMessage
	if !callHeaders(data) || json.Unmarshal(data, &values) != nil {
		return false
	}
	for name := range values {
		if !slices.Contains(mySentHeaders, name) {
			return false
		}
	}
	return true
}

var (
	mySourcesFields = adminFields{
		"snapshot_at": adminSnapshotAt,
		"summary":     adminFields{"total": callCount, "scoped_callable": callCount}.check,
		"sources": adminList(adminFields{
			"id": teamText, "preset": callText, "matched_source_tags": adminStringList, "models": adminStringList,
			"state": adminAccountFields["state"], "scoped_callable": adminScalar[bool], "cooldown_until": callTimeOrNull,
			"model_cooldowns": adminList(adminFields{"model": adminScalar[string], "until": callRecordTime}.check),
			"breaker_state":   adminBreakerState,
			"admission":       adminFields{"active": callCount, "queued": callCount}.check,
		}.check),
	}
	myProjectFields = adminFields{
		"name": teamText, "is_personal": adminScalar[bool], "origin": adminOrigin, "policy": callText, "deadline": callText,
		"max_concurrency": teamConcurrency, "queue_limit": teamQueueLimit, "queue_wait_s": teamQueueWait,
		"models": adminNullable(adminStringList),
		"own_summary": adminNullable(adminFields{
			"from": adminSnapshotAt, "to": adminSnapshotAt, "calls": callCount, "recovered": callCount, "not_recovered": callCount, "usage": callUsage,
		}.check),
	}
	myCallsFields = eventFields(adminCallsFields, adminFields{
		"rows": adminList(adminWithout(adminCallRowFields, "attempt_path", "events").check),
	})
	myCallDetailFields = eventFields(
		adminWithout(adminCallDetailFields, "attempt_path", "events", "message", "upstream_error_body", "skips", "omitted_skips", "summaries"),
		adminFields{
			"sent_headers":    adminNullable(myHeaders),
			"attempt_records": adminNullable(adminList(adminWithout(adminCallAttemptRecord, "adapter", "error", "request_id").check)),
		},
	)
	myKeyFields = eventFields(keyBasicFields, adminFields{"has_revoked_entries": adminScalar[bool]})
)
