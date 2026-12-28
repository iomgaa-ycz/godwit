package admin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

var offline = store.AuditActor{AuthMethod: store.AuthCLIOffline}

func bootstrapBody(token, password string) string {
	b, _ := json.Marshal(map[string]string{"bootstrap_token": token, "username": "root", "password": password})
	return string(b)
}

func freshHandler(t *testing.T) *Handler {
	t.Helper()
	h, _ := sharedFixture(t, "uninitialized")
	return h
}

func events(h *Handler, event string) uint64 {
	return h.guard.Counts()[hook.Key{Slot: "admin", Event: event}]
}

func captureLogs(h *Handler) *strings.Builder {
	logs := &strings.Builder{}
	h.log = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return logs
}

func addUser(t *testing.T, h *Handler, name string, role store.Role) store.User {
	t.Helper()
	user, err := h.store.CreateUser(name, fixturePassword, role, offline, h.now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.ChangeOwnPasswordWithHash(user.ID, fixtureHash(t), store.AuditActor{UserID: user.ID, AuthMethod: store.AuthSession}, h.now()); err != nil {
		t.Fatal(err)
	}
	user, _ = h.store.UserByID(user.ID)
	return user
}

func sessionFor(t *testing.T, h *Handler, user store.User) string {
	t.Helper()
	token, _, err := h.sessions.create(user, h.now())
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func signInFrom(t *testing.T, h *Handler, remote, username, password string) *httptest.ResponseRecorder {
	t.Helper()
	return request(t, h, "", "POST", signInPath, signInAs(username, password), browser(func(r *http.Request) {
		r.RemoteAddr = remote
		r.Header.Set("X-Forwarded-Proto", "https")
		if h.remote {
			r.Header.Set("Origin", "https://localhost")
		}
	}))
}

func proxiedFixture(t *testing.T) (*Handler, string) {
	t.Helper()
	h, key, _ := adminFixture(t, true)
	h.proxies = append(h.proxies, netip.MustParsePrefix("192.0.2.0/24"))
	return h, key
}

func changePassword(t *testing.T, h *Handler, session, current, next string, modify ...func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"current_password": current, "new_password": next})
	return request(t, h, "", "POST", myPasswordPath, string(b), browser(append([]func(*http.Request){withCookie(session)}, modify...)...))
}

func TestUninitializedGate(t *testing.T) {
	h := freshHandler(t)
	closed := New(nil, false, h.backend, h.manual, h.watcher, h.guard, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(closed.Close)
	for _, h := range []*Handler{h, closed} {
		for _, r := range defaultRoutes() {
			if r.Pattern == capabilitiesPath {
				continue
			}
			for _, key := range []string{"", "gwa_unknown-token"} {
				wantCode(t, request(t, h, key, r.Method, strings.ReplaceAll(r.Pattern, "{id}", "a"), "", nil), 503, "admin_uninitialized")
			}
		}
		for _, path := range []string{signInPath, signOutPath, "/admin/v1", "/admin/v1/missing"} {
			wantCode(t, request(t, h, "", "POST", path, "", browser()), 503, "admin_uninitialized")
		}
		for _, modify := range []func(*http.Request){nil, browser(), browser(withCookie("bogus"))} {
			w := request(t, h, "", "GET", capabilitiesPath, "", modify)
			if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"initialized":false}` || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal(w.Code, w.Body.String())
			}
			noSetCookie(t, w)
		}
		wantCode(t, request(t, h, "", "POST", capabilitiesPath, "", nil), 405, "method_not_allowed")
		wantCode(t, request(t, h, "", "GET", capabilitiesPath+"?x=1", "", nil), 400, "bad_request")
		wantCode(t, request(t, h, "", "GET", capabilitiesPath, "{}", nil), 400, "bad_request")
		wantCode(t, request(t, h, "", "PUT", bootstrapPath+"?x=1", "", nil), 405, "method_not_allowed")
		wantCode(t, request(t, h, "", "POST", bootstrapPath+"?x=1", "", nil), 400, "bad_request")
		if h.loopback.failures != 0 {
			t.Fatal("the uninitialized gate counted failures")
		}
	}
	wantCode(t, request(t, closed, "", "POST", bootstrapPath, bootstrapBody("", "init-password-1"), nil), 400, "bad_request")
	wantCode(t, request(t, closed, "", "POST", bootstrapPath, bootstrapBody(fixtureBootstrapToken, "init-password-1"), nil), 401, "unauthorized")
}

func TestConcurrentBootstrapSucceedsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := freshHandler(t)
		codes := make([]int, 8)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Go(func() {
				w := request(t, h, "", "POST", bootstrapPath, bootstrapBody(fixtureBootstrapToken, "init-password-1"), browser())
				codes[i] = w.Code
				noSetCookie(t, w)
			})
		}
		wg.Wait()
		slices.Sort(codes)
		if !slices.Equal(codes, []int{200, 409, 409, 409, 409, 409, 409, 409}) {
			t.Fatal(codes)
		}
		wantCode(t, request(t, h, "", "POST", bootstrapPath, "{", nil), 409, "already_initialized")
		wantCode(t, request(t, h, "", "GET", bootstrapPath, "", nil), 405, "method_not_allowed")
		wantCode(t, request(t, h, "", "POST", bootstrapPath+"?x=1", "", nil), 400, "bad_request")
		user, _ := h.store.UserByUsername("root")
		if user.Role != store.RoleAdmin || user.MustChangePassword || h.loopback.failures != 0 || h.sessions.size() != 0 {
			t.Fatalf("%+v", user.Actor())
		}
		w := request(t, h, "", "POST", signInPath, signInAs("root", "init-password-1"), browser())
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"must_change_password":false`) {
			t.Fatal(w.Code, w.Body.String())
		}
	})
}

func TestBootstrapFailuresBanThePeerAndKeepTheToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := freshHandler(t)
		h.remote = true
		h.proxies = append(h.proxies, netip.MustParsePrefix("192.0.2.0/24"))
		logs := captureLogs(h)
		send := func(remote, body string) *httptest.ResponseRecorder {
			return request(t, h, "", "POST", bootstrapPath, body, func(r *http.Request) {
				r.RemoteAddr = remote
				r.Header.Set("X-Forwarded-Proto", "https")
			})
		}
		for _, body := range []string{"", "{}", bootstrapBody(fixtureBootstrapToken, "short"), strings.Replace(bootstrapBody(fixtureBootstrapToken, "init-password-1"), "root", "system", 1), strings.Replace(bootstrapBody(fixtureBootstrapToken, "init-password-1"), "root", "Root", 1)} {
			wantCode(t, send("192.0.2.1:1", body), 400, "bad_request")
		}
		for range 5 {
			wantCode(t, send("192.0.2.1:1", bootstrapBody("wrong", "init-password-1")), 401, "unauthorized")
		}
		w := send("192.0.2.1:1", bootstrapBody(fixtureBootstrapToken, "init-password-1"))
		wantCode(t, w, 403, "banned")
		if w.Header().Get("Retry-After") != "1800" {
			t.Fatal(w.Header().Get("Retry-After"))
		}
		if w := send("192.0.2.2:1", bootstrapBody(fixtureBootstrapToken, "init-password-1")); w.Code != 200 {
			t.Fatal("one peer's failures invalidated the token", w.Code)
		}
		for _, private := range []string{fixtureBootstrapToken, "init-password-1", "$argon2id$"} {
			if strings.Contains(logs.String(), private) {
				t.Fatal("a secret reached the logs")
			}
		}
		if !strings.Contains(logs.String(), `"auth_method":"bootstrap"`) || !strings.Contains(logs.String(), `"actor_user_id":"usr_`) {
			t.Fatal("bootstrap was not audited")
		}
	})
}

func TestBootstrapTokenFileIsRemovedOnSuccessAndOnExpiry(t *testing.T) {
	for name, expire := range map[string]bool{"success": false, "expiry": true} {
		t.Run(name, func(t *testing.T) {
			st, err := store.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			synctest.Test(t, func(t *testing.T) {
				log := slog.New(slog.NewTextHandler(io.Discard, nil))
				b := &backend{}
				h := New(st, false, b, b, nil, hook.NewGuard(log), log)
				t.Cleanup(h.Close)
				path, _, active, err := st.EnsureBootstrapToken(h.now())
				if err != nil || !active {
					t.Fatal(active, err)
				}
				token, _, err := store.ReadBootstrapTokenFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if expire {
					time.Sleep(31 * time.Minute)
					synctest.Wait()
				} else if w := request(t, h, "", "POST", bootstrapPath, bootstrapBody(token, "init-password-1"), nil); w.Code != 200 {
					t.Fatal(w.Code, w.Body.String())
				}
				if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
					t.Fatal("the bootstrap token file was left behind", err)
				}
				if expire {
					wantCode(t, request(t, h, "", "POST", bootstrapPath, bootstrapBody(token, "init-password-1"), nil), 401, "unauthorized")
				}
			})
		})
	}
}

func TestSignInBansOnlyThePeerAndUsernamePair(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := proxiedFixture(t)
		addUser(t, h, "second", store.RoleMember)
		const proxy, elsewhere = "192.0.2.1:1", "192.0.2.2:1"
		for range 4 {
			wantCode(t, signInFrom(t, h, proxy, "admin", wrongPassword), 401, "unauthorized")
		}
		if signInFrom(t, h, proxy, "admin", fixturePassword).Code != 200 || pairFailures(h, "192.0.2.1", "admin") != 0 {
			t.Fatal("a success did not clear the pair")
		}
		if n := len(h.usernames.entries["admin"].failures); n != 4 {
			t.Fatal("a success touched the username window", n)
		}
		for range 5 {
			wantCode(t, signInFrom(t, h, proxy, "ADMIN", wrongPassword), 401, "unauthorized")
		}
		w := signInFrom(t, h, proxy, "admin", fixturePassword)
		wantCode(t, w, 403, "banned")
		if w.Header().Get("Retry-After") != "900" {
			t.Fatal(w.Header().Get("Retry-After"))
		}
		if signInFrom(t, h, proxy, "second", fixturePassword).Code != 200 {
			t.Fatal("one member's ban blocked another behind the same proxy")
		}
		if signInFrom(t, h, elsewhere, "admin", fixturePassword).Code != 200 {
			t.Fatal("the pair ban followed the username to another peer")
		}
		time.Sleep(15*time.Minute - 500*time.Millisecond)
		if w := signInFrom(t, h, proxy, "admin", fixturePassword); w.Code != 403 || w.Header().Get("Retry-After") != "1" {
			t.Fatal("Retry-After is not rounded up", w.Code, w.Header().Get("Retry-After"))
		}
		time.Sleep(500 * time.Millisecond)
		if signInFrom(t, h, proxy, "admin", fixturePassword).Code != 200 {
			t.Fatal("the pair ban did not end")
		}
		if len(h.peers) != 0 {
			t.Fatal("password failures reached the peer table")
		}
	})
}

func TestUsernameLockSpansPeersAndSparesSessionsAndTokens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key := proxiedFixture(t)
		user := fixtureUser(t, h)
		session := sessionFor(t, h, user)
		var known, unknown []string
		for i := range 11 {
			remote := []string{"192.0.2.1:1", "192.0.2.2:1", "192.0.2.3:1"}[i%3]
			for name, bodies := range map[string]*[]string{"admin": &known, "nobody": &unknown} {
				w := signInFrom(t, h, remote, name, wrongPassword)
				*bodies = append(*bodies, w.Header().Get("Retry-After")+w.Body.String())
			}
		}
		if !slices.Equal(known, unknown) || !strings.Contains(known[9], "unauthorized") || !strings.Contains(known[10], "banned") || !strings.HasPrefix(known[10], "900") {
			t.Fatal("an unknown username can be told apart or the lock is off", known, unknown)
		}
		wantCode(t, signInFrom(t, h, "192.0.2.9:1", "admin", fixturePassword), 403, "banned")
		secure := func(r *http.Request) {
			r.RemoteAddr = "192.0.2.9:1"
			r.Header.Set("X-Forwarded-Proto", "https")
			r.Header.Set("Origin", "https://localhost")
		}
		if w := request(t, h, "", "GET", "/admin/v1/accounts", "", browser(withCookie(session), secure)); w.Code != 200 {
			t.Fatal("the lock interrupted a session", w.Code)
		}
		if w := request(t, h, key, "GET", "/admin/v1/accounts", "", nil); w.Code != 200 {
			t.Fatal("the lock interrupted a token", w.Code)
		}
		before := events(h, "invalid_password")
		w := changePassword(t, h, session, fixturePassword, "new-password-2", secure)
		wantCode(t, w, 403, "banned")
		if w.Header().Get("Retry-After") != "900" || events(h, "invalid_password") != before || !h.store.Initialized() {
			t.Fatal("a locked username reached the password check")
		}
		time.Sleep(15 * time.Minute)
		if w := signInFrom(t, h, "192.0.2.9:1", "admin", fixturePassword); w.Code != 200 {
			t.Fatal("the lock did not end", w.Code)
		}
	})
}

func TestConcurrentGuessesCannotPassTheLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		var wg sync.WaitGroup
		for range 40 {
			wg.Go(func() { signIn(t, h, wrongPassword) })
		}
		wg.Wait()
		if n := events(h, "invalid_password"); n != 5 {
			t.Fatalf("%d passwords were checked, want 5", n)
		}
		wantCode(t, signIn(t, h, fixturePassword), 403, "banned")
	})
}

func TestHashingSlotsWaitTwoSecondsThenRecheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		session := sessionFor(t, h, fixtureUser(t, h))
		fill := func() {
			for range hashSlots {
				h.hashing <- struct{}{}
			}
		}
		drain := func() {
			for range hashSlots {
				<-h.hashing
			}
		}
		fill()
		start := time.Now()
		for _, w := range []*httptest.ResponseRecorder{signIn(t, h, fixturePassword), changePassword(t, h, session, fixturePassword, "new-password-2")} {
			wantCode(t, w, 503, "auth_busy")
			if w.Header().Get("Retry-After") != "1" {
				t.Fatal(w.Header().Get("Retry-After"))
			}
		}
		if waited := time.Since(start); waited != 4*time.Second {
			t.Fatal("wait", waited)
		}
		during := func(change func(), do func() *httptest.ResponseRecorder) *httptest.ResponseRecorder {
			done := make(chan *httptest.ResponseRecorder)
			go func() { done <- do() }()
			time.Sleep(time.Second)
			synctest.Wait()
			change()
			drain()
			w := <-done
			fill()
			return w
		}
		if w := during(func() {}, func() *httptest.ResponseRecorder { return signIn(t, h, fixturePassword) }); w.Code != 200 {
			t.Fatal("a slot freed in time was not used", w.Code)
		}
		w := during(func() {
			h.mu.Lock()
			h.usernames.entries["admin"] = &throttleEntry{until: h.now().Add(time.Minute), last: h.now()}
			h.mu.Unlock()
		}, func() *httptest.ResponseRecorder { return signIn(t, h, wrongPassword) })
		wantCode(t, w, 403, "banned")
		h.mu.Lock()
		delete(h.usernames.entries, "admin")
		h.mu.Unlock()
		w = during(func() { h.sessions.remove(session) }, func() *httptest.ResponseRecorder {
			return changePassword(t, h, session, fixturePassword, "new-password-2")
		})
		wantCode(t, w, 401, "unauthorized")
		if events(h, "invalid_password") != 0 {
			t.Fatal("a refused attempt reached the hash")
		}
	})
}

func TestSeventeenthSessionEvictsOnlyThatUsersOldest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		other := sessionFor(t, h, addUser(t, h, "second", store.RoleMember))
		user := fixtureUser(t, h)
		var tokens []string
		for range 17 {
			time.Sleep(time.Second)
			tokens = append(tokens, sessionFor(t, h, user))
		}
		for i, token := range append(tokens, other) {
			if live := !h.sessions.expiry(token).IsZero(); live != (i != 0) {
				t.Fatalf("session %d live=%t", i, live)
			}
		}
	})
}

func TestTokenLifecycleAndPeerCounting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key, _ := adminFixture(t, false)
		now := h.now()
		get := func(key string) *httptest.ResponseRecorder {
			return request(t, h, key, "GET", "/admin/v1/accounts", "", nil)
		}
		admin := fixtureUser(t, h)
		soon := now.Add(time.Hour)
		expired := issueToken(t, h.store, admin.ID, nil, &soon, now)
		revoked, meta, err := h.store.CreateToken(admin.ID, "gone", nil, nil, offline, now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.store.RevokeToken(admin.ID, meta.ID, offline, now); err != nil {
			t.Fatal(err)
		}
		if get(expired).Code != 200 {
			t.Fatal("token refused before its expiry")
		}
		time.Sleep(time.Hour)
		disabled := addUser(t, h, "disabled", store.RoleAdmin)
		disabledKey := issueToken(t, h.store, disabled.ID, nil, nil, now)
		disabledSession := sessionFor(t, h, disabled)
		if _, err := h.store.DisableUser(disabled.ID, offline, now); err != nil {
			t.Fatal(err)
		}
		demoted := addUser(t, h, "demoted", store.RoleAdmin)
		demotedKey := issueToken(t, h.store, demoted.ID, nil, nil, now)
		demotedSession := sessionFor(t, h, demoted)
		if _, err := h.store.SetUserRole(demoted.ID, store.RoleMember, offline, now); err != nil {
			t.Fatal(err)
		}
		reset := addUser(t, h, "reset", store.RoleAdmin)
		resetKey := issueToken(t, h.store, reset.ID, nil, nil, now)
		resetSession := sessionFor(t, h, reset)
		if _, err := h.store.ResetPassword("reset", "temporary-1", offline, now); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			for _, key := range []string{expired, revoked, disabledKey, demotedKey, resetKey} {
				wantCode(t, get(key), 401, "unauthorized")
			}
			for _, session := range []string{disabledSession, demotedSession, resetSession} {
				wantCode(t, request(t, h, "", "GET", capabilitiesPath, "", browser(withCookie(session))), 401, "unauthorized")
			}
		}
		if h.loopback.failures != 0 {
			t.Fatal("a known inactive token was counted")
		}
		if _, err := h.store.EnableUser(disabled.ID, "temporary-2", offline, now); err != nil {
			t.Fatal(err)
		}
		wantCode(t, get(disabledKey), 401, "unauthorized")
		wantCode(t, request(t, h, "", "POST", signInPath, signInAs("disabled", fixturePassword), browser()), 401, "unauthorized")
		if w := request(t, h, "", "POST", signInPath, signInAs("disabled", "temporary-2"), browser()); w.Code != 200 || !strings.Contains(w.Body.String(), `"must_change_password":true`) {
			t.Fatal(w.Code, w.Body.String())
		}
		for _, key := range []string{"gwa_unknown-token-value", "gwk_model-call-key", "plain", "GWA_" + key[4:]} {
			wantCode(t, get(key), 401, "unauthorized")
		}
		if h.loopback.failures != 4 {
			t.Fatal("unknown credentials were not counted", h.loopback.failures)
		}
		wantCode(t, get("gwa_"), 401, "unauthorized")
		w := get(key)
		wantCode(t, w, 403, "banned")
		if w.Header().Get("Retry-After") != "1800" {
			t.Fatal(w.Header().Get("Retry-After"))
		}
	})
}

func TestTokenPermissionsStayFrozenAcrossARoleUpgrade(t *testing.T) {
	h, _, _ := gatewayHandler(t, "gateway_capabilities")
	member := addUser(t, h, "second", store.RoleMember)
	key := issueToken(t, h.store, member.ID, nil, nil, h.now())
	session := sessionFor(t, h, member)
	wantCode(t, request(t, h, key, "GET", "/admin/v1/accounts", "", nil), 403, "forbidden")
	wantCode(t, request(t, h, "", "GET", "/admin/v1/accounts", "", browser(withCookie(session))), 403, "forbidden")
	upgraded, err := h.store.SetUserRole(member.ID, store.RoleAdmin, offline, h.now())
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, request(t, h, "", "GET", "/admin/v1/accounts", "", browser(withCookie(session))), 401, "unauthorized")
	wantCode(t, request(t, h, key, "GET", "/admin/v1/accounts", "", nil), 403, "forbidden")
	var caps capabilitiesAnswer
	getJSON(t, h, key, capabilitiesPath, &caps)
	if !slices.Equal(caps.Permissions, store.RolePermissions(store.RoleMember)) || caps.Actor.Role != store.RoleAdmin {
		t.Fatalf("%+v", caps)
	}
	if w := request(t, h, "", "GET", "/admin/v1/accounts", "", browser(withCookie(sessionFor(t, h, upgraded)))); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if h.loopback.failures != 0 {
		t.Fatal("a refused permission was counted")
	}
}

func TestEveryRouteNamesAKnownPermission(t *testing.T) {
	for _, r := range defaultRoutes() {
		if r.Open != (r.Pattern == capabilitiesPath) || !r.Open && !slices.Contains(store.AllPermissions(), r.Permission) {
			t.Fatalf("%s %s: open=%t permission=%q", r.Method, r.Pattern, r.Open, r.Permission)
		}
	}
	h, _, _ := adminFixture(t, false)
	for _, r := range defaultRoutes() {
		if r.Open || r.BrowserOnly {
			continue
		}
		others := slices.DeleteFunc(store.AllPermissions(), func(p string) bool { return p == r.Permission })
		key := issueToken(t, h.store, fixtureUser(t, h).ID, others, nil, h.now())
		spy := &spyBody{}
		w := request(t, h, key, r.Method, strings.ReplaceAll(r.Pattern, "{id}", "a"), "", func(q *http.Request) { q.Body = spy })
		wantCode(t, w, 403, "forbidden")
		if spy.reads != 0 {
			t.Fatal("the body was read before the permission check", r.Pattern)
		}
	}
}

func TestMustChangePasswordGate(t *testing.T) {
	h, _, _ := adminFixture(t, false)
	key := mustChangeToken(t, h.store)
	user, _ := h.store.UserByUsername("invited")
	w := request(t, h, "", "POST", signInPath, signInAs("invited", fixturePassword), browser())
	session := tokenOf(t, w)
	if !strings.Contains(w.Body.String(), `"must_change_password":true`) {
		t.Fatal(w.Body.String())
	}
	for _, r := range defaultRoutes() {
		path := strings.ReplaceAll(r.Pattern, "{id}", "a")
		wantCode(t, request(t, h, key, r.Method, path, "", nil), 403, "password_change_required")
		if r.Pattern != capabilitiesPath && r.Pattern != myPasswordPath {
			wantCode(t, request(t, h, "", r.Method, path, "", browser(withCookie(session))), 403, "password_change_required")
		}
	}
	wantCode(t, request(t, h, key, "GET", "/admin/v1/missing", "", nil), 403, "password_change_required")
	wantCode(t, request(t, h, "", "GET", "/admin/v1/missing", "", browser(withCookie(session))), 403, "password_change_required")
	w = request(t, h, "", "GET", capabilitiesPath, "", browser(withCookie(session)))
	var caps capabilitiesAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &caps); err != nil || w.Code != 200 || !caps.MustChangePassword || !slices.Equal(caps.Permissions, []string{"auth.change_own_password"}) || caps.Actor.Username != "invited" {
		t.Fatal(w.Code, w.Body.String())
	}
	wantCode(t, changePassword(t, h, session, fixturePassword, fixturePassword), 400, "bad_request")
	if user, _ = h.store.UserByID(user.ID); !user.MustChangePassword {
		t.Fatal("repeating the password cleared the flag")
	}
	if w := changePassword(t, h, session, fixturePassword, "new-password-2"); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if user, _ = h.store.UserByID(user.ID); user.MustChangePassword {
		t.Fatal("the flag survived a password change")
	}
	if w := request(t, h, key, "GET", myTokensPath, "", nil); w.Code != 200 {
		t.Fatal("the token did not survive the password change", w.Code)
	}
	second := sessionFor(t, h, user)
	if w := request(t, h, "", "POST", signOutPath, "", browser(withCookie(second))); w.Code != 200 {
		t.Fatal(w.Code)
	}
}

func TestBrowserOnlyGatePrecedesPermissionsAndBody(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	narrow := issueToken(t, h.store, fixtureUser(t, h).ID, []string{"gateway.read"}, nil, h.now())
	for _, key := range []string{key, narrow} {
		for _, path := range []string{myPasswordPath, myTokensPath} {
			spy := &spyBody{}
			w := request(t, h, key, "POST", path, "", func(r *http.Request) { r.Body = spy })
			wantCode(t, w, 403, "browser_session_required")
			if spy.reads != 0 {
				t.Fatal("the body was read before the channel check")
			}
		}
	}
	if h.loopback.failures != 0 || len(h.usernames.entries) != 0 {
		t.Fatal("the channel check counted a failure")
	}
}

func TestOwnPasswordFiveStrikesEndTheSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key := proxiedFixture(t)
		logs := captureLogs(h)
		session := sessionFor(t, h, fixtureUser(t, h))
		other := sessionFor(t, h, fixtureUser(t, h))
		from := func(i int) func(*http.Request) {
			return func(r *http.Request) {
				r.RemoteAddr = []string{"192.0.2.1:1", "192.0.2.2:1", "192.0.2.3:1"}[i%3]
				r.Header.Set("X-Forwarded-Proto", "https")
				r.Header.Set("Origin", "https://localhost")
			}
		}
		for i := range 5 {
			w := changePassword(t, h, session, wrongPassword, "new-password-2", from(i))
			wantCode(t, w, 401, "invalid_current_password")
			lines := w.Header().Values("Set-Cookie")
			if len(lines) != 1 || strings.Contains(lines[0], "Max-Age=0") != (i == 4) {
				t.Fatalf("failure %d: %q", i+1, lines)
			}
		}
		wantCode(t, changePassword(t, h, session, fixturePassword, "new-password-2", from(0)), 401, "unauthorized")
		if len(h.signIns.entries) != 0 || len(h.peers) != 0 {
			t.Fatal("own password failures reached the sign-in or peer table")
		}
		if w := request(t, h, "", "GET", "/admin/v1/accounts", "", browser(withCookie(other), from(0))); w.Code != 200 {
			t.Fatal("another session of the same user ended", w.Code)
		}
		for i := range 5 {
			wantCode(t, changePassword(t, h, other, wrongPassword, "new-password-2", from(i)), 401, "invalid_current_password")
		}
		third := sessionFor(t, h, fixtureUser(t, h))
		wantCode(t, changePassword(t, h, third, fixturePassword, "new-password-2", from(0)), 403, "banned")
		time.Sleep(15 * time.Minute)
		w := changePassword(t, h, third, fixturePassword, "new-password-2", from(0))
		if w.Code != 200 || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") || h.sessions.size() != 0 {
			t.Fatal(w.Code, w.Body.String())
		}
		if w := request(t, h, key, "GET", "/admin/v1/accounts", "", nil); w.Code != 200 {
			t.Fatal("a password change ended a token", w.Code)
		}
		wantCode(t, signInFrom(t, h, "192.0.2.1:1", "admin", fixturePassword), 401, "unauthorized")
		if w := signInFrom(t, h, "192.0.2.1:1", "admin", "new-password-2"); w.Code != 200 {
			t.Fatal(w.Code)
		}
		for _, private := range []string{wrongPassword, fixturePassword, "new-password-2", session, key, "$argon2id$"} {
			if strings.Contains(logs.String(), private) {
				t.Fatal("a secret reached the logs")
			}
		}
		if !strings.Contains(logs.String(), `"operation":"change_my_password","peer":"192.0.2.1:1","result":"password_changed","actor_user_id":"usr_`) {
			t.Fatal("the password change was not audited", logs.String())
		}
	})
}

func TestConcurrentOwnPasswordGuessesAreCheckedFiveTimes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		session := sessionFor(t, h, fixtureUser(t, h))
		codes := make([]string, 30)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Go(func() {
				var wire struct{ Error struct{ Code string } }
				_ = json.Unmarshal(changePassword(t, h, session, wrongPassword, "new-password-2").Body.Bytes(), &wire)
				codes[i] = wire.Error.Code
			})
		}
		wg.Wait()
		checked := 0
		for _, code := range codes {
			switch code {
			case "invalid_current_password":
				checked++
			case "unauthorized":
			default:
				t.Fatal("unexpected answer", code)
			}
		}
		if checked != 5 || events(h, "invalid_password") != 5 || h.sessions.size() != 0 {
			t.Fatal(checked, events(h, "invalid_password"))
		}
	})
}

func TestConcurrentOwnPasswordChangesSucceedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		codes := make([]int, 4)
		var wg sync.WaitGroup
		for i := range codes {
			session := sessionFor(t, h, fixtureUser(t, h))
			wg.Go(func() {
				codes[i] = changePassword(t, h, session, fixturePassword, "new-password-"+strconv.Itoa(i)).Code
			})
		}
		wg.Wait()
		slices.Sort(codes)
		if !slices.Equal(codes, []int{200, 401, 401, 401}) || h.sessions.size() != 0 {
			t.Fatal(codes, h.sessions.size())
		}
	})
}

func TestOwnTokenRoutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, key, _ := adminFixture(t, false)
		logs := captureLogs(h)
		member := addUser(t, h, "second", store.RoleMember)
		session := sessionFor(t, h, member)
		create := func(body string) *httptest.ResponseRecorder {
			return request(t, h, "", "POST", myTokensPath, body, browser(withCookie(session)))
		}
		for name, body := range map[string]string{
			"no name": `{}`, "empty name": `{"name":""}`, "null name": `{"name":null}`, "unknown": `{"name":"a","x":1}`,
			"empty permissions": `{"name":"a","permissions":[]}`, "beyond the role": `{"name":"a","permissions":["accounts.manage"]}`,
			"unknown permission": `{"name":"a","permissions":["x"]}`, "wrong permissions": `{"name":"a","permissions":"x"}`,
			"past": `{"name":"a","expires_at":"1999-01-01T00:00:00Z"}`, "offset": `{"name":"a","expires_at":"2030-01-01T00:00:00+08:00"}`,
			"not a time": `{"name":"a","expires_at":"soon"}`, "duplicate": `{"name":"a","name":"b"}`,
		} {
			if w := create(body); w.Code != 400 {
				t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
			}
		}
		if n := len(h.store.ListTokens(member.ID, h.now())); n != 0 {
			t.Fatal("a refused request created a token", n)
		}
		var made struct {
			Token string
			Item  tokenItem
		}
		w := create(`{"name":"full","permissions":null,"expires_at":"2000-01-01T01:00:00Z"}`)
		if err := json.Unmarshal(w.Body.Bytes(), &made); err != nil || w.Code != 200 || !strings.HasPrefix(made.Token, "gwa_") || made.Item.Prefix != made.Token[:12] || made.Item.Status != store.TokenActive || made.Item.ExpiresAt == nil {
			t.Fatal(w.Code, made.Item, err)
		}
		if !slices.Equal(made.Item.Permissions, store.RolePermissions(store.RoleMember)) {
			t.Fatal("omitted permissions were not fixed to the role", made.Item.Permissions)
		}
		w = request(t, h, made.Token, "GET", myTokensPath, "", nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), made.Token) || !strings.Contains(w.Body.String(), made.Item.ID) || strings.Contains(w.Body.String(), "hash") {
			t.Fatal(w.Code, w.Body.String())
		}
		revoke := func(key, id string) *httptest.ResponseRecorder {
			return request(t, h, key, "POST", myTokensPath+"/revoke", `{"id":"`+id+`"}`, nil)
		}
		wantCode(t, revoke(key, made.Item.ID), 404, "not_found")
		wantCode(t, revoke(key, "tok_missing"), 404, "not_found")
		if w := revoke(made.Token, made.Item.ID); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"id":"`+made.Item.ID+`","result":"revoked"}` {
			t.Fatal(w.Code, w.Body.String())
		}
		wantCode(t, request(t, h, made.Token, "GET", myTokensPath, "", nil), 401, "unauthorized")
		if strings.Contains(logs.String(), made.Token) || strings.Contains(logs.String(), key) {
			t.Fatal("a token reached the logs")
		}
		for _, want := range []string{
			`"operation":"create_my_token","peer":"127.0.0.1:1000","result":"token_created","target_token_id":"` + made.Item.ID + `","actor_user_id":"` + member.ID + `","auth_method":"session"}`,
			`"operation":"revoke_my_token","peer":"127.0.0.1:1000","result":"token_revoked","target_token_id":"` + made.Item.ID + `","actor_user_id":"` + member.ID + `","auth_method":"admin_token","token_id":"` + made.Item.ID + `"}`,
		} {
			if !strings.Contains(logs.String(), want) {
				t.Fatalf("missing audit line %s in %s", want, logs.String())
			}
		}
		request(t, h, key, "POST", "/admin/v1/accounts/clear-cooldown", `{"account":"a"}`, nil)
		if !strings.Contains(logs.String(), `"account":"a","peer":"127.0.0.1:1000","result":"cleared","actor_user_id":"`+fixtureUser(t, h).ID+`","auth_method":"admin_token","token_id":"tok_`) {
			t.Fatal("an existing write was not attributed", logs.String())
		}
	})
}

func TestCredentialRoutesRefuseOtherOrigins(t *testing.T) {
	h, _, _ := adminFixture(t, false)
	session := sessionFor(t, h, fixtureUser(t, h))
	empty := freshHandler(t)
	for _, evil := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		func(r *http.Request) { r.Header.Set("Origin", "null") },
	} {
		wantCode(t, request(t, empty, "", "POST", bootstrapPath, bootstrapBody(fixtureBootstrapToken, "init-password-1"), evil), 403, "cross_origin")
		for _, path := range []string{signInPath, myPasswordPath, myTokensPath, myTokensPath + "/revoke"} {
			wantCode(t, request(t, h, "", "POST", path, gateBodies[path], func(r *http.Request) {
				withCookie(session)(r)
				evil(r)
			}), 403, "cross_origin")
		}
	}
	if empty.store.Initialized() || h.sessions.size() != 1 || len(h.store.ListTokens(fixtureUser(t, h).ID, h.now())) != 1 {
		t.Fatal("a cross-origin request had an effect")
	}
}

func TestSlowBodySessionRevocationBlocksTokenCreateRevokeAndWrite(t *testing.T) {
	type slowBody struct {
		paused chan struct{}
		resume chan struct{}
	}
	newSlow := func(prefix, suffix string) (*slowBody, io.Reader) {
		sb := &slowBody{paused: make(chan struct{}), resume: make(chan struct{})}
		pr, pw := io.Pipe()
		go func() {
			_, _ = pw.Write([]byte(prefix))
			close(sb.paused)
			<-sb.resume
			_, _ = pw.Write([]byte(suffix))
			_ = pw.Close()
		}()
		return sb, pr
	}

	t.Run("create-token-after-password-change", func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		u := fixtureUser(t, h)
		sessA := sessionFor(t, h, u)
		sessB := sessionFor(t, h, u)
		sb, body := newSlow(`{"name":"stolen"`, `}`)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, myTokensPath, body)
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
		browser(withCookie(sessA))(req)
		rec := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.ServeHTTP(rec, req)
		}()

		<-sb.paused
		if w := changePassword(t, h, sessB, fixturePassword, "brand-new-pass-2"); w.Code != 200 {
			t.Fatalf("password change failed: %d %s", w.Code, w.Body.String())
		}
		close(sb.resume)
		<-done

		wantCode(t, rec, 401, "unauthorized")
		if !strings.Contains(rec.Header().Get("Set-Cookie"), "Max-Age=0") {
			t.Fatalf("expected cleared cookie, got %q", rec.Header().Values("Set-Cookie"))
		}
		if got := len(h.store.ListTokens(u.ID, h.now())); got != 1 {
			t.Fatalf("stolen token was created despite password change: count=%d", got)
		}
	})

	t.Run("create-token-after-sign-out", func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		u := fixtureUser(t, h)
		sess := sessionFor(t, h, u)
		sb, body := newSlow(`{"name":"after-signout"`, `}`)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, myTokensPath, body)
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
		browser(withCookie(sess))(req)
		rec := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.ServeHTTP(rec, req)
		}()

		<-sb.paused
		if w := request(t, h, "", http.MethodPost, signOutPath, "", browser(withCookie(sess))); w.Code != 200 {
			t.Fatalf("sign-out failed: %d", w.Code)
		}
		close(sb.resume)
		<-done

		wantCode(t, rec, 401, "unauthorized")
		if got := len(h.store.ListTokens(u.ID, h.now())); got != 1 {
			t.Fatalf("token was created after sign-out: count=%d", got)
		}
	})

	t.Run("revoke-token-after-sign-out", func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		u := fixtureUser(t, h)
		existing := h.store.ListTokens(u.ID, h.now())[0]
		sess := sessionFor(t, h, u)
		sb, body := newSlow(`{"id":"`+existing.ID, `"}`)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, myTokensPath+"/revoke", body)
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
		browser(withCookie(sess))(req)
		rec := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.ServeHTTP(rec, req)
		}()

		<-sb.paused
		if w := request(t, h, "", http.MethodPost, signOutPath, "", browser(withCookie(sess))); w.Code != 200 {
			t.Fatalf("sign-out failed: %d", w.Code)
		}
		close(sb.resume)
		<-done

		wantCode(t, rec, 401, "unauthorized")
		if got := h.store.ListTokens(u.ID, h.now())[0].Status; got != store.TokenActive {
			t.Fatalf("token was revoked after sign-out: status=%s", got)
		}
	})

	t.Run("admin-write-after-sign-out", func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		u := fixtureUser(t, h)
		sess := sessionFor(t, h, u)
		sb, body := newSlow(`{"account":"a"`, `}`)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/admin/v1/accounts/clear-cooldown", body)
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
		browser(withCookie(sess))(req)
		rec := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.ServeHTTP(rec, req)
		}()

		<-sb.paused
		if w := request(t, h, "", http.MethodPost, signOutPath, "", browser(withCookie(sess))); w.Code != 200 {
			t.Fatalf("sign-out failed: %d", w.Code)
		}
		close(sb.resume)
		<-done

		wantCode(t, rec, 401, "unauthorized")
	})
}

func TestBodyReadTimeoutClosesSlowConnectionAndUnblocksShutdown(t *testing.T) {
	h, _, _ := adminFixture(t, false)
	h.bodyReadTimeout = 150 * time.Millisecond
	u := fixtureUser(t, h)
	sess := sessionFor(t, h, u)

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		if err := <-served; err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve: %v", err)
		}
	}()

	dial := func() net.Conn {
		t.Helper()
		c, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(t.Context(), "tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	for _, tc := range []struct {
		name    string
		path    string
		headers string
		partial string
		length  int
	}{
		{
			name:    "unauthenticated-sign-in",
			path:    signInPath,
			headers: "Host: localhost\r\nOrigin: http://localhost\r\nContent-Type: application/json\r\n",
			partial: `{"username":"admin","password":"` + fixturePassword + `"`,
			length:  len(`{"username":"admin","password":"` + fixturePassword + `"}`),
		},
		{
			name:    "authenticated-my-tokens",
			path:    myTokensPath,
			headers: "Host: localhost\r\nOrigin: http://localhost\r\nCookie: " + sessionCookie + "=" + sess + "\r\nContent-Type: application/json\r\n",
			partial: `{"name":"slow-timeout"`,
			length:  len(`{"name":"slow-timeout"}`),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := dial()
			defer func() { _ = c.Close() }()
			rawReq := "POST " + tc.path + " HTTP/1.1\r\n" + tc.headers + "Content-Length: " + strconv.Itoa(tc.length) + "\r\n\r\n" + tc.partial
			if _, err := io.WriteString(c, rawReq); err != nil {
				t.Fatal(err)
			}
			if err := c.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			br := bufio.NewReader(c)
			resp, err := http.ReadResponse(br, nil)
			if err != nil {
				t.Fatalf("did not receive timeout response: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != 400 || !strings.Contains(string(body), `"bad_request"`) {
				t.Fatalf("got %d %s, want 400 bad_request", resp.StatusCode, body)
			}
			var tail [1]byte
			if _, err := br.Read(tail[:]); !errors.Is(err, io.EOF) {
				t.Fatalf("expected server to close timed-out connection, got err=%v", err)
			}
		})
	}

	if got := len(h.store.ListTokens(u.ID, h.now())); got != 1 {
		t.Fatalf("timed-out request created a token: count=%d", got)
	}

	t.Run("keep-alive-preserved-after-successful-read", func(t *testing.T) {
		c := dial()
		defer func() { _ = c.Close() }()
		body1 := `{"name":"ok-ka"}`
		req1 := "POST " + myTokensPath + " HTTP/1.1\r\nHost: localhost\r\nOrigin: http://localhost\r\nCookie: " + sessionCookie + "=" + sess + "\r\nContent-Type: application/json\r\nContent-Length: " + strconv.Itoa(len(body1)) + "\r\n\r\n" + body1
		if _, err := io.WriteString(c, req1); err != nil {
			t.Fatal(err)
		}
		if err := c.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		br := bufio.NewReader(c)
		resp1, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.ReadAll(resp1.Body)
		_ = resp1.Body.Close()
		if resp1.StatusCode != 200 {
			t.Fatalf("first keep-alive request got %d", resp1.StatusCode)
		}
		time.Sleep(2 * h.bodyReadTimeout)
		req2 := "GET " + myTokensPath + " HTTP/1.1\r\nHost: localhost\r\nOrigin: http://localhost\r\nCookie: " + sessionCookie + "=" + sess + "\r\n\r\n"
		if _, err := io.WriteString(c, req2); err != nil {
			t.Fatal(err)
		}
		resp2, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatalf("second keep-alive request failed: %v", err)
		}
		_, _ = io.ReadAll(resp2.Body)
		_ = resp2.Body.Close()
		if resp2.StatusCode != 200 {
			t.Fatalf("second keep-alive request got %d", resp2.StatusCode)
		}
	})

	shutCtx, cancel := context.WithTimeout(t.Context(), 1*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		t.Fatalf("shutdown blocked after slow-body timeout: %v", err)
	}
}
