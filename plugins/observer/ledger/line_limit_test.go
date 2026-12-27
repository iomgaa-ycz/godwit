package ledger

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func sizedRecord(t *testing.T, size int, at time.Time) (contract.Record, []byte) {
	t.Helper()
	r := recordAt(fmt.Sprintf("line-%d", size), at)
	r.Call.Model = ""
	data, err := json.Marshal(envelope{Version: 1, Record: r})
	if err != nil {
		t.Fatal(err)
	}
	r.Call.Model = strings.Repeat("m", size-len(data)-1)
	data, err = json.Marshal(envelope{Version: 1, Record: r})
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if len(data) != size {
		t.Fatalf("encoded line bytes=%d want=%d", len(data), size)
	}
	return r, data
}

func TestEncodedLineLimitWriteAndReopen(t *testing.T) {
	t.Parallel()
	for _, mib := range []int{1, 2} {
		limit := mib << 20
		for _, packed := range []bool{false, true} {
			t.Run(fmt.Sprintf("mib-%d/gzip-%v", mib, packed), func(t *testing.T) {
				s := newStoreWith(t, t.TempDir(), 1000, mib)
				scanned(t, s)
				at := time.Now().UTC().AddDate(0, 0, -1).Truncate(time.Second)
				day := at.Local().Format(dayLayout)
				var want []contract.Record
				var expected bytes.Buffer
				for _, size := range []int{limit - 1, limit} {
					r, data := sizedRecord(t, size, at)
					want = append(want, r)
					expected.Write(data)
					s.ObserveRecord(t.Context(), r)
				}
				path := filepath.Join(s.dir, day+".jsonl")
				data, err := os.ReadFile(path) //nolint:gosec
				if err != nil || !bytes.Equal(data, expected.Bytes()) {
					t.Fatalf("stored bytes=%d expected=%d error=%v", len(data), expected.Len(), err)
				}
				if packed {
					if err := s.compressDay(t.Context(), day); err != nil {
						t.Fatal(err)
					}
				}
				s.stop()
				rebuilt, err := openStore(s.cfg, func() error { return nil })
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(rebuilt.stop)
				scanned(t, rebuilt)
				status := query(t, rebuilt, ledgerapi.Request{Kind: "calls"})
				if status.Total != 2 || status.Status.SkippedLines != 0 || status.Status.WriteFailures != 0 {
					t.Fatalf("reopened total=%d status=%+v", status.Total, status.Status)
				}
				for _, r := range want {
					got := query(t, rebuilt, ledgerapi.Request{Kind: "call", CallID: r.CallID})
					if got.Record == nil || !reflect.DeepEqual(*got.Record, r) {
						t.Fatalf("record did not round trip: %s", r.CallID)
					}
				}
			})
		}
	}
}

func TestOversizedEncodedLineFailsBeforeDiskAndIndex(t *testing.T) {
	s := newStoreWith(t, t.TempDir(), 1000, 1)
	scanned(t, s)
	var logs bytes.Buffer
	oldLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(oldLog) })
	at := time.Now().UTC().Truncate(time.Second)
	r, _ := sizedRecord(t, (1<<20)+1, at)
	for range 2 {
		s.ObserveRecord(t.Context(), r)
	}
	if _, err := os.Stat(filepath.Join(s.dir, at.Local().Format(dayLayout)+".jsonl")); !os.IsNotExist(err) {
		t.Fatalf("oversized write touched disk: %v", err)
	}
	if status := query(t, s, ledgerapi.Request{Kind: "status"}).Status; status.WriteFailures != 2 || status.Calls != 0 {
		t.Fatalf("failed writes status=%+v", status)
	}
	if got := query(t, s, ledgerapi.Request{Kind: "call", CallID: r.CallID}); got.Record != nil {
		t.Fatal("rejected record entered index")
	}
	if got := query(t, s, ledgerapi.Request{Kind: "stats"}); got.Total != 0 {
		t.Fatalf("rejected record counted in statistics: %d", got.Total)
	}
	if lines := bytes.Count(logs.Bytes(), []byte{'\n'}); lines != 1 || !bytes.Contains(logs.Bytes(), []byte(`"level":"WARN"`)) || !bytes.Contains(logs.Bytes(), []byte(`"operation":"write"`)) || bytes.Contains(logs.Bytes(), []byte(r.CallID)) {
		t.Fatalf("failure warning=%s", logs.String())
	}
	s.ObserveRecord(t.Context(), recordAt("after-rejection", at))
	s.stop()
	rebuilt, err := openStore(s.cfg, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rebuilt.stop)
	scanned(t, rebuilt)
	if got := query(t, rebuilt, ledgerapi.Request{Kind: "calls"}); got.Total != 1 || got.Calls[0].Record.CallID != "after-rejection" || got.Status.SkippedLines != 0 {
		t.Fatalf("rejection damaged subsequent write: total=%d status=%+v", got.Total, got.Status)
	}
}

func TestScanRejectsOversizedJSONLineAndFindsNext(t *testing.T) {
	for _, packed := range []bool{false, true} {
		t.Run(fmt.Sprintf("gzip-%v", packed), func(t *testing.T) {
			at := time.Now().UTC().Truncate(time.Second)
			_, oversized := sizedRecord(t, (1<<20)+1, at)
			good := recordAt("after-oversized-json", at)
			line, err := json.Marshal(envelope{Version: 1, Record: good})
			if err != nil {
				t.Fatal(err)
			}
			data := append(oversized, append(line, '\n')...)
			dir := t.TempDir()
			path := filepath.Join(dir, at.Local().Format(dayLayout)+".jsonl")
			if packed {
				var compressed bytes.Buffer
				z := gzip.NewWriter(&compressed)
				if _, err := z.Write(data); err != nil {
					t.Fatal(err)
				}
				if err := z.Close(); err != nil {
					t.Fatal(err)
				}
				data, path = compressed.Bytes(), path+".gz"
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			s := newStoreWith(t, dir, 1000, 1)
			scanned(t, s)
			got := query(t, s, ledgerapi.Request{Kind: "calls"})
			if got.Total != 1 || got.Status.SkippedLines != 1 || got.Calls[0].Offset != (1<<20)+1 {
				t.Fatalf("scan total=%d status=%+v", got.Total, got.Status)
			}
			full := query(t, s, ledgerapi.Request{Kind: "call", CallID: good.CallID})
			if full.Record == nil || !reflect.DeepEqual(*full.Record, good) {
				t.Fatal("valid record after oversized JSON did not round trip")
			}
		})
	}
}
