package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func yesterdayNoon() time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local).AddDate(0, 0, -1)
}

func TestJournalBytesAndOffsetsMatchAppendOrder(t *testing.T) {
	dir := t.TempDir()
	at := yesterdayNoon()
	day := at.Local().Format(dayLayout)
	partial := []byte(`{"version":1,"record":`)
	if err := os.WriteFile(filepath.Join(dir, day+".jsonl"), partial, 0o600); err != nil {
		t.Fatal(err)
	}
	s := newStoreWith(t, dir, 1000, 2)
	scanned(t, s)
	records := []contract.Record{
		recordAt("call-one", at),
		{Kind: contract.RecordAccountChange, At: at.Add(time.Second), AccountID: "a", AccountChange: &contract.AccountChange{Order: 1}},
		{Kind: contract.RecordProcess, At: at.Add(2 * time.Second), Process: &contract.ProcessRecord{Phase: "start"}},
		recordAt("call-two", at.Add(3*time.Second)),
	}
	expected := append(slices.Clone(partial), '\n')
	offsets := map[string]int64{}
	for _, r := range records {
		data, err := json.Marshal(envelope{Version: 1, Record: r})
		if err != nil {
			t.Fatal(err)
		}
		if r.CallID != "" {
			offsets[r.CallID] = int64(len(expected))
		}
		expected = append(expected, data...)
		expected = append(expected, '\n')
		s.ObserveRecord(t.Context(), r)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	s.ObserveRecord(cancelled, recordAt("cancelled", at.Add(4*time.Second)))
	stored, err := os.ReadFile(filepath.Join(dir, day+".jsonl")) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, expected) {
		t.Fatalf("journal bytes=%d want=%d", len(stored), len(expected))
	}
	out := query(t, s, ledgerapi.Request{Kind: "calls", Sort: "start"})
	if out.Total != 2 || out.Status.WriteFailures != 1 || out.Status.SkippedLines != 1 || out.Status.Events != 2 {
		t.Fatalf("status=%+v total=%d", out.Status, out.Total)
	}
	for _, row := range out.Calls {
		if want, ok := offsets[row.Record.CallID]; !ok || row.Offset != want {
			t.Fatalf("call %s offset=%d want=%d", row.Record.CallID, row.Offset, offsets[row.Record.CallID])
		}
	}
	if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: "cancelled"}); got.Record != nil {
		t.Fatal("cancelled record entered the index")
	}
}

func TestLineLimitReconciliationByConfiguredMiB(t *testing.T) {
	for _, mib := range []int{1, 2} {
		t.Run(fmt.Sprintf("mib-%d", mib), func(t *testing.T) {
			limit := int64(mib) << 20
			dir := t.TempDir()
			s := newStoreWith(t, dir, 1000, mib)
			scanned(t, s)
			at := yesterdayNoon()
			day := at.Local().Format(dayLayout)
			var expected bytes.Buffer
			offsets := map[string]int64{}
			for _, size := range []int64{limit - 1, limit} {
				r, data := sizedRecord(t, int(size), at)
				offsets[r.CallID] = int64(expected.Len())
				expected.Write(data)
				s.ObserveRecord(t.Context(), r)
			}
			over, overData := sizedRecord(t, int(limit)+1, at)
			s.ObserveRecord(t.Context(), over)
			stored, err := os.ReadFile(filepath.Join(dir, day+".jsonl")) //nolint:gosec
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(stored, expected.Bytes()) {
				t.Fatalf("journal bytes=%d want=%d", len(stored), expected.Len())
			}
			out := query(t, s, ledgerapi.Request{Kind: "calls", Sort: "start"})
			if out.Total != 2 || out.Status.WriteFailures != 1 || out.Status.Calls != 2 {
				t.Fatalf("status=%+v total=%d", out.Status, out.Total)
			}
			for _, row := range out.Calls {
				if want, ok := offsets[row.Record.CallID]; !ok || row.Offset != want {
					t.Fatalf("call %s offset=%d want=%d", row.Record.CallID, row.Offset, offsets[row.Record.CallID])
				}
			}
			if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: over.CallID}); got.Record != nil {
				t.Fatal("oversized record entered the index")
			}
			reopen := t.TempDir()
			var file bytes.Buffer
			file.Write(expected.Bytes())
			file.Write(overData)
			after := recordAt("after-oversized", at.Add(time.Minute))
			tail, err := json.Marshal(envelope{Version: 1, Record: after})
			if err != nil {
				t.Fatal(err)
			}
			offsets[after.CallID] = int64(file.Len())
			file.Write(tail)
			file.WriteByte('\n')
			if err := os.WriteFile(filepath.Join(reopen, day+".jsonl"), file.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			rebuilt, err := openStore(config{Dir: reopen, RetentionDays: 30, IndexMaxCalls: 1000, MaxLineMiB: mib}, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(rebuilt.stop)
			scanned(t, rebuilt)
			reopened := query(t, rebuilt, ledgerapi.Request{Kind: "calls", Sort: "start"})
			if reopened.Total != 3 || reopened.Status.SkippedLines != 1 || reopened.Status.WriteFailures != 0 {
				t.Fatalf("reopen status=%+v total=%d", reopened.Status, reopened.Total)
			}
			for _, row := range reopened.Calls {
				if want, ok := offsets[row.Record.CallID]; !ok || row.Offset != want {
					t.Fatalf("reopened call %s offset=%d want=%d", row.Record.CallID, row.Offset, offsets[row.Record.CallID])
				}
			}
		})
	}
}
