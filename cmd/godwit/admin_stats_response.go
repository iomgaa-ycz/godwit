package main

import (
	"encoding/json"
	"errors"
	"maps"
	"math"
	"slices"
)

func adminPositiveCounts(keys []string) adminCheck {
	return func(data json.RawMessage) bool {
		var values map[string]json.RawMessage
		if json.Unmarshal(data, &values) != nil || values == nil {
			return false
		}
		for key, value := range values {
			if (keys != nil && !slices.Contains(keys, key)) || !callPositive(value) {
				return false
			}
		}
		return true
	}
}

func adminKeyedCounts(keys ...string) adminCheck {
	fields := adminFields{}
	for _, key := range keys {
		fields[key] = callCount
	}
	return fields.check
}

func adminWaitMap(data json.RawMessage) bool {
	var values map[string]json.RawMessage
	if json.Unmarshal(data, &values) != nil || values == nil {
		return false
	}
	entry := adminFields{"count": callPositive, "total_ms": callCount, "median_ms": callOptional, "p95_ms": callOptional, "max_ms": callCount}
	for stage, value := range values {
		if !slices.Contains(callWaitStages, stage) || !entry.check(value) {
			return false
		}
	}
	return true
}

var (
	statsSegments = adminKeyedCounts("first_try", "recovered", "not_recovered", "other", "undetermined")

	statsBucket = adminFields{"from": adminSnapshotAt, "to": adminSnapshotAt, "calls": callPositive, "segments": statsSegments}

	statsMetrics = adminFields{
		"calls": callCount, "segments": statsSegments, "outcomes": adminPositiveCounts(callOutcomes), "codes": adminPositiveCounts(nil),
		"attempts": callCount, "failed_attempts": callCount, "blocked_failures": callCount, "blocked_by_category": adminPositiveCounts(callCategories),
		"switches": callCount, "switched_calls": callCount, "queued_calls": callCount, "waited_calls": callCount,
		"call_hours": statsHours, "sessions": callCount, "usage": callUsage,
		"waits_partial": callFlag, "last_call_at": callTimeOrNull,
	}

	memberStats = statsShape{
		bucket: eventFields(statsBucket, adminFields{"list_cost_micros": callMicros}),
		metrics: eventFields(statsMetrics, adminFields{
			"list_cost_micros": callMicros, "list_unpriced_calls": callOptional, "cost_missing_calls": callOptional,
		}),
	}
	adminStats = statsShape{
		bucket: eventFields(memberStats.bucket, adminFields{"cost_micros": callMicros}),
		metrics: eventFields(memberStats.metrics, adminFields{
			"cost_micros": callMicros, "failed_cost_micros": callMicros, "blocked_cost_micros": callMicros, "unpriced_calls": callOptional,
		}),
	}
)

type statsShape struct {
	bucket, metrics adminFields
}

func (s statsShape) answer() adminFields {
	return eventFields(pricingRateFields, adminFields{
		"snapshot_at": adminSnapshotAt,
		"window": adminFields{
			"from": adminSnapshotAt, "to": adminSnapshotAt, "requested_from": adminNullable(adminSnapshotAt), "period": callText, "clipped": callFlag,
		}.check,
		"bucket_ms": callInteger(60000, 1<<53),
		"total":     eventFields(s.metrics, adminFields{"waits": adminWaitMap}).check,
		"buckets":   adminList(s.bucket.check),
	})
}

func (s statsShape) group(data json.RawMessage) bool {
	var value map[string]json.RawMessage
	if json.Unmarshal(data, &value) != nil || value == nil {
		return false
	}
	fields := eventFields(s.metrics, adminFields{"key": callText, "buckets": adminList(s.bucket.check)})
	if _, ok := value["waits"]; ok {
		fields["waits"] = adminWaitMap
	}
	return fields.validObject(value)
}

func (s statsShape) result(value map[string]json.RawMessage) (int, error) {
	rest := maps.Clone(value)
	delete(rest, "groups")
	if groups, ok := value["groups"]; ok && !adminList(s.group)(groups) {
		return 1, errors.New("invalid call statistics groups")
	}
	if !s.answer().validObject(rest) {
		return 1, errors.New("invalid management response fields")
	}
	return 0, nil
}

func statsHours(data json.RawMessage) bool {
	var value float64
	return adminScalar[float64](data) && json.Unmarshal(data, &value) == nil && !math.Signbit(value) && !math.IsNaN(value) && !math.IsInf(value, 0)
}
