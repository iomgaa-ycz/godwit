package main

import "encoding/json"

var (
	callOutcomes   = []string{"success", "request_rejected", "refused", "result_invalid", "exhausted", "deadline_exceeded", "stalled", "internal_error", "canceled"}
	callCategories = []string{"transient", "source_dead", "request_rejected", "result_invalid"}
	callMarks      = []string{"pushback", "unreached", "skip_adapter", "empty_reply", "refused"}
	callNexts      = []string{"answered", "sub_attempt", "continued", "next_candidate", "new_round", "ended"}
	callWaitStages = []string{"admission", "rpm", "round", "quota_restore", "continuation", "project"}
	callSkips      = []string{"cooling", "model_cooling", "credential_locked", "breaker_open", "breaker_probing", "adapter_skipped", "adapter_missing", "adapter_failed", "translator_missing", "queue_full", "queue_wait", "rpm", "removed", "unusable", "breaker_gate"}
	callEnds       = []string{"success", "failure", "stopped", "internal_error", "unsupported"}
	callAdmissions = []string{"immediate", "queued", "rpm", "none"}
	callBreakers   = []string{"opened", "closed", "probe_returned"}
	callScopes     = []string{"account", "model", "until_credential_change"}
	callReasons    = []string{"rate_limit", "quota", "source_dead", "translation", "model_unserved", "other"}
	callStops      = []string{"answered", "cache_hit", "refused", "final_failure", "failure_limit", "retry_budget", "round_limit", "admission_full", "adapter_full", "wait_too_long", "no_candidates", "unsupported", "deadline", "stalled", "caller_gone", "internal_error"}

	adminMarks   = adminList(adminEnum(callMarks...))
	adminCooling = adminNullable(adminFields{
		"scope": adminEnum(callScopes...), "model": callText, "reason": adminEnum(callReasons...), "until": callTimeOrNull,
	}.check)
	callCategory = adminNullable(adminEnum(callCategories...))
	callNext     = adminNullable(adminEnum(callNexts...))
	callEnd      = adminNullable(adminEnum(callEnds...))

	adminCallPathItem = func(data json.RawMessage) bool {
		var head struct{ Kind string }
		if json.Unmarshal(data, &head) != nil {
			return false
		}
		switch head.Kind {
		case "attempt":
			return adminFields{
				"kind": adminEnum("attempt"), "from": callRecordTime, "to": callRecordTime, "count": callPositive, "account": callText, "model": callText,
				"status": callAnyStatus, "category": callCategory, "marks": adminMarks,
				"effect": adminNullable(adminFields{"cooldown": adminCooling, "breaker": adminNullable(adminEnum(callBreakers...))}.check),
				"next":   callNext,
			}.check(data)
		case "wait":
			return adminFields{"kind": adminEnum("wait"), "stage": adminEnum(callWaitStages...), "account": callText, "start": callRecordTime, "duration_ms": callOptional}.check(data)
		case "skip":
			return adminFields{
				"kind": adminEnum("skip"), "round": callCount, "reason": adminEnum(callSkips...), "cause": callText, "until": callTimeOrNull,
				"count": callPositive, "accounts": adminStringList,
			}.check(data)
		}
		return false
	}

	adminCallRowFields = eventFields(pricingCallFields, adminFields{
		"id": callID, "process_start": adminSnapshotAt, "started_at": callRecordTime, "ended_at": callTimeOrNull,
		"project": callText, "declared_project": callText, "key_id": callText, "session": callText, "call_kind": callText, "protocol": callText, "ingress": callText,
		"stream": callFlag, "cache_hit": callFlag, "direct_key": callFlag,
		"model": callText, "served_model": callText, "policy": callText, "policy_source": adminNullable(adminEnum("header", "model", "standard", "project")),
		"deadline_s": callOptionalMin, "deadline_source": adminNullable(adminEnum("header", "policy", "kind", "project")),
		"outcome": adminNullable(adminEnum(callOutcomes...)), "reason": adminNullable(adminEnum("retry_exhausted", "no_sources")), "code": callText,
		"stop": adminNullable(adminEnum(callStops...)), "status": callStatus,
		"segment":  adminNullable(adminEnum("first_try", "recovered", "not_recovered", "other", "undetermined")),
		"attempts": callCount, "failed_attempts": callCount, "blocked_failures": callOptional, "switches": callCount,
		"queued_ms": callCount, "waited_ms": callCount, "duration_ms": callCount,
		"usage": callUsage, "attempt_path": adminNullable(adminList(adminCallPathItem)), "account": callText,
		"events": adminNullable(adminList(adminFields{"id": adminScalar[string], "impact": adminScalar[string]}.check)),
		"phase":  adminNullable(adminEnum("queued", "waiting", "attempting")), "stage": adminNullable(adminEnum(callWaitStages...)), "phase_ms": callOptional,
		"next_attempt_at": callTimeOrNull,
		"last_failure": adminNullable(adminFields{
			"account": callText, "model": callText, "status": callAnyStatus, "category": callCategory, "marks": adminMarks, "at": callTimeOrNull,
		}.check),
	})

	adminCallAttemptRecord = adminFields{
		"seq": callCount, "round": callCount, "continues": callCount, "reasks": callCount,
		"sub": callFlag, "sent": callFlag, "probe": callFlag,
		"account": callText, "adapter": callText, "model": callText, "upstream_model": callText,
		"admission": adminNullable(adminEnum(callAdmissions...)), "stop_reason": callText, "category": callCategory,
		"breaker": adminNullable(adminEnum(callBreakers...)), "judge": callText, "status": callStatus, "start": callTimeOrNull,
		"end": callEnd, "next": callNext, "marks": adminMarks, "cooled": adminCooling,
		"usage": callUsage, "admission_wait_ms": callCount, "first_event_ms": callOptional, "generation_ms": callCount,
		"error": callText, "request_id": callText,
		"cost_micros": callMicros, "list_cost_micros": callMicros, "price_source": pricingAccount,
	}

	adminCallDetailFields = adminCallDetailChecks()
)

func adminCallDetailChecks() adminFields {
	return eventFields(adminCallRowFields, pricingRateFields, adminFields{
		"price_version": adminNullable(pricingVersion),
		"snapshot_at":   adminSnapshotAt, "message": callText, "upstream_error_body": adminNullable(callFlag),
		"sent_headers": adminNullable(callHeaders), "released_at": callTimeOrNull, "keepalives": callOptional, "retry_after_s": callOptionalMin,
		"attempt_records": adminNullable(adminList(adminCallAttemptRecord.check)),
		"waits": adminNullable(adminList(adminFields{
			"stage": adminEnum(callWaitStages...), "account": callText, "seq": callCount, "start": callTimeOrNull, "duration_ms": callOptional,
		}.check)),
		"skips": adminNullable(adminList(adminFields{
			"round": callCount, "account": callText, "model": callText, "reason": adminNullable(adminEnum(callSkips...)), "cause": callText, "until": callTimeOrNull,
		}.check)),
		"omitted_attempts": callOptional, "omitted_waits": callOptional, "omitted_skips": callOptional,
		"detail_available": callFlag,
		"stats": adminNullable(adminFields{
			"failed_attempts": callCount, "blocked_failures": callOptional, "switches": callCount, "queued_ms": callCount, "waited_ms": callCount,
		}.check),
		"summaries": adminNullable(callSummaryFields().check),
	})
}

var adminCallsFields = eventFields(pricingRateFields, adminFields{
	"snapshot_at": adminSnapshotAt,
	"window": adminFields{
		"from": adminSnapshotAt, "to": adminSnapshotAt, "requested_from": adminNullable(adminSnapshotAt), "period": callText, "clipped": callFlag,
	}.check,
	"total": callCount, "offset": callCount, "limit": callLimit, "rows": adminList(adminCallRowFields.check),
})
