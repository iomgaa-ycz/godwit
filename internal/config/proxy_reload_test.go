package config_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
	_ "github.com/iomgaa-ycz/godwit/plugins/auth/statickeys"
	_ "github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"
	_ "github.com/iomgaa-ycz/godwit/plugins/kind/chat"
	_ "github.com/iomgaa-ycz/godwit/plugins/upstream/openaicompat"
)

func TestProxyWatcherRejectsInvalidConfig(t *testing.T) {
	var requests atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer proxy.Close()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, config.AccountsDir), 0o750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.yaml")
	body := fmt.Sprintf("listen: 127.0.0.1:8317\ndata_dir: %q\nallow_memory_only_state: true\nplugins:\n  - id: static-keys\n    config:\n      keys: [{id: test, key: t-caller}]\n  - id: openai-chat\n  - id: chat\n  - id: openai-compat\n", dir)
	write := func(value, wait string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body+fmt.Sprintf("proxy: %q\nshutdown_wait: %s\n", value, wait)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(proxy.URL, "3s")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	guard := hook.NewGuard(log)
	rt, err := pluginrt.New(contract.Registered(), guard, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	if err := rt.Reconcile(cfg.Plugins); err != nil {
		t.Fatal(err)
	}
	table, err := account.New([]account.Account{{ID: "a", Adapter: "openai-compat", Models: []string{"m"}, Credential: contract.NewCredential([]byte("synthetic-upstream-key")), Settings: json.RawMessage(`{"base_url":"http://upstream-only.invalid"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	saver := persist.NewSaver(rt, table, guard, log)
	if _, err := saver.Restore(t.Context(), true, time.Now()); err != nil {
		t.Fatal(err)
	}
	eng, err := engine.New(rt, table, saver, guard, log, cfg.Options, cfg.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	w, err := watcher.Start(t.Context(), watcher.Params{ConfigPath: path, ConfigHash: cfg.SourceHash, Listen: cfg.Listen, DataDir: cfg.DataDir, ShutdownWait: cfg.ShutdownWait, Events: cfg.Events, Engine: eng, Guard: guard, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := w.StopWithin(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	call := func() {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
		r.Header.Set("Authorization", "Bearer t-caller")
		rec := httptest.NewRecorder()
		eng.ServeHTTP(rec, r)
		if rec.Code != http.StatusOK {
			t.Fatalf("call status %d: %s", rec.Code, rec.Body.String())
		}
	}
	waitFor := func(ready func() bool) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); !ready(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("watcher did not process the configuration")
			}
		}
	}
	call()
	write("http://missing-port.invalid", "7s")
	waitFor(func() bool {
		return guard.Counts()[hook.Key{Slot: watcher.Slot, Event: watcher.EventConfigRefused}] > 0
	})
	call()
	if requests.Load() != 2 || w.ShutdownWait() != 3*time.Second {
		t.Fatal("refused file changed the proxy or another configuration field")
	}

	write(proxy.URL, "7s")
	waitFor(func() bool { return w.ShutdownWait() == 7*time.Second })
	call()
	if requests.Load() != 3 {
		t.Fatal("valid recovery lost the proxy")
	}
}
