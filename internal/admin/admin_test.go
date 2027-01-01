package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/watcher"
)

type backend struct {
	err       error
	quota     *contract.QuotaRecord
	panicRead bool
}

func (b *backend) AdminAccounts(time.Time) []engine.AdminAccount {
	if b.panicRead {
		panic("internal")
	}
	return []engine.AdminAccount{b.account("a")}
}

func (b *backend) account(id string) engine.AdminAccount {
	return engine.AdminAccount{AdminStatus: account.AdminStatus{ID: id, Adapter: "up", Generation: 1, Models: []string{"m"}, ConfiguredModels: []string{"m"}, Quota: b.quota, Weight: 1, Servable: []string{"m"}}, Callable: true}
}

func (b *backend) AdminAccount(id string, _ time.Time) (engine.AdminAccount, error) {
	if b.panicRead {
		panic("internal")
	}
	switch id {
	case "tpl":
		return engine.AdminAccount{}, account.ErrTemplateAccount
	case "a", "none", "other":
		return b.account(id), nil
	}
	return engine.AdminAccount{}, account.ErrUnknownAccount
}

func (*backend) AdminCounters() map[hook.Key]uint64 {
	return map[hook.Key]uint64{{Slot: "s", PluginID: "p", Event: "e"}: 3}
}

func (b *backend) ClearCooldown(string) (account.ClearedCooldown, *breaker.Status, error) {
	return account.ClearedCooldown{Until: time.Unix(1, 0), Models: 2, CredentialLocked: true}, nil, b.err
}

func (b *backend) ResetBreaker(string) (reset bool, current *breaker.Status, err error) {
	return false, nil, b.err
}

func (b *backend) Restore(string) (engine.ManualResult, error) {
	return engine.ManualResult{Result: "restored", Quota: b.quota}, b.err
}

type reloadFunc func(context.Context) (watcher.ReloadResult, error)

func (f reloadFunc) Reload(ctx context.Context) (watcher.ReloadResult, error) { return f(ctx) }

func adminFixture(t *testing.T, remote bool) (*Handler, string, *backend) {
	t.Helper()
	st, key := fixtureStore(t)
	b := &backend{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	g := hook.NewGuard(log)
	h := New(st, remote, b, b, reloadFunc(func(context.Context) (watcher.ReloadResult, error) {
		return watcher.ReloadResult{Results: []watcher.SourceResult{}, WatchErrors: []string{}}, nil
	}), g, log)
	t.Cleanup(h.Close)
	return h, key, b
}

func request(t *testing.T, h *Handler, key, method, path, body string, modify func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	r.Host = "localhost"
	r.RemoteAddr = "127.0.0.1:1000"
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	if modify != nil {
		modify(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func wantCode(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var wire struct {
		Error struct{ Code, Message string }
	}
	if json.Unmarshal(w.Body.Bytes(), &wire) != nil || w.Code != status || wire.Error.Code != code || wire.Error.Message == "" || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %s; want %d %s", w.Code, w.Body.String(), status, code)
	}
}

func TestPriceOverrideFailuresHaveTheirOwnAnswers(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{account.ErrUnknownAccount, 404, "account_not_found"},
		{errPricingUnavailable, 503, "pricing_unavailable"},
		{store.ErrBudgetPricingMissing, 503, "pricing_unavailable"},
		{errPriceNotConvertible, 400, "price_not_convertible"},
		{store.ErrPriceOverrideNotFound, 404, "not_found"},
		{store.ErrRevisionConflict, 409, "revision_conflict"},
		{store.ErrTooManyPriceOverrides, 409, "too_many_overrides"},
		{errors.New("the price table was not rebuilt"), 500, "internal_error"},
	} {
		if status, code := teamFailure(fmt.Errorf("wrapped: %w", tc.err)); status != tc.status || code != tc.code {
			t.Errorf("%v: %d %s, want %d %s", tc.err, status, code, tc.status, tc.code)
		}
	}
}

func TestAuthenticationOrderAndHostRules(t *testing.T) {
	for _, name := range []string{"Origin", "Sec-Fetch-Site"} {
		t.Run(name, func(t *testing.T) {
			h, key, _ := adminFixture(t, false)
			w := request(t, h, key, "GET", "/admin/v1/missing", "", func(r *http.Request) { r.Header[name] = []string{""} })
			wantCode(t, w, 403, "cross_origin")
			if len(h.peers) != 0 {
				t.Fatal("origin created counter")
			}
		})
	}
	t.Run("Sec-Fetch-Mode", func(t *testing.T) {
		h, key, _ := adminFixture(t, true)
		wantCode(t, request(t, h, key, "GET", "/admin/v1/missing", "", func(r *http.Request) { r.Header["Sec-Fetch-Mode"] = []string{""} }), 404, "not_found")
	})
	for _, host := range []string{"localhost", "LOCALHOST:8317", "127.22.33.44", "127.0.0.1:80", "[::1]:80", "[::1]", "::1"} {
		t.Run(host, func(t *testing.T) {
			h, key, _ := adminFixture(t, false)
			w := request(t, h, key, "GET", "/admin/v1/counters", "", func(r *http.Request) { r.Host = host })
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
	for _, host := range []string{"", "localhost.", "localhost.:80", "evil.test", "128.0.0.1", "[::2]", "[localhost]", "localhost]", "[127.0.0.1]"} {
		t.Run(host, func(t *testing.T) {
			h, key, _ := adminFixture(t, false)
			wantCode(t, request(t, h, key, "GET", "/admin/v1/accounts", "", func(r *http.Request) { r.Host = host }), 403, "cross_origin")
		})
	}
	for _, header := range []string{"Forwarded", "X-Forwarded-For", "X-Real-IP", "CF-Connecting-IP", "True-Client-IP", "Tailscale-User-Login"} {
		t.Run(header, func(t *testing.T) {
			h, key, _ := adminFixture(t, false)
			wantCode(t, request(t, h, key, "GET", "/admin/v1/missing", "", func(r *http.Request) { r.Header[header] = []string{""} }), 403, "remote_disabled")
		})
	}
	h, key, _ := adminFixture(t, false)
	wantCode(t, request(t, h, key, "GET", "/admin/v1/missing", "", func(r *http.Request) { r.RemoteAddr = "10.0.0.1:80" }), 403, "remote_disabled")
	for _, remote := range []string{"127.9.8.7:100", "[::1]:100", "[::ffff:127.0.0.1]:100"} {
		if w := request(t, h, key, "GET", "/admin/v1/counters", "", func(r *http.Request) { r.RemoteAddr = remote }); w.Code != 200 {
			t.Fatal(remote, w.Code)
		}
	}
	wantCode(t, request(t, h, "", "GET", "/admin/v1/missing", "", nil), 401, "unauthorized")
	wantCode(t, request(t, h, key, "GET", "/admin/v1/missing", "", nil), 404, "not_found")
	wantCode(t, request(t, h, key, "POST", "/admin/v1/counters", "", nil), 405, "method_not_allowed")
	if h.loopback.failures != 0 {
		t.Fatal("missing key counted")
	}
}

func TestHeaderSelectionAndBanKeyNormalization(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key, _ := adminFixture(t, true)
		for _, scheme := range []string{"bEaReR", "Bearer"} {
			if w := request(t, h, "", "GET", "/admin/v1/counters", "", func(r *http.Request) { r.Header.Set("Authorization", scheme+" "+key) }); w.Code != 200 {
				t.Fatal(w.Code)
			}
		}
		for _, modify := range []func(*http.Request){
			nil,
			func(r *http.Request) { r.Header.Set("Authorization", "Basic "+key) },
			func(r *http.Request) { r.Header.Set("Authorization", key) },
			func(r *http.Request) { r.Header.Set("X-Godwit-Admin-Secret", key) },
		} {
			wantCode(t, request(t, h, "", "GET", "/admin/v1/counters", "", modify), 401, "unauthorized")
		}
		if h.loopback.failures != 0 {
			t.Fatal("a request without a Bearer credential was counted")
		}
		wantCode(t, request(t, h, "", "GET", "/admin/v1/counters", "", func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer")
			r.Header.Set("X-Godwit-Admin-Secret", key)
		}), 401, "unauthorized")
		if h.loopback.failures != 1 {
			t.Fatal("an empty Bearer credential was not counted")
		}
		if w := request(t, h, key, "GET", "/admin/v1/counters", "", nil); w.Code != 200 || h.loopback.failures != 0 {
			t.Fatal("success did not reset failures", w.Code)
		}
		for i := range 5 {
			remote := []string{"127.1.2.3:9", "[::1]:9", "[::ffff:127.0.0.2]:9"}[i%3]
			wantCode(t, request(t, h, "wrong", "GET", "/admin/v1/counters", "", func(r *http.Request) { r.RemoteAddr = remote }), 401, "unauthorized")
		}
		wantCode(t, request(t, h, key, "GET", "/admin/v1/counters", "", nil), 403, "banned")
		time.Sleep(30 * time.Minute)
		if w := request(t, h, key, "GET", "/admin/v1/counters", "", nil); w.Code != 200 {
			t.Fatal("ban did not expire")
		}
		if h.loopback.failures != 0 {
			t.Fatal("success did not reset failures")
		}
		for _, remote := range []string{"[2001:db8:1:2::1]:9", "[2001:db8:1:2::ff]:9"} {
			request(t, h, "wrong", "GET", "/admin/v1/counters", "", func(r *http.Request) { r.RemoteAddr = remote })
		}
		if h.peers["2001:db8:1:2::/64"].failures != 2 {
			t.Fatal("IPv6 /64 not shared")
		}
		request(t, h, "wrong", "GET", "/admin/v1/counters", "", func(r *http.Request) { r.RemoteAddr = "[::ffff:192.0.2.1]:9" })
		if h.peers["192.0.2.1"].failures != 1 {
			t.Fatal("mapped IPv4 not normalized")
		}
	})
}

func TestCapacityCleanupAndLogRate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key, _ := adminFixture(t, true)
		for i := range maxPeers {
			h.peers[fmt.Sprintf("p-%d", i)] = &attempt{last: time.Now()}
		}
		var logs strings.Builder
		h.log = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		for range 30 {
			wantCode(t, request(t, h, key, "GET", "/admin/v1/counters", "", func(r *http.Request) { r.RemoteAddr = "192.0.2.50:9" }), 403, "banned")
		}
		if strings.Count(logs.String(), "management authentication table is full") != 1 || strings.Count(logs.String(), "management requests rejected") != 1 {
			t.Fatal("unbounded logs", logs.String())
		}
		if w := request(t, h, key, "GET", "/admin/v1/counters", "", nil); w.Code != 200 {
			t.Fatal("capacity rejected loopback")
		}
		time.Sleep(3 * time.Hour)
		synctest.Wait()
		if len(h.peers) != 0 {
			t.Fatal("hourly cleanup did not evict idle entries")
		}
		if w := request(t, h, key, "GET", "/admin/v1/counters", "", func(r *http.Request) { r.RemoteAddr = "192.0.2.50:9" }); w.Code != 200 {
			t.Fatal(w.Code)
		}
		if strings.Contains(logs.String(), key) {
			t.Fatal("secret in logs")
		}
	})
}

func TestOperationErrorCodesAndJSONBoundary(t *testing.T) {
	h, key, b := adminFixture(t, false)
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{{account.ErrUnknownAccount, 404, "account_not_found"}, {account.ErrTemplateAccount, 400, "template_account"}, {account.ErrStaleAccount, 409, "generation_changed"}, {engine.ErrRestoreUnsupported, 400, "restore_unsupported"}, {engine.ErrRestoreInProgress, 409, "restore_in_progress"}, {engine.ErrRestoreUnavailable, 503, "restore_unavailable"}, {errors.New("opaque proxy http://private.invalid:8080"), 500, "internal_error"}} {
		b.err = tc.err
		w := request(t, h, key, "POST", "/admin/v1/accounts/restore", `{"account":"a"}`, nil)
		wantCode(t, w, tc.status, tc.code)
		if strings.Contains(w.Body.String(), "private.invalid") {
			t.Fatal("adapter text escaped")
		}
	}
	b.err = nil
	for _, body := range []string{"", `{`, `null`, `{}`, `{"account":5}`, strings.Repeat("x", 64*1024+1)} {
		wantCode(t, request(t, h, key, "POST", "/admin/v1/accounts/restore", body, nil), 400, "bad_request")
	}
	b.quota = &contract.QuotaRecord{ObservedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600)), Windows: []contract.QuotaWindow{{Name: "week", Used: 5}, {Name: "day", Used: 10, Span: time.Hour, Resets: time.Unix(1, 0)}}}
	for _, path := range []string{"/admin/v1/accounts", "/admin/v1/counters"} {
		w := request(t, h, key, "GET", path, "", nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), key) {
			t.Fatal(w.Body.String())
		}
	}
	w := request(t, h, key, "GET", "/admin/v1/accounts", "", nil)
	for _, fragment := range []string{`"generation":1`, `"health":null`, `"state":"closed"`, `"open_until":null`, `"model_cooldowns":[]`, `"observed_at":"2026-01-02T02:04:05Z"`, `"resets_at":null`, `"span_seconds":null`} {
		if !strings.Contains(w.Body.String(), fragment) {
			t.Fatal("missing", fragment, w.Body.String())
		}
	}
	w = request(t, h, key, "POST", "/admin/v1/accounts/clear-cooldown", `{"account":"a"}`, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"model_cooldowns":2`) || !strings.Contains(w.Body.String(), `"credential_locked":true`) {
		t.Fatal(w.Body.String())
	}
	b.panicRead = true
	wantCode(t, request(t, h, key, "GET", "/admin/v1/accounts", "", nil), 500, "internal_error")
}

func TestReloadTimeoutAndUnavailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key, _ := adminFixture(t, false)
		h.watcher = reloadFunc(func(ctx context.Context) (watcher.ReloadResult, error) {
			<-ctx.Done()
			return watcher.ReloadResult{}, ctx.Err()
		})
		wantCode(t, request(t, h, key, "POST", "/admin/v1/reload", "", nil), 504, "reload_timeout")
		h.watcher = reloadFunc(func(context.Context) (watcher.ReloadResult, error) {
			return watcher.ReloadResult{}, watcher.ErrReloadUnavailable
		})
		wantCode(t, request(t, h, key, "POST", "/admin/v1/reload", "", nil), 503, "reload_unavailable")
	})
}

func TestPlaneClassificationAndOutsideTheMountedPrefix(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	h.ConfigureBrowser(BrowserConfig{Page: NewConsole(testAssets(), []byte(indexHTML), false)})
	for path, wantJSON := range map[string]bool{"/admin/v1": true, "/admin/v1/": true, "/admin/v1/x": true, "/admin/v10": false, "/admin/v1x/y": false, "/admin": false, "/admin/x": false, "/adminish": false, "/other": false} {
		w := request(t, h, "", "GET", path, "", nil)
		isJSON := strings.Contains(w.Header().Get("Content-Type"), "json")
		if isJSON != wantJSON || wantJSON && w.Code != 401 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Header().Get("Content-Type"))
		}
	}
	wantCode(t, request(t, h, key, "GET", "/admin/v1", "", nil), 404, "not_found")
	wantCode(t, request(t, h, key, "GET", "/admin/v1/", "", nil), 404, "not_found")
	for _, path := range []string{"/adminish", "/other", "/"} {
		if w := request(t, h, key, "GET", path, "", nil); w.Code != 404 || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Fatal(path, w.Code)
		}
	}
	if w := request(t, h, "", "GET", "/admin/v10", "", nil); w.Code != 200 || w.Body.String() != indexHTML {
		t.Fatal("/admin/v10 is a page path", w.Code)
	}
}

func TestRejectionPriorityWithoutLowerSideEffects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key, _ := adminFixture(t, false)
		h.ConfigureBrowser(BrowserConfig{Page: NewConsole(testAssets(), []byte(indexHTML), false)})
		token, _, _ := h.sessions.create(fixtureUser(t, h), h.now())
		expiry := h.sessions.expiry(token)
		h.loopback.bannedUntil = h.now().Add(time.Hour)
		spy := &spyBody{}
		state := struct{ host, remote, origin, method, target string }{"evil.test", "192.0.2.9:1", "https://evil.test", "GET", "/admin/v1/sign-in?x=1"}
		send := func() *httptest.ResponseRecorder {
			return request(t, h, key, state.method, state.target, "", func(r *http.Request) {
				r.Host, r.RemoteAddr, r.Body = state.host, state.remote, spy
				r.Header.Set("Origin", state.origin)
				withCookie(token)(r)
			})
		}
		wantCode(t, send(), 403, "cross_origin")
		state.host = "localhost"
		wantCode(t, send(), 403, "remote_disabled")
		state.remote = "127.0.0.1:1"
		wantCode(t, send(), 403, "banned")
		h.loopback.bannedUntil = time.Time{}
		wantCode(t, send(), 403, "cross_origin")
		state.origin = "http://localhost"
		wantCode(t, send(), 405, "method_not_allowed")
		state.method = "POST"
		wantCode(t, send(), 400, "bad_request")
		state.target = "/admin/v1/sign-out"
		if w := send(); w.Code != 200 {
			t.Fatal(w.Code)
		}
		if spy.reads != 0 || h.sessions.size() != 0 || h.loopback.failures != 0 || len(h.peers) != 0 || expiry.IsZero() {
			t.Fatal("a lower step ran before a higher rejection", spy.reads)
		}
	})
}

type firstWrite struct {
	*httptest.ResponseRecorder
	snapshot http.Header
}

func (w *firstWrite) WriteHeader(code int) {
	if w.snapshot == nil {
		w.snapshot = w.Header().Clone()
	}
	w.ResponseRecorder.WriteHeader(code)
}

func (w *firstWrite) Write(b []byte) (int, error) {
	if w.snapshot == nil {
		w.snapshot = w.Header().Clone()
	}
	return w.ResponseRecorder.Write(b) //nolint:wrapcheck
}

func TestEveryAnswerCarriesSecurityHeadersBeforeOutput(t *testing.T) {
	h, key, b := adminFixture(t, false)
	h.ConfigureBrowser(BrowserConfig{Page: NewConsole(testAssets(), []byte(indexHTML), false)})
	token, _, _ := h.sessions.create(fixtureUser(t, h), h.now())
	type call struct {
		name, method, path, body string
		modify                   func(*http.Request)
		api                      bool
	}
	calls := []call{
		{"api success", "GET", "/admin/v1/counters", "", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key) }, true},
		{"api 401", "GET", "/admin/v1/counters", "", nil, true},
		{"api 404", "GET", "/admin/v1/nope", "", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key) }, true},
		{"api 405", "POST", "/admin/v1/counters", "", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key) }, true},
		{"api cross origin", "GET", "/admin/v1/counters", "", func(r *http.Request) { r.Header.Set("Origin", "http://evil.test") }, true},
		{"api bad host", "GET", "/admin/v1/counters", "", func(r *http.Request) { r.Host = "evil.test" }, true},
		{"api remote peer", "GET", "/admin/v1/counters", "", func(r *http.Request) { r.RemoteAddr = "192.0.2.1:1" }, true},
		{"sign-in", "POST", "/admin/v1/sign-in", signInBody(fixturePassword), browser(), true},
		{"sign-in refused", "POST", "/admin/v1/sign-in", signInBody("wrong-password-1"), browser(), true},
		{"sign-out", "POST", "/admin/v1/sign-out", "", browser(withCookie(token)), true},
		{"sign-out wrong method", "GET", "/admin/v1/sign-out", "", browser(), true},
		{"cookie answer", "GET", "/admin/v1/counters", "", browser(withCookie(token)), true},
		{"page", "GET", "/admin/", "", nil, false},
		{"page head", "HEAD", "/admin/", "", nil, false},
		{"redirect", "GET", "/admin", "", nil, false},
		{"page 404", "GET", "/admin/missing.js", "", nil, false},
		{"page 405", "POST", "/admin/", "", nil, false},
		{"outside prefix", "GET", "/other", "", nil, false},
		{"page bad host", "GET", "/admin/", "", func(r *http.Request) { r.Host = "evil.test" }, false},
		{"page remote peer", "GET", "/admin/", "", func(r *http.Request) { r.RemoteAddr = "192.0.2.1:1" }, false},
	}
	for _, c := range calls {
		func() {
			r := httptest.NewRequestWithContext(t.Context(), c.method, c.path, strings.NewReader(c.body))
			r.Host, r.RemoteAddr = "localhost", "127.0.0.1:1"
			if c.modify != nil {
				c.modify(r)
			}
			w := &firstWrite{ResponseRecorder: httptest.NewRecorder()}
			h.ServeHTTP(w, r)
			for name, value := range wantSecurityHeaders {
				if got := w.snapshot.Values(name); len(got) != 1 || got[0] != value {
					t.Fatalf("%s before output: %q", name, got)
				}
			}
			for name := range w.Header() {
				if name == "Strict-Transport-Security" || strings.HasPrefix(name, "Access-Control-") {
					t.Fatal("forbidden header", name)
				}
			}
			if got := w.snapshot.Get("Cache-Control") == "no-store"; got != c.api {
				t.Fatalf("%s: Cache-Control %q on api=%t", c.name, w.snapshot.Get("Cache-Control"), c.api)
			}
		}()
	}
	b.panicRead = true
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/admin/v1/accounts", nil)
	r.Host, r.RemoteAddr = "localhost", "127.0.0.1:1"
	r.Header.Set("Authorization", "Bearer "+key)
	w := &firstWrite{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(w, r)
	if w.Code != 500 || w.snapshot.Get("Cache-Control") != "no-store" || w.snapshot.Get("X-Frame-Options") != "DENY" {
		t.Fatal("panic answer", w.Code)
	}
}
