package ledger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

func TestLedgerDirectoryLock(t *testing.T) {
	if os.Getenv("GODWIT_LEDGER_LOCK_CHILD") != "yes" {
		return
	}
	log := slog.New(slog.DiscardHandler)
	rt, err := pluginrt.NewWithHost(contract.Registered(), hook.NewGuard(log), log, pluginrt.Host{Provides: pricingtest.Services()})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]string{"dir": os.Getenv("GODWIT_LEDGER_E2E_DIR")})
	if err != nil {
		t.Fatal(err)
	}
	entries := []pluginrt.Entry{{ID: "ledger", Config: raw}}
	err = rt.Reconcile(entries)
	if err == nil {
		err = rt.CheckActive(entries)
	}
	out := reply{}
	if err != nil {
		out.Error = err.Error()
	}
	if err := rt.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		t.Fatal(err)
	}
}

func checkLockInProcess(t *testing.T, dir string, available bool) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestLedgerDirectoryLock$") //nolint:gosec
	cmd.Env = append(os.Environ(), "GODWIT_LEDGER_LOCK_CHILD=yes", "GODWIT_LEDGER_E2E_DIR="+dir, "GORACE=atexit_sleep_ms=0")
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("lock process: %v: %s", err, data)
	}
	var out reply
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if available && out.Error != "" {
		t.Fatal(out.Error)
	}
	if !available && !strings.Contains(out.Error, "held by another process") {
		t.Fatalf("expected exclusive directory lock, got %q", out.Error)
	}
}
