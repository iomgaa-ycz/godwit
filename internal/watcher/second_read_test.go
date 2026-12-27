//go:build linux

package watcher

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSecondReadFailureOfTheMainFileKeepsItsDiagnostic(t *testing.T) {
	w, logs := loggingWatcher(t)
	fifo := filepath.Join(w.dataDir, "fifo.yaml")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("named pipes are not available:", err)
	}
	w.configPath = fifo
	w.report = map[string]SourceResult{}
	guard := time.AfterFunc(10*time.Second, func() {
		if f, err := os.OpenFile(fifo, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil { //nolint:gosec
			_ = f.Close()
		}
	})
	defer guard.Stop()

	done := make(chan struct{})
	go func() {
		defer close(done)
		w.reloadConfig(false)
	}()
	writer, err := os.OpenFile(fifo, os.O_WRONLY, 0) //nolint:gosec
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteString("listen: " + logMarker + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(fifo); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("reloadConfig did not return")
	}

	recs := logs.take()
	rec := only(t, recs, refusedMsg)
	if rec.level != slog.LevelError || !slices.Equal(keys(rec.attrs), []string{"err", "file"}) || rec.attrs["file"] != fifo {
		t.Fatalf("record %+v", rec)
	}
	if want := "config file " + fifo + ": read: open " + fifo + ": no such file or directory"; rec.attrs["err"] != want {
		t.Fatalf("err %q, want %q", rec.attrs["err"], want)
	}
	if got := w.report[fifo]; got.Result != "failed" || got.Reason != nil {
		t.Fatalf("result %+v", got)
	}
	if w.count(EventConfigRefused) != 1 || w.count(EventReadFailed) != 0 {
		t.Fatalf("counts refused=%d read_failed=%d", w.count(EventConfigRefused), w.count(EventReadFailed))
	}
	if len(recs) != 1 || strings.Contains(rec.attrs["err"], logMarker) {
		t.Fatalf("records %+v", recs)
	}
}
