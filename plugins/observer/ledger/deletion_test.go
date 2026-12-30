package ledger

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func obstructRawRemoval(t *testing.T, path string) func() {
	t.Helper()
	saved := path + ".saved"
	if err := os.Rename(path, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(path, "occupied")
	if err := os.WriteFile(child, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(child); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(saved, path); err != nil {
			t.Fatal(err)
		}
	}
}

func assertRetainedRecords(t *testing.T, s *store, ids []string, events int) {
	t.Helper()
	assertFileWindow(t, s)
	list := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500})
	if list.Total != len(ids) {
		t.Fatalf("calls=%d want=%d", list.Total, len(ids))
	}
	var actual []string
	for _, row := range list.Calls {
		actual = append(actual, row.Record.CallID)
		full, err := s.readFull(row)
		if err != nil || full.Record.CallID != row.Record.CallID {
			t.Fatalf("full record %s: got=%s error=%v", row.Record.CallID, full.Record.CallID, err)
		}
	}
	want := slices.Clone(ids)
	slices.Sort(want)
	slices.Sort(actual)
	if !slices.Equal(actual, want) {
		t.Fatalf("call IDs=%v want=%v", actual, want)
	}
	if len(ids) > 0 {
		for _, id := range []string{ids[0], ids[len(ids)-1]} {
			if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: id}); got.Record == nil {
				t.Fatalf("missing full record %s", id)
			}
		}
	}
	if got := query(t, s, ledgerapi.Request{Kind: "events"}); got.Total != events {
		t.Fatalf("events=%d want=%d", got.Total, events)
	}
}

func TestPartialDayDeletionRetainsOnlySurvivingFile(t *testing.T) {
	t.Parallel()
	for _, interrupted := range []bool{false, true} {
		name := "late-raw"
		if interrupted {
			name = "duplicated-prefix"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := newStore(t, dir, 10000)
			scanned(t, s)
			at := time.Now().Truncate(time.Hour).AddDate(0, 0, -2)
			day := at.Local().Format(dayLayout)
			raw := filepath.Join(dir, day+".jsonl")
			for i := range 256 {
				s.ObserveRecord(t.Context(), recordAt("archived-"+time.Duration(i).String(), at))
				s.ObserveRecord(t.Context(), recordAt("kept-"+time.Duration(i).String(), at.AddDate(0, 0, 2)))
			}
			s.ObserveRecord(t.Context(), contract.Record{Kind: contract.RecordProcess, At: at, Process: &contract.ProcessRecord{Phase: "start"}})
			if err := s.compressDay(t.Context(), day); err != nil {
				t.Fatal(err)
			}
			s.ObserveRecord(t.Context(), recordAt("late", at.Add(time.Second)))
			s.ObserveRecord(t.Context(), contract.Record{Kind: contract.RecordAccountChange, At: at.Add(time.Second), AccountID: "example", AccountChange: &contract.AccountChange{Order: 1}})
			if interrupted {
				data, err := os.ReadFile(raw) //nolint:gosec
				if err != nil {
					t.Fatal(err)
				}
				staged, err := s.stageDay(t.Context(), day)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.compressDay(t.Context(), day); err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{staged.source, day + ".jsonl"} {
					if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil { //nolint:gosec
						t.Fatal(err)
					}
				}
				rebuilt, err := openStore(s.cfg, func() error { return nil })
				if err != nil {
					t.Fatal(err)
				}
				s = rebuilt
				scanned(t, s)
			}
			block := indexBlocks(t, s)[0]
			stale := query(t, s, ledgerapi.Request{Kind: "calls", Filter: ledgerapi.Filter{Project: "alpha"}})
			var removed ledgerapi.Summary
			for _, row := range stale.Calls {
				if row.Record.CallID == "archived-0s" {
					removed = row
				}
			}
			if removed.Record.Call == nil {
				t.Fatal("archived snapshot missing")
			}
			query(t, s, ledgerapi.Request{Kind: "calls"})
			query(t, s, ledgerapi.Request{Kind: "stats"})
			query(t, s, ledgerapi.Request{Kind: "events"})
			query(t, s, ledgerapi.Request{Kind: "call", CallID: "archived-0s"})
			restore := obstructRawRemoval(t, raw)
			err := s.deleteDay(t.Context(), day)
			restore()
			if err == nil {
				t.Fatal("second removal unexpectedly succeeded")
			}
			if _, err := os.Stat(raw + ".gz"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("first removal did not succeed: %v", err)
			}
			if _, err := s.readFull(removed); err == nil {
				t.Fatal("removed archive was readable through an old snapshot")
			}
			if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "archived-0s"}); got.Record != nil {
				t.Error("deleted archive was returned from cache")
			}
			ids := []string{"late"}
			for i := range 256 {
				ids = append(ids, "kept-"+time.Duration(i).String())
			}
			assertRetainedRecords(t, s, ids, 1)
			if indexBlocks(t, s)[0] != block {
				t.Fatal("mixed index block was rewritten")
			}
			status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
			if !status.Earliest.Equal(at.Add(time.Second)) {
				t.Fatalf("earliest=%s want=%s", status.Earliest, at.Add(time.Second))
			}
			s.ObserveRecord(t.Context(), recordAt("later", at.Add(2*time.Second)))
			ids = append(ids, "later")
			assertRetainedRecords(t, s, ids, 1)
			if err := s.compressDay(t.Context(), day); err != nil {
				t.Fatal("compression referenced deleted archive", err)
			}
			assertRetainedRecords(t, s, ids, 1)
			rebuilt, err := openStore(s.cfg, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			scanned(t, rebuilt)
			assertRetainedRecords(t, rebuilt, ids, 1)
			if err := s.deleteDay(t.Context(), day); err != nil {
				t.Fatal(err)
			}
			assertRetainedRecords(t, s, ids[1:257], 0)
			restarted, err := openStore(s.cfg, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			scanned(t, restarted)
			assertRetainedRecords(t, restarted, ids[1:257], 0)
		})
	}
}

func TestPartialDeletionUpdatesRetentionSizeBeforeNextDay(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reopen    bool
		oldDays   int
		lateCalls int
		retain    bool
	}{
		{name: "same-store", oldDays: 2},
		{name: "reopen-under-limit", reopen: true, oldDays: 2, retain: true},
		{name: "reopen-over-limit", reopen: true, oldDays: 2, lateCalls: 19},
		{name: "reopen-expired", reopen: true, oldDays: 31},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := config{Dir: t.TempDir(), RetentionDays: 30, RetentionMiB: 1, IndexMaxCalls: 1000}
			s, _, err := acquire(cfg)
			if err != nil {
				t.Fatal(err)
			}
			current := s
			t.Cleanup(func() {
				if current != nil {
					release(current)
				}
			})
			scanned(t, s)
			at := time.Now().Truncate(time.Hour)
			old := at.AddDate(0, 0, -tc.oldDays)
			kept := at.AddDate(0, 0, -1)
			var ids []string
			for _, group := range []struct {
				id string
				at time.Time
				n  int
			}{{"old", old, 35}, {"kept", kept, 16}} {
				for i := range group.n {
					data := make([]byte, 32000)
					if _, err := rand.Read(data); err != nil {
						t.Fatal(err)
					}
					id := fmt.Sprintf("%s-%03d", group.id, i)
					r := recordAt(id, group.at)
					r.Call.Message = base64.StdEncoding.EncodeToString(data)
					s.ObserveRecord(t.Context(), r)
					if group.id == "kept" {
						ids = append(ids, id)
					}
				}
				if err := s.compressDay(t.Context(), group.at.Local().Format(dayLayout)); err != nil {
					t.Fatal(err)
				}
			}
			withLate := append(slices.Clone(ids), "late")
			s.ObserveRecord(t.Context(), recordAt("late", old.Add(time.Second)))
			day := old.Local().Format(dayLayout)
			raw := filepath.Join(s.dir, day+".jsonl")
			restore := obstructRawRemoval(t, raw)
			s.maintain(t.Context(), at)
			restore()
			assertRetainedRecords(t, s, withLate, 0)
			if got := query(t, s, ledgerapi.Request{Kind: "status"}).Status; got.MaintenanceFailures != 2 {
				t.Fatalf("partial deletion failures=%d", got.MaintenanceFailures)
			}
			if tc.reopen {
				release(s)
				current = nil
				s, _, err = acquire(cfg)
				if err != nil {
					t.Fatal(err)
				}
				current = s
				scanned(t, s)
				assertRetainedRecords(t, s, withLate, 0)
			}
			for i := range tc.lateCalls {
				data := make([]byte, 32000)
				if _, err := rand.Read(data); err != nil {
					t.Fatal(err)
				}
				id := fmt.Sprintf("late-%03d", i)
				late := recordAt(id, old.Add(2*time.Second))
				late.Call.Message = base64.StdEncoding.EncodeToString(data)
				s.ObserveRecord(t.Context(), late)
				withLate = append(withLate, id)
			}
			assertRetainedRecords(t, s, withLate, 0)
			if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "old-000"}); got.Record != nil {
				t.Fatal("deleted archive became visible")
			}
			s.maintain(t.Context(), at)
			if tc.retain {
				assertRetainedRecords(t, s, withLate, 0)
				if _, err := os.Stat(raw + ".gz"); err != nil {
					t.Fatal("retained raw file was not compressed", err)
				}
			} else {
				assertRetainedRecords(t, s, ids, 0)
				for _, ext := range []string{"", ".gz"} {
					if _, err := os.Stat(raw + ext); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("deleted date file %s: %v", ext, err)
					}
				}
				if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "late"}); got.Record != nil {
					t.Fatal("removed raw record remained visible")
				}
			}
			release(s)
			current = nil
			s, _, err = acquire(cfg)
			if err != nil {
				t.Fatal(err)
			}
			current = s
			scanned(t, s)
			if tc.retain {
				assertRetainedRecords(t, s, withLate, 0)
			} else {
				assertRetainedRecords(t, s, ids, 0)
			}
		})
	}
}

func TestStatusEarliestAfterFinalCallDateRemoval(t *testing.T) {
	for _, event := range []contract.Record{
		{Kind: contract.RecordProcess, Process: &contract.ProcessRecord{Phase: "start"}},
		{Kind: contract.RecordAccountChange, AccountID: "example", AccountChange: &contract.AccountChange{Order: 1}},
	} {
		t.Run(string(event.Kind), func(t *testing.T) {
			s := newStore(t, t.TempDir(), 512)
			scanned(t, s)
			now := time.Now().Truncate(time.Hour)
			old := now.AddDate(0, 0, -2)
			for i := range 513 {
				s.ObserveRecord(t.Context(), recordAt(fmt.Sprintf("evicted-%03d", i), old.Add(time.Duration(i)*time.Millisecond)))
			}
			s.flush()
			floor := owned(t, s).callFloor
			if floor.IsZero() {
				t.Fatal("calls did not exceed the index limit")
			}
			event.At = now
			s.ObserveRecord(t.Context(), event)
			if err := s.deleteDay(t.Context(), old.Local().Format(dayLayout)); err != nil {
				t.Fatal(err)
			}
			disk := fileRecords(t, s.dir)
			if len(disk) != 1 || disk[0].Kind != event.Kind || !disk[0].At.Equal(now) {
				t.Fatalf("retained file records=%+v", disk)
			}
			for _, kind := range []string{"status", "calls", "stats", "events"} {
				got := query(t, s, ledgerapi.Request{Kind: kind, Window: ledgerapi.Window{From: old}})
				if got.Status.Calls != 0 || got.Status.Events != 1 || !got.Status.Earliest.Equal(now) {
					t.Fatalf("%s status=%+v", kind, got.Status)
				}
				if (kind == "calls" || kind == "stats") && !got.Window.From.Equal(floor) {
					t.Fatalf("%s window=%s want=%s", kind, got.Window.From, floor)
				}
			}
			if err := s.deleteDay(t.Context(), now.Local().Format(dayLayout)); err != nil {
				t.Fatal(err)
			}
			status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
			if status.Calls != 0 || status.Events != 0 || !status.Earliest.IsZero() || status.FirstDay != "" || status.LastDay != "" {
				t.Fatalf("empty index status=%+v", status)
			}
		})
	}
}

func TestMaintenancePartialDeletionCountsFailureAndRetries(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(logger) })
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	s.cfg.RetentionDays = 1
	at := time.Now().AddDate(0, 0, -2)
	day := at.Local().Format(dayLayout)
	s.ObserveRecord(t.Context(), recordAt("archived", at))
	if err := s.compressDay(t.Context(), day); err != nil {
		t.Fatal(err)
	}
	s.ObserveRecord(t.Context(), recordAt("late", at.Add(time.Second)))
	restore := obstructRawRemoval(t, filepath.Join(s.dir, day+".jsonl"))
	s.maintain(t.Context(), time.Now())
	restore()
	status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	if status.MaintenanceFailures != 2 || !strings.Contains(logs.String(), `"operation":"maintenance"`) {
		t.Fatalf("failure not observable: status=%+v logs=%s", status, logs.String())
	}
	assertRetainedRecords(t, s, []string{"late"}, 0)
	s.maintain(t.Context(), time.Now())
	assertRetainedRecords(t, s, nil, 0)
	if len(s.days) != 0 || len(owned(t, s).dates) != 0 {
		t.Fatal("retry retained deleted date metadata")
	}
}
