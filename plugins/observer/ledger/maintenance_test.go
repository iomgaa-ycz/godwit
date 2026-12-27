package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func flushWithin(t *testing.T, s *store) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		s.flush()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("the barrier did not complete within 60s")
	}
}

func scanned(t *testing.T, s *store) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.scan(t.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the scan did not complete within 60s")
	}
	flushWithin(t, s)
}

func TestCompressionLateRecordsAndRestart(t *testing.T) {
	now := time.Now()
	at := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local).AddDate(0, 0, -1)
	dir := t.TempDir()
	s := newStore(t, dir, 1000)
	scanned(t, s)
	for _, id := range []string{"a", "b"} {
		s.ObserveRecord(context.Background(), recordAt(id, at))
	}
	for round, id := range []string{"c", "d"} {
		if err := s.compressDay(context.Background(), at.Format(dayLayout)); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, at.Format(dayLayout)+".jsonl")); !os.IsNotExist(err) {
			t.Fatal("raw day retained after compression")
		}
		s.ObserveRecord(context.Background(), recordAt(id, at.Add(time.Duration(round+1)*time.Second)))
		for _, name := range []string{"a", "b", id} {
			out := query(t, s, ledgerapi.Request{Kind: "call", CallID: name})
			if out.Record == nil || out.Record.CallID != name {
				t.Fatalf("full record missing after compression: %s", name)
			}
		}
	}
	if err := s.compressDay(context.Background(), at.Format(dayLayout)); err != nil {
		t.Fatal(err)
	}
	s2, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	scanned(t, s2)
	list := query(t, s2, ledgerapi.Request{Kind: "calls"})
	if list.Total != 4 {
		t.Fatalf("restarted count %d", list.Total)
	}
	for _, row := range list.Calls {
		out := query(t, s2, ledgerapi.Request{Kind: "call", CallID: row.Record.CallID})
		if out.Record == nil || out.Record.Call.Message != "test message" {
			t.Fatalf("restarted record %+v", out)
		}
	}
}

func TestInterruptedCompressionDoesNotDuplicateSource(t *testing.T) {
	now := time.Now().AddDate(0, 0, -1)
	dir := t.TempDir()
	s := newStore(t, dir, 1000)
	scanned(t, s)
	s.ObserveRecord(context.Background(), recordAt("first", now))
	path := filepath.Join(dir, now.Local().Format(dayLayout)+".jsonl")
	raw, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	staged, err := s.stageDay(t.Context(), now.Local().Format(dayLayout))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.compressDay(context.Background(), now.Local().Format(dayLayout)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, staged.source), raw, 0o600); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	appendRecord(t, path, recordAt("second", now.Add(time.Second)))
	s2, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	scanned(t, s2)
	if list := query(t, s2, ledgerapi.Request{Kind: "calls"}); list.Total != 2 {
		t.Fatalf("duplicated compressed source: %d", list.Total)
	}
	if err := s2.compressDay(context.Background(), now.Local().Format(dayLayout)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		if got := query(t, s2, ledgerapi.Request{Kind: "call", CallID: id}); got.Record == nil {
			t.Fatalf("missing %s", id)
		}
	}
}

func TestRetentionWholeDaysAndMixedBlocks(t *testing.T) {
	now := time.Now()
	noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local)
	dir := t.TempDir()
	s := newStore(t, dir, 10000)
	scanned(t, s)
	s.cfg.RetentionDays = 2
	old := noon.AddDate(0, 0, -2)
	kept := noon.AddDate(0, 0, -1)
	for i := 0; i < 256; i++ {
		s.ObserveRecord(context.Background(), recordAt("old-"+time.Duration(i).String(), old))
		s.ObserveRecord(context.Background(), recordAt("kept-"+time.Duration(i).String(), kept))
	}
	s.ObserveRecord(context.Background(), recordAt("today", noon))
	s.maintain(context.Background(), now)
	out := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500})
	blocks := indexBlocks(t, s)
	if out.Total != 257 || len(blocks) != 1 || out.Status.FirstDay != kept.Format(dayLayout) {
		t.Fatalf("retention %+v blocks %d", out.Status, len(blocks))
	}
	if _, err := os.Stat(filepath.Join(dir, old.Format(dayLayout)+".jsonl.gz")); !os.IsNotExist(err) {
		t.Fatalf("old day exists: %v", err)
	}
	s.cfg.RetentionMiB = 1
	var large []contract.Record
	for i := range 3 {
		r, _ := sizedRecord(t, (512<<10)+i, noon.Add(time.Duration(i+1)*time.Second))
		large = append(large, r)
		s.ObserveRecord(context.Background(), r)
	}
	info, err := os.Stat(filepath.Join(dir, noon.Format(dayLayout)+".jsonl"))
	if err != nil || info.Size() <= 1<<20 {
		t.Fatalf("today did not exceed retention size: %v", err)
	}
	s.maintain(context.Background(), now)
	out = query(t, s, ledgerapi.Request{Kind: "calls"})
	if out.Total != 4 || out.Status.WriteFailures != 0 || out.Status.FirstDay != noon.Format(dayLayout) || len(indexBlocks(t, s)) != 0 {
		t.Fatalf("size retention %+v", out.Status)
	}
	for _, r := range large {
		if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: r.CallID}); got.Record == nil || got.Record.Call.Model != r.Call.Model {
			t.Fatalf("today record deleted or changed: %s", r.CallID)
		}
	}
}

func TestFailureCountsWarnThrottleAndInvalidEncoding(t *testing.T) {
	var logs bytes.Buffer
	oldLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(oldLog) })
	dir := t.TempDir()
	s := newStore(t, dir, 1000)
	scanned(t, s)
	now := time.Now()
	path := filepath.Join(dir, now.Local().Format(dayLayout)+".jsonl")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		s.ObserveRecord(context.Background(), recordAt("bad", now))
	}
	s.lastWriteWarn = time.Now().Add(-11 * time.Minute)
	bad := recordAt("nan", now)
	bad.Usage["tokens"] = contract.Quantity{Value: math.NaN()}
	s.ObserveRecord(context.Background(), bad)
	out := query(t, s, ledgerapi.Request{Kind: "status"})
	if out.Status.WriteFailures != 4 || out.Status.Calls != 0 {
		t.Fatalf("failure status %+v", out.Status)
	}
	if got := strings.Count(logs.String(), "ledger operation failed"); got != 2 {
		t.Fatalf("warn count %d", got)
	}
	var notices []map[string]any
	dec := json.NewDecoder(bytes.NewReader(logs.Bytes()))
	for {
		var event map[string]any
		err := dec.Decode(&event)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		notices = append(notices, event)
	}
	if notices[1]["failures"] != float64(3) || strings.Contains(logs.String(), "test message") {
		t.Fatalf("warn content %+v", notices)
	}
}

func TestCompressedScanErrorIsVisible(t *testing.T) {
	dir := t.TempDir()
	day := time.Now().AddDate(0, 0, -1).Local().Format(dayLayout)
	if err := os.WriteFile(filepath.Join(dir, day+".jsonl.gz"), []byte("broken gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newStore(t, dir, 1000)
	s.start(t.Context())
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("scan did not finish")
	}
	out := query(t, s, ledgerapi.Request{Kind: "status"})
	if out.Status.Ready || out.Status.MaintenanceFailures != 3 {
		t.Fatalf("corrupt scan %+v", out.Status)
	}
	if _, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "calls"}); err == nil {
		t.Fatal("corrupt scan returned successful query")
	}
}

func TestMaintenanceFailureRetainsSourceAndCanRetry(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	s.ObserveRecord(context.Background(), recordAt("retained", yesterday))
	raw := filepath.Join(s.dir, yesterday.Local().Format(dayLayout)+".jsonl")
	if err := os.Mkdir(raw+".gz", 0o700); err != nil {
		t.Fatal(err)
	}
	s.maintain(context.Background(), now)
	if got := query(t, s, ledgerapi.Request{Kind: "status"}).Status; got.MaintenanceFailures != 1 {
		t.Fatalf("failure invisible: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(s.dir, s.days[yesterday.Local().Format(dayLayout)].source)); err != nil {
		t.Fatal("failed compression removed source", err)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "retained"}); got.Record == nil {
		t.Fatal("failed compression lost query")
	}
	if err := os.Remove(raw + ".gz"); err != nil {
		t.Fatal(err)
	}
	s.maintain(context.Background(), now)
	if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "retained"}); got.Record == nil {
		t.Fatal("retry lost query")
	}
	files, err := filepath.Glob(filepath.Join(s.dir, ".ledger-compress-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("temporary outputs remain: %v", files)
	}
}

func TestCompleteLastLineWithoutNewlineAcrossMembers(t *testing.T) {
	dir := t.TempDir()
	at := time.Now().AddDate(0, 0, -1)
	day := at.Local().Format(dayLayout)
	first := recordAt("no-newline", at)
	raw, err := json.Marshal(envelope{Version: 1, Record: first})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, day+".jsonl"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	s := newStore(t, dir, 1000)
	scanned(t, s)
	if err := s.compressDay(context.Background(), day); err != nil {
		t.Fatal(err)
	}
	s.ObserveRecord(context.Background(), recordAt("late", at.Add(time.Second)))
	if err := s.compressDay(context.Background(), day); err != nil {
		t.Fatal(err)
	}
	verify := func(s *store) {
		t.Helper()
		if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 2 {
			t.Fatalf("list total %d", got.Total)
		}
		for _, id := range []string{"no-newline", "late"} {
			got := query(t, s, ledgerapi.Request{Kind: "call", CallID: id})
			if got.Record == nil || got.Record.CallID != id {
				t.Fatalf("missing %s", id)
			}
		}
	}
	verify(s)
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	scanned(t, rebuilt)
	verify(rebuilt)
}
