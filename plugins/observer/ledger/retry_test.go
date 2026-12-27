package ledger

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestScanRetryRecoversWithoutAnotherInstance(t *testing.T) {
	dir := t.TempDir()
	at := time.Now()
	path := filepath.Join(dir, at.Local().Format(dayLayout)+".jsonl.gz")
	if err := os.WriteFile(path, []byte("broken gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newStore(t, dir, 1000)
	s.start(t.Context())
	deadline := time.After(5 * time.Second)
	for {
		status := query(t, s, ledgerapi.Request{Kind: "status"}).Status
		if status.MaintenanceFailures > 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("initial scan did not fail")
		case <-time.After(time.Millisecond):
		}
	}
	var encoded bytes.Buffer
	z := gzip.NewWriter(&encoded)
	if err := json.NewEncoder(z).Encode(envelope{Version: 1, Record: recordAt("repaired", at)}); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	s.ObserveRecord(t.Context(), recordAt("live", at.Add(time.Second)))
	ready(t, s)
	got := query(t, s, ledgerapi.Request{Kind: "calls"})
	if got.Total != 2 || got.Status.MaintenanceFailures != 1 {
		t.Fatalf("retry result total=%d status=%+v", got.Total, got.Status)
	}
}
