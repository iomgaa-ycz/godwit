package chat_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/filekit"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/codex"
)

func TestCodexLockHolder(t *testing.T) {
	dir := os.Getenv("GODWIT_TEST_CODEX_LOCK_DIR")
	if dir == "" {
		return
	}
	release, err := filekit.Lock(filepath.Join(dir, "tokens"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := release(); err != nil {
			t.Error(err)
		}
	}()
	if _, err := io.WriteString(os.Stdout, "ready\n"); err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(io.Discard, os.Stdin)
	if err != nil {
		t.Fatal(err)
	}
}

func holdCodexLock(t *testing.T, dir string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestCodexLockHolder$") //nolint:gosec
	cmd.Env = append(os.Environ(), "GODWIT_TEST_CODEX_LOCK_DIR="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer cancel()
		if err := stdin.Close(); err != nil {
			t.Error(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	sc := bufio.NewScanner(stdout)
	if !sc.Scan() || sc.Text() != "ready" {
		t.Fatal("lock child did not become ready")
	}
}

func TestCodexPluginConfiguration(t *testing.T) {
	locked := t.TempDir()
	holdCodexLock(t, locked)
	for _, tc := range []struct {
		name   string
		config json.RawMessage
		valid  bool
	}{
		{"missing", nil, false},
		{"empty", []byte(`{}`), false},
		{"null", []byte(`null`), false},
		{"unknown", []byte(`{"dir":"/unused","unknown":true}`), false},
		{"nonexistent", []byte(`{"dir":"` + filepath.Join(t.TempDir(), "missing") + `"}`), false},
		{"locked", []byte(`{"dir":"` + locked + `"}`), false},
		{"existing", []byte(`{"dir":"` + t.TempDir() + `"}`), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			rt, err := pluginrt.New(contract.Registered(), hook.NewGuard(log), log)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := rt.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			}()
			es := []pluginrt.Entry{{ID: codex.ID, Config: tc.config}}
			p, err := rt.Prepare(es)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := p.Discard(); err != nil {
					t.Error(err)
				}
			}()
			if err := p.CheckActive(es); (err == nil) != tc.valid {
				t.Fatal("plugin activation", err)
			}
		})
	}
}

func TestCodexBadSettingsRefuseStartup(t *testing.T) {
	dir := t.TempDir()
	a := codexAccount(t, dir, "http://127.0.0.1", true)
	a.Settings = []byte(`{"instructions":"EMPTY"}`)
	w := &world{t: t, logs: &logBuf{}, m: &meter{}, obs: &observer{}, wrote: &tee{}}
	if err := w.plugins(codexOptions(t, dir, a)); err == nil {
		t.Fatal("invalid settings started")
	}
	if w.rt != nil {
		if err := w.rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	}
}

func TestCodexDirectoryLockedReloadRetainsOld(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	holdCodexLock(t, other)
	s, _ := codexServer(t, func(w http.ResponseWriter, _ *http.Request, _ int32) { sse(w, codexText) })
	a := codexAccount(t, dir, s.URL, true)
	w := newWorld(t, codexOptions(t, dir, a))
	if err := codexReload(t, w, codexOptions(t, other, a)); err == nil {
		t.Fatal("locked directory reload accepted")
	}
	if got := w.call(request(false, "")); got.status != 200 {
		t.Fatal("old configuration lost")
	}
	w.wantFailures()
}
