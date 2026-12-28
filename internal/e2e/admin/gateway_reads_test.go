package admin_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

func (r *worldReloader) ReloadRequested(ctx context.Context) (watcher.ReloadResult, error) {
	if callback := r.before.Swap(nil); callback != nil {
		(*callback)()
	}
	result, err := r.watch.ReloadRequested(ctx)
	if err != nil {
		return result, fmt.Errorf("world catch-up: %w", err)
	}
	return result, nil
}

func (w *world) read(t *testing.T, name string, into any) string {
	t.Helper()
	status, body := w.request(t, "GET", "/admin/v1/"+name, "", w.adminKey)
	if status != 200 {
		t.Fatalf("%s answered %d %s", name, status, body)
	}
	if err := json.Unmarshal([]byte(body), into); err != nil {
		t.Fatal(err)
	}
	return body
}

type statusAnswer struct {
	Version      string `json:"version"`
	ProcessStart string `json:"process_start"`
	SnapshotAt   string `json:"snapshot_at"`
	InFlight     int    `json:"in_flight"`
	Queued       int    `json:"queued"`
	Accounts     struct {
		Total       int      `json:"total"`
		Callable    int      `json:"callable"`
		NeedsPerson []string `json:"needs_person"`
	} `json:"accounts"`
	ModelsWithoutCallable []string `json:"models_without_callable"`
	RunningProjects       []string `json:"running_projects"`
	LastReload            *struct {
		Results     []watcher.SourceResult `json:"results"`
		WatchErrors []string               `json:"watch_errors"`
		At          string                 `json:"at"`
	} `json:"last_reload"`
}

var (
	nineDecimals  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{9}Z$`)
	threeDecimals = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`)
)

func TestStatusOfARunningGateway(t *testing.T) {
	w := newWorld(t)
	var got statusAnswer
	body := w.read(t, "status", &got)
	if got.Version != "e2e" || !nineDecimals.MatchString(got.ProcessStart) || !nineDecimals.MatchString(got.SnapshotAt) {
		t.Fatal("identity fields", body)
	}
	if got.InFlight != 0 || got.Queued != 0 || got.Accounts.Total != 2 || got.Accounts.Callable != 2 || len(got.Accounts.NeedsPerson) != 0 {
		t.Fatal("counts", body)
	}
	if len(got.ModelsWithoutCallable) != 0 || len(got.RunningProjects) != 0 || got.LastReload != nil {
		t.Fatal("lists", body)
	}
	if strings.Contains(body, `null,"running_projects"`) || strings.Contains(body, `"running_projects":null`) || strings.Contains(body, `"needs_person":null`) {
		t.Fatal("an empty list was written as null", body)
	}

	w.reload(t)
	w.read(t, "status", &got)
	if got.LastReload == nil || !threeDecimals.MatchString(got.LastReload.At) || got.LastReload.Results == nil || got.LastReload.WatchErrors == nil {
		t.Fatal("last reload after POST /admin/v1/reload", got.LastReload)
	}
	first := got.LastReload.At

	put(t, filepath.Join(w.dir, "accounts", "c.json"), w.accountSource)
	if status, body := w.request(t, "POST", "/admin/v1/accounts/update", `{"account":"a","patch":{"weight":3}}`, w.adminKey); status != 200 {
		t.Fatal(status, body)
	}
	w.read(t, "status", &got)
	if got.LastReload.At != first {
		t.Fatal("an account write changed last_reload")
	}
	if status, _ := w.request(t, "GET", "/admin/v1/status?x=1", "", w.adminKey); status != 400 {
		t.Fatal("a query on status was accepted", status)
	}
	if status, _ := w.request(t, "GET", "/admin/v1/status", "", w.callerKey); status != 401 {
		t.Fatal("a caller key read the status", status)
	}
}

func TestStatusCountsARealInFlightCall(t *testing.T) {
	w := newWorld(t)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	arrived := make(chan struct{}, 1)
	gate := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			rw.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(rw, `{"object":"list","data":[{"id":"slow"}]}`)
			return
		}
		select {
		case arrived <- struct{}{}:
		default:
		}
		<-release
		rw.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(rw, `{"id":"x","object":"chat.completion","created":1,"model":"slow","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	t.Cleanup(gate.Close)
	t.Cleanup(unblock)
	raw, err := json.Marshal(map[string]any{"adapter": "openai-compat", "models": []string{"slow"}, "credential": w.upKey, "settings": map[string]any{"base_url": gate.URL}})
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(w.dir, "accounts", "slow.json"), string(raw))
	w.reload(t)

	type outcome struct {
		status int
		err    error
	}
	done := make(chan outcome, 1)
	ctx := t.Context()
	go func() {
		status, _, err := w.send(ctx, "POST", "/v1/chat/completions", `{"model":"slow","messages":[{"role":"user","content":"hi"}]}`, w.callerKey)
		done <- outcome{status, err}
	}()
	select {
	case <-arrived:
	case <-time.After(20 * time.Second):
		t.Fatal("the call never reached the upstream")
	}
	var got statusAnswer
	w.read(t, "status", &got)
	if got.InFlight != 1 || got.Queued != 0 {
		t.Fatalf("in_flight %d queued %d while one call is attempting", got.InFlight, got.Queued)
	}
	unblock()
	if got := <-done; got.err != nil || got.status != 200 {
		t.Fatal("the call ended with", got.status, got.err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		w.read(t, "status", &got)
		if got.InFlight == 0 && got.Queued == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("in_flight %d queued %d after the call ended", got.InFlight, got.Queued)
		}
	}
}

func TestConfigNeverCarriesSecrets(t *testing.T) {
	w := newWorld(t)
	var got struct {
		ConfigPath  string `json:"config_path"`
		AccountsDir string `json:"accounts_dir"`
		Listen      string `json:"listen"`
		Keys        []struct {
			ID     string `json:"id"`
			Source string `json:"source"`
		} `json:"keys"`
		KeysListed   bool     `json:"keys_listed"`
		KeysComplete bool     `json:"keys_complete"`
		KeysError    *string  `json:"keys_error"`
		AuthPlugins  []string `json:"auth_plugins"`
		Policies     []struct {
			Name string `json:"name"`
		} `json:"policies"`
	}
	body := w.read(t, "config", &got)
	for _, secret := range []string{w.adminKey, w.callerKey, w.upKey, w.upURL, "state_dir", strings.TrimSpace(w.stateLine), "credential"} {
		if strings.Contains(body, secret) {
			t.Fatalf("the config answer carries %q", secret)
		}
	}
	if got.ConfigPath != w.path || got.Listen != "127.0.0.1:0" || !strings.HasSuffix(got.AccountsDir, string(filepath.Separator)) {
		t.Fatal("paths", body)
	}
	if !got.KeysListed || !got.KeysComplete || got.KeysError != nil || len(got.Keys) != 1 || got.Keys[0].ID != "test" || got.Keys[0].Source != "static-keys" {
		t.Fatal("keys", body)
	}
	if !slices.Equal(got.AuthPlugins, []string{"static-keys"}) {
		t.Fatal("auth plugins", got.AuthPlugins)
	}
	if len(got.Policies) == 0 || !slices.IsSortedFunc(got.Policies, func(a, b struct {
		Name string `json:"name"`
	},
	) int {
		return strings.Compare(a.Name, b.Name)
	}) {
		t.Fatal("policies", body)
	}
}

func TestConfigFollowsAReloadedFileAndNeverShowsTheProxy(t *testing.T) {
	w := newWorld(t)
	var got struct {
		ProxySet bool `json:"proxy_set"`
		Records  struct {
			DetailLimit int `json:"detail_limit"`
		} `json:"records"`
	}
	w.read(t, "config", &got)
	if got.ProxySet || got.Records.DetailLimit == 8 {
		t.Fatal("the starting configuration already has the proxy or the limit", got)
	}
	secretProxy := "http://" + "sentinel-user" + ":" + "sentinel-pass" + "@proxy.invalid:3128"
	put(t, w.path, w.source+"proxy: \""+secretProxy+"\"\nrecords:\n  detail_limit: 8\n")
	if r := w.reload(t); len(r.WatchErrors) != 0 {
		t.Fatal("reload", r)
	}
	body := w.read(t, "config", &got)
	if !got.ProxySet || got.Records.DetailLimit != 8 {
		t.Fatal("the reloaded configuration is not reported", body)
	}
	for _, secret := range []string{secretProxy, "sentinel-user", "sentinel-pass", "proxy.invalid"} {
		if strings.Contains(body, secret) {
			t.Fatalf("the config answer carries %q", secret)
		}
	}
}

func TestPluginsListEveryDeclaredSlotInOrder(t *testing.T) {
	w := newWorld(t)
	var got struct {
		Slots []struct {
			Slot    string `json:"slot"`
			OnPath  bool   `json:"on_path"`
			Plugins []struct {
				ID      string `json:"id"`
				Builtin bool   `json:"builtin"`
				Enabled bool   `json:"enabled"`
			} `json:"plugins"`
		} `json:"slots"`
	}
	body := w.read(t, "plugins", &got)
	if len(got.Slots) != 14 || got.Slots[0].Slot != "ingress" || !got.Slots[0].OnPath || got.Slots[13].Slot != "api" || got.Slots[13].OnPath {
		t.Fatal("slot order", body)
	}
	enabled := map[string]bool{}
	for _, slot := range got.Slots {
		for _, p := range slot.Plugins {
			if p.Enabled {
				enabled[p.ID] = true
			}
		}
	}
	for _, id := range []string{"openai-chat", "chat", "openai-compat", "static-keys"} {
		if !enabled[id] {
			t.Fatalf("plugin %s is not enabled in %s", id, body)
		}
	}
}
