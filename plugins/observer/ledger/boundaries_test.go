package ledger

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type cancelAfterRead struct {
	source   io.Reader
	cancel   context.CancelFunc
	consumed int
}

func (r *cancelAfterRead) Read(p []byte) (int, error) {
	n, err := r.source.Read(p)
	r.consumed += n
	r.cancel()
	if err != nil {
		return n, fmt.Errorf("cancel-after-read input: %w", err)
	}
	return n, nil
}

func TestScanCancellationBetweenFragments(t *testing.T) {
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	chunk := bytes.Repeat([]byte("x"), 64<<10)
	for range 256 {
		if _, err := z.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	for _, compressed := range []bool{false, true} {
		t.Run(fmt.Sprintf("gzip-%v", compressed), func(t *testing.T) {
			var source io.Reader = bytes.NewReader(bytes.Repeat([]byte("x"), 16<<20))
			if compressed {
				rd, err := gzip.NewReader(bytes.NewReader(packed.Bytes()))
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := rd.Close(); err != nil {
						t.Error(err)
					}
				}()
				source = rd
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reader := &cancelAfterRead{source: source, cancel: cancel}
			visits := 0
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			offset, err := lines(ctx, reader, 0, 1<<20, func(b []byte, at int64) {
				visits++
				t.Logf("visited bytes=%d offset=%d cancelled=%v", len(b), at, ctx.Err())
			})
			runtime.ReadMemStats(&after)
			t.Logf("compressed=%d expanded=%d consumed_after_cancel=%d offset=%d allocations=%d visits=%d err=%v", packed.Len(), 16<<20, reader.consumed, offset, after.TotalAlloc-before.TotalAlloc, visits, err)
			if !errors.Is(err, context.Canceled) || reader.consumed > 64<<10 || visits != 0 {
				t.Fatal("scan did not stop at the cancelled fragment")
			}
		})
	}
}

func TestVisibleEarliestAcrossOverlappingBlocks(t *testing.T) {
	s := newStore(t, t.TempDir(), 1024)
	scanned(t, s)
	base := time.Date(2026, 11, 23, 0, 0, 0, 0, time.Local)
	for i := range 1025 {
		at := base.Add(10 * time.Hour)
		if i >= 512 && i < 1024 {
			at = base.Add(9 * time.Hour)
			if i%2 == 1 {
				at = base.Add(11 * time.Hour)
			}
		}
		if i == 1024 {
			at = base.Add(12 * time.Hour)
		}
		r := recordAt(fmt.Sprintf("overlap-%04d", i), at)
		r.Call.Start = at.Add(-30 * time.Minute)
		s.ObserveRecord(t.Context(), r)
	}
	list := query(t, s, ledgerapi.Request{Kind: "calls", Limit: 500})
	status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
	earliest := base.Add(11 * time.Hour)
	until := base.Add(12*time.Hour + 30*time.Minute)
	stats := query(t, s, ledgerapi.Request{Kind: "stats", Window: ledgerapi.Window{Until: until}})
	expectedWidth := time.Minute
	expectedHours := 0.5
	t.Logf("floor=%s status_earliest=%s list_from=%s earliest_visible=%s total=%d bucket=%s expected_bucket=%s call_hours=%g expected_hours=%g", owned(t, s).callFloor, status.Earliest, list.Window.From, list.Calls[0].Record.At, list.Total, stats.BucketWidth, expectedWidth, stats.Overall.CallHours, expectedHours)
	if !status.Earliest.Equal(earliest) || !list.Window.From.Equal(earliest) || stats.BucketWidth != expectedWidth || stats.Overall.CallHours != expectedHours {
		t.Fatal("earliest timestamp and statistics use synthetic eviction floor")
	}
}

func TestFreshIdenticalRawSurvivesRestart(t *testing.T) {
	for _, identical := range []bool{false, true} {
		t.Run(fmt.Sprintf("identical-%v", identical), func(t *testing.T) {
			cfg := config{Dir: t.TempDir(), RetentionDays: 30, IndexMaxCalls: 1000}
			s, err := openStore(cfg, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			scanned(t, s)
			at := time.Date(2026, 11, 22, 12, 0, 0, 0, time.Local)
			first := recordAt("replayed", at)
			s.ObserveRecord(t.Context(), first)
			day := at.Format(dayLayout)
			if err := s.compressDay(t.Context(), day); err != nil {
				t.Fatal(err)
			}
			second := first
			if !identical {
				second = recordAt("distinct", at.Add(time.Second))
			}
			s.ObserveRecord(t.Context(), second)
			before := query(t, s, ledgerapi.Request{Kind: "calls"}).Total
			diskBefore := len(fileRecords(t, s.dir))
			rawInfo, err := os.Stat(filepath.Join(s.dir, day+".jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			s.stop()
			rebuilt, err := openStore(cfg, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			scanned(t, rebuilt)
			after := query(t, rebuilt, ledgerapi.Request{Kind: "calls"}).Total
			skip := rebuilt.days[day].pendingSize()
			if err := rebuilt.compressDay(t.Context(), day); err != nil {
				t.Fatal(err)
			}
			diskAfter := len(fileRecords(t, rebuilt.dir))
			t.Logf("identical=%v new_raw_bytes=%d recovery_skip=%d before=%d disk_before=%d after_restart=%d disk_after_compress=%d failures=%d skipped=%d", identical, rawInfo.Size(), skip, before, diskBefore, after, diskAfter, rebuilt.writeFailures+rebuilt.maintenanceFailures, owned(t, rebuilt).skippedLines)
			if before != 2 || diskBefore != 2 || after != 2 || diskAfter != 2 {
				t.Fatal("fresh raw records silently treated as old compression source")
			}
		})
	}
}
