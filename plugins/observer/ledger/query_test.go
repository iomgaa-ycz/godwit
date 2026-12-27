package ledger

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func lastPackedSource(t *testing.T, path string) string {
	t.Helper()
	f, err := os.OpenInRoot(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	rd := bufio.NewReader(f)
	last := ""
	for {
		z, err := gzip.NewReader(rd)
		if errors.Is(err, io.EOF) {
			return last
		}
		if err != nil {
			t.Fatal(err)
		}
		z.Multistream(false)
		var marker packedSource
		if json.Unmarshal([]byte(z.Comment), &marker) != nil {
			marker = packedSource{}
		}
		last = marker.Source
		if _, err := io.Copy(io.Discard, z); err != nil { //nolint:gosec
			t.Fatal(err)
		}
	}
}

func fileRecords(t *testing.T, dir string) []contract.Record {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	packed, err := filepath.Glob(filepath.Join(dir, "*.jsonl.gz"))
	if err != nil {
		t.Fatal(err)
	}
	staged, err := filepath.Glob(filepath.Join(dir, sourcePrefix+"*"))
	if err != nil {
		t.Fatal(err)
	}
	done := map[string]bool{}
	for _, path := range packed {
		day := strings.TrimSuffix(filepath.Base(path), ".jsonl.gz")
		if source := lastPackedSource(t, path); strings.HasPrefix(source, sourcePrefix+day+"-") {
			done[source] = true
		}
	}
	paths = append(paths, packed...)
	for _, path := range staged {
		if !done[filepath.Base(path)] {
			paths = append(paths, path)
		}
	}
	var records []contract.Record
	for _, path := range paths {
		f, err := os.Open(path) //nolint:gosec
		if err != nil {
			t.Fatal(err)
		}
		var scanner *bufio.Scanner
		var z *gzip.Reader
		if strings.HasSuffix(path, ".gz") {
			z, err = gzip.NewReader(f)
			if err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
			scanner = bufio.NewScanner(z)
		} else {
			scanner = bufio.NewScanner(f)
		}
		for scanner.Scan() {
			var e envelope
			if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
				t.Fatal(err)
			}
			if e.Version != 1 {
				t.Fatal("wrong version")
			}
			records = append(records, e.Record)
		}
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
		if z != nil {
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return records
}

func TestQueriesAgreeWithFiles(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	now := time.Now().Truncate(time.Second)
	for i := 0; i < 600; i++ {
		r := recordAt(strconv.Itoa(i), now.Add(time.Duration(i)*time.Second))
		r.ProcessStart = now.Add(-time.Hour)
		r.Call.DeclaredProject = "claimed"
		r.Call.KeyID = "caller"
		r.Call.CallKind = "chat"
		r.Call.Protocol = "openai"
		r.Call.Ingress = "chat-in"
		r.Call.PolicySource = contract.PolicyFromStandard
		r.Call.Waits = []contract.WaitRecord{{Stage: contract.WaitAdmission, Account: "a", Start: r.Call.Start, Duration: time.Duration(i+1) * time.Millisecond}, {Stage: contract.WaitRPM, Account: "b", Duration: 2 * time.Millisecond}}
		if i%2 != 0 {
			r.Call.Project = "beta"
			r.Status = 503
			r.Outcome = contract.OutcomeExhausted
			r.Call.Stop = contract.CallStopFinalFailure
			r.Call.Code = "unavailable"
			r.Call.Reason = contract.ReasonNoSources
			r.Call.Attempts[0].End = contract.AttemptFailure
			r.Call.Attempts[0].Status = 429
			r.Call.Attempts[0].Category = contract.Transient
			r.Call.Attempts[0].Marks = []contract.FailureMark{contract.MarkPushback}
			r.Call.Attempts[0].Admission = contract.AdmissionRPM
			r.Call.Attempts[0].Next = contract.NextCandidate
			r.Call.Attempts = append(r.Call.Attempts, contract.AttemptRecord{Account: "b", Model: "other", Adapter: "second", Start: r.Call.Start.Add(time.Second), End: contract.AttemptFailure, Next: contract.NextEnded})
			r.Call.Skips = []contract.SkipRecord{{Account: "c", Reason: contract.SkipCooling}}
		} else {
			r.Call.Attempts[0].Admission = contract.AdmissionImmediate
		}
		s.ObserveRecord(context.Background(), r)
	}
	records := fileRecords(t, s.dir)
	if len(records) != 600 {
		t.Fatalf("disk records %d", len(records))
	}
	for _, tc := range []struct {
		name   string
		filter ledgerapi.Filter
		want   int
	}{
		{"project", ledgerapi.Filter{Project: "beta"}, 300},
		{"absent", ledgerapi.Filter{Project: "absent"}, 0},
		{"identity", ledgerapi.Filter{DeclaredProject: "claimed", KeyID: "caller", Session: "session-a", Model: "example", Policy: "standard", PolicySource: "standard", CallKind: "chat", Protocol: "openai", Ingress: "chat-in"}, 600},
		{"failure", ledgerapi.Filter{Outcome: string(contract.OutcomeExhausted), Status: 503, Code: "unavailable", Stop: string(contract.CallStopFinalFailure), Reason: string(contract.ReasonNoSources)}, 300},
		{"attempt", ledgerapi.Filter{Account: "a", Adapter: "fake", CandidateModel: "example", Category: "transient", Mark: "pushback", Admission: "rpm", UpstreamStatus: 429}, 300},
		{"same attempt", ledgerapi.Filter{Account: "a", Adapter: "second"}, 0},
		{"skipped", ledgerapi.Filter{SkipReason: "cooling"}, 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := query(t, s, ledgerapi.Request{Kind: "calls", Filter: tc.filter})
			if result.Total != tc.want {
				t.Fatalf("total %d want %d", result.Total, tc.want)
			}
		})
	}
	yes, no := true, false
	for _, tc := range []struct {
		filter ledgerapi.Filter
		want   int
	}{{ledgerapi.Filter{Switched: &yes, FailedAttempts: &yes}, 300}, {ledgerapi.Filter{Switched: &no, FailedAttempts: &no, Stream: &no, CacheHit: &no, DirectKey: &no}, 300}} {
		if got := query(t, s, ledgerapi.Request{Kind: "calls", Filter: tc.filter}).Total; got != tc.want {
			t.Fatalf("boolean total %d", got)
		}
	}
	paged := query(t, s, ledgerapi.Request{Kind: "calls", Sort: "end", Desc: true, Offset: 5, Limit: 3})
	if paged.Total != 600 || len(paged.Calls) != 3 || paged.Calls[0].Record.CallID != "594" || paged.Calls[2].Record.CallID != "592" {
		t.Fatalf("page %+v", paged.Calls)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 900}); len(got.Calls) != 500 {
		t.Fatal("limit not clamped")
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls", Offset: 1000}); len(got.Calls) != 0 {
		t.Fatal("past end page")
	}
	stats := query(t, s, ledgerapi.Request{Kind: "stats", Window: ledgerapi.Window{From: now.Add(-time.Hour), Until: now.Add(time.Hour)}, Dimension: "project"})
	if len(stats.Groups) != 2 || stats.BucketWidth != time.Minute {
		t.Fatalf("stats %+v", stats)
	}
	var tokens float64
	var calls, attempts int
	var duration time.Duration
	for _, r := range records {
		tokens += r.Usage["tokens"].Value
		calls++
		attempts += len(r.Call.Attempts)
		start := r.Call.Start
		if start.Before(stats.Window.From) {
			start = stats.Window.From
		}
		if r.At.After(start) {
			duration += r.At.Sub(start)
		}
	}
	var gotTokens, gotHours float64
	var gotCalls, gotAttempts int
	for _, g := range stats.Groups {
		gotTokens += g.Usage["tokens"].Value
		gotCalls += g.Calls
		gotAttempts += g.Attempts
		gotHours += g.CallHours
		if g.Sessions != 1 || g.Waits["rpm"].Count != 300 {
			t.Fatalf("group %+v", g)
		}
	}
	if gotTokens != tokens || gotCalls != calls || gotAttempts != attempts || gotHours < duration.Hours()-.000001 || gotHours > duration.Hours()+.000001 {
		t.Fatalf("file totals differ tokens %v/%v calls %d/%d attempts %d/%d hours %f/%f", gotTokens, tokens, gotCalls, calls, gotAttempts, attempts, gotHours, duration.Hours())
	}
	sum := 0
	for _, bucket := range stats.Overall.Buckets {
		sum += bucket.Calls
	}
	if sum != 600 {
		t.Fatalf("buckets %d", sum)
	}
	full := query(t, s, ledgerapi.Request{Kind: "call", CallID: "599", ProcessStart: now.Add(-time.Hour)})
	if full.Record == nil || !reflect.DeepEqual(*full.Record, records[599]) {
		t.Fatal("full differs from JSONL")
	}
	newer := recordAt("599", now.Add(time.Hour))
	newer.ProcessStart = now
	s.ObserveRecord(context.Background(), newer)
	if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "599"}); got.Record == nil || !got.Record.ProcessStart.Equal(now) {
		t.Fatal("latest process not selected")
	}
	if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "599", ProcessStart: now.Add(-time.Hour)}); got.Record == nil || !got.Record.ProcessStart.Equal(now.Add(-time.Hour)) {
		t.Fatal("explicit process ignored")
	}
}

func TestBucketBoundariesAndWaitQuantiles(t *testing.T) {
	for _, tc := range []struct{ span, width time.Duration }{{time.Hour, time.Minute}, {2 * time.Hour, 10 * time.Minute}, {24 * time.Hour, time.Hour}, {3 * 24 * time.Hour, 8 * time.Hour}, {7 * 24 * time.Hour, 24 * time.Hour}, {31 * 24 * time.Hour, 24 * time.Hour}, {31*24*time.Hour + time.Second, 3 * 24 * time.Hour}, {90 * 24 * time.Hour, 7 * 24 * time.Hour}, {365 * 24 * time.Hour, 30 * 24 * time.Hour}} {
		if got := bucketWidth(tc.span); got != tc.width {
			t.Fatalf("span %s width %s want %s", tc.span, got, tc.width)
		}
	}
	for _, tc := range []struct {
		values           []time.Duration
		median, p95, max time.Duration
	}{{[]time.Duration{4, 1, 3, 2}, 2, 4, 4}, {[]time.Duration{9, 1, 5}, 5, 9, 9}, {[]time.Duration{13, 2, 11, 4, 9, 6, 1, 8, 12, 3, 10, 5, 7}, 7, 13, 13}, {nil, 0, 0, 0}} {
		got := waitStats(tc.values)
		if got.Median != tc.median || got.P95 != tc.p95 || got.Max != tc.max {
			t.Fatalf("quantiles %+v", got)
		}
	}
}

func TestCacheLimitInvalidationAndConcurrentFlight(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	now := time.Now()
	s.ObserveRecord(context.Background(), recordAt("one", now))
	for i := 0; i < 16; i++ {
		query(t, s, ledgerapi.Request{Kind: "calls", Offset: i})
	}
	if len(s.cache) != 16 {
		t.Fatalf("cache %d", len(s.cache))
	}
	query(t, s, ledgerapi.Request{Kind: "calls", Offset: 16})
	if len(s.cache) != 1 {
		t.Fatalf("cache did not clear %d", len(s.cache))
	}
	s.ObserveRecord(context.Background(), recordAt("two", now))
	s.flush()
	if len(s.cache) != 0 {
		t.Fatal("append did not invalidate")
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 2 {
		t.Fatal("stale cached list")
	}
	s.diskMu.Lock()
	const n = 12
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "call", CallID: "one"})
			if err == nil && (out.Record == nil || out.Record.CallID != "one") {
				t.Error("wrong concurrent full record")
			}
			errs <- err
		}()
	}
	deadline := time.After(5 * time.Second)
	for {
		s.mu.Lock()
		count := len(s.flights)
		s.mu.Unlock()
		if count == 1 {
			break
		}
		select {
		case <-deadline:
			s.diskMu.Unlock()
			t.Fatal("no in-flight query")
		case <-time.After(time.Millisecond):
		}
	}
	s.mu.Lock()
	if len(s.flights) != 1 {
		t.Error("identical concurrent queries computed separately")
	}
	s.mu.Unlock()
	s.diskMu.Unlock()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(s.flights) != 0 {
		t.Fatal("flight retained")
	}
}

func TestSnapshotReadDoesNotHoldWriterAndRetainedEarliest(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	now := time.Now()
	old := now.AddDate(0, 0, -2)
	for i := 0; i < 256; i++ {
		s.ObserveRecord(context.Background(), recordAt("old", old))
		s.ObserveRecord(context.Background(), recordAt("kept", now))
	}
	snap := s.readView()
	done := make(chan struct{})
	go func() { s.ObserveRecord(context.Background(), recordAt("new", now)); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("snapshot blocked writer")
	}
	if rows, err := snap.summaries(ledgerapi.Window{}); err != nil || len(rows) != 512 {
		t.Fatalf("snapshot changed: %d %v", len(rows), err)
	}
	if err := s.deleteDay(t.Context(), old.Local().Format(dayLayout)); err != nil {
		t.Fatal(err)
	}
	status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if !status.Earliest.Equal(now) {
		t.Fatalf("earliest retained %s want %s", status.Earliest, now)
	}
}

func TestIndexAndDiskSizeMeasurement(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	now := time.Now()
	for i := 0; i < 1024; i++ {
		r := recordAt(strconv.Itoa(i), now.Add(time.Duration(i)*time.Millisecond))
		r.Call.Waits = []contract.WaitRecord{{Stage: contract.WaitAdmission, Account: "a", Duration: 3 * time.Millisecond}}
		s.ObserveRecord(context.Background(), r)
	}
	status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	info, err := os.Stat(filepath.Join(s.dir, now.Local().Format(dayLayout)+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("samples=1024 compressed_index_bytes=%d index_bytes_per_call=%.2f jsonl_bytes=%d jsonl_bytes_per_call=%.2f projected_daily_at_10_calls_per_second=%.0f", status.IndexBytes, float64(status.IndexBytes)/1024, info.Size(), float64(info.Size())/1024, float64(info.Size())/1024*864000)
}

func TestOmittedAttemptsCountedWithoutInventingAttribution(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	now := time.Now()
	for _, id := range []string{"retained", "omitted"} {
		r := recordAt(id, now)
		r.Call.Attempts = nil
		for i := 0; i < 64; i++ {
			r.Call.Attempts = append(r.Call.Attempts, contract.AttemptRecord{Account: "a", Adapter: "fake", Model: "example", End: contract.AttemptSuccess})
		}
		if id == "omitted" {
			r.Call.OmittedAttempts = 1
		}
		s.ObserveRecord(context.Background(), r)
	}
	list := query(t, s, ledgerapi.Request{Kind: "calls", Sort: "attempts", Desc: true})
	if list.Total != 2 || list.Calls[0].Record.CallID != "omitted" || list.Calls[0].Attempts != 65 {
		t.Fatalf("omitted count %+v", list.Calls)
	}
	if overall := query(t, s, ledgerapi.Request{Kind: "stats"}).Overall; overall.Attempts != 129 {
		t.Fatalf("overall attempts %+v", overall)
	}
	for _, dimension := range []string{"project", "model"} {
		stats := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: dimension})
		if len(stats.Groups) != 1 || stats.Groups[0].Attempts != 129 {
			t.Fatalf("dimension %s attempts %+v", dimension, stats.Groups)
		}
	}
	for _, dimension := range []string{"account", "adapter", "candidate_model"} {
		stats := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: dimension})
		if len(stats.Groups) != 1 || stats.Groups[0].Attempts != 128 {
			t.Fatalf("invented attribution %s: %+v", dimension, stats.Groups)
		}
	}
}

func TestRecoveredFailuresRequireAnsweredCallAndFailedAttempt(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	at := time.Now()
	for _, tc := range []struct {
		id       string
		end      contract.AttemptEnd
		category contract.Category
		outcome  contract.OutcomeKind
		want     int
	}{
		{"exhausted", contract.AttemptFailure, contract.Transient, contract.OutcomeExhausted, 0},
		{"unsupported", contract.AttemptUnsupported, "", contract.OutcomeSuccess, 0},
		{"recovered", contract.AttemptFailure, contract.Transient, contract.OutcomeSuccess, 1},
		{"internal", contract.AttemptInternal, "", contract.OutcomeSuccess, 0},
		{"stopped", contract.AttemptStopped, contract.Transient, contract.OutcomeSuccess, 1},
	} {
		r := recordAt(tc.id, at)
		r.Outcome = tc.outcome
		r.Call.Attempts[0].End = tc.end
		r.Call.Attempts[0].Category = tc.category
		r.Call.Attempts[0].Next = contract.NextCandidate
		last := contract.AttemptRecord{Account: "b", Model: "example", Adapter: "second", End: contract.AttemptSuccess, Next: contract.NextAnswered}
		if tc.outcome != contract.OutcomeSuccess {
			last.End = contract.AttemptFailure
			last.Next = contract.NextEnded
		}
		r.Call.Attempts = append(r.Call.Attempts, last)
		s.ObserveRecord(context.Background(), r)
		full := query(t, s, ledgerapi.Request{Kind: "calls", Sort: "id"})
		found := false
		for _, row := range full.Calls {
			if row.Record.CallID == tc.id {
				found = true
				if row.BlockedFailures != tc.want {
					t.Fatalf("%s recovered failures %d want %d", tc.id, row.BlockedFailures, tc.want)
				}
			}
		}
		if !found {
			t.Fatal("new row missing")
		}
	}
	exhausted := query(t, s, ledgerapi.Request{Kind: "stats", Filter: ledgerapi.Filter{Outcome: string(contract.OutcomeExhausted)}})
	if exhausted.Overall.BlockedFailures != 0 {
		t.Fatal("exhausted call reported recovery")
	}
	all := query(t, s, ledgerapi.Request{Kind: "stats"})
	if all.Overall.BlockedFailures != 2 {
		t.Fatalf("recovered count %d", all.Overall.BlockedFailures)
	}
	accounts := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: "account"})
	if len(accounts.Groups) != 2 || accounts.Groups[0].Key != "a" || accounts.Groups[0].BlockedFailures != 2 || accounts.Groups[1].BlockedFailures != 0 {
		t.Fatalf("failure attributed to wrong account %+v", accounts.Groups)
	}
}
