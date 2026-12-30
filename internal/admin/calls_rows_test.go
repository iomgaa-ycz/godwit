package admin

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestEndedRowProjection(t *testing.T) {
	b := newRowBuilder(callsNow, callsMeasures)
	s := recoveredSummary()
	row := asMap(t, b.ended(s))
	for name, want := range map[string]any{
		"id": "17", "process_start": "2026-01-01T22:00:00.123456789Z", "started_at": "2026-01-01T23:00:00.000Z", "ended_at": "2026-01-01T23:00:01.830Z",
		"served_model": "m", "deadline_s": float64(90), "segment": "recovered", "attempts": float64(2), "failed_attempts": float64(1), "blocked_failures": float64(1), "switches": float64(1),
		"queued_ms": float64(5), "waited_ms": float64(0), "duration_ms": float64(1830), "status": float64(200), "account": "a2", "events": nil,
		"phase": nil, "stage": nil, "phase_ms": nil, "next_attempt_at": nil, "last_failure": nil, "declared_project": nil, "cache_hit": false,
	} {
		if got, _ := json.Marshal(row[name]); string(got) != mustJSON(t, want) {
			t.Errorf("%s = %s want %s", name, got, mustJSON(t, want))
		}
	}
	if len(row) != 48 {
		t.Fatalf("%d row keys %v", len(row), keysOf(row))
	}
	usage := row["usage"].(map[string]any)["tokens"].(map[string]any)
	if usage["unit"] != "token" || usage["source"] != "measured" || usage["value"] != float64(42) {
		t.Fatalf("usage %v", usage)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEndedRowEdgeValues(t *testing.T) {
	b := newRowBuilder(callsNow, callsMeasures)
	for _, tc := range []struct {
		deadline time.Duration
		want     any
	}{{0, nil}, {-time.Second, nil}, {500 * time.Millisecond, float64(1)}, {time.Second, float64(1)}, {1500 * time.Millisecond, float64(2)}, {time.Duration(1<<63 - 1), float64(9223372037)}} {
		s := firstTrySummary()
		s.Record.Call.Deadline = tc.deadline
		if got := asMap(t, b.ended(s))["deadline_s"]; got != tc.want {
			t.Errorf("deadline %v -> %v want %v", tc.deadline, got, tc.want)
		}
	}
	s := firstTrySummary()
	s.QueuedNS, s.WaitedNS = 999999, 1999999
	s.Record.At = s.Record.Call.Start.Add(1999999 * time.Nanosecond)
	row := asMap(t, b.ended(s))
	if row["queued_ms"] != float64(0) || row["waited_ms"] != float64(1) || row["duration_ms"] != float64(1) {
		t.Fatalf("not floored: %v %v %v", row["queued_ms"], row["waited_ms"], row["duration_ms"])
	}
	s = firstTrySummary()
	s.Record.Call.CallKind = "unmeasured"
	s.Record.Usage = contract.Usage{"tokens": {Value: 1, Source: contract.SourceEstimated}, "other": {Source: contract.SourceUnavailable}}
	usage := asMap(t, b.ended(s))["usage"].(map[string]any)
	if usage["tokens"].(map[string]any)["unit"] != nil || usage["other"].(map[string]any)["source"] != "unavailable" {
		t.Fatalf("usage %v", usage)
	}
	s = exhaustedSummary()
	if row := asMap(t, b.ended(s)); row["served_model"] != nil || row["account"] != nil {
		t.Fatalf("a failed call names a serving account: %v %v", row["served_model"], row["account"])
	}
	s = firstTrySummary()
	s.Record.AccountID = "a1"
	s.Record.Call.Attempts = append(s.Record.Call.Attempts, contract.AttemptRecord{Seq: 2, Account: "a1", Model: "m-later"})
	if row := asMap(t, b.ended(s)); row["served_model"] != "m-later" {
		t.Fatalf("served_model %v is not the answering attempt's candidate", row["served_model"])
	}
}

func TestHistoricalRowsKeepTheRetainedView(t *testing.T) {
	b := newRowBuilder(callsNow, callsMeasures)
	s := firstTrySummary()
	s.Exact, s.UnknownVersion = false, true
	s.Record.Call.Stats = &contract.CallStats{Version: 2}
	s.Attempts, s.FailedAttempts, s.BlockedFailures, s.Switches = 70, 1, 0, 0
	row := asMap(t, b.ended(s))
	if row["attempts"] != float64(70) || row["failed_attempts"] != float64(1) || row["segment"] != "recovered" {
		t.Fatalf("%v", row)
	}
	detail := asMap(t, b.endedDetail(s))
	if detail["stats"] != nil || detail["summaries"] != nil || detail["detail_available"] != true {
		t.Fatalf("unknown versions did not degrade: stats %v summaries %v", detail["stats"], detail["summaries"])
	}
	s = recoveredSummary()
	s.Record.Call.Summaries = &contract.CallSummaries{Version: 2}
	s.Exact = false
	if detail := asMap(t, b.endedDetail(s)); detail["stats"] != nil || detail["summaries"] != nil {
		t.Fatal("a summaries version mismatch must degrade both")
	}
}

func runningCall(mutate func(*ledgerapi.AdminCall)) ledgerapi.AdminCallDetail {
	c := ledgerapi.AdminCall{ID: "30", ProcessStart: callsProcessStart, Start: callsNow.Add(-time.Second), CallKind: "chat", Model: "m", Phase: ledgerapi.PhaseAttempting, Attempts: 1, Stats: &contract.CallStats{Version: 1}}
	if mutate != nil {
		mutate(&c)
	}
	return ledgerapi.AdminCallDetail{Call: c, Detail: true}
}

func TestRunningRowProjection(t *testing.T) {
	b := newRowBuilder(callsNow, callsMeasures)
	queued := runningCall(func(c *ledgerapi.AdminCall) {
		c.Phase, c.Stage, c.PhaseStart = ledgerapi.PhaseQueued, contract.WaitAdmission, callsNow.Add(-100*time.Millisecond)
		c.Account = "wait-target"
	})
	row := asMap(t, b.running(queued))
	if row["queued_ms"] != float64(100) || row["waited_ms"] != float64(0) || row["phase"] != "queued" || row["stage"] != "admission" || row["phase_ms"] != float64(100) || row["account"] != "wait-target" || row["served_model"] != nil {
		t.Fatalf("queued %v", row)
	}
	waiting := runningCall(func(c *ledgerapi.AdminCall) {
		c.Phase, c.Stage, c.PhaseStart = ledgerapi.PhaseWaiting, contract.WaitRound, callsNow.Add(-250*time.Millisecond)
		c.NextAttemptAt = callsNow.Add(time.Second)
		c.Stats = &contract.CallStats{Version: 1, WaitedNS: int64(50 * time.Millisecond)}
	})
	row = asMap(t, b.running(waiting))
	if row["waited_ms"] != float64(300) || row["queued_ms"] != float64(0) || row["next_attempt_at"] != "2026-01-02T00:00:01.123Z" || row["account"] != nil {
		t.Fatalf("waiting %v", row)
	}
	for _, name := range []string{"outcome", "reason", "code", "stop", "status", "segment", "ended_at", "blocked_failures", "declared_project"} {
		if row[name] != nil {
			t.Errorf("%s = %v want null", name, row[name])
		}
	}
	if row["cache_hit"] != false || len(row) != 48 {
		t.Fatalf("cache_hit %v keys %d", row["cache_hit"], len(row))
	}
	future := runningCall(func(c *ledgerapi.AdminCall) { c.Start = callsNow.Add(time.Hour) })
	if got := asMap(t, b.running(future))["duration_ms"]; got != float64(0) {
		t.Fatalf("future start gives duration %v", got)
	}
	attempting := runningCall(func(c *ledgerapi.AdminCall) { c.ServedModel, c.Account = "served", "acct" })
	row = asMap(t, b.running(attempting))
	if row["served_model"] != "served" || row["account"] != "acct" || row["phase_ms"] != float64(0) {
		t.Fatalf("attempting %v", row)
	}
	if row["attempt_path"] == nil {
		t.Fatal("a call with detail but no retained items must give [], not null")
	}
	plain := runningCall(nil)
	plain.Detail = false
	if asMap(t, b.running(plain))["attempt_path"] != nil {
		t.Fatal("a call without detail must give null")
	}
}

func TestStatsMatchTheRowFieldsAtTheSameInstant(t *testing.T) {
	b := newRowBuilder(callsNow, callsMeasures)
	check := func(name string, detail map[string]any) {
		t.Helper()
		stats := detail["stats"].(map[string]any)
		for _, k := range []string{"failed_attempts", "blocked_failures", "switches", "queued_ms", "waited_ms"} {
			if stats[k] != detail[k] {
				t.Errorf("%s: stats.%s = %v row %v", name, k, stats[k], detail[k])
			}
		}
	}
	check("ended", asMap(t, b.endedDetail(recoveredSummary())))
	queued := runningCall(func(c *ledgerapi.AdminCall) {
		c.Phase, c.Stage, c.PhaseStart = ledgerapi.PhaseQueued, contract.WaitAdmission, callsNow.Add(-100*time.Millisecond)
	})
	detail := asMap(t, b.runningDetail(queued, nil))
	check("queued", detail)
	if detail["queued_ms"] != float64(100) || detail["blocked_failures"] != nil || detail["stats"].(map[string]any)["blocked_failures"] != nil {
		t.Fatalf("queued %v", detail)
	}
	waiting := runningCall(func(c *ledgerapi.AdminCall) {
		c.Phase, c.Stage, c.PhaseStart = ledgerapi.PhaseWaiting, contract.WaitRound, callsNow.Add(-100*time.Millisecond)
	})
	detail = asMap(t, b.runningDetail(waiting, nil))
	check("waiting", detail)
	if detail["waited_ms"] != float64(100) {
		t.Fatalf("waited %v", detail["waited_ms"])
	}
}

func TestDetailFieldNullAndEmptyRules(t *testing.T) {
	b := newRowBuilder(callsNow, callsMeasures)
	want := 48 + 23
	ended := asMap(t, b.endedDetail(recoveredSummary()))
	if len(ended) != want {
		t.Fatalf("%d keys %v", len(ended), keysOf(ended))
	}
	running := runningDetailMap(t, b, runningCall(nil))
	if len(running) != want {
		t.Fatalf("%d keys %v", len(running), keysOf(running))
	}
	if ended["message"] != "private text" || ended["upstream_error_body"] != false || ended["retry_after_s"] != nil || ended["keepalives"] != float64(0) || ended["detail_available"] != true {
		t.Fatalf("ended %v", ended)
	}
	if ended["sent_headers"].(map[string]any)["X-Godwit-Account"] != "a2" {
		t.Fatal("sent headers lost")
	}
	s := exhaustedSummary()
	s.Record.Call.Message = ""
	s.Record.Call.SentHeaders = nil
	detail := asMap(t, b.endedDetail(s))
	if detail["message"] != nil || len(detail["sent_headers"].(map[string]any)) != 0 || detail["retry_after_s"] != float64(2) {
		t.Fatalf("exhausted %v %v %v", detail["message"], detail["sent_headers"], detail["retry_after_s"])
	}
	records := detail["attempt_records"].([]any)
	if first := records[0].(map[string]any); first["error"] != nil || first["request_id"] != nil || first["first_event_ms"] != nil || first["admission_wait_ms"] != float64(0) || first["marks"] == nil || first["usage"] == nil {
		t.Fatalf("attempt record %v", first)
	}
	for _, name := range []string{"outcome", "reason", "code", "status", "segment", "ended_at", "message", "upstream_error_body", "sent_headers", "released_at", "keepalives", "retry_after_s", "blocked_failures"} {
		if running[name] != nil {
			t.Errorf("running %s = %v want null", name, running[name])
		}
	}
	if running["detail_available"] != true || running["attempt_records"] == nil || running["waits"] == nil || running["skips"] == nil || running["omitted_attempts"] != float64(0) {
		t.Fatalf("running with detail %v", running)
	}
	plain := runningCall(nil)
	plain.Detail = false
	bare := runningDetailMap(t, b, plain)
	for _, name := range []string{"attempt_records", "waits", "skips", "omitted_attempts", "omitted_waits", "omitted_skips", "summaries"} {
		if bare[name] != nil {
			t.Errorf("detail without observer: %s = %v want null", name, bare[name])
		}
	}
	if bare["detail_available"] != false || bare["stats"] == nil {
		t.Fatalf("bare %v", bare)
	}
}

func runningDetailMap(t *testing.T, b rowBuilder, d ledgerapi.AdminCallDetail) map[string]any {
	t.Helper()
	return asMap(t, b.runningDetail(d, []callEvent{}))
}

func TestRunningDetailRecordsAndCurrentWait(t *testing.T) {
	b := newRowBuilder(callsNow, callsMeasures)
	next := contract.NextRound
	d := runningCall(nil)
	d.Attempts = []ledgerapi.AdminAttempt{
		{Seq: 1, Account: "a", Model: "m", Start: callsNow.Add(-time.Second), End: contract.AttemptFailure, Status: 429, Category: contract.Transient, Next: &next, FirstEvent: ptr(2 * time.Millisecond)},
		{Seq: 2, Account: "a", Model: "m", Start: callsNow.Add(-time.Millisecond)},
	}
	d.Waits = []ledgerapi.AdminWait{{Stage: contract.WaitRound, Account: "a", Seq: 1, Start: callsNow.Add(-500 * time.Millisecond), Duration: ptr(200 * time.Millisecond)}, {Stage: contract.WaitAdmission, Start: callsNow.Add(-time.Millisecond)}}
	d.Skips = []ledgerapi.AdminSkip{{Round: 0, Account: "b", Reason: contract.SkipCooling}}
	detail := runningDetailMap(t, b, d)
	records := detail["attempt_records"].([]any)
	open := records[1].(map[string]any)
	if open["end"] != nil || open["next"] != nil || open["status"] != nil || open["error"] != nil || open["request_id"] != nil || open["first_event_ms"] != nil {
		t.Fatalf("open attempt %v", open)
	}
	if first := records[0].(map[string]any); first["first_event_ms"] != float64(2) || first["status"] != float64(429) {
		t.Fatalf("closed attempt %v", first)
	}
	waits := detail["waits"].([]any)
	current := waits[1].(map[string]any)
	if current["duration_ms"] != nil || current["seq"] != float64(0) || waits[0].(map[string]any)["duration_ms"] != float64(200) {
		t.Fatalf("waits %v", waits)
	}
	if skip := detail["skips"].([]any)[0].(map[string]any); skip["until"] != nil || skip["reason"] != "cooling" {
		t.Fatalf("skip %v", skip)
	}
}

func TestSummariesProjection(t *testing.T) {
	at := callsNow.Add(-time.Hour)
	sum := &contract.CallSummaries{
		Version: 1,
		Attempts: contract.AttemptSummary{
			Buckets:  []contract.AttemptBucket{{Account: "a", Marks: contract.MarkBitPushback | contract.MarkBitRefused, Count: 2, FirstSeq: 3, LastSeq: 4, FirstAt: at, Truncated: true}, {Count: 1}},
			Triggers: []contract.TriggerRef{{Seq: 3, Account: "a"}}, Slowest: []contract.SlowCandidate{{Seq: 4, FirstEventNS: 5}}, Watchdog: []contract.SlowCandidate{},
		},
		Skips: contract.SkipSummary{Buckets: []contract.SkipBucket{{Round: 1, Reason: contract.SkipRPM, Count: 3, UntilMax: at}}},
		Waits: contract.WaitSummary{Buckets: []contract.WaitBucket{{Stage: contract.WaitRound, TotalNS: 7, MaxNS: 5, Count: 2}}, Overflow: contract.WaitOverflow{Stages: []contract.WaitStageTotal{{Stage: contract.WaitRPM, Count: 1}}}},
	}
	got := asMap(t, summariesOf(sum))
	if !slices.Equal(keysOf(got), []string{"attempts", "skips", "waits"}) {
		t.Fatalf("%v", keysOf(got))
	}
	attempts := got["attempts"].(map[string]any)
	wantKeys := []string{"buckets", "overflow", "slowest", "slowest_dropped_max_ns", "slowest_overflow", "trigger_overflow", "triggers", "watchdog", "watchdog_overflow"}
	if !slices.Equal(keysOf(attempts), wantKeys) {
		t.Fatalf("%v", keysOf(attempts))
	}
	first := attempts["buckets"].([]any)[0].(map[string]any)
	if !slices.Equal(toStrings(first["marks"].([]any)), []string{"pushback", "refused"}) || first["truncated"] != true || first["first_at"] == nil || first["last_at"] != nil || first["account"] != "a" || first["adapter"] != nil {
		t.Fatalf("bucket %v", first)
	}
	if second := attempts["buckets"].([]any)[1].(map[string]any); len(second["marks"].([]any)) != 0 || second["status"] != nil {
		t.Fatalf("empty bucket %v", second)
	}
	if got["waits"].(map[string]any)["buckets"].([]any)[0].(map[string]any)["total_ns"] != float64(7) {
		t.Fatal("wait totals")
	}
	if summariesOf(nil) != nil || summariesOf(&contract.CallSummaries{Version: 2}) != nil {
		t.Fatal("missing or unknown summaries must be null")
	}
}

func toStrings(in []any) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = v.(string)
	}
	return out
}
