package ledger

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func packedBytes(t *testing.T, dir, day string) int64 {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, day+".jsonl.gz")) //nolint:gosec
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, z) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return n
}

func dayFileOf(t *testing.T, s *store, day string) dayFile {
	t.Helper()
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	d := s.days[day]
	if d == nil {
		t.Fatalf("day %s is not in the bookkeeping", day)
	}
	copied := *d
	copied.bases = maps.Clone(d.bases)
	return copied
}

func TestRebuildKeepsTheDateLayoutAndEveryAbsolutePosition(t *testing.T) {
	now := time.Now()
	at := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local).AddDate(0, 0, -3)
	day := at.Local().Format(dayLayout)
	layouts := []struct {
		name  string
		build func(t *testing.T, s *store) ([]string, *snapshot)
		check func(t *testing.T, s *store)
	}{
		{"two-stagings-archive-and-raw", func(t *testing.T, s *store) ([]string, *snapshot) {
			s.ObserveRecord(t.Context(), recordAt("a0", at))
			s.ObserveRecord(t.Context(), recordAt("a1", at))
			if err := s.compressDay(t.Context(), day); err != nil {
				t.Fatal(err)
			}
			s.ObserveRecord(t.Context(), recordAt("b0", at.Add(time.Second)))
			if err := s.compressDay(t.Context(), day); err != nil {
				t.Fatal(err)
			}
			s.ObserveRecord(t.Context(), recordAt("c0", at.Add(2*time.Second)))
			return []string{"a0", "a1", "b0", "c0"}, nil
		}, func(t *testing.T, s *store) {
			if d := dayFileOf(t, s, day); d.generation < 2 || d.packedSize == 0 || d.source != "" {
				t.Fatalf("layout (a) precondition %+v", d)
			}
		}},
		{"staged-and-not-compressed", func(t *testing.T, s *store) ([]string, *snapshot) {
			s.ObserveRecord(t.Context(), recordAt("a0", at))
			if _, err := s.stageDay(t.Context(), day); err != nil {
				t.Fatal(err)
			}
			s.ObserveRecord(t.Context(), recordAt("b0", at.Add(time.Second)))
			return []string{"a0", "b0"}, nil
		}, func(t *testing.T, s *store) {
			if d := dayFileOf(t, s, day); d.source == "" || d.packedSize != 0 || d.sourcePacked {
				t.Fatalf("layout (b) precondition %+v", d)
			}
		}},
		{"published-with-the-source-kept", func(t *testing.T, s *store) ([]string, *snapshot) {
			s.ObserveRecord(t.Context(), recordAt("a0", at))
			if _, err := s.stageDay(t.Context(), day); err != nil {
				t.Fatal(err)
			}
			withDeniedUnlink(t, func() {
				if err := s.compressDay(t.Context(), day); err == nil {
					t.Error("the compression removed its packed source")
				}
			})
			s.ObserveRecord(t.Context(), recordAt("b0", at.Add(time.Second)))
			return []string{"a0", "b0"}, nil
		}, func(t *testing.T, s *store) {
			if d := dayFileOf(t, s, day); !d.sourcePacked || d.source == "" || d.packedSize == 0 {
				t.Fatalf("layout (c) precondition %+v", d)
			}
		}},
		{"archive-and-source-deleted-raw-kept", func(t *testing.T, s *store) ([]string, *snapshot) {
			for i := range 4 {
				s.ObserveRecord(t.Context(), recordAt("arch-"+strconv.Itoa(i), at))
			}
			if err := s.compressDay(t.Context(), day); err != nil {
				t.Fatal(err)
			}
			s.ObserveRecord(t.Context(), recordAt("late", at.Add(time.Second)))
			s.flush()
			before := s.readView()
			restore := obstructRawRemoval(t, filepath.Join(s.dir, day+".jsonl"))
			err := s.deleteDay(t.Context(), day)
			restore()
			if err == nil {
				t.Fatal("the obstructed deletion succeeded")
			}
			return []string{"late"}, &before
		}, func(t *testing.T, s *store) {
			d := dayFileOf(t, s, day)
			if d.archiveBase <= 0 || d.unpackedSize != d.archiveBase || d.packedSize != 0 || d.source != "" {
				t.Fatalf("layout (d1) precondition %+v", d)
			}
		}},
		{"archive-deleted-unpublished-source-kept", func(t *testing.T, s *store) ([]string, *snapshot) {
			s.ObserveRecord(t.Context(), recordAt("a0", at))
			if err := s.compressDay(t.Context(), day); err != nil {
				t.Fatal(err)
			}
			s.ObserveRecord(t.Context(), recordAt("b0", at.Add(time.Second)))
			staged, err := s.stageDay(t.Context(), day)
			if err != nil {
				t.Fatal(err)
			}
			s.ObserveRecord(t.Context(), recordAt("c0", at.Add(2*time.Second)))
			s.flush()
			before := s.readView()
			restore := obstructRawRemoval(t, filepath.Join(s.dir, staged.source))
			err = s.deleteDay(t.Context(), day)
			restore()
			if err == nil {
				t.Fatal("the obstructed deletion succeeded")
			}
			return []string{"b0", "c0"}, &before
		}, func(t *testing.T, s *store) {
			d := dayFileOf(t, s, day)
			if d.archiveBase <= 0 || d.packedSize != 0 || d.source == "" || d.sourcePacked {
				t.Fatalf("layout (d2) precondition %+v", d)
			}
		}},
	}
	for _, layout := range layouts {
		t.Run(layout.name, func(t *testing.T) {
			s := newStore(t, t.TempDir(), 100000)
			scanned(t, s)
			ids, carried := layout.build(t, s)
			s.flush()
			layout.check(t, s)
			beforeLayout, beforePositions := layoutOf(t, s, day), absolutePositions(t, s, day)
			if len(beforePositions) != len(ids) {
				t.Fatalf("retained records %d, want %d", len(beforePositions), len(ids))
			}
			before := dayFileOf(t, s, day)
			if before.unpackedSize != before.archiveBase+packedBytes(t, s.dir, day) {
				t.Fatalf("unpackedSize %d is not archiveBase %d plus the decompressed archive %d", before.unpackedSize, before.archiveBase, packedBytes(t, s.dir, day))
			}
			held := s.readView()
			if carried != nil {
				held = *carried
			}
			heldRows := held.summariesFor(t)
			readableBefore := map[string]bool{}
			mustRead := map[string]bool{}
			removed := 0
			for _, row := range heldRows {
				_, err := s.readFull(row)
				readableBefore[row.Record.CallID] = err == nil
				position := row.Offset
				if row.Segment >= 0 {
					position += before.bases[row.Segment]
				}
				mustRead[row.Record.CallID] = position >= before.archiveBase
				if !mustRead[row.Record.CallID] {
					removed++
					if err == nil {
						t.Fatalf("record %s before archiveBase %d is still readable", row.Record.CallID, before.archiveBase)
					}
				}
			}
			if before.archiveBase > 0 && removed == 0 {
				t.Fatalf("the held snapshot holds no record before archiveBase %d, the removed-file branch is not exercised", before.archiveBase)
			}
			scanned(t, s)
			if got := layoutOf(t, s, day); got != beforeLayout {
				t.Fatalf("the rebuild changed the date layout:\n%s\n%s", beforeLayout, got)
			}
			afterPositions := absolutePositions(t, s, day)
			if len(afterPositions) != len(beforePositions) {
				t.Fatalf("retained records %d then %d", len(beforePositions), len(afterPositions))
			}
			for id, offset := range beforePositions {
				if afterPositions[id] != offset {
					t.Fatalf("record %s moved from %d to %d", id, offset, afterPositions[id])
				}
			}
			after := dayFileOf(t, s, day)
			if after.unpackedSize != after.archiveBase+packedBytes(t, s.dir, day) {
				t.Fatalf("unpackedSize %d is not archiveBase %d plus the decompressed archive %d after the rebuild", after.unpackedSize, after.archiveBase, packedBytes(t, s.dir, day))
			}
			for _, row := range heldRows {
				_, err := s.readFull(row)
				if readable := err == nil; readable != readableBefore[row.Record.CallID] {
					t.Fatalf("held record %s changed readability across the rebuild: before=%v after=%v", row.Record.CallID, readableBefore[row.Record.CallID], readable)
				}
				if mustRead[row.Record.CallID] && err != nil {
					t.Fatalf("retained record %s became unreadable: %v", row.Record.CallID, err)
				}
			}
			info, err := os.Stat(filepath.Join(s.dir, day+".jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			rawBefore := info.Size()
			s.ObserveRecord(t.Context(), recordAt("after-rebuild", at.Add(time.Hour)))
			flushWithin(t, s)
			rows := allCalls(t, s)
			if len(rows) != len(ids)+1 {
				t.Fatalf("rows after the rebuild %d, want %d", len(rows), len(ids)+1)
			}
			for _, row := range rows {
				if row.Record.CallID == "after-rebuild" {
					if row.Day != day {
						t.Fatalf("the record written after the rebuild landed in %s, want %s", row.Day, day)
					}
					if row.Offset != rawBefore {
						t.Fatalf("the record written after the rebuild has offset %d, want the raw size %d", row.Offset, rawBefore)
					}
				}
				full, err := s.readFull(row)
				if err != nil || full.Record.CallID != row.Record.CallID || !full.Record.At.Equal(row.Record.At) {
					t.Fatalf("record %s is not readable after the rebuild: %v", row.Record.CallID, err)
				}
			}
		})
	}
}

func TestFailedRebuildCycleCountsThreeFailuresAndStillMaintains(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 2000)
	scanned(t, s)
	at := time.Now().Truncate(time.Hour)
	expired := at.AddDate(0, 0, -40).Local().Format(dayLayout)
	s.ObserveRecord(t.Context(), recordAt("kept", at))
	s.ObserveRecord(t.Context(), recordAt("old", at.AddDate(0, 0, -40)))
	s.flush()
	broken := filepath.Join(dir, at.Local().Format(dayLayout)+".jsonl.gz")
	if err := os.WriteFile(broken, []byte("broken gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	appendPoisoned(t, s)
	s.flush()
	before := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if before.Ready || before.MaintenanceFailures != 1 {
		t.Fatalf("precondition %+v", before)
	}
	done := make(chan struct{})
	go func() {
		s.cycle(t.Context(), at)
		close(done)
	}()
	waitFor(t, "the first failed rebuild attempt", func() bool {
		return maintenanceFailuresOf(s) > before.MaintenanceFailures
	})
	if mid := query(t, s, ledgerapi.Request{Kind: "status"}).Status; mid.Ready {
		t.Fatal("the index was ready between two failed rebuild attempts")
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("cycle did not return within 10s")
	}
	after := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if after.Ready {
		t.Fatal("the index is ready after three failed rebuilds")
	}
	if after.MaintenanceFailures != before.MaintenanceFailures+3 {
		t.Fatalf("maintenance failures %d, want %d", after.MaintenanceFailures, before.MaintenanceFailures+3)
	}
	if _, err := os.Stat(filepath.Join(dir, expired+".jsonl")); !os.IsNotExist(err) {
		t.Fatalf("the expired day was not deleted in the failing cycle: %v", err)
	}
	s.ioMu.Lock()
	_, pending := s.days[expired]
	s.ioMu.Unlock()
	if pending {
		t.Fatal("the expired day stayed in the bookkeeping")
	}
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	recovered := make(chan struct{})
	go func() {
		s.cycle(t.Context(), at)
		close(recovered)
	}()
	select {
	case <-recovered:
	case <-time.After(10 * time.Second):
		t.Fatal("the recovering cycle did not return within 10s")
	}
	final := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if !final.Ready || final.MaintenanceFailures != before.MaintenanceFailures+3 {
		t.Fatalf("status after the recovering cycle %+v", final)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 1 {
		t.Fatalf("rows after the recovery %d", got.Total)
	}
}

func waitGroupWithin(t *testing.T, wg *sync.WaitGroup) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("the writer goroutines did not finish within 60s")
	}
}

func waitForStack(t *testing.T, what, needle string) {
	t.Helper()
	buf := make([]byte, 8<<20)
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		n := runtime.Stack(buf, true)
		if bytes.Contains(buf[:n], []byte(needle)) {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", what)
		case <-ticker.C:
		}
	}
}

func awaitStopStart(t *testing.T, s *store) {
	t.Helper()
	waitFor(t, "stop to mark the store closed", func() bool {
		s.ioMu.Lock()
		closed := s.closed
		s.ioMu.Unlock()
		return closed
	})
}

func TestStopRacesWithMaintenanceInFlight(t *testing.T) {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local)
	oldestAt := today.AddDate(0, 0, -7)
	oldest := oldestAt.Local().Format(dayLayout)
	nextAt := oldestAt.AddDate(0, 0, 1)
	writeOldest := func(t *testing.T, s *store, _ string) {
		t.Helper()
		for i := range 40 {
			s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("old-%02d", i), oldestAt.Add(time.Duration(i)*time.Second)))
		}
	}
	cases := []struct {
		name    string
		setup   func(t *testing.T, s *store, dir string)
		prepare func(t *testing.T, s *store, dir string)
	}{
		{"stop-while-a-compression-is-in-flight", func(t *testing.T, s *store, dir string) {
			writeOldest(t, s, dir)
			for i := range 40 {
				s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("next-%02d", i), nextAt.Add(time.Duration(i)*time.Second)))
			}
		}, func(t *testing.T, s *store, _ string) {
			s.pipe.commandSlots = 1
			var once sync.Once
			reached, release := make(chan struct{}), make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			s.pipe.gate = func() {
				s.ioMu.Lock()
				staged := s.days[oldest] != nil && s.days[oldest].generation > 0
				s.ioMu.Unlock()
				if staged {
					once.Do(func() { close(reached) })
					<-release
				}
			}
			s.start(t.Context())
			select {
			case <-reached:
			case <-time.After(10 * time.Second):
				t.Fatal("the first compression did not submit its date command")
			}
			waitFor(t, "the second compression to wait for a command slot while holding diskMu", func() bool {
				_, waiters := s.waiterCounts()
				return waiters == 1
			})
			if d := dayFileOf(t, s, oldest); d.packedSize == 0 || d.source != "" || d.generation == 0 {
				t.Fatalf("the first compression left no file effects before the stop %+v", d)
			}
			stopped := make(chan struct{})
			go func() {
				s.stop()
				close(stopped)
			}()
			waitFor(t, "the store to be sealed", func() bool { return s.sealed() })
			select {
			case <-stopped:
				t.Fatal("stop finished while the index goroutine was stopped")
			default:
			}
			close(release)
			select {
			case <-stopped:
			case <-time.After(10 * time.Second):
				t.Fatal("stop did not finish after the compression was released")
			}
		}},
		{"stop-while-a-day-deletion-is-in-flight", func(t *testing.T, s *store, dir string) {
			writeOldest(t, s, dir)
			s.flush()
			restore := obstructRawRemoval(t, filepath.Join(dir, oldest+".jsonl"))
			err := s.deleteDay(t.Context(), oldest)
			restore()
			if err == nil {
				t.Fatal("the obstructed deletion succeeded")
			}
		}, func(t *testing.T, s *store, dir string) {
			stopped := make(chan struct{})
			func() {
				s.diskMu.Lock()
				defer s.diskMu.Unlock()
				s.start(t.Context())
				waitForStack(t, "the maintenance goroutine to enter deleteDay", "(*store).deleteDay")
				go func() {
					s.stop()
					close(stopped)
				}()
				awaitStopStart(t, s)
				select {
				case <-stopped:
					t.Fatal("stop finished while the deletion was in flight")
				default:
				}
				if _, err := os.Stat(filepath.Join(dir, oldest+".jsonl")); err != nil {
					t.Fatalf("the in-flight deletion removed the raw file before it was released: %v", err)
				}
			}()
			select {
			case <-stopped:
			case <-time.After(10 * time.Second):
				t.Fatal("stop did not finish after the deletion was released")
			}
			if _, err := os.Stat(filepath.Join(dir, oldest+".jsonl")); !os.IsNotExist(err) {
				t.Fatalf("the in-flight deletion did not finish its file effects: %v", err)
			}
		}},
		{"stop-while-maintenance-waits-for-a-command-slot", writeOldest, func(t *testing.T, s *store, _ string) {
			s.pipe.commandSlots = 1
			g := newGate(t, s)
			g.hold()
			s.activate(t.Context(), s.cfg, 2)
			g.awaitReached(t)
			s.start(t.Context())
			waitFor(t, "the maintenance goroutine to wait for a command slot", func() bool {
				_, waiters := s.waiterCounts()
				return waiters == 1
			})
			stopped := make(chan struct{})
			go func() {
				s.stop()
				close(stopped)
			}()
			waitFor(t, "the store to be sealed", func() bool { return s.sealed() })
			select {
			case <-stopped:
				t.Fatal("stop finished while the index goroutine was stopped")
			default:
			}
			g.open()
			select {
			case <-stopped:
			case <-time.After(10 * time.Second):
				t.Fatal("stop did not finish after the gate opened")
			}
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			s, _, err := acquire(config{Dir: dir, RetentionDays: 2, IndexMaxCalls: 1000000, MaxLineMiB: 2})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { release(s) })
			for i := range 10 {
				s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("today-%02d", i), today.Add(time.Duration(i)*time.Second)))
			}
			testCase.setup(t, s, dir)
			scanned(t, s)
			testCase.prepare(t, s, dir)
			terminal := s.terminalSnapshot()
			if terminal == nil || !terminal.status.Ready {
				t.Fatalf("terminal snapshot %+v", terminal)
			}
			rows, err := terminal.summaries(ledgerapi.Window{})
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				if _, err := s.readFull(row); err != nil {
					t.Fatalf("terminal record %s is not readable: %v", row.Record.CallID, err)
				}
			}
			if items, weight := s.pendingItems(); items != 0 || weight != 0 {
				t.Fatalf("occupancy after the stop items=%d weight=%d", items, weight)
			}
			rebuilt, err := openStore(s.cfg, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(rebuilt.stop)
			scanned(t, rebuilt)
			if visibleIdentity(t, rebuilt) != visibleIdentity(t, s) {
				t.Fatalf("the terminal snapshot and a rescan of the final directory disagree (%d terminal rows)", len(rows))
			}
		})
	}
}

func TestDrainAppliesEveryQueuedCommand(t *testing.T) {
	at := time.Now().Truncate(time.Hour)
	yesterday := at.AddDate(0, 0, -1)
	yesterdayDay := yesterday.Local().Format(dayLayout)
	cases := []struct {
		name   string
		queue  func(t *testing.T, s *store)
		verify func(t *testing.T, s *store)
	}{
		{"queued-day-deletion", func(t *testing.T, s *store) {
			appendCommand(t, s, &item{kind: itemDay, day: yesterdayDay, drop: true})
		}, func(t *testing.T, s *store) {
			out := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500})
			if out.Total != 8 {
				t.Fatalf("the queued day deletion was not applied: %d rows", out.Total)
			}
			for _, row := range out.Calls {
				if row.Day == yesterdayDay {
					t.Fatalf("the deleted day %s is still visible", yesterdayDay)
				}
			}
		}},
		{"queued-hot-reload", func(t *testing.T, s *store) {
			s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 4, MaxLineMiB: 2}, 2)
		}, func(t *testing.T, s *store) {
			out := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500})
			if out.Status.CallsTrimmedCount != 16 || out.Status.Calls != 0 {
				t.Fatalf("the queued hot reload was not applied: %+v", out.Status)
			}
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			s, _, err := acquire(config{Dir: t.TempDir(), RetentionDays: 30, IndexMaxCalls: 1000})
			if err != nil {
				t.Fatal(err)
			}
			scanned(t, s)
			g := newGate(t, s)
			g.hold()
			for i := range 8 {
				s.ObserveRecord(t.Context(), recordAt("y"+strconv.Itoa(i), yesterday.Add(time.Duration(i)*time.Second)))
				s.ObserveRecord(t.Context(), recordAt("t"+strconv.Itoa(i), at.Add(time.Duration(i)*time.Second)))
			}
			g.awaitReached(t)
			testCase.queue(t, s)
			appended, _ := s.sequences()
			released := make(chan struct{})
			go func() {
				release(s)
				close(released)
			}()
			waitFor(t, "the store to be sealed", func() bool { return s.sealed() })
			select {
			case <-released:
				t.Fatal("release finished while the index goroutine was stopped")
			default:
			}
			g.open()
			select {
			case <-released:
			case <-time.After(5 * time.Second):
				t.Fatal("release did not finish after the gate opened")
			}
			terminal := s.terminalSnapshot()
			if terminal == nil || terminal.applied != appended {
				t.Fatalf("terminal snapshot %+v, want applied %d", terminal, appended)
			}
			if !s.indexerExited() {
				t.Fatal("the index goroutine outlived the drain")
			}
			testCase.verify(t, s)
			if items, weight := s.pendingItems(); items != 0 || weight != 0 {
				t.Fatalf("occupancy after the drain items=%d weight=%d", items, weight)
			}
		})
	}
}

func TestQueriesAfterACommandSeeItsEffect(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	g := newGate(t, s)
	at := time.Now().Truncate(time.Second)
	s.ObserveRecord(t.Context(), recordAt("one", at))
	s.ObserveRecord(t.Context(), recordAt("two", at.Add(time.Second)))
	s.flush()
	g.hold()
	s.activate(t.Context(), config{Dir: s.dir, RetentionDays: 30, IndexMaxCalls: 1}, 2)
	pending := beginQuery(s, ledgerapi.Request{Kind: "calls"})
	waitFor(t, "the query to reach the barrier", func() bool {
		waiters, _ := s.waiterCounts()
		return waiters == 1
	})
	select {
	case got := <-pending:
		t.Fatalf("the query returned before the hot reload command was applied: %+v", got.result)
	default:
	}
	g.open()
	out := awaitQuery(t, pending)
	if out.Total != 0 || !out.Status.CallsTrimmed || out.Status.CallsTrimmedCount != 2 {
		t.Fatalf("the query after the hot reload command %+v", out.Status)
	}
}

func TestEveryWriterSeesItsOwnWriteInEveryQueryKind(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 25 {
				id := fmt.Sprintf("w%d-%03d", w, i)
				when := at.Add(time.Duration(w*1000+i) * time.Second)
				before := query(t, s, ledgerapi.Request{Kind: "status"}).Status
				s.ObserveRecord(t.Context(), recordAt(id, when))
				s.ObserveRecord(t.Context(), contract.Record{Kind: contract.RecordAccountChange, At: when, AccountID: id, AccountChange: &contract.AccountChange{Order: uint64(w*1000 + i + 1)}}) //nolint:gosec
				window := ledgerapi.Window{From: when, Until: when.Add(time.Nanosecond)}
				if out, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "calls", Window: window, Limit: 500}); err != nil || out.Total != 1 {
					t.Errorf("calls after %s: total=%d err=%v", id, out.Total, err)
					return
				}
				if out, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "call", CallID: id}); err != nil || out.Record == nil {
					t.Errorf("call after %s: err=%v", id, err)
					return
				}
				if out, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "stats", Window: window}); err != nil || out.Total != 1 {
					t.Errorf("stats after %s: total=%d err=%v", id, out.Total, err)
					return
				}
				if out, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "events", Filter: ledgerapi.Filter{Account: id}}); err != nil || out.Total != 1 {
					t.Errorf("events after %s: total=%d err=%v", id, out.Total, err)
					return
				}
				if out, err := s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "status"}); err != nil || !out.Status.Ready || out.Status.Calls < before.Calls+1 || out.Status.Events < before.Events+1 {
					t.Errorf("status after %s: %+v err=%v", id, out.Status, err)
					return
				}
			}
		}()
	}
	waitGroupWithin(t, &wg)
	if got := query(t, s, ledgerapi.Request{Kind: "status"}).Status; got.Calls != 100 || got.Events != 100 {
		t.Fatalf("final status %+v", got)
	}
}

func TestBudgetFullWithCommandsAndAnInFlightBatch(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	s.pipe.budgetBytes = 16 * minEntryWeight
	s.pipe.commandSlots = 4
	g := newGate(t, s)
	at := time.Now().Truncate(time.Second)
	g.hold()
	for i := range 16 {
		s.ObserveRecord(t.Context(), recordAt("r"+strconv.Itoa(i), at))
	}
	g.awaitReached(t)
	for i := range 4 {
		appendCommand(t, s, &item{kind: itemDay, day: fmt.Sprintf("1970-01-0%d", i+1), state: dayState{generation: uint64(i + 1)}})
	}
	blockedEntry := make(chan struct{})
	go func() {
		s.ObserveRecord(t.Context(), recordAt("blocked-entry", at))
		close(blockedEntry)
	}()
	blockedCommand := make(chan struct{})
	go func() {
		appendCommand(t, s, &item{kind: itemDay, day: "1970-01-05", state: dayState{generation: 5}})
		close(blockedCommand)
	}()
	waitFor(t, "one entry and one command waiter", func() bool {
		barrier, admit := s.waiterCounts()
		return barrier == 0 && admit == 2
	})
	items, weight := s.pendingItems()
	if items != 16+4 || weight != 16*minEntryWeight {
		t.Fatalf("occupancy items=%d weight=%d", items, weight)
	}
	entryHigh, commandHigh, used, commands := s.occupancy()
	if entryHigh > s.pipe.budgetBytes || commandHigh > s.pipe.commandSlots || used != s.pipe.budgetBytes || commands != 4 {
		t.Fatalf("high water entry=%d command=%d used=%d commands=%d", entryHigh, commandHigh, used, commands)
	}
	if !s.ioMu.TryLock() {
		t.Fatal("an admission wait holds ioMu")
	}
	s.ioMu.Unlock()
	g.open()
	select {
	case <-blockedEntry:
	case <-time.After(5 * time.Second):
		t.Fatal("the blocked entry did not proceed")
	}
	select {
	case <-blockedCommand:
	case <-time.After(5 * time.Second):
		t.Fatal("the blocked command did not proceed")
	}
	s.flush()
	if items, weight := s.pendingItems(); items != 0 || weight != 0 {
		t.Fatalf("occupancy after the drain items=%d weight=%d", items, weight)
	}
	if entryHigh, commandHigh, _, _ := s.occupancy(); entryHigh > s.pipe.budgetBytes || commandHigh > s.pipe.commandSlots {
		t.Fatalf("high water entry=%d command=%d", entryHigh, commandHigh)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "calls"}); got.Total != 17 {
		t.Fatalf("rows after the drain %d", got.Total)
	}
}

func TestMaintenanceHoldsDiskMuWhileItWaitsForACommandSlot(t *testing.T) {
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	s.pipe.commandSlots = 4
	g := newGate(t, s)
	at := time.Now().Truncate(time.Hour).AddDate(0, 0, -1)
	day := at.Local().Format(dayLayout)
	s.ObserveRecord(t.Context(), recordAt("staged", at))
	g.hold()
	for i := range 4 {
		appendCommand(t, s, &item{kind: itemDay, day: fmt.Sprintf("1970-01-0%d", i+1), state: dayState{generation: uint64(i + 1)}})
	}
	g.awaitReached(t)
	done := make(chan error, 1)
	go func() { done <- s.compressDay(t.Context(), day) }()
	waitFor(t, "the compression to wait for a command slot", func() bool {
		_, waiters := s.waiterCounts()
		return waiters == 1
	})
	if !s.ioMu.TryLock() {
		t.Fatal("the command slot wait holds ioMu")
	}
	s.ioMu.Unlock()
	if s.diskMu.TryLock() {
		s.diskMu.Unlock()
		t.Fatal("the waiting compression does not hold diskMu")
	}
	if _, err := os.Stat(filepath.Join(s.dir, day+".jsonl")); err != nil {
		t.Fatalf("the day was staged before its command slot was available: %v", err)
	}
	g.open()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the compression did not proceed")
	}
	s.flush()
	if items, weight := s.pendingItems(); items != 0 || weight != 0 {
		t.Fatalf("occupancy after the compression items=%d weight=%d", items, weight)
	}
}

func retainedRows(t *testing.T, s *store) int {
	t.Helper()
	x := owned(t, s)
	total := len(x.tail)
	for _, b := range x.blocks {
		total += b.count
	}
	return total
}

func TestMixedBlockPagingAndWholeDayDeletionReconciliation(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 1000000)
	scanned(t, s)
	now := time.Now()
	at := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local).AddDate(0, 0, -2)
	dayA := at.Local().Format(dayLayout)
	dayB := at.AddDate(0, 0, -1).Local().Format(dayLayout)
	for i := range 512 {
		when := at.Add(time.Duration(i) * time.Second)
		if i%2 == 1 {
			when = at.AddDate(0, 0, -1).Add(time.Duration(i) * time.Second)
		}
		s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("m-%03d", i), when))
	}
	s.flush()
	status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if status.CallsTrimmed || status.CallsTrimmedCount != 0 || status.Calls != 512 {
		t.Fatalf("precondition %+v", status)
	}
	perDay := map[string]int{}
	for _, row := range allCalls(t, s) {
		perDay[row.Day]++
	}
	if perDay[dayA] != 256 || perDay[dayB] != 256 {
		t.Fatalf("the mixed block does not hold 256 records per day: %v", perDay)
	}
	first := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500})
	second := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500, Offset: 500})
	if first.Total != 512 || len(first.Calls) != 500 || len(second.Calls) != 12 {
		t.Fatalf("paging over the mixed block: total=%d first=%d second=%d", first.Total, len(first.Calls), len(second.Calls))
	}
	if rows := allCalls(t, s); len(rows) != 512 {
		t.Fatalf("visible rows before the deletion %d", len(rows))
	}
	if status.Calls != retainedRows(t, s) {
		t.Fatalf("online calls %d against %d retained rows", status.Calls, retainedRows(t, s))
	}
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	if visibleIdentity(t, rebuilt) != visibleIdentity(t, s) {
		t.Fatal("the online index and a rescan disagree before the deletion")
	}
	if err := s.deleteDay(t.Context(), dayA); err != nil {
		t.Fatal(err)
	}
	s.flush()
	online := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if online.Calls != 512 {
		t.Fatalf("online calls after the deletion %d, want 512", online.Calls)
	}
	if online.Calls != retainedRows(t, s) {
		t.Fatalf("online calls %d against %d retained rows", online.Calls, retainedRows(t, s))
	}
	if rows := allCalls(t, s); len(rows) != 256 {
		t.Fatalf("online visible rows after the deletion %d", len(rows))
	}
	rescanned, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rescanned.stop)
	scanned(t, rescanned)
	after := query(t, rescanned, ledgerapi.Request{Kind: "status"}).Status
	if after.Calls != 256 {
		t.Fatalf("rescanned calls after the deletion %d, want 256", after.Calls)
	}
	if after.Calls != retainedRows(t, rescanned) {
		t.Fatalf("rescanned calls %d against %d retained rows", after.Calls, retainedRows(t, rescanned))
	}
	if rows := allCalls(t, rescanned); len(rows) != 256 {
		t.Fatalf("rescanned visible rows after the deletion %d", len(rows))
	}
	if visibleIdentity(t, rescanned) != visibleIdentity(t, s) {
		t.Fatal("the online index and a rescan disagree after the deletion")
	}
}

func TestConcurrentRunWithTrimmingKeepsTheInvariants(t *testing.T) {
	s, _, err := acquire(config{Dir: t.TempDir(), RetentionDays: 2, IndexMaxCalls: 600, MaxLineMiB: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(s) })
	scanned(t, s)
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local)
	expiredAt := today.AddDate(0, 0, -2)
	expired := expiredAt.Local().Format(dayLayout)
	for i := range 60 {
		s.ObserveRecord(t.Context(), contract.Record{Kind: contract.RecordAccountChange, At: expiredAt.Add(time.Duration(i) * time.Second), AccountID: fmt.Sprintf("x-%02d", i), AccountChange: &contract.AccountChange{Order: uint64(i + 1)}})
	}
	s.flush()
	var written atomic.Int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 1100 {
			s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("c-%04d", i), today.Add(time.Duration(i)*time.Second)))
			written.Add(1)
		}
	}()
	for w := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 20 {
				s.ObserveRecord(t.Context(), contract.Record{Kind: contract.RecordAccountChange, At: today.Add(time.Duration(i) * time.Second), AccountID: fmt.Sprintf("t%d-%02d", w, i), AccountChange: &contract.AccountChange{Order: uint64(w*1000 + i + 1)}}) //nolint:gosec
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 6 {
			s.maintain(t.Context(), time.Now())
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 40 {
			_, _ = s.Query(context.Background(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: "calls", Limit: 10})
		}
	}()
	waitGroupWithin(t, &wg)
	s.flush()
	for i := range 5 {
		s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("late-%02d", i), today.Add(time.Duration(2000+i)*time.Second)))
		written.Add(1)
	}
	s.flush()
	x := owned(t, s)
	status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if status.WriteFailures != 0 {
		t.Fatalf("write failures %d, the attempt count can no longer stand for successful writes", status.WriteFailures)
	}
	rows := allCalls(t, s)
	stored := eventRowsOf(t, x.event)
	if len(rows) == 0 || len(rows) != status.Calls || len(stored) == 0 {
		t.Fatalf("the fixture left %d visible calls (status %d) and %d events, the invariants would be vacuous", len(rows), status.Calls, len(stored))
	}
	for _, row := range rows {
		state, ok := x.dates[row.Day]
		if !ok || state.generation != row.DayGeneration {
			t.Fatalf("visible call %s refers to (%s, %d) which is not a current date state", row.Record.CallID, row.Day, row.DayGeneration)
		}
	}
	for _, event := range stored {
		state, ok := x.dates[event.Day]
		if !ok || state.generation != event.Generation {
			t.Fatalf("visible event refers to (%s, %d) which is not a current date state", event.Day, event.Generation)
		}
	}
	if status.Calls > x.indexMaxCalls {
		t.Fatalf("calls %d exceed the applied limit %d", status.Calls, x.indexMaxCalls)
	}
	if uint64(status.Calls)+status.CallsTrimmedCount > uint64(written.Load()) { //nolint:gosec
		t.Fatalf("calls %d plus trimmed %d exceed the %d written call records", status.Calls, status.CallsTrimmedCount, written.Load())
	}
	if !status.CallsTrimmed {
		t.Fatal("the fixture did not trim, the invariants would be vacuous")
	}
	if _, ok := x.dates[expired]; ok {
		t.Fatalf("the expired day %s survived the retention pass, the resurrection invariant is not exercised", expired)
	}
}

func TestReplayWarningReportsTheAccumulatedFailureCount(t *testing.T) {
	handler := &captureHandler{}
	previous := slog.Default()
	slog.SetDefault(slog.New(handler))
	t.Cleanup(func() { slog.SetDefault(previous) })
	dir := t.TempDir()
	s := newStore(t, dir, 100000)
	scanned(t, s)
	at := time.Now().Truncate(time.Second)
	for i := range 1536 {
		r := recordAt("row-"+strconv.Itoa(i), at)
		r.Call.Model = noisy(i, 4096)
		s.ObserveRecord(t.Context(), r)
	}
	s.flush()
	s.activate(t.Context(), config{Dir: dir, RetentionDays: 30, IndexMaxCalls: 100000, IndexMaxMiB: 1}, 2)
	s.flush()
	handler.reset()
	initials, err := s.scanBoundary(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	history, _, err := s.replay(t.Context(), initials)
	if err != nil {
		t.Fatal(err)
	}
	if history.warns < 2 {
		t.Fatalf("the fixture produced %d replay warnings, the assertion needs more than one", history.warns)
	}
	want := strconv.FormatUint(history.warns, 10)
	if !slices.Contains(handler.values("failures"), want) {
		t.Fatalf("no replay warning reported %s failures: %v", want, handler.values("failures"))
	}
}

func TestFreezePanicWarningCarriesThePanicDiagnostic(t *testing.T) {
	handler := &captureHandler{}
	previous := slog.Default()
	slog.SetDefault(slog.New(handler))
	t.Cleanup(func() { slog.SetDefault(previous) })
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	s.ObserveRecord(t.Context(), recordAt("kept", time.Now().Truncate(time.Second)))
	x := owned(t, s)
	x.blocks = append(x.blocks, nil)
	x.dirty = true
	handler.reset()
	s.flush()
	waitFor(t, "the maintenance warning of the freeze panic", func() bool {
		return len(handler.values("detail")) > 0
	})
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		var b *block
		_ = b.data
	}()
	want := fmt.Sprintf("%T", recovered)
	details := handler.values("detail")
	if len(details) != 1 || !strings.Contains(details[0], want) {
		t.Fatalf("the maintenance warning carries no panic diagnostic of type %s: %v", want, details)
	}
	if strings.Contains(details[0], "kept") || strings.Contains(details[0], "example") {
		t.Fatalf("the panic diagnostic leaked record content: %q", details[0])
	}
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; status.Ready || status.MaintenanceFailures != 1 {
		t.Fatalf("status after the freeze panic %+v", status)
	}
}
