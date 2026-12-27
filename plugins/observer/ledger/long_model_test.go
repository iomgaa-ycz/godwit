package ledger

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configpkg "github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestLongConfiguredModelLineLimit(t *testing.T) {
	for _, size := range []int{8 << 10, 70 << 10} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			upstream := strings.Repeat("m", size)
			raw, err := json.Marshal(map[string]any{"adapter": "fake", "models": []map[string]string{{"alias": "example", "name": upstream}}})
			if err != nil {
				t.Fatal(err)
			}
			acct, err := configpkg.ParseAccountBytes("example-account", raw)
			if err != nil {
				t.Fatal("configuration rejected", err)
			}
			if acct.UpstreamNames["example"] != upstream {
				t.Fatal("model changed by validation")
			}
			at := time.Now()
			r := recordAt("valid-long-configured-model", at)
			r.Call.Attempts = nil
			for i := range 64 {
				r.Call.Attempts = append(r.Call.Attempts, contract.AttemptRecord{Seq: i + 1, Round: i + 1, Account: acct.ID, Adapter: acct.Adapter, Model: "example", UpstreamModel: acct.UpstreamNames["example"], Start: at.Add(-time.Second), End: contract.AttemptFailure, Category: contract.Transient, Status: 503, Next: contract.NextCandidate})
			}
			data, err := json.Marshal(envelope{Version: 1, Record: r})
			if err != nil {
				t.Fatal(err)
			}
			wantTotal := 1
			if size == 70<<10 {
				wantTotal = 0
			}
			if (len(data)+1 > 1<<20) != (wantTotal == 0) {
				t.Fatalf("invalid witness size %d", len(data)+1)
			}
			s := newStore(t, t.TempDir(), 1000)
			scanned(t, s)
			s.ObserveRecord(t.Context(), r)
			got := query(t, s, ledgerapi.Request{Kind: "calls"})
			t.Logf("valid_configured_model_bytes=%d attempts=%d encoded_record_bytes=%d write_failures=%d total=%d", len(upstream), len(r.Call.Attempts), len(data)+1, got.Status.WriteFailures, got.Total)
			dir := t.TempDir()
			appendRecord(t, filepath.Join(dir, at.Local().Format(dayLayout)+".jsonl"), r)
			rebuilt := newStore(t, dir, 1000)
			scanned(t, rebuilt)
			fromFile := query(t, rebuilt, ledgerapi.Request{Kind: "calls"})
			t.Logf("same_record_scanned_total=%d skipped=%d", fromFile.Total, fromFile.Status.SkippedLines)
			if got.Total != wantTotal || got.Status.WriteFailures != uint64(1-wantTotal) || fromFile.Total != wantTotal || fromFile.Status.SkippedLines != uint64(1-wantTotal) {
				t.Fatal("write and scan disagree with encoded line limit")
			}
		})
	}
}
