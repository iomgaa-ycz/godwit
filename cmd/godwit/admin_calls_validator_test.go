package main

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

type callEdit struct {
	path, raw string
}

const callMoment = `"2026-01-01T23:00:00.010Z"`

var callRowPatch = []callEdit{
	{"attempt_path", `[{"kind":"attempt","from":@,"to":@,"count":1,"account":"a1","model":"m","status":429,"category":"transient","marks":["pushback"],"effect":{"cooldown":{"scope":"model","model":"m","reason":"rate_limit","until":@},"breaker":"opened"},"next":"next_candidate"},{"kind":"wait","stage":"rpm","account":"a1","start":@,"duration_ms":50},{"kind":"skip","round":0,"reason":"cooling","cause":"c","until":@,"count":2,"accounts":["a1","a2"]}]`},
	{"last_failure", `{"account":"a1","model":"m","status":429,"category":"transient","marks":["pushback"],"at":@}`},
}

var callDetailPatch = []callEdit{
	{"waits", `[{"stage":"rpm","account":"a1","seq":1,"start":@,"duration_ms":50}]`},
	{"skips", `[{"round":0,"account":"a1","model":"m","reason":"cooling","cause":"c","until":@}]`},
	{"attempt_records.0.cooled", `{"scope":"account","model":null,"reason":"quota","until":@}`},
	{"summaries", `{"attempts":{"buckets":[{"account":"a1","adapter":"up","model":"m","category":"transient","admission":"immediate","end":"failure","stop_reason":null,"marks":["pushback"],"status":429,"count":2,"first_seq":1,"last_seq":2,"first_at":@,"last_at":@,"truncated":false}],"overflow":{"count":0,"failed":0,"first_at":null,"last_at":null},"triggers":[{"seq":1,"account":"a1","model":"m","start":@,"truncated":false}],"trigger_overflow":0,"slowest":[{"seq":1,"account":"a1","model":"m","start":@,"first_event_ns":5,"end":"success","stop_reason":null,"truncated":false}],"slowest_overflow":0,"slowest_dropped_max_ns":0,"watchdog":[{"seq":1,"account":"a1","model":"m","start":@,"first_event_ns":5,"end":"success","stop_reason":null,"truncated":false}],"watchdog_overflow":0},"skips":{"buckets":[{"round":0,"account":"a1","reason":"cooling","cause":null,"count":1,"until_min":@,"until_max":@,"truncated":false}],"overflow":{"count":0,"until_min":null,"until_max":null}},"waits":{"buckets":[{"stage":"rpm","account":"a1","count":1,"total_ns":5,"max_ns":5,"first_at":@,"last_at":@,"truncated":false}],"overflow":{"stages":[{"stage":"rpm","count":1,"total_ns":5,"max_ns":5}]}}}`},
}

var callRowMutations = []callEdit{
	{"id", `null`},
	{"id", `"abc"`},
	{"id", `17`},
	{"stream", `"yes"`},
	{"stream", `null`},
	{"extra", `1`},
	{"usage", `{"x":1}`},
	{"stop", `"bogus"`},
	{"stop", `1`},
	{"status", `700`},
	{"status", `99`},
	{"status", `600`},
	{"status", `"200"`},
	{"started_at", `"2026-01-01T23:00:00.000000Z"`},
	{"started_at", `"2026-01-01T23:00:00Z"`},
	{"ended_at", `"2026-01-01T23:00:01.8Z"`},
	{"process_start", `"2026-01-01T22:00:00.123Z"`},
	{"attempts", `-1`},
	{"attempts", `1.5`},
	{"queued_ms", `"5"`},
	{"deadline_s", `0`},
	{"segment", `"bogus"`},
	{"outcome", `"bogus"`},
	{"phase", `"bogus"`},
	{"stage", `"bogus"`},
	{"phase_ms", `-1`},
	{"next_attempt_at", `"2026-01-01T23:00:00.1234Z"`},
	{"events", `[{"id":"a"}]`},
	{"events", `[{"id":"a","impact":"b","extra":1}]`},
	{"events", `{}`},
	{"usage.tokens.source", `"guessed"`},
	{"usage.tokens.value", `"42"`},
	{"usage.tokens.extra", `1`},
	{"usage.tokens.unit", `1`},
	{"attempt_path.0.extra", `1`},
	{"attempt_path.0.kind", `"bogus"`},
	{"attempt_path.0.count", `0`},
	{"attempt_path.0.count", `1.5`},
	{"attempt_path.0.from", `"2026-01-01T23:00:00.010000Z"`},
	{"attempt_path.0.to", `null`},
	{"attempt_path.0.status", `"429"`},
	{"attempt_path.0.category", `"bogus"`},
	{"attempt_path.0.next", `"bogus"`},
	{"attempt_path.0.marks", `["bogus"]`},
	{"attempt_path.0.marks", `null`},
	{"attempt_path.0.effect.extra", `1`},
	{"attempt_path.0.effect.breaker", `"bogus"`},
	{"attempt_path.0.effect.cooldown.scope", `"bogus"`},
	{"attempt_path.0.effect.cooldown.reason", `"bogus"`},
	{"attempt_path.0.effect.cooldown.until", `"2026-01-01T23:00:00Z"`},
	{"attempt_path.1.stage", `"bogus"`},
	{"attempt_path.1.extra", `1`},
	{"attempt_path.1.start", `"2026-01-01T23:00:00.010000Z"`},
	{"attempt_path.1.duration_ms", `-1`},
	{"attempt_path.2.reason", `"bogus"`},
	{"attempt_path.2.extra", `1`},
	{"attempt_path.2.count", `0`},
	{"attempt_path.2.round", `-1`},
	{"attempt_path.2.until", `"2026-01-01T23:00:00.010000Z"`},
	{"attempt_path.2.accounts", `[1]`},
	{"attempt_path.2.accounts", `null`},
	{"last_failure.at", `"2026-01-01T23:00:00.010000Z"`},
	{"last_failure.extra", `1`},
	{"last_failure.marks", `["bogus"]`},
	{"last_failure.category", `"bogus"`},
	{"last_failure.status", `"429"`},
}

var callDetailMutations = []callEdit{
	{"snapshot_at", `"2026-01-02T00:00:00.000Z"`},
	{"extra", `1`},
	{"detail_available", `null`},
	{"upstream_error_body", `"x"`},
	{"message", `1`},
	{"sent_headers", `{"X-Godwit-Test":99}`},
	{"sent_headers", `[]`},
	{"sent_headers", `{"X-Godwit-Test":null}`},
	{"retry_after_s", `0`},
	{"retry_after_s", `1.5`},
	{"keepalives", `-1`},
	{"released_at", `"2026-01-01T23:00:00.010000Z"`},
	{"omitted_attempts", `1.5`},
	{"omitted_waits", `-1`},
	{"omitted_skips", `"1"`},
	{"stats", `{}`},
	{"stats.extra", `1`},
	{"stats.switches", `-1`},
	{"attempt_records.0.extra", `1`},
	{"attempt_records.0.end", `"bogus"`},
	{"attempt_records.0.next", `"bogus"`},
	{"attempt_records.0.admission", `"bogus"`},
	{"attempt_records.0.breaker", `"bogus"`},
	{"attempt_records.0.category", `"bogus"`},
	{"attempt_records.0.status", `99`},
	{"attempt_records.0.status", `600`},
	{"attempt_records.0.start", `"2026-01-01T23:00:00.010000Z"`},
	{"attempt_records.0.first_event_ms", `1.5`},
	{"attempt_records.0.seq", `-1`},
	{"attempt_records.0.sub", `null`},
	{"attempt_records.0.marks", `["bogus"]`},
	{"attempt_records.0.usage", `null`},
	{"attempt_records.0.cooled.extra", `1`},
	{"attempt_records.0.cooled.reason", `"bogus"`},
	{"attempt_records.0.cooled.until", `"x"`},
	{"waits.0.stage", `"bogus"`},
	{"waits.0.extra", `1`},
	{"waits.0.seq", `-1`},
	{"waits.0.start", `"2026-01-01T23:00:00.010000Z"`},
	{"waits.0.duration_ms", `-1`},
	{"skips.0.reason", `"bogus"`},
	{"skips.0.extra", `1`},
	{"skips.0.until", `"2026-01-01T23:00:00.010000Z"`},
	{"skips.0.round", `-1`},
	{"summaries", `{"bogus":1}`},
	{"summaries", `{}`},
	{"summaries.extra", `1`},
	{"summaries.skips", `null`},
	{"summaries.attempts.extra", `1`},
	{"summaries.attempts.buckets", `null`},
	{"summaries.attempts.buckets.0.extra", `1`},
	{"summaries.attempts.buckets.0.status", `99`},
	{"summaries.attempts.buckets.0.status", `600`},
	{"summaries.attempts.buckets.0.count", `-1`},
	{"summaries.attempts.buckets.0.end", `"bogus"`},
	{"summaries.attempts.buckets.0.admission", `"bogus"`},
	{"summaries.attempts.buckets.0.marks", `["bogus"]`},
	{"summaries.attempts.buckets.0.truncated", `null`},
	{"summaries.attempts.buckets.0.first_at", `"2026-01-01T23:00:00.010000Z"`},
	{"summaries.attempts.overflow.extra", `1`},
	{"summaries.attempts.overflow.failed", `1.5`},
	{"summaries.attempts.triggers.0.start", `"x"`},
	{"summaries.attempts.triggers.0.extra", `1`},
	{"summaries.attempts.trigger_overflow", `-1`},
	{"summaries.attempts.slowest.0.end", `"bogus"`},
	{"summaries.attempts.slowest.0.first_event_ns", `-1`},
	{"summaries.attempts.watchdog.0.extra", `1`},
	{"summaries.attempts.slowest_dropped_max_ns", `null`},
	{"summaries.skips.buckets.0.reason", `"bogus"`},
	{"summaries.skips.buckets.0.until_min", `"2026-01-01T23:00:00.010000Z"`},
	{"summaries.skips.overflow.extra", `1`},
	{"summaries.waits.buckets.0.stage", `"bogus"`},
	{"summaries.waits.buckets.0.total_ns", `-1`},
	{"summaries.waits.overflow.extra", `1`},
	{"summaries.waits.overflow.stages.0.stage", `"bogus"`},
	{"summaries.waits.overflow.stages.0.count", `-1`},
	{"summaries.waits.overflow.stages.0.extra", `1`},
}

var callListMutations = []callEdit{
	{"snapshot_at", `"2026-01-02T00:00:00.000Z"`},
	{"extra", `1`},
	{"total", `-1`},
	{"offset", `1.5`},
	{"limit", `0`},
	{"limit", `501`},
	{"rows", `null`},
	{"rows.0", `1`},
	{"window.extra", `1`},
	{"window.from", `"2025-12-26T00:00:00.000Z"`},
	{"window.period", `1`},
	{"window.clipped", `null`},
	{"window.requested_from", `"x"`},
}

func callTree(t *testing.T, name string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../../api/admin/cases/" + name + ".json") //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	var shared struct{ Expect struct{ Body map[string]any } }
	if err := json.Unmarshal(raw, &shared); err != nil {
		t.Fatal(err)
	}
	return shared.Expect.Body
}

func callApply(t *testing.T, body map[string]any, prefix string, edits ...callEdit) map[string]any {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	root := map[string]any{}
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	for _, edit := range edits {
		var value any
		if err := json.Unmarshal([]byte(strings.ReplaceAll(edit.raw, "@", callMoment)), &value); err != nil {
			t.Fatalf("%s: %v", edit.raw, err)
		}
		steps := strings.Split(prefix+edit.path, ".")
		var current any = root
		for _, step := range steps[:len(steps)-1] {
			current = callStep(t, current, step)
		}
		last := steps[len(steps)-1]
		switch container := current.(type) {
		case map[string]any:
			container[last] = value
		case []any:
			index, err := strconv.Atoi(last)
			if err != nil || index >= len(container) {
				t.Fatalf("bad path %s", edit.path)
			}
			container[index] = value
		default:
			t.Fatalf("bad path %s", edit.path)
		}
	}
	return root
}

func callStep(t *testing.T, current any, step string) any {
	t.Helper()
	switch container := current.(type) {
	case map[string]any:
		if next, ok := container[step]; ok {
			return next
		}
	case []any:
		if index, err := strconv.Atoi(step); err == nil && index < len(container) {
			return container[index]
		}
	}
	t.Fatalf("bad path step %s", step)
	return nil
}

func callAccepts(check adminCheck, body map[string]any) bool {
	data, err := json.Marshal(body)
	return err == nil && check(data)
}

func TestCallValidatorsAcceptTheSharedBodies(t *testing.T) {
	detail := callApply(t, callTree(t, "call_detail-success"), "", append(append([]callEdit{}, callRowPatch...), callDetailPatch...)...)
	list := callApply(t, callTree(t, "calls-success"), "rows.0.", callRowPatch...)
	for name, body := range map[string]map[string]any{"call_detail-success": callTree(t, "call_detail-success"), "rich detail": detail} {
		if !callAccepts(adminCallDetailFields.check, body) {
			t.Errorf("%s rejected", name)
		}
	}
	for name, body := range map[string]map[string]any{"calls-success": callTree(t, "calls-success"), "rich list": list} {
		if !callAccepts(adminCallsFields.check, body) {
			t.Errorf("%s rejected", name)
		}
	}
}

func TestCallValidatorsRejectMutations(t *testing.T) {
	detail := callApply(t, callTree(t, "call_detail-success"), "", append(append([]callEdit{}, callRowPatch...), callDetailPatch...)...)
	list := callApply(t, callTree(t, "calls-success"), "rows.0.", callRowPatch...)
	reject := func(t *testing.T, check adminCheck, base map[string]any, prefix string, edit callEdit) {
		t.Helper()
		t.Run(prefix+edit.path+"="+edit.raw, func(t *testing.T) {
			if callAccepts(check, callApply(t, base, prefix, edit)) {
				t.Fatal("mutated body accepted")
			}
		})
	}
	for _, edit := range callRowMutations {
		reject(t, adminCallDetailFields.check, detail, "", edit)
		reject(t, adminCallsFields.check, list, "rows.0.", edit)
	}
	for _, edit := range callDetailMutations {
		reject(t, adminCallDetailFields.check, detail, "", edit)
	}
	for _, edit := range callListMutations {
		reject(t, adminCallsFields.check, list, "", edit)
	}
}
