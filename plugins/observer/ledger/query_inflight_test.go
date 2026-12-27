package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func seededStore(t *testing.T) (*store, time.Time) {
	t.Helper()
	s := newStore(t, t.TempDir(), 1000)
	now := time.Now().Truncate(time.Second)
	for i := range 3 {
		s.ObserveRecord(t.Context(), recordAt("c"+strconv.Itoa(i), now.Add(time.Duration(i)*time.Second)))
	}
	ready(t, s)
	return s, now
}

func TestQueryBeforeTheIndexIsReadyIsErrNotReady(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	for _, qctx := range []ledgerapi.QueryContext{{}, {Inflight: &ledgerapi.InflightSnapshot{}}} {
		for _, kind := range []string{"calls", "call", "stats", "events"} {
			_, err := s.Query(t.Context(), qctx, ledgerapi.Request{Kind: kind, CallID: "x"})
			if !errors.Is(err, ledgerapi.ErrNotReady) || errors.Is(err, ledgerapi.ErrRecordRemoved) {
				t.Errorf("%s: %v", kind, err)
			}
		}
	}
	if _, err := s.Query(t.Context(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "status"}); err != nil {
		t.Fatalf("status: %v", err)
	}
}

func TestReadFullSeparatesRemovedRecordsFromFailures(t *testing.T) {
	s, _ := seededStore(t)
	rows := query(t, s, ledgerapi.Request{Kind: "calls"}).Calls
	row := rows[0]
	if _, err := s.readFull(row); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.dir, row.Day+".jsonl")
	original, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	restore := func() {
		if err := os.WriteFile(path, original, 0o600); err != nil { //nolint:gosec
			t.Fatal(err)
		}
	}
	other := row
	other.Day = "1999-01-01"
	_, dateGone := s.readFull(other)
	s.ioMu.Lock()
	day := s.days[row.Day]
	before := day.archiveBase
	day.archiveBase = row.Offset + 1
	s.ioMu.Unlock()
	_, fileGone := s.readFull(row)
	s.ioMu.Lock()
	day.archiveBase = before
	s.ioMu.Unlock()
	for name, err := range map[string]error{"date removed": dateGone, "file removed": fileGone} {
		if !errors.Is(err, ledgerapi.ErrRecordRemoved) || errors.Is(err, ledgerapi.ErrNotReady) {
			t.Errorf("%s: %v", name, err)
		}
	}
	mismatch := row
	mismatch.Record.CallID = "someone-else"
	_, mismatched := s.readFull(mismatch)
	line := bytes.IndexByte(original[row.Offset:], '\n')
	garbage := append(bytes.Repeat([]byte("x"), line), '\n')
	corrupt := append(append([]byte{}, original[:row.Offset]...), garbage...)
	corrupt = append(corrupt, original[row.Offset+int64(len(garbage)):]...)
	if err := os.WriteFile(path, corrupt, 0o600); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	_, undecodable := s.readFull(row)
	restore()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	_, unopenable := s.readFull(row)
	restore()
	for name, want := range map[string]struct {
		err  error
		text string
	}{
		"mismatch": {mismatched, "does not match"}, "decode": {undecodable, "decode full record"}, "open": {unopenable, "open full record"},
	} {
		if want.err == nil || !strings.Contains(want.err.Error(), want.text) || errors.Is(want.err, ledgerapi.ErrRecordRemoved) || errors.Is(want.err, ledgerapi.ErrNotReady) {
			t.Errorf("%s: %v", name, want.err)
		}
	}
	if _, err := s.readFull(row); err != nil {
		t.Fatalf("after the restore: %v", err)
	}
}

func TestClipWindowKeepsAnEmptyWindowEmpty(t *testing.T) {
	first := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		in        ledgerapi.Window
		wantFrom  time.Time
		wantUntil time.Time
		wantEmpty bool
	}{
		{"entirely before the coverage", ledgerapi.Window{From: first.Add(-3 * time.Hour), Until: first.Add(-time.Hour)}, first, first.Add(-time.Hour), true},
		{"partly before the coverage", ledgerapi.Window{From: first.Add(-time.Hour), Until: first.Add(time.Hour)}, first, first.Add(time.Hour), false},
		{"no from", ledgerapi.Window{Until: first.Add(time.Hour)}, first, first.Add(time.Hour), false},
		{"no until", ledgerapi.Window{From: first.Add(-time.Hour)}, first, time.Time{}, false},
		{"inside the coverage", ledgerapi.Window{From: first.Add(time.Hour), Until: first.Add(2 * time.Hour)}, first.Add(time.Hour), first.Add(2 * time.Hour), false},
	} {
		got := clipWindow(tc.in, first)
		empty := !got.Until.IsZero() && got.From.After(got.Until)
		if !got.From.Equal(tc.wantFrom) || !got.Until.Equal(tc.wantUntil) || empty != tc.wantEmpty {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
	if got := clipWindow(ledgerapi.Window{}, time.Time{}); got != (ledgerapi.Window{}) {
		t.Errorf("no coverage: %+v", got)
	}
}

func TestAWindowBeforeTheCoverageAnswersEmptyForEveryKind(t *testing.T) {
	s, now := seededStore(t)
	window := ledgerapi.Window{From: now.Add(-48 * time.Hour), Until: now.Add(-24 * time.Hour)}
	for _, kind := range []string{"calls", "stats"} {
		out, err := s.Query(t.Context(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: kind, Window: window})
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if !out.Window.From.After(out.Window.Until) || out.Total != 0 || len(out.Calls) != 0 || len(out.Events) != 0 {
			t.Errorf("%s: window %+v total %d", kind, out.Window, out.Total)
		}
	}
	partly := query(t, s, ledgerapi.Request{Kind: "calls", Window: ledgerapi.Window{From: now.Add(-48 * time.Hour), Until: now.Add(time.Hour)}})
	if partly.Total != 3 || partly.Window.From.After(partly.Window.Until) || !partly.Window.Until.Equal(now.Add(time.Hour)) {
		t.Errorf("partly clipped: %+v total %d", partly.Window, partly.Total)
	}
}

func TestExplicitSnapshotsAndEventConfigsBypassTheCacheAndTheFlight(t *testing.T) {
	s, _ := seededStore(t)
	req := ledgerapi.Request{Kind: "calls", Limit: 10}
	cached := query(t, s, req)
	size := func() int {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.cache)
	}
	base := size()
	cfg := ledgerapi.DefaultEventConfig()
	for name, qctx := range map[string]ledgerapi.QueryContext{
		"empty snapshot": {Inflight: &ledgerapi.InflightSnapshot{}},
		"snapshot":       {Inflight: &ledgerapi.InflightSnapshot{Calls: []ledgerapi.AdminCallDetail{{Call: ledgerapi.AdminCall{ID: "x"}}}}, Now: time.Now()},
		"event config":   {EventConfig: &cfg},
	} {
		for _, other := range []ledgerapi.Request{req, {Kind: "calls", Limit: 7}, {Kind: "stats"}, {Kind: "events"}} {
			if _, err := s.Query(t.Context(), qctx, other); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		if size() != base {
			t.Fatalf("%s: the cache grew from %d to %d", name, base, size())
		}
		s.mu.Lock()
		flights := len(s.flights)
		s.mu.Unlock()
		if flights != 0 {
			t.Fatalf("%s: %d flights left", name, flights)
		}
	}
	if again := query(t, s, req); !reflect.DeepEqual(again, cached) {
		t.Fatal("the plain query changed after bypassing ones")
	}
	if size() != base {
		t.Fatalf("a plain repeat grew the cache to %d", size())
	}
}

func TestBypassNeitherReadsTheCacheNorWaitsForAFlight(t *testing.T) {
	s, _ := seededStore(t)
	req := ledgerapi.Request{Kind: "calls", Limit: 10}
	key := func() string {
		data, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		return strconv.FormatUint(s.readView().version, 10) + string(data)
	}()
	poisoned, err := json.Marshal(ledgerapi.Result{Total: 999})
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.cache[key] = poisoned
	s.mu.Unlock()
	if got := query(t, s, req); got.Total != 999 {
		t.Fatalf("the plain query missed the planted cache entry: %d", got.Total)
	}
	cfg := ledgerapi.DefaultEventConfig()
	for name, qctx := range map[string]ledgerapi.QueryContext{"snapshot": {Inflight: &ledgerapi.InflightSnapshot{}}, "event config": {EventConfig: &cfg}} {
		got, err := s.Query(t.Context(), qctx, req)
		if err != nil || got.Total != 3 {
			t.Fatalf("%s read the cache: %v %d", name, err, got.Total)
		}
	}
	s.mu.Lock()
	delete(s.cache, key)
	pending := &flight{done: make(chan struct{})}
	s.flights[key] = pending
	s.mu.Unlock()
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	got, err := s.Query(ctx, ledgerapi.QueryContext{Inflight: &ledgerapi.InflightSnapshot{}}, req)
	if err != nil || got.Total != 3 {
		t.Fatalf("a bypassing query waited for the flight: %v %d", err, got.Total)
	}
	s.mu.Lock()
	delete(s.flights, key)
	s.mu.Unlock()
	close(pending.done)
}

func TestBypassResultsAreIsolatedFromTheIndexAndTheCache(t *testing.T) {
	s, _ := seededStore(t)
	req := ledgerapi.Request{Kind: "calls", Limit: 10}
	want := query(t, s, req)
	qctx := ledgerapi.QueryContext{Inflight: &ledgerapi.InflightSnapshot{}}
	out, err := s.Query(t.Context(), qctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatal("a bypassing query answers differently from the plain one")
	}
	call := out.Calls[0].Record.Call
	call.Project, call.Attempts[0].Account, call.Attempts[0].Usage["tokens"] = "mutated", "mutated", contract.Quantity{Value: 99}
	call.SentHeaders = map[string]string{"mutated": "yes"}
	out.Calls[1].Record.Usage["tokens"] = contract.Quantity{Value: 99}
	out.Calls = out.Calls[:0]
	for _, qc := range []ledgerapi.QueryContext{{}, qctx} {
		got, err := s.Query(t.Context(), qc, req)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("a mutated bypass result reached a later answer: %+v", got.Calls[0].Record.Call)
		}
	}
	full, err := s.Query(t.Context(), qctx, ledgerapi.Request{Kind: "call", CallID: "c0"})
	if err != nil || full.Record == nil {
		t.Fatalf("full record: %v %+v", err, full)
	}
	full.Record.Call.Attempts[0].Account = "mutated"
	if again := query(t, s, ledgerapi.Request{Kind: "call", CallID: "c0"}); again.Record.Call.Attempts[0].Account != "a" {
		t.Fatal("the cache was mutated through a bypass result")
	}
}

func TestEventConfigIsValidatedBeforeAnyKeyIsEncoded(t *testing.T) {
	s, _ := seededStore(t)
	cfg := ledgerapi.DefaultEventConfig()
	if _, err := s.Query(t.Context(), ledgerapi.QueryContext{EventConfig: &cfg}, ledgerapi.Request{Kind: "calls"}); err != nil {
		t.Fatal(err)
	}
	partial := ledgerapi.EventConfig{SlowFirstToken: ledgerapi.SlowFirstTokenConfig{Enabled: true, Threshold: time.Minute}}
	negative := ledgerapi.DefaultEventConfig()
	negative.MergeGap = -time.Second
	for name, bad := range map[string]ledgerapi.EventConfig{"zero value": {}, "partial": partial, "negative gap": negative} {
		for _, req := range []ledgerapi.Request{{Kind: "calls"}, {Kind: "status"}, {Kind: "events"}} {
			if _, err := s.Query(t.Context(), ledgerapi.QueryContext{EventConfig: &bad}, req); err == nil {
				t.Errorf("%s with %s: accepted", name, req.Kind)
			}
		}
	}
}

func TestQueriesStopOnACancelledContext(t *testing.T) {
	s, _ := seededStore(t)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	cfg := ledgerapi.DefaultEventConfig()
	for name, qctx := range map[string]ledgerapi.QueryContext{"plain": {}, "bypass": {EventConfig: &cfg}} {
		if _, err := s.Query(cancelled, qctx, ledgerapi.Request{Kind: "calls"}); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
	}
	req := ledgerapi.Request{Kind: "stats"}
	snap := s.readView()
	keyData, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	key := strconv.FormatUint(snap.version, 10) + string(keyData)
	f := &flight{done: make(chan struct{})}
	s.mu.Lock()
	s.flights[key] = f
	s.mu.Unlock()
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if _, err := s.Query(ctx, ledgerapi.QueryContext{}, req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting on a flight: %v", err)
	}
	s.mu.Lock()
	delete(s.flights, key)
	s.mu.Unlock()
	close(f.done)
}

func TestQueriesStopWhileTheBarrierWaitsForTheIndex(t *testing.T) {
	s, now := seededStore(t)
	hold := make(chan struct{})
	s.pipe.qmu.Lock()
	s.pipe.gate = func() { <-hold }
	s.pipe.qmu.Unlock()
	defer close(hold)
	s.ObserveRecord(t.Context(), recordAt("late", now.Add(time.Minute)))
	cfg := ledgerapi.DefaultEventConfig()
	for name, qctx := range map[string]ledgerapi.QueryContext{
		"plain":    {},
		"snapshot": {Inflight: &ledgerapi.InflightSnapshot{}},
		"config":   {EventConfig: &cfg},
	} {
		ctx, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
		began := time.Now()
		_, err := s.Query(ctx, qctx, ledgerapi.Request{Kind: "calls"})
		stop()
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > 5*time.Second {
			t.Errorf("%s: %v after %v", name, err, time.Since(began))
		}
	}
}
