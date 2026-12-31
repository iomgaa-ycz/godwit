package main

import (
	"bytes"
	"encoding/json"
	"math"
)

func adminListOfAtMost(ceiling int, check adminCheck) adminCheck {
	return func(data json.RawMessage) bool {
		var entries []json.RawMessage
		return adminList(check)(data) && json.Unmarshal(data, &entries) == nil && len(entries) <= ceiling
	}
}

func budgetLocked(data json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(data), []byte("false"))
}

var (
	budgetAmount = callInteger(0, 1<<53-1)
	budgetModels = adminNullable(adminListOfAtMost(20, teamText))

	budgetSharedFields = adminFields{
		"id": adminTextBetween(1, 64), "origin": adminOrigin, "managed_by": adminEnum("admin", "member"), "editable": budgetLocked,
		"project": callText, "model_pattern": callText, "matched_models": budgetModels, "matched_model_count": callOptional,
		"metric": adminEnum("list_cost", "tokens", "requests"), "cap": budgetAmount, "cap_currency": adminNullable(pricingCurrency),
		"cycle": adminEnum("hours", "day", "week", "month", "total"), "cycle_hours": adminNullable(callInteger(1, 168)), "enforce": callFlag,
		"cycle_start": callRecordTime, "cycle_end": callTimeOrNull, "counted_since": callRecordTime,
		"used": budgetAmount, "reserved": budgetAmount, "estimated": budgetAmount,
		"cap_reached": callFlag, "problem": adminNullable(adminEnum("pricing_unavailable", "currency_changed")),
	}
	budgetOwnFields = eventFields(budgetSharedFields, adminFields{
		"editable": callFlag, "key_id": callText, "note": callText, "target_missing": callFlag,
		"created_at": callTimeOrNull, "updated_at": callTimeOrNull,
		"unpriced_attempts": callCount, "would_reject_calls": callCount, "backfilling": callFlag,
	})
	budgetFields = eventFields(adminWithout(budgetOwnFields, "editable"), adminFields{
		"user_id": callText, "username": callText, "uncovered_aliases": budgetModels, "note": adminTextBetween(0, math.MaxInt),
	})

	budgetAnswerFields = eventFields(pricingRateFields, adminFields{
		"snapshot_at": adminSnapshotAt, "timezone": teamText, "unpriced": adminEnum("deny", "allow"),
		"token_weights": adminFields{
			"input": pricingDecimal, "output": pricingDecimal, "cache_read": pricingDecimal,
			"cache_write": pricingDecimal, "cache_write_1h": pricingDecimal,
		}.check,
	})
	adminBudgetsFields = eventFields(budgetAnswerFields, adminFields{
		"count_log": adminFields{
			"storage": adminEnum("file", "memory"), "write_errors": callCount, "last_error_at": callTimeOrNull, "failing_since": callTimeOrNull,
		}.check,
		"unpriced_models": adminList(adminFields{"model": teamText, "upstream_models": adminListOfAtLeast(1, teamText)}.check),
		"rules":           adminList(budgetFields.check),
	})
	myBudgetsFields = eventFields(budgetAnswerFields, adminFields{
		"own": adminList(budgetOwnFields.check), "shared": adminList(budgetSharedFields.check),
	})
)
