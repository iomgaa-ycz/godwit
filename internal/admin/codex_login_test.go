package admin

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

const (
	loginStartPath  = "/admin/v1/codex/login/start"
	loginStatusPath = "/admin/v1/codex/login/status"
	loginCancelPath = "/admin/v1/codex/login/cancel"
	loginRequest    = `{"account":"a","models":["m"]}`
)

type fakeLogin struct {
	start    func(context.Context, string) (codexauth.Device, error)
	complete func(context.Context, string, codexauth.Device) (codexauth.Record, string, error)
}

func (f *fakeLogin) Start(ctx context.Context, proxy string) (codexauth.Device, error) {
	if f.start != nil {
		return f.start(ctx, proxy)
	}
	return codexauth.Device{VerificationURL: "https://example.test/codex/device", UserCode: "CODE"}, nil
}

func (f *fakeLogin) Complete(ctx context.Context, proxy string, device codexauth.Device) (codexauth.Record, string, error) {
	if f.complete != nil {
		return f.complete(ctx, proxy, device)
	}
	<-ctx.Done()
	return codexauth.Record{}, "", fmt.Errorf("fake login wait: %w", ctx.Err())
}

func loginFixture(t *testing.T, client LoginClient) (*Handler, string, *writeFixture) {
	t.Helper()
	h, key, f := accountWriteFixture(t, "create", "success")
	h.ConfigureLogins(LoginConfig{Factory: func(_ func() string) LoginClient { return client }, GlobalProxy: func() string { return "direct" }})
	return h, key, f
}

func startSession(t *testing.T, h *Handler, key, body string) string {
	t.Helper()
	w := request(t, h, key, "POST", loginStartPath, body, nil)
	var reply struct{ Session, VerificationURL, UserCode, ExpiresAt string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Session == "" {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(w.Body.Bytes(), &fields) != nil || len(fields) != 4 {
		t.Fatal("start fields")
	}
	return reply.Session
}

func sessionRequest(t *testing.T, h *Handler, key, id, path string) loginStatus {
	t.Helper()
	w := request(t, h, key, "POST", path, fmt.Sprintf(`{"session":%q}`, id), nil)
	var reply loginStatus
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
		t.Fatalf("session: %d %s", w.Code, w.Body.String())
	}
	return reply
}

func waitSession(t *testing.T, h *Handler, key, id, status string) loginStatus {
	t.Helper()
	end := time.Now().Add(3 * time.Second)
	for time.Now().Before(end) {
		reply := sessionRequest(t, h, key, id, loginStatusPath)
		if reply.Status == status {
			return reply
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("session did not reach %s", status)
	return loginStatus{}
}

func loginRecord(t *testing.T) codexauth.Record {
	t.Helper()
	record, err := codexauth.ParseSeed([]byte(`{"tokens":{"id_token":"i","access_token":"a","refresh_token":"r"}}`))
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func TestLoginPreflight(t *testing.T) {
	for _, tt := range []struct {
		name, body, mode string
		status           int
		code             string
	}{
		{"bad id", `{"account":"../x","models":["m"]}`, "", 400, "bad_request"},
		{"duplicate", `{"account":"a","account":"b","models":["m"]}`, "", 400, "bad_request"},
		{"unknown", `{"account":"a","models":["m"],"credential":"x"}`, "", 400, "bad_request"},
		{"models duplicate", `{"account":"a","models":["m","m"]}`, "", 400, "invalid_account"},
		{"models type", `{"account":"a","models":true}`, "", 400, "invalid_account"},
		{"proxy null", `{"account":"a","models":["m"],"proxy":null}`, "", 400, "invalid_account"},
		{"proxy invalid", `{"account":"a","models":["m"],"proxy":"http://private.test"}`, "", 400, "invalid_account"},
		{"settings type", `{"account":"a","models":["m"],"settings":[]}`, "", 400, "invalid_account"},
		{"settings duplicate", `{"account":"a","models":["m"],"settings":{"x":1,"x":2}}`, "", 400, "bad_request"},
		{"settings rejected", `{"account":"a","models":["m"],"settings":{"private":"value"}}`, "reject", 400, "invalid_account"},
		{"unavailable", loginRequest, "adapter_unavailable", 400, "adapter_unavailable"},
		{"exists", loginRequest, "exists", 409, "account_exists"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var starts atomic.Int32
			h, key, f := loginFixture(t, &fakeLogin{start: func(context.Context, string) (codexauth.Device, error) { starts.Add(1); return codexauth.Device{}, nil }})
			f.mode = tt.mode
			if tt.mode == "reject" {
				f.validate = func(string, json.RawMessage) error { return errors.New("private-settings") }
			}
			if tt.mode == "exists" {
				f.put([]byte(originalAccount))
			}
			w := request(t, h, key, "POST", loginStartPath, tt.body, nil)
			wantCode(t, w, tt.status, tt.code)
			if starts.Load() != 0 {
				t.Fatal("upstream called before preflight passed")
			}
		})
	}
}

func TestLoginStartWithoutModelsWritesAutoModels(t *testing.T) {
	record := loginRecord(t)
	h, key, f := loginFixture(t, &fakeLogin{complete: func(context.Context, string, codexauth.Device) (codexauth.Record, string, error) {
		return record, "plus", nil
	}})
	id := startSession(t, h, key, `{"account":"a"}`)
	waitSession(t, h, key, id, "done")
	b, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		AutoModels *bool    `json:"auto_models"`
		Models     []string `json:"models"`
	}
	if json.Unmarshal(b, &wire) != nil || wire.AutoModels == nil || !*wire.AutoModels || len(wire.Models) != 0 {
		t.Fatal("login without models did not write auto models", string(b))
	}
}

func TestLoginStartKeepsExplicitAutoModelFields(t *testing.T) {
	record := loginRecord(t)
	h, key, f := loginFixture(t, &fakeLogin{complete: func(context.Context, string, codexauth.Device) (codexauth.Record, string, error) {
		return record, "plus", nil
	}})
	id := startSession(t, h, key, `{"account":"a","auto_models":true,"exclude_models":["*image*"]}`)
	waitSession(t, h, key, id, "done")
	b, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		AutoModels    *bool    `json:"auto_models"`
		ExcludeModels []string `json:"exclude_models"`
		Models        []string `json:"models"`
	}
	if json.Unmarshal(b, &wire) != nil || wire.AutoModels == nil || !*wire.AutoModels || len(wire.ExcludeModels) != 1 || wire.ExcludeModels[0] != "*image*" || len(wire.Models) != 0 {
		t.Fatal("login did not keep explicit auto model fields", string(b))
	}
}

func TestLoginStartRejectsAutoModelsFalseWithoutModels(t *testing.T) {
	h, key, _ := loginFixture(t, &fakeLogin{})
	w := request(t, h, key, "POST", loginStartPath, `{"account":"a","auto_models":false}`, nil)
	wantCode(t, w, 400, "invalid_account")
	if !strings.Contains(w.Body.String(), "models: required") {
		t.Fatal("missing models requirement", w.Body.String())
	}
}

func TestLoginStartAcceptsNullAutoModelFields(t *testing.T) {
	record := loginRecord(t)
	h, key, _ := loginFixture(t, &fakeLogin{complete: func(context.Context, string, codexauth.Device) (codexauth.Record, string, error) {
		return record, "plus", nil
	}})
	id := startSession(t, h, key, `{"account":"a","models":["m"],"auto_models":null,"exclude_models":null}`)
	waitSession(t, h, key, id, "done")
}

func TestLoginStartFailureAndPanicReleaseReservation(t *testing.T) {
	for _, panicStart := range []bool{false, true} {
		t.Run(fmt.Sprint(panicStart), func(t *testing.T) {
			client := &fakeLogin{start: func(context.Context, string) (codexauth.Device, error) {
				if panicStart {
					panic("private-panic")
				}
				return codexauth.Device{}, errors.New("private-upstream")
			}}
			h, key, _ := loginFixture(t, client)
			status, code := 502, "login_upstream_failed"
			if panicStart {
				status, code = 500, "internal_error"
			}
			wantCode(t, request(t, h, key, "POST", loginStartPath, loginRequest, nil), status, code)
			h.logins.mu.Lock()
			defer h.logins.mu.Unlock()
			if len(h.logins.sessions) != 0 || len(h.logins.active) != 0 {
				t.Fatal("failed start retained state")
			}
		})
	}
}

func TestLoginReservesConcurrentStarts(t *testing.T) {
	entered, release := make(chan struct{}, 8), make(chan struct{})
	client := &fakeLogin{start: func(ctx context.Context, _ string) (codexauth.Device, error) {
		entered <- struct{}{}
		select {
		case <-release:
			return codexauth.Device{UserCode: "CODE"}, nil
		case <-ctx.Done():
			return codexauth.Device{}, ctx.Err()
		}
	}}
	h, key, _ := loginFixture(t, client)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			w := request(t, h, key, "POST", loginStartPath, fmt.Sprintf(`{"account":"a%d","models":["m"]}`, i), nil)
			if w.Code != 200 {
				t.Errorf("start status: %d", w.Code)
			}
		})
	}
	for i := 0; i < 8; i++ {
		<-entered
	}
	wantCode(t, request(t, h, key, "POST", loginStartPath, `{"account":"a0","models":["m"]}`, nil), 409, "login_in_progress")
	wantCode(t, request(t, h, key, "POST", loginStartPath, loginRequest, nil), 429, "login_sessions_full")
	close(release)
	wg.Wait()
	h.StopLogins()
	h.logins.mu.Lock()
	defer h.logins.mu.Unlock()
	if len(h.logins.active) != 0 || len(h.logins.sessions) != 8 {
		t.Fatal("incorrect slot count")
	}
	ids := map[string]bool{}
	for id, s := range h.logins.sessions {
		if ids[id] || len(id) < 26 || s.reply.Status != "cancelled" {
			t.Fatal("invalid session identity or state")
		}
		ids[id] = true
	}
}

func TestLoginCancelWinsAgainstTokens(t *testing.T) {
	release, finished := make(chan struct{}), make(chan struct{})
	record := loginRecord(t)
	h, key, f := loginFixture(t, &fakeLogin{complete: func(context.Context, string, codexauth.Device) (codexauth.Record, string, error) {
		defer close(finished)
		<-release
		return record, "plus", nil
	}})
	id := startSession(t, h, key, loginRequest)
	if reply := sessionRequest(t, h, key, id, loginCancelPath); reply.Status != "cancelled" {
		t.Fatal(reply)
	}
	close(release)
	<-finished
	if reply := sessionRequest(t, h, key, id, loginStatusPath); reply.Status != "cancelled" {
		t.Fatal(reply)
	}
	if _, err := os.Stat(f.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled login wrote account")
	}
}

func TestLoginWritingCannotBeCancelled(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	record := loginRecord(t)
	h, key, f := loginFixture(t, &fakeLogin{complete: func(context.Context, string, codexauth.Device) (codexauth.Record, string, error) {
		return record, "plus", nil
	}})
	f.reload = func(context.Context) (watcher.ReloadResult, error) {
		close(entered)
		<-release
		return watcher.ReloadResult{}, nil
	}
	id := startSession(t, h, key, loginRequest)
	<-entered
	if reply := sessionRequest(t, h, key, id, loginCancelPath); reply.Status != "writing" {
		t.Fatal(reply)
	}
	h.StopLogins()
	if reply := sessionRequest(t, h, key, id, loginStatusPath); reply.Status != "writing" {
		t.Fatal(reply)
	}
	close(release)
	reply := waitSession(t, h, key, id, "done")
	if reply.PlanType == nil || *reply.PlanType != "plus" {
		t.Fatal(reply)
	}
	b, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Adapter    string
		Credential string
		Models     []string
		Proxy      *string
	}
	if json.Unmarshal(b, &wire) != nil || wire.Adapter != "codex" || len(wire.Models) != 1 || wire.Proxy != nil {
		t.Fatal("invalid saved definition")
	}
	if _, err := codexauth.ParseSeed([]byte(wire.Credential)); err != nil {
		t.Fatal("invalid saved seed")
	}
}

func TestLoginCompletionFailures(t *testing.T) {
	for _, tt := range []struct {
		name  string
		err   error
		panic bool
		want  string
	}{
		{"denied", codexauth.ErrDenied, false, "denied"},
		{"exchange", codexauth.ErrTokenExchange, false, "token_exchange_failed"},
		{"connection", errors.New("private-error"), false, "upstream_failed"},
		{"panic", nil, true, "upstream_failed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, key, f := loginFixture(t, &fakeLogin{complete: func(context.Context, string, codexauth.Device) (codexauth.Record, string, error) {
				if tt.panic {
					panic("private-panic")
				}
				return codexauth.Record{}, "", tt.err
			}})
			id := startSession(t, h, key, loginRequest)
			if reply := waitSession(t, h, key, id, "failed"); reply.Error != tt.want {
				t.Fatal(reply)
			}
			if _, err := os.Stat(f.path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("failed login wrote account")
			}
		})
	}
}

func TestLoginWriteErrors(t *testing.T) {
	for _, mode := range []string{"account_exists", "account_changed", "account_refused", "adapter_unavailable", "invalid_account", "reload_timeout", "reload_unavailable", "account_write_failed", "internal_error"} {
		t.Run(mode, func(t *testing.T) {
			release := make(chan struct{})
			record := loginRecord(t)
			h, key, f := loginFixture(t, &fakeLogin{complete: func(context.Context, string, codexauth.Device) (codexauth.Record, string, error) {
				<-release
				return record, "plus", nil
			}})
			var applies atomic.Int32
			f.validate = func(string, json.RawMessage) error {
				if applies.Add(1) == 1 {
					return nil
				}
				switch mode {
				case "adapter_unavailable":
					return engine.ErrAdapterUnavailable
				case "invalid_account":
					return errors.New("private-settings")
				case "account_changed":
					f.put([]byte(originalAccount))
				case "account_write_failed":
					if err := os.RemoveAll(filepath.Dir(f.path)); err != nil {
						t.Error(err)
					}
				}
				return nil
			}
			f.mode = mode
			if mode == "internal_error" {
				f.reload = func(context.Context) (watcher.ReloadResult, error) {
					if f.calls == 1 {
						return watcher.ReloadResult{Results: []watcher.SourceResult{{Source: "a.json", Result: "refused"}}}, nil
					}
					return watcher.ReloadResult{}, errors.New("test recovery failure")
				}
			}
			if mode == "reload_timeout" {
				f.reload = func(context.Context) (watcher.ReloadResult, error) {
					return watcher.ReloadResult{}, context.DeadlineExceeded
				}
			}
			id := startSession(t, h, key, loginRequest)
			if mode == "account_exists" {
				f.put([]byte(originalAccount))
			}
			close(release)
			reply := waitSession(t, h, key, id, "failed")
			want := mode
			if strings.HasPrefix(mode, "reload_") {
				want = "write_uncertain"
			}
			if mode == "account_write_failed" {
				if err := os.Mkdir(filepath.Dir(f.path), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if reply.Error != want {
				t.Fatalf("got %s want %s", reply.Error, want)
			}
			if mode == "account_exists" {
				b, err := os.ReadFile(f.path)
				if err != nil || string(b) != originalAccount {
					t.Fatal("overwrote another writer")
				}
			}
			if mode == "account_refused" {
				if _, err := os.Stat(f.path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("refused create was not restored")
				}
			}
		})
	}
}

func TestLoginExpiryRetentionAndCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		record := loginRecord(t)
		h, key, f := loginFixture(t, &fakeLogin{complete: func(ctx context.Context, _ string, _ codexauth.Device) (codexauth.Record, string, error) {
			<-ctx.Done()
			return record, "plus", nil
		}})
		id := startSession(t, h, key, loginRequest)
		time.Sleep(15 * time.Minute)
		synctest.Wait()
		if reply := sessionRequest(t, h, key, id, loginStatusPath); reply.Status != "expired" {
			t.Fatal(reply)
		}
		if _, err := os.Stat(f.path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("expired login wrote account")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		wantCode(t, request(t, h, key, "POST", loginStatusPath, fmt.Sprintf(`{"session":%q}`, id), nil), 404, "login_session_not_found")
		h.logins.mu.Lock()
		defer h.logins.mu.Unlock()
		if len(h.logins.sessions) != 0 {
			t.Fatal("periodic cleanup retained terminal")
		}
	})
}

func TestLoginStartTimeCountsTowardExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key, _ := loginFixture(t, &fakeLogin{start: func(ctx context.Context, _ string) (codexauth.Device, error) {
			time.Sleep(15 * time.Minute)
			return codexauth.Device{UserCode: "CODE"}, ctx.Err()
		}})
		wantCode(t, request(t, h, key, "POST", loginStartPath, loginRequest, nil), 502, "login_upstream_failed")
		h.logins.mu.Lock()
		defer h.logins.mu.Unlock()
		if len(h.logins.sessions) != 0 || len(h.logins.active) != 0 {
			t.Fatal("timed out start created session")
		}
	})
}

func TestLoginStopCancelsPendingAndJoinsWorker(t *testing.T) {
	finished := make(chan struct{})
	h, key, _ := loginFixture(t, &fakeLogin{complete: func(ctx context.Context, _ string, _ codexauth.Device) (codexauth.Record, string, error) {
		defer close(finished)
		<-ctx.Done()
		return codexauth.Record{}, "", fmt.Errorf("fake login wait: %w", ctx.Err())
	}})
	id := startSession(t, h, key, loginRequest)
	h.StopLogins()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("worker leaked")
	}
	if reply := sessionRequest(t, h, key, id, loginStatusPath); reply.Status != "cancelled" {
		t.Fatal(reply)
	}
}

type safeLoginLog struct {
	mu   sync.Mutex
	data strings.Builder
}

func (b *safeLoginLog) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.Write(p) //nolint:wrapcheck
}
func (b *safeLoginLog) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.data.String() }

func TestLoginLocalServerAndOutputBoundary(t *testing.T) {
	var log safeLoginLog
	proxy := "http://private-proxy.test:1234"
	var proxySeen atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/accounts/deviceauth/usercode":
			_, _ = io.WriteString(w, `{"device_auth_id":"private-device","user_code":"CODE","interval":1}`)
		case "/api/accounts/deviceauth/token":
			_, _ = io.WriteString(w, `{"authorization_code":"private-code","code_verifier":"private-verifier"}`)
		case "/oauth/token":
			_ = json.NewEncoder(w).Encode(map[string]string{"id_token": "private-id", "access_token": "private-access", "refresh_token": "private-refresh"})
		default:
			t.Error("unexpected request")
		}
	}))
	defer server.Close()
	c := codexauth.NewClient(codexauth.WithBaseURL(server.URL), codexauth.WithClock(time.Now, func(context.Context, time.Duration) error { return nil }))
	h, key, f := loginFixture(t, c)
	h.log = slog.New(slog.NewTextHandler(&log, nil))
	h.ConfigureLogins(LoginConfig{Factory: func(_ func() string) LoginClient { return &proxyLoginClient{inner: c, seen: &proxySeen, want: ""} }, GlobalProxy: func() string { return proxy }})
	id := startSession(t, h, key, loginRequest)
	done := waitSession(t, h, key, id, "done")
	if !proxySeen.Load() {
		t.Fatal("global proxy was not supplied")
	}
	wire, _ := json.Marshal(done)
	output := string(wire) + log.String()
	for _, private := range []string{"private-device", "private-code", "private-verifier", "private-id", "private-access", "private-refresh", proxy} {
		if strings.Contains(output, private) {
			t.Fatalf("private value escaped: %s", private)
		}
	}
	b, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), proxy) {
		t.Fatal("inherited proxy persisted in account")
	}

	sum := sha256.Sum256(b)
	hash, ok := f.AccountHash("a")
	if !ok || hash != hex.EncodeToString(sum[:]) {
		t.Fatal("write identity mismatch")
	}
}

type proxyLoginClient struct {
	inner LoginClient
	seen  *atomic.Bool
	want  string
}

func (c *proxyLoginClient) Start(ctx context.Context, proxy string) (codexauth.Device, error) {
	c.seen.Store(proxy == c.want)
	return c.inner.Start(ctx, "direct") //nolint:wrapcheck
}

func (c *proxyLoginClient) Complete(ctx context.Context, proxy string, d codexauth.Device) (codexauth.Record, string, error) {
	if proxy != c.want {
		return codexauth.Record{}, "", errors.New("wrong proxy")
	}
	return c.inner.Complete(ctx, "direct", d) //nolint:wrapcheck
}

func TestLoginReusesTerminalSlotAndCleansOnlyTerminal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key, _ := loginFixture(t, &fakeLogin{})
		ids := make([]string, 8)
		for i := range ids {
			ids[i] = startSession(t, h, key, fmt.Sprintf(`{"account":"a%d","models":["m"]}`, i))
		}
		synctest.Wait()
		wantCode(t, request(t, h, key, "POST", loginStartPath, loginRequest, nil), 429, "login_sessions_full")
		if reply := sessionRequest(t, h, key, ids[0], loginCancelPath); reply.Status != "cancelled" {
			t.Fatal(reply)
		}

		replacement := startSession(t, h, key, `{"account":"a0","models":["m"]}`)
		if replacement == ids[0] {
			t.Fatal("replacement reused terminal session identity")
		}
		wantCode(t, request(t, h, key, "POST", loginStartPath, loginRequest, nil), 429, "login_sessions_full")
		time.Sleep(time.Minute - time.Nanosecond)
		if reply := sessionRequest(t, h, key, ids[0], loginStatusPath); reply.Status != "cancelled" {
			t.Fatal("terminal session removed before one minute", reply)
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		wantCode(t, request(t, h, key, "POST", loginStatusPath, fmt.Sprintf(`{"session":%q}`, ids[0]), nil), 404, "login_session_not_found")
		for _, id := range append(ids[1:], replacement) {
			if reply := sessionRequest(t, h, key, id, loginStatusPath); reply.Status != "pending" {
				t.Fatal("terminal cleanup affected active session", reply)
			}
		}
		h.logins.mu.Lock()
		defer h.logins.mu.Unlock()
		if len(h.logins.sessions) != 8 || len(h.logins.active) != 8 || h.logins.active["a0"] != h.logins.sessions[replacement] || h.logins.active["a1"] != h.logins.sessions[ids[1]] {
			t.Fatal("terminal cleanup lost active reservations")
		}
	})
}

func TestLoginWritesExactAuthJSON(t *testing.T) {
	for _, accountID := range []string{"test-account", ""} {
		t.Run("account_id="+accountID, func(t *testing.T) {
			claims := `{"https://api.openai.com/auth":{"chatgpt_plan_type":"plus"}}`
			if accountID != "" {
				claims = `{"https://api.openai.com/auth":{"chatgpt_account_id":"test-account","chatgpt_plan_type":"plus"}}`
			}
			idToken := "e30." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".test"
			stamp := time.Date(2026, 11, 11, 14, 0, 0, 0, time.FixedZone("test-offset", 2*60*60))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/accounts/deviceauth/usercode":
					_, _ = io.WriteString(w, `{"device_auth_id":"d","user_code":"CODE","interval":1}`)
				case "/api/accounts/deviceauth/token":
					_, _ = io.WriteString(w, `{"authorization_code":"c","code_verifier":"v"}`)
				case "/oauth/token":
					_ = json.NewEncoder(w).Encode(map[string]string{"id_token": idToken, "access_token": "a", "refresh_token": "r"})
				default:
					t.Error("unexpected authentication path")
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			client := codexauth.NewClient(codexauth.WithBaseURL(server.URL), codexauth.WithClock(func() time.Time { return stamp }, func(context.Context, time.Duration) error { return nil }))
			h, key, f := loginFixture(t, client)
			id := startSession(t, h, key, loginRequest)
			if reply := waitSession(t, h, key, id, "done"); reply.PlanType == nil || *reply.PlanType != "plus" {
				t.Fatal("incorrect plan type", reply)
			}
			raw, err := os.ReadFile(f.path)
			if err != nil {
				t.Fatal(err)
			}
			var definition map[string]json.RawMessage
			var models []string
			if json.Unmarshal(raw, &definition) != nil || len(definition) != 3 || string(definition["adapter"]) != `"codex"` || json.Unmarshal(definition["models"], &models) != nil || len(models) != 1 || models[0] != "m" {
				t.Fatal("account must contain exactly adapter, models and credential")
			}
			var credential string
			if json.Unmarshal(definition["credential"], &credential) != nil {
				t.Fatal("credential must be auth.json text")
			}

			var seed map[string]json.RawMessage
			if json.Unmarshal([]byte(credential), &seed) != nil || len(seed) != 4 || string(seed["auth_mode"]) != `"chatgpt"` || string(seed["OPENAI_API_KEY"]) != "null" {
				t.Fatal("auth.json must contain exactly auth_mode, OPENAI_API_KEY, tokens and last_refresh")
			}
			var tokens map[string]json.RawMessage
			if json.Unmarshal(seed["tokens"], &tokens) != nil || len(tokens) != 4 {
				t.Fatal("tokens must contain exactly four required fields")
			}
			for field, want := range map[string]string{"id_token": idToken, "access_token": "a", "refresh_token": "r"} {
				var got string
				if json.Unmarshal(tokens[field], &got) != nil || got != want {
					t.Fatalf("incorrect required token field %s", field)
				}
			}
			wantID := "null"
			if accountID != "" {
				wantID = `"test-account"`
			}
			if string(tokens["account_id"]) != wantID {
				t.Fatal("account_id must be extracted from claims or explicitly null")
			}
			var timestamp string
			if json.Unmarshal(seed["last_refresh"], &timestamp) != nil {
				t.Fatal("last_refresh must be a required string")
			}
			parsed, err := time.Parse(time.RFC3339, timestamp)
			if err != nil || !strings.HasSuffix(timestamp, "Z") || timestamp != "2026-11-11T12:00:00Z" || !parsed.Equal(stamp) {
				t.Fatal("last_refresh must be the exchange time in RFC3339 UTC")
			}
		})
	}
}

func TestLoginRedactsOverlappingAuthenticationAndProxyMaterials(t *testing.T) {
	for _, inherited := range []bool{false, true} {
		t.Run(fmt.Sprint(inherited), func(t *testing.T) {
			proxy := ""
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/accounts/deviceauth/usercode":
					_, _ = io.WriteString(w, `{"device_auth_id":"device-marker","user_code":"CODE","interval":1}`)
				case "/api/accounts/deviceauth/token":
					_, _ = io.WriteString(w, `{"authorization_code":"code-marker","code_verifier":"verifier-marker"}`)
				case "/oauth/token":
					claims, err := json.Marshal(map[string]any{"https://api.openai.com/auth": map[string]string{"chatgpt_plan_type": proxy}})
					if err != nil {
						t.Error(err)
						return
					}
					id := "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".test"
					_ = json.NewEncoder(w).Encode(map[string]string{"id_token": id, "access_token": "http", "refresh_token": "fixture-user"})
				default:
					t.Error("unexpected authentication path")
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			proxy = strings.Replace(server.URL, "http://", "http://fixture-user:fixture-pass@", 1)
			h, key, _ := loginFixture(t, &fakeLogin{})
			var logs safeLoginLog
			h.log = slog.New(slog.NewTextHandler(&logs, nil))
			h.ConfigureLogins(LoginConfig{Factory: func(current func() string) LoginClient {
				return codexauth.NewClient(codexauth.WithBaseURL("http://auth.invalid"), codexauth.WithGlobalProxy(current), codexauth.WithClock(time.Now, func(context.Context, time.Duration) error { return nil }))
			}, GlobalProxy: func() string { return proxy }})
			body := loginRequest
			if !inherited {
				raw, err := json.Marshal(map[string]any{"account": "a", "models": []string{"m"}, "proxy": proxy})
				if err != nil {
					t.Fatal(err)
				}
				body = string(raw)
			}
			id := startSession(t, h, key, body)
			reply := waitSession(t, h, key, id, "done")
			if reply.PlanType == nil || *reply.PlanType != "[key redacted]" {
				t.Fatal("proxy must be redacted as one complete match")
			}
			status := request(t, h, key, "POST", loginStatusPath, fmt.Sprintf(`{"session":%q}`, id), nil)
			for _, marker := range []string{proxy, "fixture-user", "fixture-pass", strings.TrimPrefix(server.URL, "http://")} {
				if strings.Contains(status.Body.String()+logs.String(), marker) {
					t.Fatal("overlapping authentication materials exposed proxy data")
				}
			}
		})
	}
}
