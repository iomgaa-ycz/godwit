package godwit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const gatewayConfig = `listen: %q
data_dir: %q
proxy: direct
admin:
  state_dir: %q
plugins:
  - id: openai-chat
  - id: static-keys
    config:
      keys:
        - id: team
          key: %q
          projects: [smoke]
  - id: store-keys
  - id: chat
  - id: openai-compat
  - id: file
    config:
      dir: %q
  - id: ledger
    config:
      dir: %q
  - id: pricing
    config:
      dir: %q
      display_currency: ""
      catalog_sync: false
      models:
        real: {input: 3, output: 5, cache_read: 1, cache_write: 4}
policies:
  brief: {base: standard, retry_budget: 0, round_wait_max: 1s}
projects:
  smoke:
    max_concurrency: 4
`

const (
	adminName     = "root"
	adminPassword = "init-password-1"
)

type gateway struct {
	address string
	logs    *bytes.Buffer
}

func startGateway(t *testing.T) *gateway {
	t.Helper()
	binary := buildBinary(t, repository, "./cmd/godwit")
	data := t.TempDir()
	for _, name := range []string{"accounts", "admin", "state", "ledger", "pricing"} {
		if err := os.Mkdir(filepath.Join(data, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	config := filepath.Join(data, "config.yaml")
	content := fmt.Sprintf(gatewayConfig, address, data, filepath.Join(data, "admin"), testAPIKey,
		filepath.Join(data, "state"), filepath.Join(data, "ledger"), filepath.Join(data, "pricing"))
	if err := os.WriteFile(config, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	setup := exec.Command(binary, "admin", "init", "-config", config, "-username", adminName)
	setup.Stdin = strings.NewReader(adminPassword)
	if output, err := setup.CombinedOutput(); err != nil {
		t.Fatalf("create the administrator: %v\n%s", err, output)
	}
	running := &gateway{address: "http://" + address, logs: &bytes.Buffer{}}
	serve := exec.Command(binary, "serve", "-config", config)
	serve.Stdout, serve.Stderr = running.logs, running.logs
	if err := serve.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = serve.Process.Signal(syscall.SIGTERM)
		timer := time.AfterFunc(30*time.Second, func() { _ = serve.Process.Kill() })
		defer timer.Stop()
		if err := serve.Wait(); err != nil || t.Failed() {
			t.Errorf("the gateway ended: %v\n%s", err, running.logs)
		}
	})
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		connection, err := net.DialTimeout("tcp", address, time.Second)
		if err == nil {
			_ = connection.Close()
			return running
		}
		if time.Now().After(deadline) {
			t.Fatalf("the gateway does not listen: %v", err)
		}
	}
}

func (g *gateway) browser(t *testing.T, path string, cookies []*http.Cookie, body, target any) []*http.Cookie {
	t.Helper()
	content, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, g.address+path, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", g.address)
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	answer, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("%s: HTTP %d %v", path, response.StatusCode, err)
	}
	if err := json.Unmarshal(answer, target); err != nil {
		t.Fatal(err)
	}
	return response.Cookies()
}

func (g *gateway) signIn(t *testing.T) []*http.Cookie {
	t.Helper()
	var ignored map[string]any
	return g.browser(t, "/admin/v1/sign-in", nil, map[string]string{"username": adminName, "password": adminPassword}, &ignored)
}

func (g *gateway) issueToken(t *testing.T, cookies []*http.Cookie) string {
	t.Helper()
	var issued struct {
		Token string `json:"token"`
	}
	g.browser(t, "/admin/v1/my/tokens", cookies, map[string]string{"name": "sdk"}, &issued)
	return issued.Token
}

func eventually(t *testing.T, what string, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ready(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func (g *gateway) setPrice(t *testing.T, cookies []*http.Cookie, change map[string]any) string {
	t.Helper()
	var saved struct {
		PriceVersion string `json:"price_version"`
	}
	change["expected_revision"] = nil
	g.browser(t, "/admin/v1/pricing/overrides/set", cookies, change, &saved)
	return saved.PriceVersion
}

func wantPrices(t *testing.T, admin *Admin, version string, overrides int, want PricingModel) []AccountRate {
	t.Helper()
	prices, err := admin.Pricing(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if version != "" && prices.PriceVersion != version || len(prices.Overrides) != overrides || !reflect.DeepEqual(prices.Models, []PricingModel{want}) {
		t.Errorf("version %s, want %s; %s", prices.PriceVersion, version, prices.Raw)
	}
	return prices.AccountRates
}

func TestRealGateway(t *testing.T) {
	const credential = "upstream-credential"
	var down atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+credential || r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "{}", http.StatusTeapot)
			return
		}
		if down.Load() {
			http.Error(w, "{}", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "upstream-1")
		_, _ = io.WriteString(w, `{"id":"1","object":"chat.completion","created":1,"model":"real","choices":[{"index":0,`+
			`"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
	}))
	defer upstream.Close()
	running := startGateway(t)
	cookies := running.signIn(t)
	options := Options{APIKey: testAPIKey, AdminToken: running.issueToken(t, cookies), Project: "smoke", Deadline: time.Minute}
	client, err := New(running.address, options)
	if err != nil {
		t.Fatal(err)
	}
	ctx, admin := t.Context(), client.Admin

	_, err = client.Chat(ctx, ChatRequest{Model: "missing", Messages: []Message{{Role: "user", Content: "ping"}}})
	failure := wantFailure(t, err, ErrModelNotFound, 1)
	if failure.Code != "model_not_found" || failure.CallID == "" {
		t.Errorf("an unknown model: %+v", failure)
	}
	created, err := admin.CreateAccount(ctx, CreateAccountRequest{Account: "acct-01", Definition: map[string]any{
		"adapter": "openai-compat", "credential": credential, "models": []any{map[string]any{"name": "real", "alias": "alias"}},
		"settings": map[string]any{"base_url": upstream.URL + "/v1"},
	}})
	if err != nil || created.Result != "applied" || !created.Reload.OK() {
		t.Fatalf("create the account: %+v, %v", created, err)
	}
	account, err := admin.Account(ctx, "acct-01")
	if err != nil || !account.Callable || account.File == nil || account.File.Adapter != "openai-compat" {
		t.Fatalf("the account: %+v, %v", account, err)
	}

	answer, err := client.Chat(ctx, ChatRequest{Model: "alias", Messages: []Message{{Role: "user", Content: "ping"}}})
	if err != nil {
		t.Fatal(err)
	}
	if *answer.Text != "pong" || *answer.InputTokens != 3 || *answer.OutputTokens != 2 || answer.CallID == "" ||
		answer.UpstreamModel != "real" || answer.UpstreamRequestID != "upstream-1" || answer.Attempts != 1 {
		t.Errorf("the chat answer: %+v", answer)
	}
	eventually(t, "the call record", func() bool {
		calls, err := admin.Calls(ctx, &CallsParams{CallID: &answer.CallID, Limit: Ptr(int64(5))})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(string(calls.Raw), `"success"`)
	})
	call, err := admin.Call(ctx, answer.CallID)
	if err != nil || len(call.AttemptPath) != 1 || call.AttemptPath[0].Attempt == nil {
		t.Errorf("the call: %+v, %v", call, err)
	}

	flat := func(units int64) *Price {
		return &Price{Input: units, Output: units, CacheRead: units, CacheWrite: units, CacheWrite1H: units, Tiers: []PriceTier{}}
	}
	listed := &Price{Input: 3_000_000, Output: 5_000_000, CacheRead: 1_000_000, CacheWrite: 4_000_000, CacheWrite1H: 4_000_000, Tiers: []PriceTier{}}
	model := func(price *Price, source, origin string) PricingModel {
		return PricingModel{UpstreamModel: "real", ListPrice: listed, ListPriceSource: Ptr("model_default"), ListPriceOrigin: Ptr("config"), Accounts: []PricingAccount{{Account: "acct-01", Price: price, PriceSource: &source, PriceOrigin: &origin}}}
	}
	wantPrices(t, admin, "", 0, model(listed, "model_default", "config"))
	running.setPrice(t, cookies, map[string]any{"account": "acct-01", "price_rate": "0.80"})
	version := running.setPrice(t, cookies, map[string]any{"account": "acct-01", "upstream_model": "real", "price": map[string]any{
		"currency": "USD", "input": 7, "output": 7, "cache_read": 7, "cache_write": 7,
	}})
	rates := wantPrices(t, admin, version, 2, model(flat(7), "account_model", "store"))
	if !reflect.DeepEqual(rates, []AccountRate{{Account: "acct-01", PriceRate: "0.8", Origin: "store"}}) {
		t.Errorf("the account rates: %+v", rates)
	}

	options.Policy, options.MaxAttempts = "brief", 1
	impatient, err := New(running.address, options)
	if err != nil {
		t.Fatal(err)
	}
	ping := ChatRequest{Model: "alias", Messages: []Message{{Role: "user", Content: "ping"}}}
	down.Store(true)
	eventually(t, "the breaker to open", func() bool {
		if _, err := impatient.Chat(ctx, ping); err == nil {
			t.Fatal("an answer from an upstream that is down")
		}
		account, err := admin.Account(ctx, "acct-01")
		return err == nil && account.Breaker.State == "open"
	})
	down.Store(false)
	if got, err := admin.ResetBreaker(ctx, "acct-01"); err != nil || !got.Reset || got.Breaker.State != "open" {
		t.Errorf("reset the open breaker: %+v, %v", got, err)
	}
	if _, err := impatient.Chat(ctx, ping); err != nil {
		t.Errorf("the call after the reset: %v", err)
	}
	if got, err := admin.ResetBreaker(ctx, "acct-01"); err != nil || got.Reset || got.Breaker.State != "closed" {
		t.Errorf("reset the closed breaker: %+v, %v", got, err)
	}

	reads := map[string]func() error{
		"accounts":     func() error { _, err := admin.Accounts(ctx); return err },
		"calls_stats":  func() error { _, err := admin.CallsStats(ctx, nil); return err },
		"events":       func() error { _, err := admin.Events(ctx, &EventsParams{Limit: Ptr(int64(1))}); return err },
		"counters":     func() error { _, err := admin.Counters(ctx); return err },
		"status":       func() error { _, err := admin.Status(ctx); return err },
		"config":       func() error { _, err := admin.Config(ctx); return err },
		"plugins":      func() error { _, err := admin.Plugins(ctx); return err },
		"presets":      func() error { _, err := admin.Presets(ctx); return err },
		"reload":       func() error { _, err := admin.Reload(ctx); return err },
		"capabilities": func() error { _, err := admin.Capabilities(ctx); return err },
	}
	for name, read := range reads {
		if err := read(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := admin.Account(ctx, "a/b c"); !errors.Is(err, ErrAdmin) {
		t.Errorf("an unknown account: %v", err)
	}
	if deleted, err := admin.DeleteAccount(ctx, "acct-01"); err != nil || deleted.Result != "applied" {
		t.Errorf("delete the account: %+v, %v", deleted, err)
	}

	stranger, err := New(running.address, Options{APIKey: "wrong-key", AdminToken: "gwa_wrong"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = stranger.Chat(ctx, simpleChat())
	wantFailure(t, err, ErrAuthentication, 1)
	_, err = stranger.Admin.Status(ctx)
	if failure := wantFailure(t, err, ErrAdmin, 1); failure.Code != "unauthorized" {
		t.Errorf("a wrong token: %+v", failure)
	}

	tokens, err := admin.MyTokens(ctx)
	if err != nil || len(tokens.Tokens) != 1 {
		t.Fatalf("the tokens: %+v, %v", tokens, err)
	}
	if revoked, err := admin.RevokeMyToken(ctx, tokens.Tokens[0].ID); err != nil || !revoked.Revoked() {
		t.Errorf("revoke the token: %+v, %v", revoked, err)
	}
	if _, err := admin.Status(ctx); !errors.Is(err, ErrAdmin) {
		t.Errorf("a revoked token still works: %v", err)
	}
}
