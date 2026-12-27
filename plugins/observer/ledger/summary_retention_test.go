package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func ledgerConfigRaw(dir string, extra string) json.RawMessage {
	quoted, _ := json.Marshal(dir)
	if extra == "" {
		return json.RawMessage(`{"dir":` + string(quoted) + `}`)
	}
	return json.RawMessage(`{"dir":` + string(quoted) + `,` + extra + `}`)
}

func TestConfigLineAndIndexLimits(t *testing.T) {
	dir := t.TempDir()
	for _, extra := range []string{
		`"max_line_mib":1`, `"max_line_mib":2`, `"max_line_mib":8`,
		`"index_max_mib":0`, `"index_max_mib":5`, `"index_max_mib":` + itoa(math.MaxInt>>20),
		`"Max_Line_MiB":3`, `"INDEX_MAX_MIB":4`,
	} {
		c, err := parse(ledgerConfigRaw(dir, extra))
		if err != nil {
			t.Fatalf("refused %s: %v", extra, err)
		}
		if c.MaxLineMiB < 1 || c.MaxLineMiB > 8 || c.IndexMaxMiB < 0 {
			t.Fatalf("accepted %s into %+v", extra, c)
		}
	}
	for _, extra := range []string{
		`"max_line_mib":null`, `"max_line_mib":1.5`, `"max_line_mib":"2"`, `"max_line_mib":true`, `"max_line_mib":-1`, `"max_line_mib":0`, `"max_line_mib":9`,
		`"index_max_mib":null`, `"index_max_mib":1.5`, `"index_max_mib":"0"`, `"index_max_mib":false`, `"index_max_mib":-1`,
		`"index_max_mib":` + itoa((math.MaxInt>>20)+1), `"unknown":1`,
		`"Max_Line_MiB":null`, `"MAX_LINE_MIB":null`, `"Index_Max_MiB":null`, `"INDEX_MAX_MIB":null`,
		`"max_line_mib":null,"max_line_mib":3`, `"Max_Line_MiB":null,"Max_Line_MiB":3`,
		`"index_max_mib":null,"index_max_mib":3`, `"Index_Max_MiB":null,"Index_Max_MiB":3`,
	} {
		if _, err := parse(ledgerConfigRaw(dir, extra)); err == nil {
			t.Fatalf("accepted %s", extra)
		}
	}
	if _, err := parse(json.RawMessage(string(ledgerConfigRaw(dir, "")) + ` {}`)); err == nil {
		t.Fatal("accepted trailing data")
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestActivateLogsTheLineLimitOnce(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(old) })
	s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 1000, MaxLineMiB: 1}, 1)
	if !strings.Contains(logs.String(), `"max_line_mib":1`) || !strings.Contains(logs.String(), `"detail_limit_max":"64"`) {
		t.Fatalf("enable log %s", logs.String())
	}
	logs.Reset()
	s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 1000, MaxLineMiB: 1}, 1)
	if logs.Len() != 0 {
		t.Fatalf("an already applied configuration logged again: %s", logs.String())
	}
	s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 1000, MaxLineMiB: 2}, 2)
	if logs.Len() != 0 {
		t.Fatalf("the default limits logged: %s", logs.String())
	}
	s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 1000, MaxLineMiB: 2, IndexMaxMiB: 1}, 3)
	if !strings.Contains(logs.String(), `"max_line_mib":2`) || !strings.Contains(logs.String(), `"detail_limit_max":"96"`) {
		t.Fatalf("enable log %s", logs.String())
	}
}

func TestZeroValueConfigUsesTwoMebibytes(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	if got := s.maxLine.Load(); got != 2<<20 {
		t.Fatalf("max line %d", got)
	}
}

func summaryRecord(id string, at time.Time) contract.Record {
	r := recordAt(id, at)
	r.Call.Attempts = []contract.AttemptRecord{{Seq: 1, Account: "a", Adapter: "up", Model: "m", End: contract.AttemptSuccess, Start: at}}
	r.Call.OmittedAttempts = 1
	r.Call.Stats = &contract.CallStats{Version: 1, FailedAttempts: 1, BlockedFailures: 1, Switches: 2, QueuedNS: 7, WaitedNS: 9}
	r.Call.Summaries = &contract.CallSummaries{
		Version: 1,
		Attempts: contract.AttemptSummary{
			Buckets: []contract.AttemptBucket{{
				Account: "b", Adapter: "up2", Model: "Other", Category: contract.Transient, Admission: contract.AdmissionRPM,
				End: contract.AttemptFailure, Marks: contract.MarkBitPushback, Status: 429, Count: 1,
				FirstSeq: 2, LastSeq: 2, FirstAt: at, LastAt: at,
			}},
			Triggers: []contract.TriggerRef{{Seq: 2, Account: "b", Model: "Other", Start: at}},
			Slowest:  []contract.SlowCandidate{{Seq: 2, Account: "b", Model: "Other", Start: at, FirstEventNS: 5, End: contract.AttemptFailure}},
			Watchdog: []contract.SlowCandidate{{Seq: 3, Account: "b", Model: "Other", Start: at, End: contract.AttemptStopped, StopReason: contract.StopWatchdog}},
		},
		Skips: contract.SkipSummary{Buckets: []contract.SkipBucket{{Round: 1, Account: "b", Reason: contract.SkipCooling, Cause: "quota", Count: 1, UntilMin: at, UntilMax: at}}},
		Waits: contract.WaitSummary{
			Buckets:  []contract.WaitBucket{{Stage: contract.WaitRound, Account: "b", Count: 2, TotalNS: int64(2 * time.Second), MaxNS: int64(time.Second), FirstAt: at, LastAt: at}},
			Overflow: contract.WaitOverflow{Stages: []contract.WaitStageTotal{{Stage: contract.WaitContinuation, Count: 3, TotalNS: int64(3 * time.Second), MaxNS: int64(2 * time.Second)}}},
		},
	}
	return r
}

func TestSummarizeDeepCopiesAndSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 1000000)
	scanned(t, s)
	now := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 600; i++ {
		s.ObserveRecord(context.Background(), summaryRecord("r"+itoa(i), now.Add(time.Duration(i)*time.Millisecond)))
	}
	first := query(t, s, ledgerapi.Request{Kind: "calls", Sort: "id"})
	if first.Total != 600 || len(first.Calls) == 0 {
		t.Fatalf("total %d", first.Total)
	}
	row := first.Calls[0]
	if !row.Exact || row.UnknownVersion || row.FailedAttempts != 1 || row.BlockedFailures != 1 || row.Switches != 2 || row.QueuedNS != 7 || row.WaitedNS != 9 {
		t.Fatalf("summary %+v", row)
	}
	if !reflect.DeepEqual(row.Record.Call.Summaries, summaryRecord("x", now).Call.Summaries) {
		t.Fatalf("summaries %+v", row.Record.Call.Summaries)
	}
	row.Record.Call.Summaries.Attempts.Buckets[0].Account = "mutated"
	row.Record.Call.Summaries.Waits.Overflow.Stages[0].Count = 99
	row.Record.Call.Stats.FailedAttempts = 99
	again := query(t, s, ledgerapi.Request{Kind: "calls", Sort: "id"})
	if again.Calls[0].Record.Call.Summaries.Attempts.Buckets[0].Account != "b" || again.Calls[0].Record.Call.Summaries.Waits.Overflow.Stages[0].Count != 3 || again.Calls[0].Record.Call.Stats.FailedAttempts != 1 {
		t.Fatalf("a query result changed the index: %+v", again.Calls[0].Record.Call.Summaries)
	}
	s.stop()
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	after := query(t, rebuilt, ledgerapi.Request{Kind: "calls", Sort: "id"})
	if after.Total != 600 || !after.Calls[0].Exact || !reflect.DeepEqual(after.Calls[0].Record.Call.Summaries, summaryRecord("x", now).Call.Summaries) {
		t.Fatalf("after restart %+v", after.Calls[0].Record.Call.Summaries)
	}
}

func TestSummaryVersionsAndUnknownRecords(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000000)
	scanned(t, s)
	now := time.Now().Truncate(time.Second)
	historical := recordAt("historical", now)
	historical.Call.Attempts[0].Category = contract.Transient
	historical.Call.Attempts = append(historical.Call.Attempts, contract.AttemptRecord{Account: "b", Model: "example", Adapter: "second", End: contract.AttemptSuccess})
	historical.Call.Waits = []contract.WaitRecord{{Stage: contract.WaitAdmission, Account: "a", Duration: 3 * time.Millisecond}, {Stage: contract.WaitRound, Duration: 5 * time.Millisecond}}
	s.ObserveRecord(context.Background(), historical)
	exact := summaryRecord("exact", now)
	s.ObserveRecord(context.Background(), exact)
	unknownStats := summaryRecord("unknown-stats", now)
	unknownStats.Call.Stats.Version = 2
	s.ObserveRecord(context.Background(), unknownStats)
	unknownSummaries := summaryRecord("unknown-summaries", now)
	unknownSummaries.Call.Summaries.Version = 2
	s.ObserveRecord(context.Background(), unknownSummaries)
	rows := query(t, s, ledgerapi.Request{Kind: "calls", Sort: "id"})
	if rows.Total != 4 || rows.Status.SkippedLines != 0 {
		t.Fatalf("rows %d skipped %d", rows.Total, rows.Status.SkippedLines)
	}
	byID := map[string]ledgerapi.Summary{}
	for _, row := range rows.Calls {
		byID[row.Record.CallID] = row
	}
	if row := byID["historical"]; row.Exact || row.UnknownVersion || row.FailedAttempts != 1 || row.BlockedFailures != 1 || row.Switches != 1 || row.QueuedNS != int64(3*time.Millisecond) || row.WaitedNS != int64(5*time.Millisecond) {
		t.Fatalf("historical %+v", row)
	}
	if row := byID["exact"]; !row.Exact || row.UnknownVersion {
		t.Fatalf("exact %+v", row)
	}
	for _, id := range []string{"unknown-stats", "unknown-summaries"} {
		row := byID[id]
		if row.Exact || !row.UnknownVersion || row.Record.Call.Stats != nil || row.Record.Call.Summaries != nil {
			t.Fatalf("%s %+v", id, row)
		}
		if row.FailedAttempts != 0 || row.BlockedFailures != 0 {
			t.Fatalf("%s consumed new statistics: %+v", id, row)
		}
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{Account: "b", Adapter: "up2"}}); got.Total != 1 || got.Calls[0].Record.CallID != "exact" {
		t.Fatalf("an unknown version's bucket answered a filter: %+v", got.Calls)
	}
	full := query(t, s, ledgerapi.Request{Kind: "call", CallID: "unknown-stats"})
	if full.Record == nil || full.Record.Call.Stats == nil || full.Record.Call.Stats.Version != 2 {
		t.Fatalf("the full record lost its version: %+v", full.Record)
	}
}

func TestFiltersReachBucketsOnlyOnExactRecords(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000000)
	scanned(t, s)
	now := time.Now().Truncate(time.Second)
	s.ObserveRecord(context.Background(), summaryRecord("exact", now))
	historical := summaryRecord("historical", now)
	historical.Call.Stats = nil
	s.ObserveRecord(context.Background(), historical)
	for _, tc := range []struct {
		name   string
		filter ledgerapi.Filter
		want   int
	}{
		{"every condition in one bucket", ledgerapi.Filter{Account: "b", Adapter: "up2", CandidateModel: "other", Category: "transient", Mark: "pushback", Admission: "rpm", UpstreamStatus: 429}, 1},
		{"two buckets each hold half", ledgerapi.Filter{Account: "a", Adapter: "up2"}, 0},
		{"account of the bucket, adapter of the retained attempt", ledgerapi.Filter{Account: "b", Adapter: "up"}, 0},
		{"unknown mark", ledgerapi.Filter{Account: "b", Mark: "nonsense"}, 0},
		{"failed attempts from the statistics", ledgerapi.Filter{FailedAttempts: boolPtr(true)}, 1},
		{"no failed attempts", ledgerapi.Filter{FailedAttempts: boolPtr(false)}, 1},
		{"skip reason in a bucket", ledgerapi.Filter{SkipReason: "cooling"}, 1},
		{"skip reason that is absent", ledgerapi.Filter{SkipReason: "rpm"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := query(t, s, ledgerapi.Request{Kind: "calls", Filter: tc.filter})
			if got.Total != tc.want {
				t.Fatalf("total %d want %d", got.Total, tc.want)
			}
		})
	}
}

func boolPtr(v bool) *bool { return &v }

func TestStatisticsMergeBucketsAndWaitOverflow(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000000)
	scanned(t, s)
	now := time.Now().Truncate(time.Second)
	s.ObserveRecord(context.Background(), summaryRecord("exact", now))
	total := query(t, s, ledgerapi.Request{Kind: "stats"}).Overall
	if total.Attempts != 2 || total.BlockedFailures != 1 {
		t.Fatalf("total %+v", total)
	}
	round := total.Waits[string(contract.WaitRound)]
	if round.Count != 2 || round.Total != 2*time.Second || round.Max != time.Second || round.Median != 0 || round.P95 != 0 {
		t.Fatalf("round waits %+v", round)
	}
	continuation := total.Waits[string(contract.WaitContinuation)]
	if continuation.Count != 3 || continuation.Total != 3*time.Second || continuation.Max != 2*time.Second || continuation.Median != 0 {
		t.Fatalf("overflow waits %+v", continuation)
	}
	accounts := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: "account"})
	if len(accounts.Groups) != 2 {
		t.Fatalf("account groups %+v", accounts.Groups)
	}
	for _, group := range accounts.Groups {
		switch group.Key {
		case "a":
			if group.Attempts != 1 || group.BlockedFailures != 0 || len(group.Waits) != 0 {
				t.Fatalf("account a %+v", group)
			}
		case "b":
			if group.Attempts != 1 || group.BlockedFailures != 1 {
				t.Fatalf("account b %+v", group)
			}
			if got := group.Waits[string(contract.WaitRound)]; got.Count != 2 || got.Total != 2*time.Second {
				t.Fatalf("account b waits %+v", got)
			}
			if _, ok := group.Waits[string(contract.WaitContinuation)]; ok {
				t.Fatalf("an account group took the overflow waits: %+v", group.Waits)
			}
		default:
			t.Fatalf("unexpected group %+v", group)
		}
	}
	waitAccounts := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: "wait_account"})
	if len(waitAccounts.Groups) != 1 || waitAccounts.Groups[0].Key != "b" || waitAccounts.Groups[0].BlockedFailures != 1 {
		t.Fatalf("wait account groups %+v", waitAccounts.Groups)
	}
	if _, ok := waitAccounts.Groups[0].Waits[string(contract.WaitContinuation)]; ok {
		t.Fatalf("a wait account group took the overflow waits: %+v", waitAccounts.Groups[0].Waits)
	}
	adapters := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: "adapter"}).Groups
	if len(adapters) != 2 {
		t.Fatalf("adapter groups %+v", adapters)
	}
	for _, group := range adapters {
		if len(group.Waits) != 0 || group.WaitsPartial {
			t.Fatalf("adapter group %s took waits it cannot attribute: %+v", group.Key, group)
		}
	}
	candidates := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: "candidate_model"}).Groups
	if len(candidates) != 2 {
		t.Fatalf("candidate_model groups %+v", candidates)
	}
	for _, group := range candidates {
		if got := group.Waits[string(contract.WaitContinuation)]; got.Count != 3 {
			t.Fatalf("candidate_model group %s did not take the overflow waits: %+v", group.Key, got)
		}
	}
}

func sizedBlock(size int, count int, last time.Time) *block {
	return &block{data: bytes.Repeat([]byte("x"), size), count: count, first: last, last: last, firstByDay: map[dayVersion]sourceSpan{}}
}

func TestIndexByteTrimDropsTheOldestBlock(t *testing.T) {
	const mib = 1 << 20
	older, newer := time.Unix(1, 0), time.Unix(2, 0)
	s := newStore(t, t.TempDir(), 1000000)
	scanned(t, s)
	x := owned(t, s)
	x.indexMaxMiB = 1
	x.blocks = []*block{sizedBlock(600<<10, 10, newer), sizedBlock(600<<10, 20, older)}
	x.calls = 30
	x.trim()
	if len(x.blocks) != 1 || x.blocks[0].last != newer || x.calls != 10 || !x.callsTrimmed || x.callsTrimmedCount != 20 || x.failures != 0 {
		t.Fatalf("blocks %d calls %d trimmed %v/%d", len(x.blocks), x.calls, x.callsTrimmed, x.callsTrimmedCount)
	}
	if !x.callFloor.After(older) {
		t.Fatalf("floor %s", x.callFloor)
	}
	x.trim()
	if x.callsTrimmedCount != 20 || x.failures != 0 {
		t.Fatalf("a second trim counted again: %d %d", x.callsTrimmedCount, x.failures)
	}
	x.blocks = []*block{sizedBlock(900<<10, 5, newer)}
	x.calls = 5
	x.trim()
	if len(x.blocks) != 1 || x.callsTrimmedCount != 20 || x.failures != 0 {
		t.Fatalf("a single block under the limit was dropped: %d blocks, %d failures", len(x.blocks), x.failures)
	}
	x.blocks = []*block{sizedBlock(mib+1, 7, newer)}
	x.calls = 7
	x.trim()
	if len(x.blocks) != 0 || x.calls != 0 || x.callsTrimmedCount != 27 || x.failures != 1 {
		t.Fatalf("an oversized single block stayed: %d blocks, %d calls, %d failures", len(x.blocks), x.calls, x.failures)
	}
	x.trim()
	if x.failures != 1 {
		t.Fatalf("the same block failed maintenance twice: %d", x.failures)
	}
	x.dirty = true
	s.flush()
	status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if !status.CallsTrimmed || status.CallsTrimmedCount != 27 || status.MaintenanceFailures != 1 {
		t.Fatalf("status %+v", status)
	}
}

func TestCountAndByteTrimsBothApply(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000000)
	scanned(t, s)
	x := owned(t, s)
	x.indexMaxCalls = 16
	x.indexMaxMiB = 1
	x.blocks = []*block{
		sizedBlock(700<<10, 6, time.Unix(1, 0)),
		sizedBlock(700<<10, 6, time.Unix(2, 0)),
		sizedBlock(700<<10, 6, time.Unix(3, 0)),
	}
	x.calls = 18
	x.trim()
	if len(x.blocks) != 1 || x.blocks[0].last != time.Unix(3, 0) || x.calls != 6 || x.callsTrimmedCount != 12 {
		t.Fatalf("blocks %d calls %d trimmed %d", len(x.blocks), x.calls, x.callsTrimmedCount)
	}
}

func TestMergeHistoryAndRescanKeepTheEvidence(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000000)
	scanned(t, s)
	history := emptyHistory(s)
	history.calls, history.callsTrimmed, history.callsTrimmedCount, history.failures, history.callFloor = 4, true, 5, 2, time.Unix(10, 0)
	if err := installWithin(t, s, history); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	failures := s.maintenanceFailures
	s.mu.Unlock()
	if x := owned(t, s); x.calls != 4 || x.callsTrimmedCount != 5 || !x.callsTrimmed || failures != 2 || !x.callFloor.Equal(time.Unix(10, 0)) {
		t.Fatalf("merged calls %d trimmed %d/%v failures %d floor %s", x.calls, x.callsTrimmedCount, x.callsTrimmed, failures, x.callFloor)
	}
	if _, err := s.scanBoundary(t.Context()); err != nil {
		t.Fatal(err)
	}
	if x := owned(t, s); x.callsTrimmed || x.callsTrimmedCount != 0 || x.calls != 0 {
		t.Fatalf("a rescan kept the evidence: %v %d %d", x.callsTrimmed, x.callsTrimmedCount, x.calls)
	}
}

func TestLineLimitReadsRaceWithReloadAndScan(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 1000000)
	scanned(t, s)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(old) })
	now := time.Now().Truncate(time.Second)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for version := uint64(2); version <= 200; version++ {
			s.activate(t.Context(), config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 1000000, MaxLineMiB: 1 + int(version%8)}, version)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			s.ObserveRecord(context.Background(), recordAt("r"+itoa(i), now))
		}
	}()
	for i := 0; i < 20; i++ {
		if err := s.scan(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	if got := s.maxLine.Load(); got < 1<<20 || got > 8<<20 {
		t.Fatalf("max line %d", got)
	}
}

func TestDetailLimitNinetySixFitsTheDefaultLineLimit(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 1000000)
	scanned(t, s)
	at := time.Now().UTC().Truncate(time.Second)
	r := recordAt("wide", at)
	r.Call.Attempts = nil
	for i := 1; i <= 96; i++ {
		r.Call.Attempts = append(r.Call.Attempts, contract.AttemptRecord{Seq: i, Account: "a", Adapter: "up", Model: "m", UpstreamModel: "m", End: contract.AttemptFailure, Category: contract.Transient, Error: strings.Repeat("e", 2000), RequestID: strings.Repeat("r", 512), Start: at})
		r.Call.Waits = append(r.Call.Waits, contract.WaitRecord{Stage: contract.WaitRound, Account: "a", Start: at, Duration: time.Millisecond})
		r.Call.Skips = append(r.Call.Skips, contract.SkipRecord{Round: 1, Account: "a", Model: "m", Reason: contract.SkipCooling, Cause: strings.Repeat("c", 128), Until: at})
	}
	r.Call.Stats = &contract.CallStats{Version: 1, FailedAttempts: 96, BlockedFailures: 96, Switches: 0}
	r.Call.Summaries = &contract.CallSummaries{Version: 1}
	for i := 1; i <= 32; i++ {
		r.Call.Summaries.Attempts.Buckets = append(r.Call.Summaries.Attempts.Buckets, contract.AttemptBucket{Account: "a", Adapter: "up", Model: "m", Category: contract.Transient, End: contract.AttemptFailure, Count: 1, FirstSeq: i, LastSeq: i, FirstAt: at, LastAt: at})
		r.Call.Summaries.Skips.Buckets = append(r.Call.Summaries.Skips.Buckets, contract.SkipBucket{Round: 1, Account: "a", Reason: contract.SkipCooling, Cause: "c", Count: 1, UntilMin: at, UntilMax: at})
		r.Call.Summaries.Waits.Buckets = append(r.Call.Summaries.Waits.Buckets, contract.WaitBucket{Stage: contract.WaitRound, Account: "a", Count: 1, TotalNS: 1, MaxNS: 1, FirstAt: at, LastAt: at})
	}
	s.ObserveRecord(context.Background(), r)
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; status.WriteFailures != 0 || status.Calls != 1 {
		t.Fatalf("status %+v", status)
	}
	s.stop()
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	got := query(t, rebuilt, ledgerapi.Request{Kind: "call", CallID: "wide"})
	if got.Record == nil || !reflect.DeepEqual(*got.Record, r) {
		t.Fatal("the wide record did not round trip")
	}
	if _, err := os.Stat(filepath.Join(dir, at.Local().Format(dayLayout)+".jsonl")); err != nil {
		t.Fatal(err)
	}
}

func TestLoweredLineLimitSkipsFormerlyLegalLine(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 1000000)
	scanned(t, s)
	at := time.Now().AddDate(0, 0, -1).Truncate(time.Second)
	r, _ := sizedRecord(t, (3<<19)+1, at)
	s.ObserveRecord(t.Context(), r)
	if st := query(t, s, ledgerapi.Request{Kind: "status"}).Status; st.WriteFailures != 0 || st.Calls != 1 {
		t.Fatalf("write under the default limit: %+v", st)
	}
	s.stop()
	small := s.cfg
	small.MaxLineMiB = 1
	rebuilt, err := openStore(small, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	if st := query(t, rebuilt, ledgerapi.Request{Kind: "calls"}).Status; st.SkippedLines != 1 || st.WriteFailures != 0 {
		t.Fatalf("a formerly legal line was not skipped: %+v", st)
	}
}

func TestDefaultLineLimitRejectsOneByteOver(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 1000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	r, _ := sizedRecord(t, (2<<20)+1, at)
	s.ObserveRecord(t.Context(), r)
	if st := query(t, s, ledgerapi.Request{Kind: "status"}).Status; st.WriteFailures != 1 || st.Calls != 0 {
		t.Fatalf("a line one byte over the default limit was written: %+v", st)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: r.CallID}); got.Record != nil {
		t.Fatal("the rejected record entered the index")
	}
	appendRecord(t, filepath.Join(dir, at.Local().Format(dayLayout)+".jsonl"), r)
	s.ObserveRecord(t.Context(), recordAt("after-default-oversize", at))
	s.stop()
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	got := query(t, rebuilt, ledgerapi.Request{Kind: "calls"})
	if got.Total != 1 || got.Calls[0].Record.CallID != "after-default-oversize" || got.Status.SkippedLines != 1 {
		t.Fatalf("scan under the default limit: total=%d status=%+v", got.Total, got.Status)
	}
}

func TestVersionFlagsSurvivePackedBlocks(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000000)
	scanned(t, s)
	now := time.Now().Truncate(time.Second)
	for i := 0; i < 600; i++ {
		r := summaryRecord("v"+itoa(i), now.Add(time.Duration(i)*time.Millisecond))
		switch i % 3 {
		case 1:
			r.Call.Stats.Version = 2
		case 2:
			r.Call.Summaries.Version = 2
		}
		s.ObserveRecord(context.Background(), r)
	}
	if packed := len(owned(t, s).blocks); packed == 0 {
		t.Fatal("no record reached a compressed block")
	}
	got := query(t, s, ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{Account: "b", Adapter: "up2"}, Limit: 500})
	if got.Total != 200 {
		t.Fatalf("only exact records answer a bucket filter: %d", got.Total)
	}
	for _, row := range got.Calls {
		if !row.Exact || row.UnknownVersion || row.Record.Call.Stats == nil || row.Record.Call.Summaries == nil {
			t.Fatalf("flags after packing: %+v", row)
		}
	}
	all := query(t, s, ledgerapi.Request{Kind: "calls", Sort: "id", Limit: 500})
	unknown := 0
	for _, row := range all.Calls {
		if row.UnknownVersion {
			unknown++
			if row.Exact || row.Record.Call.Stats != nil || row.Record.Call.Summaries != nil {
				t.Fatalf("an unknown version kept new fields: %+v", row)
			}
		}
	}
	if unknown == 0 {
		t.Fatal("no unknown version was read back from the packed index")
	}
}

func TestTwoBucketsEachHoldingHalfDoNotMatch(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	r := recordAt("split", at)
	r.Call.Attempts = nil
	r.Call.OmittedAttempts = 2
	r.Call.Stats = &contract.CallStats{Version: 1}
	r.Call.Summaries = &contract.CallSummaries{Version: 1, Attempts: contract.AttemptSummary{Buckets: []contract.AttemptBucket{
		{Account: "x", Adapter: "p", Model: "m", End: contract.AttemptSuccess, Count: 1, FirstSeq: 1, LastSeq: 1, FirstAt: at, LastAt: at},
		{Account: "y", Adapter: "q", Model: "m", End: contract.AttemptSuccess, Count: 1, FirstSeq: 2, LastSeq: 2, FirstAt: at, LastAt: at},
	}}}
	s.ObserveRecord(context.Background(), r)
	for _, tc := range []struct {
		filter ledgerapi.Filter
		want   int
	}{
		{ledgerapi.Filter{Account: "x", Adapter: "p"}, 1},
		{ledgerapi.Filter{Account: "y", Adapter: "q"}, 1},
		{ledgerapi.Filter{Account: "x", Adapter: "q"}, 0},
		{ledgerapi.Filter{Account: "y", Adapter: "p"}, 0},
		{ledgerapi.Filter{Account: "x", Adapter: "p", CandidateModel: "M"}, 1},
		{ledgerapi.Filter{Account: "x", Adapter: "q", CandidateModel: "M"}, 0},
	} {
		if got := query(t, s, ledgerapi.Request{Kind: "calls", Filter: tc.filter}); got.Total != tc.want {
			t.Fatalf("filter %+v: %d want %d", tc.filter, got.Total, tc.want)
		}
	}
}
