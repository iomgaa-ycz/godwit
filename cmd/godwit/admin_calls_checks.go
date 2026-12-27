package main

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"time"
)

var (
	callRecordShape = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{3}Z$`)
	callIDShape     = regexp.MustCompile(`^[0-9]{1,32}$`)

	callCount       = adminInteger
	callPositive    = callInteger(1, math.MaxFloat64)
	callLimit       = callInteger(1, 500)
	callStatus      = adminNullable(callInteger(100, 599))
	callAnyStatus   = adminNullable(adminSignedInteger)
	callOptional    = adminNullable(adminInteger)
	callOptionalMin = adminNullable(callPositive)
	callTimeOrNull  = adminNullable(callRecordTime)
	callText        = adminNullable(adminScalar[string])
	callFlag        = adminScalar[bool]
)

func callInteger(low, high float64) adminCheck {
	return func(data json.RawMessage) bool {
		var number json.Number
		if !adminInteger(data) || json.Unmarshal(bytes.TrimSpace(data), &number) != nil {
			return false
		}
		value, err := strconv.ParseFloat(string(number), 64)
		return err == nil && value >= low && value <= high
	}
}

func callMatch(shape *regexp.Regexp, parse bool) adminCheck {
	return func(data json.RawMessage) bool {
		var text string
		if json.Unmarshal(data, &text) != nil || !shape.MatchString(text) {
			return false
		}
		if !parse {
			return true
		}
		_, err := time.Parse(time.RFC3339Nano, text)
		return err == nil
	}
}

var (
	callRecordTime = callMatch(callRecordShape, true)
	callID         = callMatch(callIDShape, false)
)

func callBucketList(fields adminFields) adminCheck {
	return adminList(fields.check)
}

func callSummaryFields() adminFields {
	slow := adminFields{
		"seq": callCount, "account": callText, "model": callText, "start": callTimeOrNull, "first_event_ns": callCount,
		"end": adminNullable(adminEnum(callEnds...)), "stop_reason": callText, "truncated": callFlag,
	}
	return adminFields{
		"attempts": adminFields{
			"buckets": callBucketList(adminFields{
				"account": callText, "adapter": callText, "model": callText, "category": adminNullable(adminEnum(callCategories...)),
				"admission": adminNullable(adminEnum(callAdmissions...)), "end": adminNullable(adminEnum(callEnds...)),
				"stop_reason": callText, "marks": adminMarks, "status": callStatus, "count": callCount,
				"first_seq": callCount, "last_seq": callCount, "first_at": callTimeOrNull, "last_at": callTimeOrNull, "truncated": callFlag,
			}),
			"overflow": adminFields{"count": callCount, "failed": callCount, "first_at": callTimeOrNull, "last_at": callTimeOrNull}.check,
			"triggers": callBucketList(adminFields{
				"seq": callCount, "account": callText, "model": callText, "start": callTimeOrNull, "truncated": callFlag,
			}),
			"trigger_overflow": callCount, "slowest": callBucketList(slow), "slowest_overflow": callCount,
			"slowest_dropped_max_ns": callCount, "watchdog": callBucketList(slow), "watchdog_overflow": callCount,
		}.check,
		"skips": adminFields{
			"buckets": callBucketList(adminFields{
				"round": callCount, "account": callText, "reason": adminNullable(adminEnum(callSkips...)), "cause": callText,
				"count": callCount, "until_min": callTimeOrNull, "until_max": callTimeOrNull, "truncated": callFlag,
			}),
			"overflow": adminFields{"count": callCount, "until_min": callTimeOrNull, "until_max": callTimeOrNull}.check,
		}.check,
		"waits": adminFields{
			"buckets": callBucketList(adminFields{
				"stage": adminEnum(callWaitStages...), "account": callText, "count": callCount, "total_ns": callCount, "max_ns": callCount,
				"first_at": callTimeOrNull, "last_at": callTimeOrNull, "truncated": callFlag,
			}),
			"overflow": adminFields{"stages": callBucketList(adminFields{
				"stage": adminEnum(callWaitStages...), "count": callCount, "total_ns": callCount, "max_ns": callCount,
			})}.check,
		}.check,
	}
}

func callUsage(data json.RawMessage) bool {
	var values map[string]json.RawMessage
	if json.Unmarshal(data, &values) != nil || values == nil {
		return false
	}
	entry := adminFields{"value": adminScalar[float64], "unit": callText, "source": adminEnum("measured", "estimated", "unavailable")}
	for _, value := range values {
		if !entry.check(value) {
			return false
		}
	}
	return true
}

func callHeaders(data json.RawMessage) bool {
	var values map[string]json.RawMessage
	if json.Unmarshal(data, &values) != nil || values == nil {
		return false
	}
	for _, value := range values {
		if !adminScalar[string](value) {
			return false
		}
	}
	return true
}
