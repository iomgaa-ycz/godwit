package admin

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type spyBody struct{ reads int }

func (b *spyBody) Read([]byte) (int, error) { b.reads++; return 0, io.EOF }
func (*spyBody) Close() error               { return nil }

func httptestRequest(t *testing.T, method, target string) *http.Request {
	t.Helper()
	return httptest.NewRequestWithContext(t.Context(), method, target, nil)
}

func sameOriginHeaders(r *http.Request) {
	r.Header.Set("Origin", "http://localhost")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
}

func browser(extra ...func(*http.Request)) func(*http.Request) {
	return func(r *http.Request) {
		sameOriginHeaders(r)
		for _, f := range extra {
			if f != nil {
				f(r)
			}
		}
	}
}

func withCookie(token string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Add("Cookie", sessionCookie+"="+token) }
}

func signIn(t *testing.T, h *Handler, password string, modify ...func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	return request(t, h, "", "POST", "/admin/v1/sign-in", signInBody(password), browser(modify...))
}

func pairFailures(h *Handler, peer, username string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	entry := h.signIns.entries[peer+"\x00"+username]
	if entry == nil {
		return 0
	}
	return len(entry.failures)
}

func tokenOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookie || cookies[0].Value == "" {
		t.Fatalf("Set-Cookie %q", w.Header().Values("Set-Cookie"))
	}
	return cookies[0].Value
}

func noSetCookie(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("unexpected Set-Cookie %q", got)
	}
}

func TestSignInCreatesSessionAndLogsWithoutSecrets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key, _ := adminFixture(t, false)
		var logs strings.Builder
		h.log = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		g := hook.NewGuard(h.log)
		h.guard = g
		for range 3 {
			wantCode(t, signIn(t, h, wrongPassword), 401, "unauthorized")
		}
		if pairFailures(h, "loopback", fixtureUsername) != 3 || h.loopback.failures != 0 {
			t.Fatal("wrong passwords not counted in their own table")
		}
		w := signIn(t, h, fixturePassword)
		var reply struct {
			Result     string `json:"result"`
			ExpiresAt  string `json:"expires_at"`
			MustChange *bool  `json:"must_change_password"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Result != "signed_in" || reply.MustChange == nil || *reply.MustChange || w.Header().Get("Content-Type") != "application/json" {
			t.Fatal(w.Code, w.Body.String())
		}
		token := tokenOf(t, w)
		if want := time.Now().Add(sessionTTL).UTC().Format(time.RFC3339); reply.ExpiresAt != want || !h.sessions.expiry(token).Equal(time.Now().Add(sessionTTL)) {
			t.Fatal(reply.ExpiresAt, want)
		}
		line := w.Header().Get("Set-Cookie")
		for _, part := range []string{"Path=/admin", "Max-Age=43200", "HttpOnly", "SameSite=Lax"} {
			if !strings.Contains(line, part) {
				t.Fatal(line)
			}
		}
		if strings.Contains(line, "Secure") || strings.Contains(line, "Domain") {
			t.Fatal(line)
		}
		if pairFailures(h, "loopback", fixtureUsername) != 0 {
			t.Fatal("success did not clear the failures")
		}
		if g.Counts()[hook.Key{Slot: "admin", Event: "sign_in_succeeded"}] != 1 || strings.Count(logs.String(), `"operation":"sign_in"`) != 1 {
			t.Fatal("sign-in event", logs.String())
		}
		for _, private := range []string{key, token, wrongPassword, fixturePassword, fixtureHash(t)} {
			if strings.Contains(logs.String(), private) {
				t.Fatal("a secret reached the logs")
			}
		}
	})
}

func TestSignInBodyRules(t *testing.T) {
	h, _, _ := adminFixture(t, false)
	valid := signInBody(wrongPassword)
	for name, body := range map[string]string{ //nolint:gosec
		"duplicate":        `{"username":"admin","username":"admin","password":"wrong-password-1"}`,
		"unknown":          `{"username":"admin","password":"wrong-password-1","x":1}`,
		"old shape":        `{"secret":"wrong-password-1"}`,
		"number":           `{"username":"admin","password":12345678}`,
		"null":             `{"username":"admin","password":null}`,
		"empty":            `{"username":"admin","password":""}`,
		"empty username":   `{"username":"","password":"wrong-password-1"}`,
		"missing username": `{"password":"wrong-password-1"}`,
		"missing password": `{"username":"admin"}`,
		"missing":          `{}`,
		"trailing":         valid + ` {}`,
		"array":            `["a"]`,
		"malformed":        `{`,
		"blank":            ``,
		"seven characters": signInBody("1234567"),
		"seven wide":       signInBody(strings.Repeat("é", 7)),
		"129 characters":   signInBody(strings.Repeat("a", 129)),
		"invalid UTF-8":    "{\"username\":\"admin\",\"password\":\"abcdefgh\xff\"}",
		"over the cap":     valid + strings.Repeat(" ", 64*1024+1-len(valid)),
	} {
		t.Run(name, func(t *testing.T) {
			wantCode(t, request(t, h, "", "POST", "/admin/v1/sign-in", body, browser()), 400, "bad_request")
		})
	}
	if h.loopback.failures != 0 || len(h.peers) != 0 || len(h.signIns.entries) != 0 || len(h.usernames.entries) != 0 || h.sessions.size() != 0 {
		t.Fatal("malformed bodies had side effects")
	}
	exact := valid + strings.Repeat(" ", 64*1024-len(valid))
	wantCode(t, request(t, h, "", "POST", "/admin/v1/sign-in", exact, browser()), 401, "unauthorized")
	for _, password := range []string{" " + fixturePassword, fixturePassword + "\n", strings.Repeat("é", 128)} {
		wantCode(t, signIn(t, h, password), 401, "unauthorized")
	}
	if n := pairFailures(h, "loopback", fixtureUsername); n != 4 {
		t.Fatal("padded passwords were not counted", n)
	}
	if w := request(t, h, "", "POST", "/admin/v1/sign-in", signInAs("ADMIN", fixturePassword), browser()); w.Code != 200 {
		t.Fatal("a username is case-insensitive", w.Code)
	}
}

func TestSignInHonoursPeerBansAndFullTable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		h.loopback = attempt{failures: 5, bannedUntil: h.now().Add(30 * time.Minute), last: h.now()}
		w := signIn(t, h, fixturePassword)
		wantCode(t, w, 403, "banned")
		noSetCookie(t, w)
		if w.Header().Get("Retry-After") != "1800" || h.sessions.size() != 0 {
			t.Fatal("a banned peer signed in", w.Header().Get("Retry-After"))
		}
		time.Sleep(30 * time.Minute)
		if signIn(t, h, fixturePassword).Code != 200 {
			t.Fatal("ban did not end")
		}
		for i := range maxPeers {
			h.peers[time.Duration(i).String()] = &attempt{last: time.Now()}
		}
		if signIn(t, h, fixturePassword).Code != 200 {
			t.Fatal("loopback is exempt from the table cap")
		}
		h.remote = true
		w = signIn(t, h, fixturePassword, func(r *http.Request) {
			r.RemoteAddr, r.TLS = "192.0.2.9:1000", &tls.ConnectionState{}
			r.Header.Set("Origin", "https://localhost")
		})
		wantCode(t, w, 403, "banned")
		if w.Header().Get("Retry-After") != "60" {
			t.Fatal("full table Retry-After", w.Header().Get("Retry-After"))
		}
	})
}

type slowBody struct {
	io.Reader
	delay time.Duration
	slept bool
}

func (b *slowBody) Read(p []byte) (int, error) {
	if !b.slept {
		b.slept = true
		time.Sleep(b.delay)
	}
	return b.Reader.Read(p) //nolint:wrapcheck
}

func TestSignInClockStartsAfterTheBodyIsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		for range 4 {
			wantCode(t, signIn(t, h, wrongPassword), 401, "unauthorized")
		}
		body := &slowBody{Reader: strings.NewReader(signInBody(wrongPassword)), delay: 14 * time.Minute}
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/admin/v1/sign-in", body)
		r.Host, r.RemoteAddr = "localhost", "127.0.0.1:1000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		wantCode(t, w, 401, "unauthorized")
		time.Sleep(14 * time.Minute)
		wantCode(t, signIn(t, h, fixturePassword), 403, "banned")
		time.Sleep(time.Minute + time.Second)
		if signIn(t, h, fixturePassword).Code != 200 {
			t.Fatal("ban did not last a full 15 minutes from the failure")
		}
	})
}

func TestStaleAdmissionCannotOverrideBanOrTableCap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := adminFixture(t, true)
		a := access{ip: netip.MustParseAddr("192.0.2.1"), key: "192.0.2.1", now: time.Now()}
		h.peers[a.key] = &attempt{failures: 5, bannedUntil: a.now.Add(time.Minute), last: a.now}
		w := httptest.NewRecorder()
		if h.judge(w, a, true, "invalid_token") {
			t.Fatal("a correct secret passed a ban that started after admission")
		}
		wantCode(t, w, 403, "banned")
		if h.peers[a.key].failures != 5 || h.peers[a.key].bannedUntil.IsZero() {
			t.Fatal("ban was cleared")
		}
		delete(h.peers, a.key)
		for i := range maxPeers {
			h.peers[time.Duration(i).String()] = &attempt{last: a.now}
		}
		w = httptest.NewRecorder()
		if h.judge(w, a, false, "invalid_token") {
			t.Fatal("accepted")
		}
		wantCode(t, w, 403, "banned")
		if len(h.peers) != maxPeers {
			t.Fatal("the table grew past its cap")
		}
	})
}

func TestSignOutIsIdempotentAndIgnoresBody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		token := tokenOf(t, signIn(t, h, fixturePassword))
		other := tokenOf(t, signIn(t, h, fixturePassword))
		spy := &spyBody{}
		w := request(t, h, "", "POST", "/admin/v1/sign-out", "", browser(withCookie(token), withCookie(other), func(r *http.Request) { r.Body = spy }))
		if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"result":"signed_out"}` || spy.reads != 0 {
			t.Fatal(w.Code, w.Body.String(), spy.reads)
		}
		line := w.Header().Get("Set-Cookie")
		if !strings.HasPrefix(line, sessionCookie+"=;") || !strings.Contains(line, "Max-Age=0") || !strings.Contains(line, "Path=/admin") || !strings.Contains(line, "HttpOnly") {
			t.Fatal(line)
		}
		if h.sessions.size() != 0 {
			t.Fatal("the session survived sign-out")
		}
		for _, modify := range []func(*http.Request){nil, withCookie("bogus"), withCookie(token)} {
			w := request(t, h, "", "POST", "/admin/v1/sign-out", `{"malformed`, browser(modify))
			if w.Code != 200 || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
				t.Fatal(w.Code, w.Body.String())
			}
		}
		if wantCode(t, request(t, h, "", "GET", "/admin/v1/counters", "", browser(withCookie(token))), 401, "unauthorized"); h.loopback.failures != 0 {
			t.Fatal("a signed-out cookie counted as a key failure")
		}
	})
}

func TestBrowserRoutesMethodQueryAndOrderWithoutSideEffects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key, _ := adminFixture(t, false)
		token := tokenOf(t, signIn(t, h, fixturePassword))
		expiry := h.sessions.expiry(token)
		time.Sleep(time.Hour)
		for _, path := range []string{"/admin/v1/sign-in", "/admin/v1/sign-out", "/admin/v1/bootstrap"} {
			for _, method := range []string{"GET", "HEAD", "PUT", "DELETE", "OPTIONS"} {
				for _, query := range []string{"", "?x=1"} {
					spy := &spyBody{}
					w := request(t, h, key, method, path+query, "", browser(withCookie(token), func(r *http.Request) { r.Body = spy }))
					wantCode(t, w, 405, "method_not_allowed")
					if spy.reads != 0 {
						t.Fatal("body read before the method check")
					}
					noSetCookie(t, w)
				}
			}
			for _, query := range []string{"?x=1", "?", "?a=1&b=2"} {
				spy := &spyBody{}
				w := request(t, h, key, "POST", path+query, "", browser(withCookie(token), func(r *http.Request) { r.Body = spy }))
				wantCode(t, w, 400, "bad_request")
				if spy.reads != 0 {
					t.Fatal("body read before the query check", path, query)
				}
				noSetCookie(t, w)
			}
		}
		if h.sessions.expiry(token) != expiry || h.sessions.size() != 1 || h.loopback.failures != 0 || len(h.peers) != 0 {
			t.Fatal("rejected browser routes changed state")
		}
		for _, path := range []string{"/admin/v1/sign-in", "/admin/v1/sign-out", "/admin/v1/bootstrap"} {
			w := request(t, h, key, "POST", path, "{}", func(r *http.Request) {
				r.Header.Set("Origin", "https://evil.example")
				withCookie(token)(r)
			})
			wantCode(t, w, 403, "cross_origin")
			noSetCookie(t, w)
		}
		if h.sessions.expiry(token) != expiry {
			t.Fatal("a cross-site sign-out touched the session")
		}
	})
}

func TestCookieChannelRefreshesEveryAuthenticatedAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, b := adminFixture(t, false)
		token := tokenOf(t, signIn(t, h, fixturePassword))
		check := func(w *httptest.ResponseRecorder, status int) {
			t.Helper()
			if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal(w.Code, w.Body.String())
			}
			cookies := w.Result().Cookies()
			if len(cookies) != 1 || cookies[0].Value != token || cookies[0].MaxAge != 43200 || cookies[0].Path != "/admin" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Secure || cookies[0].Domain != "" {
				t.Fatalf("refresh cookie %q", w.Header().Values("Set-Cookie"))
			}
			if !h.sessions.expiry(token).Equal(time.Now().Add(sessionTTL)) {
				t.Fatal("expiry not slid")
			}
		}
		for range 3 {
			time.Sleep(11 * time.Hour)
			check(request(t, h, "", "GET", "/admin/v1/counters", "", browser(withCookie(token))), 200)
			check(request(t, h, "", "GET", "/admin/v1/unknown", "", browser(withCookie(token))), 404)
			check(request(t, h, "", "POST", "/admin/v1/counters", "", browser(withCookie(token))), 405)
		}
		b.panicRead = true
		check(request(t, h, "", "GET", "/admin/v1/accounts", "", browser(withCookie(token))), 500)
		b.panicRead = false
		cancelled := request(t, h, "", "GET", "/admin/v1/counters", "", browser(withCookie(token), func(r *http.Request) {
			ctx, cancel := context.WithCancel(r.Context())
			cancel()
			*r = *r.WithContext(ctx)
		}))
		check(cancelled, 200)
		check(request(t, h, "", "GET", "/admin/v1/counters", "", browser(withCookie(token))), 200)
		time.Sleep(sessionTTL)
		wantCode(t, request(t, h, "", "GET", "/admin/v1/counters", "", browser(withCookie(token))), 401, "unauthorized")
	})
}

func TestChannelsAreNeverMixed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key, _ := adminFixture(t, false)
		token := tokenOf(t, signIn(t, h, fixturePassword))
		const path = "/admin/v1/counters"
		wantCode(t, request(t, h, "wrong", "GET", path, "", withCookie(token)), 401, "unauthorized")
		if h.loopback.failures != 1 {
			t.Fatal("a wrong key beside a valid cookie was not counted")
		}
		w := request(t, h, "wrong", "GET", path, "", browser(withCookie(token)))
		if w.Code != 200 || h.loopback.failures != 1 {
			t.Fatal("the key header leaked into the cookie channel", w.Code)
		}
		wantCode(t, request(t, h, key, "GET", path, "", browser()), 401, "unauthorized")
		wantCode(t, request(t, h, key, "GET", path, "", browser(withCookie("0000"))), 401, "unauthorized")
		wantCode(t, request(t, h, "", "GET", path, "", withCookie(token)), 401, "unauthorized")
		wantCode(t, request(t, h, "", "GET", path, "", func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Mode", "cors")
			r.Header.Set("Referer", "http://localhost/admin/")
			withCookie(token)(r)
		}), 401, "unauthorized")
		if w := request(t, h, key, "GET", path, "", func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Mode", "cors")
			withCookie("bogus")(r)
		}); w.Code != 200 {
			t.Fatal("Sec-Fetch-Mode switched the channel", w.Code)
		}
		for range 50 {
			wantCode(t, request(t, h, "", "GET", path, "", browser(withCookie("expired"))), 401, "unauthorized")
		}
		if h.loopback.failures != 0 || len(h.peers) != 0 || request(t, h, key, "GET", path, "", nil).Code != 200 {
			t.Fatal("cookie failures polluted the failure table", h.loopback.failures)
		}
	})
}

func TestDuplicateSessionCookiesUseTheFirstValue(t *testing.T) {
	h, _, _ := adminFixture(t, false)
	token := tokenOf(t, signIn(t, h, fixturePassword))
	wantCode(t, request(t, h, "", "GET", "/admin/v1/counters", "", browser(withCookie("bogus"), withCookie(token))), 401, "unauthorized")
	if w := request(t, h, "", "GET", "/admin/v1/counters", "", browser(withCookie(token), withCookie("bogus"))); w.Code != 200 {
		t.Fatal(w.Code)
	}
}

func TestNonRenewingRequestsKeepTheExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key, _ := adminFixture(t, false)
		token := tokenOf(t, signIn(t, h, fixturePassword))
		expiry := h.sessions.expiry(token)
		time.Sleep(time.Hour)
		h.page = NewConsole(testAssets(), []byte("<html></html>"), false)
		for name, do := range map[string]func() *httptest.ResponseRecorder{
			"page":          func() *httptest.ResponseRecorder { return request(t, h, "", "GET", "/admin/", "", withCookie(token)) },
			"page redirect": func() *httptest.ResponseRecorder { return request(t, h, "", "GET", "/admin", "", withCookie(token)) },
			"key channel": func() *httptest.ResponseRecorder {
				return request(t, h, key, "GET", "/admin/v1/counters", "", withCookie(token))
			},
			"bad host": func() *httptest.ResponseRecorder {
				return request(t, h, "", "GET", "/admin/v1/counters", "", browser(withCookie(token), func(r *http.Request) { r.Host = "evil.test" }))
			},
			"remote peer": func() *httptest.ResponseRecorder {
				return request(t, h, "", "GET", "/admin/v1/counters", "", browser(withCookie(token), func(r *http.Request) { r.RemoteAddr = "192.0.2.1:1" }))
			},
			"cross site": func() *httptest.ResponseRecorder {
				return request(t, h, "", "GET", "/admin/v1/counters", "", func(r *http.Request) { withCookie(token)(r); r.Header.Set("Sec-Fetch-Site", "cross-site") })
			},
			"sign-out query": func() *httptest.ResponseRecorder {
				return request(t, h, "", "POST", "/admin/v1/sign-out?x=1", "", browser(withCookie(token)))
			},
		} {
			w := do()
			noSetCookie(t, w)
			if h.sessions.expiry(token) != expiry {
				t.Fatalf("%s moved the expiry", name)
			}
		}
		if h.loopback.failures != 0 || len(h.peers) != 0 {
			t.Fatal("rejections created failure state")
		}
	})
}
