package ledger

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestStartupScanRetainsNewestAndCompleteWindow(t *testing.T) {
	dir := t.TempDir()
	at := time.Now().Truncate(time.Hour)
	path := filepath.Join(dir, at.Local().Format(dayLayout)+".jsonl")
	for i := range 1024 {
		appendRecord(t, path, recordAt(fmt.Sprintf("history-%04d", i), at.Add(time.Duration(i)*time.Millisecond)))
	}
	s := newStore(t, dir, 1024)
	s.ObserveRecord(t.Context(), recordAt("live-newest", at.Add(time.Minute)))
	scanned(t, s)
	if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "live-newest"}); got.Record == nil {
		t.Fatal("newest live call was evicted")
	}
	assertFileWindow(t, s)
}

func assertFileWindow(t *testing.T, s *store) {
	t.Helper()
	got := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500})
	var want []string
	for _, r := range fileRecords(t, s.dir) {
		if r.Call != nil && inWindow(r.At, got.Window) {
			want = append(want, r.CallID)
		}
	}
	var ids []string
	for offset := 0; offset < got.Total; offset += 500 {
		page := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500, Offset: offset})
		for _, row := range page.Calls {
			ids = append(ids, row.Record.CallID)
		}
	}
	slices.Sort(want)
	slices.Sort(ids)
	if !slices.Equal(want, ids) || got.Total != len(want) {
		t.Fatalf("incomplete reported window %s: files=%d index=%d", got.Window.From, len(want), got.Total)
	}
	stats := query(t, s, ledgerapi.Request{Kind: "stats"})
	if count := stats.Overall.Calls; count != len(want) {
		t.Fatalf("stats=%d files=%d", count, len(want))
	}
}

func TestFileWindowCountsAnInterruptedCompressionSource(t *testing.T) {
	dir := t.TempDir()
	at := time.Now().Truncate(time.Hour)
	day := at.AddDate(0, 0, -1).Local().Format(dayLayout)
	appendRecord(t, filepath.Join(dir, day+".jsonl"), recordAt("staged", at.AddDate(0, 0, -1)))
	s := newStore(t, dir, 1000)
	s.diskMu.Lock()
	unlock := sync.OnceFunc(s.diskMu.Unlock)
	defer unlock()
	ready(t, s)
	s.ObserveRecord(t.Context(), recordAt("live", at.Add(time.Second)))
	if _, err := s.stageDay(t.Context(), day); err != nil {
		t.Fatal(err)
	}
	s.ioMu.Lock()
	cancel := s.cancel
	s.ioMu.Unlock()
	cancel()
	unlock()
	s.stop()
	if _, err := os.Stat(filepath.Join(dir, sourcePrefix+day+"-a")); err != nil {
		t.Fatalf("the cancelled compression left no staged source: %v", err)
	}
	assertFileWindow(t, s)
}

func TestOutOfOrderEvictionReportsCompleteWindow(t *testing.T) {
	s := newStore(t, t.TempDir(), 1024)
	scanned(t, s)
	at := time.Now().Truncate(time.Hour)
	for i := range 1025 {
		timestamp := at.Add(time.Duration(i) * time.Millisecond)
		if i == 0 {
			timestamp = at.Add(time.Minute)
		}
		s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("call-%04d", i), timestamp))
	}
	if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "call-0000"}); got.Record == nil {
		t.Fatal("newest call was evicted with older calls")
	}
	assertFileWindow(t, s)
}

func TestDeletedDateDoesNotResurrectOldSummaries(t *testing.T) {
	s := newStore(t, t.TempDir(), 10000)
	scanned(t, s)
	at := time.Now().Truncate(time.Hour)
	old := at.AddDate(0, 0, -2)
	for i := range 256 {
		s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("old-%03d", i), old))
		s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("kept-%03d", i), at))
	}
	before := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500})
	stale := before.Calls[0]
	block := indexBlocks(t, s)[0]
	day := old.Local().Format(dayLayout)
	for round := range 2 {
		if err := s.deleteDay(t.Context(), day); err != nil {
			t.Fatal(err)
		}
		if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 256 {
			t.Fatalf("after delete: %d", got.Total)
		}
		id := fmt.Sprintf("late-%d", round)
		s.ObserveRecord(t.Context(), recordAt(id, old.Add(time.Second)))
		if indexBlocks(t, s)[0] != block {
			t.Fatal("retention rewrote a mixed compressed block")
		}
		assertFileWindow(t, s)
		if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "old-001"}); got.Record != nil {
			t.Fatal("deleted summary became visible")
		}
		if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: id}); got.Record == nil {
			t.Fatal("late record is not readable")
		}
		if _, err := s.readFull(stale); err == nil {
			t.Fatal("old snapshot read from a new date generation")
		}
	}
}

func TestScanRepairAndReloadDoesNotDuplicatePartialOrLiveRecords(t *testing.T) {
	dir := t.TempDir()
	at := time.Now().Truncate(time.Hour)
	old := at.AddDate(0, 0, -1)
	appendRecord(t, filepath.Join(dir, old.Local().Format(dayLayout)+".jsonl"), recordAt("already-scanned", old))
	path := filepath.Join(dir, at.Local().Format(dayLayout)+".jsonl.gz")
	if err := os.WriteFile(path, []byte("broken gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newStore(t, dir, 1000)
	s.ObserveRecord(t.Context(), recordAt("live-before-failure", at.Add(time.Second)))
	s.start(t.Context())
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("failed scan did not stop")
	}
	if got := query(t, s, ledgerapi.Request{Kind: "status"}).Status; got.Ready || got.MaintenanceFailures != 3 {
		t.Fatalf("scan failure not reported: %+v", got)
	}
	s.ObserveRecord(t.Context(), recordAt("live-after-failure", at.Add(2*time.Second)))
	f, err := os.Create(path) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	z := gzip.NewWriter(f)
	err = json.NewEncoder(z).Encode(envelope{Version: 1, Record: recordAt("repaired", at)})
	if err := errors.Join(err, z.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	cfg := config{Dir: dir, RetentionDays: 29, IndexMaxCalls: 1000}
	next, version, err := acquire(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer release(next)
	if next != s {
		t.Fatal("reload replaced shared store")
	}
	next.activate(t.Context(), cfg, version)
	ready(t, next)
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 4 {
		t.Fatalf("recovered count %d", got.Total)
	}
	for _, id := range []string{"already-scanned", "repaired", "live-before-failure", "live-after-failure"} {
		if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: id}); got.Record == nil {
			t.Fatalf("missing %s", id)
		}
	}
	s.stop()
	assertFileWindow(t, s)
}

type cancellingWriter struct {
	cancel context.CancelFunc
	bytes  int
}

func (w *cancellingWriter) Write(b []byte) (int, error) {
	w.bytes += len(b)
	w.cancel()
	return len(b), nil
}

func TestBulkCopyRespondsToCancellationBetweenChunks(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	writer := &cancellingWriter{cancel: cancel}
	input := bytes.NewReader(make([]byte, 4<<20))
	n, err := copyContext(ctx, writer, input)
	if !errors.Is(err, context.Canceled) || n > 64<<10 || writer.bytes != int(n) || input.Len() < (4<<20)-(64<<10) {
		t.Fatalf("unbounded cancelled copy: bytes=%d remaining=%d error=%v", n, input.Len(), err)
	}
}

func TestCompressionCancellationAfterWaitingForDiskLock(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	at := time.Now().AddDate(0, 0, -1)
	s.ObserveRecord(t.Context(), recordAt("source", at))
	day := at.Local().Format(dayLayout)
	s.diskMu.Lock()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.compressDay(ctx, day) }()
	cancel()
	s.diskMu.Unlock()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("compression ignored cancellation")
	}
	if _, err := os.Stat(filepath.Join(s.dir, day+".jsonl")); err != nil {
		t.Fatal("cancelled compression removed source", err)
	}
	files, err := filepath.Glob(filepath.Join(s.dir, ".ledger-compress-*"))
	if err != nil || len(files) != 0 {
		t.Fatalf("temporary outputs: %v %v", files, err)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "source"}); got.Record == nil {
		t.Fatal("cancelled compression lost record")
	}
}

func TestCancelledFileCopyDoesNotOpenSource(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	missing := filepath.Join(t.TempDir(), "missing")
	if err := copyFile(ctx, io.Discard, missing, 0, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled file copy opened input: %v", err)
	}
}
