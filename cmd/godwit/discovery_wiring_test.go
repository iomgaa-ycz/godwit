package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type discoveryLifecycle struct {
	mu                         sync.Mutex
	started, canceled, release chan struct{}
	parseEntered, parseRelease chan struct{}
	parseOnce                  sync.Once
	returned                   bool
	saves                      []contract.State
	finalAfterReturn           bool
}

var lifecycle *discoveryLifecycle

func init() {
	contract.Register(contract.Manifest{ID: "discovery-lifecycle", Slots: []string{"upstream", "store"}, Apply: func(c contract.Ctx) error {
		p := lifecycle
		if _, err := c.Registry().Upstream("discovery-probe", p); err != nil {
			return fmt.Errorf("register lifecycle upstream: %w", err)
		}
		_, err := c.Registry().Store(p)
		if err != nil {
			return fmt.Errorf("register lifecycle store: %w", err)
		}
		return nil
	}})
}

func (*discoveryLifecycle) Protocol() string { return "" }
func (p *discoveryLifecycle) ParseAccount(raw json.RawMessage) (any, error) {
	if p.parseRelease != nil && strings.Contains(string(raw), "block") {
		p.parseOnce.Do(func() { close(p.parseEntered) })
		<-p.parseRelease
	}
	return struct{}{}, nil
}
func (*discoveryLifecycle) Prefill(contract.UpstreamAccount, string) bool { return false }
func (*discoveryLifecycle) Send(context.Context, *contract.Call, *contract.Attempt, contract.UpstreamAccount) (contract.Reply, error) {
	return contract.Reply{}, errors.New("the lifecycle probe must not receive a model call")
}

func (p *discoveryLifecycle) ListModels(ctx context.Context, _ contract.UpstreamAccount) ([]contract.ListedModel, error) {
	close(p.started)
	<-ctx.Done()
	close(p.canceled)
	<-p.release
	p.mu.Lock()
	p.returned = true
	p.mu.Unlock()
	return []contract.ListedModel{{Name: "cached-model"}}, nil
}

func (*discoveryLifecycle) Load(context.Context) (contract.State, error) {
	sum := sha256.Sum256([]byte("not-real"))
	return contract.State{Cooldowns: []contract.CooldownRecord{{
		AccountID: "a1", Model: "cached-model", UpstreamModel: "cached-model",
		CredentialVersion: contract.CredentialVersion(hex.EncodeToString(sum[:])), Until: time.Now().Add(time.Hour),
	}}}, nil
}

func (p *discoveryLifecycle) Save(_ context.Context, st contract.State) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.saves = append(p.saves, st)
	p.finalAfterReturn = p.returned
	return nil
}

func TestDiscoveryLifecycleRestoresAutoCooldownAndStopsBeforeFinalSave(t *testing.T) {
	p := &discoveryLifecycle{started: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{})}
	lifecycle = p
	release := sync.OnceFunc(func() { close(p.release) })
	defer release()
	d := deployWith(t, "127.0.0.1:0", allPlugins+"  - id: discovery-lifecycle\n", map[string]string{
		"a1": `{"adapter":"discovery-probe","auto_models":true,"credential":"not-real"}`,
	}, stateNone)
	key := strings.Repeat("k", 40)
	t.Setenv("GODWIT_TEST_DISCOVERY_ADMIN", key)
	write(t, d.config, readFile(t, d.config)+"admin:\n  secret_env: GODWIT_TEST_DISCOVERY_ADMIN\n")
	dir := filepath.Join(d.dir, "discovery")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("not-real"))
	id := account.ListIdentity("discovery-probe", contract.CredentialVersion(hex.EncodeToString(sum[:])), nil)
	write(t, filepath.Join(dir, "a1.json"), `{"version":1,"account":"a1","identity":"`+id+`","fetched_at":"2026-12-08T10:30:00Z","models":["cached-model"]}`)
	r := start(t, d.config)
	addr := r.started(t)
	select {
	case <-p.started:
	case <-time.After(3 * time.Second):
		t.Fatal("discovery did not start after listening")
	}
	if status, body, _ := zeroRequest(t, addr, "GET", "/admin/v1/accounts", "", key); status != 200 || !strings.Contains(body, `"discovery_storage":"file"`) {
		t.Fatal("discovery storage is not reported as file", status, body)
	}
	if got := readBack(t, r).Get("placed").Int(); got != 1 {
		t.Fatalf("restored %d cooldowns; discovery must load before cooldown restoration", got)
	}
	r.cancel()
	select {
	case <-p.canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not cancel the discovery context")
	}
	select {
	case err := <-r.done:
		t.Fatalf("shutdown returned before the discovery pull returned: %v", err)
	default:
	}
	release()
	if err := r.wait(t, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.finalAfterReturn || len(p.saves) == 0 {
		t.Fatal("final save did not follow discovery shutdown")
	}
	cool := p.saves[len(p.saves)-1].Cooldowns
	if len(cool) != 1 || cool[0].Model != "cached-model" {
		t.Fatalf("final cooldowns %+v, want the restored auto model", cool)
	}
}

func TestDiscoveryWriteFailureKeepsFileStorageInTheAdminView(t *testing.T) {
	u := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, `{"data":[{"id":"listed-model"}]}`); err != nil {
			return
		}
	}))
	defer u.Close()
	d := deployWith(t, "127.0.0.1:0", allPlugins, map[string]string{
		"a1": `{"adapter":"openai-compat","auto_models":true,"credential":"` + upstreamKey + `","settings":{"base_url":"` + u.URL + `/v1"}}`,
	}, stateInMemory)
	key := strings.Repeat("k", 40)
	t.Setenv("GODWIT_TEST_DISCOVERY_ADMIN", key)
	write(t, d.config, readFile(t, d.config)+"admin:\n  secret_env: GODWIT_TEST_DISCOVERY_ADMIN\n")
	dir := filepath.Join(d.dir, "discovery")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "a1.json"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a1.json", "occupied"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := start(t, d.config)
	addr := r.started(t)
	failed := func() bool {
		return r.logs.find(func(line string) bool {
			return strings.Contains(line, "a model list file cannot be written") && strings.Contains(line, `"a1"`)
		}) != ""
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		status, body, _ := zeroRequest(t, addr, "GET", "/admin/v1/accounts", "", key)
		if status != 200 {
			t.Fatal("admin view", status, body)
		}
		if failed() && strings.Contains(body, "listed-model") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the write failure and the in-memory list were not both observed", r.logs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	status, body, _ := zeroRequest(t, addr, "GET", "/admin/v1/accounts", "", key)
	var view struct {
		Accounts []struct {
			ID        string   `json:"id"`
			Models    []string `json:"models"`
			Discovery struct {
				Models []string `json:"models"`
			} `json:"discovery"`
		} `json:"accounts"`
		DiscoveryStorage string `json:"discovery_storage"`
	}
	if status != 200 || json.Unmarshal([]byte(body), &view) != nil || view.DiscoveryStorage != "file" ||
		len(view.Accounts) != 1 || view.Accounts[0].ID != "a1" ||
		!slices.Contains(view.Accounts[0].Models, "listed-model") ||
		!slices.Contains(view.Accounts[0].Discovery.Models, "listed-model") {
		t.Fatalf("admin view after the write failure: %d %s", status, body)
	}
	r.cancel()
	if err := r.wait(t, 5*time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryDoesNotStartWhenStartupFails(t *testing.T) {
	p := &discoveryLifecycle{started: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{})}
	lifecycle = p
	d := deployWith(t, "invalid-listen-address", allPlugins+"  - id: discovery-lifecycle\n", map[string]string{
		"a1": `{"adapter":"discovery-probe","models":["m"]}`,
	}, stateNone)
	if err := run(t.Context(), d.config, (&logBuf{}).logger()); err == nil {
		t.Fatal("invalid listen address started")
	}
	select {
	case <-p.started:
		t.Fatal("discovery ran during failed startup")
	default:
	}
}

type modelListFunc func(http.ResponseWriter, *http.Request)

func (f modelListFunc) ServeModelList(w http.ResponseWriter, r *http.Request) { f(w, r) }

func TestHostHandlerRoutesAdminThenTheModelList(t *testing.T) {
	var hits []string
	model := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { hits = append(hits, "model:"+r.URL.Path) })
	admin := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { hits = append(hits, "admin:"+r.URL.Path) })
	models := modelListFunc(func(_ http.ResponseWriter, r *http.Request) { hits = append(hits, "models:"+r.URL.Path) })
	h := hostHandler(model, admin, models)
	for _, p := range []string{"/admin", "/admin/v1/accounts", "/v1/models", "/v1/models/a/b", "/v1/modelsx", "/v1/chat/completions"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, p, nil))
	}
	want := []string{"admin:/admin", "admin:/admin/v1/accounts", "models:/v1/models", "models:/v1/models/a/b", "model:/v1/modelsx", "model:/v1/chat/completions"}
	if !slices.Equal(hits, want) {
		t.Fatalf("routed %v, want %v", hits, want)
	}
}
