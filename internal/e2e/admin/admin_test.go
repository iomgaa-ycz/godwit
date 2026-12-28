package admin_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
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

type world struct {
	management                                                                     *admin.Handler
	server                                                                         *httptest.Server
	eng                                                                            *engine.Engine
	table                                                                          *account.Table
	dir, path, source, accountSource, stateLine, adminKey, callerKey, upKey, upURL string
	logs                                                                           *capturedLog
	sends                                                                          atomic.Int32
	lists                                                                          atomic.Int32
	reloader                                                                       *worldReloader
}

type capturedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *capturedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p) //nolint:wrapcheck
}
func (l *capturedLog) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.buf.String() }

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newWorld(t *testing.T, zero ...bool) *world {
	t.Helper()
	w := &world{dir: t.TempDir(), callerKey: rand.Text() + rand.Text(), upKey: rand.Text() + rand.Text()}
	up := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.lists.Add(1)
			rw.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(rw, `{"object":"list","data":[{"id":"m"}]}`)
			return
		}
		w.sends.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+w.upKey {
			t.Error("upstream credential mismatch")
		}
		rw.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(rw, `{"id":"x","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(up.Close)
	w.upURL = up.URL
	if err := os.Mkdir(filepath.Join(w.dir, "accounts"), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"adapter": "openai-compat", "models": []string{"m"}, "credential": w.upKey, "settings": map[string]any{"base_url": up.URL}})
	if err != nil {
		t.Fatal(err)
	}
	w.accountSource = string(raw)
	if len(zero) == 0 || !zero[0] {
		put(t, filepath.Join(w.dir, "accounts", "a.json"), w.accountSource)
		put(t, filepath.Join(w.dir, "accounts", "b.json"), w.accountSource)
	}
	w.path = filepath.Join(w.dir, "config.yaml")
	w.stateLine = fmt.Sprintf("  state_dir: %q\n", t.TempDir())
	w.source = fmt.Sprintf("listen: 127.0.0.1:0\ndata_dir: %q\nallow_memory_only_state: true\nadmin:\n%splugins:\n  - id: openai-chat\n  - id: chat\n  - id: openai-compat\n  - id: static-keys\n    config:\n      keys:\n        - id: test\n          key: %s\n", w.dir, w.stateLine, w.callerKey)
	put(t, w.path, w.source)
	cfg, err := config.Load(w.path)
	if err != nil {
		t.Fatal(err)
	}
	identities, token := openAdmin(t, cfg.Admin.StateDir)
	w.adminKey = token
	w.logs = &capturedLog{}
	log := slog.New(slog.NewJSONHandler(w.logs, nil))
	g := hook.NewGuard(log)
	rt, err := pluginrt.New(contract.Registered(), g, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Reconcile(cfg.Plugins); err != nil {
		t.Fatal(err)
	}
	if err := rt.CheckActive(cfg.Plugins); err != nil {
		t.Fatal(err)
	}
	accounts, hashes, err := config.LoadAccounts(w.dir, log)
	if err != nil {
		t.Fatal(err)
	}
	w.table, err = account.New(accounts)
	if err != nil {
		t.Fatal(err)
	}
	saver := persist.NewSaver(rt, w.table, g, log)
	if _, err := saver.Restore(t.Context(), true, time.Now()); err != nil {
		t.Fatal(err)
	}
	w.eng, err = engine.New(rt, w.table, saver, g, log, cfg.Options, cfg.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	watch, err := watcher.Start(t.Context(), watcher.Params{ConfigPath: w.path, ConfigHash: cfg.SourceHash, Listen: cfg.Listen, DataDir: w.dir, Admin: cfg.Admin, AccountHashes: hashes, ShutdownWait: cfg.ShutdownWait, Events: cfg.Events, Engine: w.eng, Guard: g, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	manual := w.eng.StartManualRestorations(t.Context())
	discovery := w.eng.StartModelDiscovery(t.Context())
	w.reloader = &worldReloader{watch: watch}
	readsRuntime, err := pluginrt.New(contract.Registered(), hook.NewGuard(log), log)
	if err != nil {
		t.Fatal(err)
	}
	reads := admin.ReadConfig{
		Version: "e2e", ConfigPath: w.path, DataDir: w.dir, Listen: "127.0.0.1:0",
		Calls: w.eng, Gateway: func() admin.GatewayView { return w.eng.AdminView() },
		Plugins: readsRuntime, Reloads: watch, Events: watch.Events,
	}
	handler := admin.New(identities, false, w.eng, manual, w.reloader, g, log, admin.WriteConfig{DataDir: w.dir, Validator: w.eng, Hashes: watch, Discovery: discovery}, reads)
	w.management = handler
	w.server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin" || strings.HasPrefix(r.URL.Path, "/admin/") {
			handler.ServeHTTP(rw, r)
		} else {
			w.eng.ServeHTTP(rw, r)
		}
	}))
	t.Cleanup(func() {
		w.server.Close()
		handler.Close()
		if err := watch.StopWithin(context.Background()); err != nil {
			t.Error(err)
		}
		<-manual.StopDispatch()
		<-discovery.StopDispatch()
		if err := saver.Final(); err != nil {
			t.Error(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := rt.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	return w
}

func (w *world) request(t *testing.T, method, path, body, key string) (int, string) {
	t.Helper()
	status, raw, err := w.send(t.Context(), method, path, body, key)
	if err != nil {
		t.Fatal(err)
	}
	return status, raw
}

func (w *world) send(ctx context.Context, method, path, body, key string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, method, w.server.URL+path, strings.NewReader(body))
	if err != nil {
		return 0, "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := w.server.Client().Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("send request: %w", err)
	}
	raw, err := io.ReadAll(res.Body)
	if closeErr := res.Body.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return 0, "", fmt.Errorf("read response: %w", err)
	}
	return res.StatusCode, string(raw), nil
}

func (w *world) waitForDiscovery(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		pending := false
		for _, s := range w.table.AdminStatuses() {
			if s.Discovery == nil || s.Discovery.AttemptedAt.IsZero() {
				pending = true
			}
		}
		if !pending {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the background discovery did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (w *world) reload(t *testing.T) watcher.ReloadResult {
	t.Helper()
	status, body := w.request(t, "POST", "/admin/v1/reload", "", w.adminKey)
	if status != 200 {
		t.Fatalf("reload %d %s", status, body)
	}
	var r watcher.ReloadResult
	if json.Unmarshal([]byte(body), &r) != nil {
		t.Fatal(body)
	}
	return r
}

func TestManagementUsesIndependentKeyAndOnlyStoredState(t *testing.T) {
	w := newWorld(t)
	body := `{"model":"m","messages":[{"role":"user","content":"hi"}]}`
	if status, _ := w.request(t, "POST", "/v1/chat/completions", body, w.adminKey); status != 401 {
		t.Fatal("management key authenticated model call")
	}
	if status, _ := w.request(t, "POST", "/v1/chat/completions", body, w.callerKey); status != 200 {
		t.Fatal("ordinary call changed")
	}
	if status, _ := w.request(t, "GET", "/admin/v1/accounts", "", w.callerKey); status != 401 {
		t.Fatal("caller key authenticated management")
	}
	v := w.table.AdminStatuses()[0]
	now := time.Now()
	for _, cool := range []contract.Cooldown{{Scope: contract.CooldownAccount, Until: now.Add(time.Hour)}, {Scope: contract.CooldownModel, Model: "m", Until: now.Add(time.Hour)}, {Scope: contract.CooldownUntilCredentialChange}} {
		if err := w.table.Fail("a", v.Generation, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &cool}, false, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.table.Quota("a", v.Generation, contract.QuotaSignal{ObservedAt: now, Windows: []contract.QuotaWindow{{Name: "week", Used: 70}}}); err != nil {
		t.Fatal(err)
	}
	w.waitForDiscovery(t)
	count, lists := w.sends.Load(), w.lists.Load()
	for _, path := range []string{"/admin/v1/accounts", "/admin/v1/counters"} {
		status, data := w.request(t, "GET", path, "", w.adminKey)
		if status != 200 {
			t.Fatal(status, data)
		}
		for _, secret := range []string{w.adminKey, w.callerKey, w.upKey, w.upURL, "settings", "credential_version"} {
			if strings.Contains(data, secret) {
				t.Fatal("private account data exposed")
			}
		}
	}
	status, data := w.request(t, "POST", "/admin/v1/accounts/clear-cooldown", `{"account":"a"}`, w.adminKey)
	if status != 200 || !strings.Contains(data, `"account_cooldown":true`) || !strings.Contains(data, `"model_cooldowns":1`) || !strings.Contains(data, `"credential_locked":true`) {
		t.Fatal(status, data)
	}
	if w.sends.Load() != count || w.lists.Load() != lists {
		t.Fatal("management operation reached upstream")
	}
	status, data = w.request(t, "POST", "/admin/v1/accounts/restore", `{"account":"a"}`, w.adminKey)
	if status != 400 || !strings.Contains(data, "restore_unsupported") {
		t.Fatal(status, data)
	}
}

func TestManagementReloadClassifiesSourcesAndRecoversLostDirectory(t *testing.T) {
	w := newWorld(t)
	put(t, w.path, strings.Replace(w.source, w.stateLine, w.stateLine+"  allow_remote: true\n", 1))
	result := w.reload(t)
	if len(result.Results) != 1 || result.Results[0].Result != "invalid" || result.Results[0].Reason == nil || !strings.Contains(*result.Results[0].Reason, "restart") {
		t.Fatal(result)
	}
	put(t, w.path, w.source)
	put(t, filepath.Join(w.dir, "accounts", "b.json"), `{"credential":"do-not-reflect-this",`)
	result = w.reload(t)
	found := false
	for _, r := range result.Results {
		if strings.HasSuffix(r.Source, "b.json") {
			found = true
			if r.Result != "invalid" || r.Reason == nil || *r.Reason != "account file is invalid" {
				t.Fatal(r)
			}
		}
	}
	if !found {
		t.Fatal("invalid account omitted")
	}
	put(t, filepath.Join(w.dir, "accounts", "b.json"), strings.Replace(w.accountSource, `"settings":{`, `"settings":{"unknown":true,`, 1))
	result = w.reload(t)
	found = false
	for _, r := range result.Results {
		if strings.HasSuffix(r.Source, "b.json") {
			found = true
			if r.Result != "refused" || r.Reason != nil {
				t.Fatal(r)
			}
		}
	}
	if !found {
		t.Fatal("refused account omitted")
	}
	if err := os.RemoveAll(filepath.Join(w.dir, "accounts")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(w.dir, "accounts"), 0o700); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(w.dir, "accounts", "a.json"), w.accountSource)
	w.reload(t)
	if got := w.eng.AdminAccounts(time.Now()); len(got) != 1 || got[0].ID != "a" {
		t.Fatal("recreated directory not reconciled", got)
	}
}

func TestExpiredCooldownsAndReloadPublicNames(t *testing.T) {
	w := newWorld(t)
	v := w.table.AdminStatuses()[0]
	now := time.Now()
	for _, cool := range []contract.Cooldown{{Scope: contract.CooldownAccount, Until: now.Add(-time.Second)}, {Scope: contract.CooldownModel, Model: "m", Until: now.Add(-time.Second)}} {
		if err := w.table.Fail("a", v.Generation, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &cool}, false, now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.table.Fail("b", v.Generation, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: now.Add(time.Hour)}}, false, now); err != nil {
		t.Fatal(err)
	}
	status, body := w.request(t, "GET", "/admin/v1/accounts", "", w.adminKey)
	var list struct {
		Accounts []struct {
			ID     string  `json:"id"`
			Until  *string `json:"cooldown_until"`
			Models []struct {
				Model string `json:"model"`
			} `json:"model_cooldowns"`
		} `json:"accounts"`
	}
	if status != 200 || json.Unmarshal([]byte(body), &list) != nil {
		t.Fatal(status, body)
	}
	for _, a := range list.Accounts {
		if a.ID == "a" && (a.Until != nil || len(a.Models) != 0) {
			t.Fatal(body)
		}
	}
	status, body = w.request(t, "POST", "/admin/v1/accounts/clear-cooldown", `{"account":"a"}`, w.adminKey)
	if status != 200 || !strings.Contains(body, `"account_cooldown":false`) || !strings.Contains(body, `"model_cooldowns":0`) {
		t.Fatal(status, body)
	}
	status, body = w.request(t, "POST", "/admin/v1/accounts/clear-cooldown", `{"account":"b"}`, w.adminKey)
	if status != 200 || !strings.Contains(body, `"model_cooldowns":1`) {
		t.Fatal(status, body)
	}
	for _, value := range []string{`"/nonexistent-admin-reload-directory"`, `[]`, `""`} {
		source := strings.Replace(w.source, fmt.Sprintf("data_dir: %q", w.dir), "data_dir: "+value, 1)
		put(t, w.path, source)
		result := w.reload(t)
		if len(result.Results) != 1 || result.Results[0].Source != "config.yaml" || result.Results[0].Result != "invalid" || result.Results[0].Reason == nil || *result.Results[0].Reason != "listen, data_dir and admin changes require a restart" {
			t.Fatal(result)
		}
	}
	if err := os.RemoveAll(filepath.Join(w.dir, "accounts")); err != nil {
		t.Fatal(err)
	}
	result := w.reload(t)
	if len(result.WatchErrors) != 1 || result.WatchErrors[0] != "accounts" {
		t.Fatal(result)
	}
	for _, r := range result.Results {
		if filepath.Base(r.Source) != r.Source {
			t.Fatal("absolute source", r)
		}
	}
}

type worldReloader struct {
	watch  *watcher.Watcher
	before atomic.Pointer[func()]
}

func (r *worldReloader) Reload(ctx context.Context) (watcher.ReloadResult, error) {
	if callback := r.before.Swap(nil); callback != nil {
		(*callback)()
	}
	result, err := r.watch.Reload(ctx)
	if err != nil {
		return result, fmt.Errorf("world catch-up: %w", err)
	}
	return result, nil
}
