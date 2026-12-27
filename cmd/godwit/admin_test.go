package main

import (
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHostManagementPrefixAndDisabledPaths(t *testing.T) {
	model := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	management := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(202) })
	models := stubModelLister{code: 203}
	for _, path := range []string{"/admin", "/admin/", "/admin/v1/accounts", "/adminish", "/v1/chat/completions", "/v1/models", "/v1/models/", "/v1/models/gpt-4", "/v1/modelsx"} {
		for _, enabled := range []bool{false, true} {
			var admin http.Handler
			if enabled {
				admin = management
			}
			rw := httptest.NewRecorder()
			hostHandler(model, admin, models).ServeHTTP(rw, httptest.NewRequestWithContext(t.Context(), "GET", path, nil))
			want := 204
			switch {
			case path == "/admin" || strings.HasPrefix(path, "/admin/"):
				want = 404
				if enabled {
					want = 202
				}
			case path == "/v1/models" || strings.HasPrefix(path, "/v1/models/"):
				want = 203
			}
			if rw.Code != want {
				t.Fatalf("%s enabled=%t got %d, want %d", path, enabled, rw.Code, want)
			}
		}
	}
}

type stubModelLister struct{ code int }

func (s stubModelLister) ServeModelList(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(s.code)
}

func TestRunAdminKeyValidationBeforeListening(t *testing.T) {
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile("http://127.0.0.1:1")})
	write(t, d.config, readFile(t, d.config)+"admin:\n  secret_env: GODWIT_TEST_START_ADMIN\n")
	key := rand.Text() + rand.Text()
	for _, tc := range []struct{ name, value string }{{"empty", ""}, {"short", key[:31]}, {"trailing space", key + " "}, {"leading newline", "\n" + key}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GODWIT_TEST_START_ADMIN", tc.value)
			err := run(context.Background(), d.config, slog.New(slog.DiscardHandler))
			if err == nil || err.Error() != secretEnvWant || strings.Contains(err.Error(), "GODWIT_TEST_START_ADMIN") || tc.value != "" && strings.Contains(err.Error(), tc.value) {
				t.Fatal("key startup validation or output boundary failed")
			}
		})
	}
}

func TestRunServesManagementOnSameListener(t *testing.T) {
	up, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile(up.URL)})
	key := rand.Text() + rand.Text()
	t.Setenv("GODWIT_TEST_START_ADMIN", key)
	write(t, d.config, readFile(t, d.config)+"admin:\n  secret_env: GODWIT_TEST_START_ADMIN\n")
	running := start(t, d.config)
	addr := running.started(t)
	req, err := http.NewRequestWithContext(t.Context(), "GET", "http://"+addr+"/admin/v1/accounts", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || !strings.Contains(string(b), `"id":"a"`) {
		t.Fatal(res.StatusCode, string(b))
	}
	if status, _, err := postChat(addr); err != nil || status != 200 {
		t.Fatal("model routing changed", status, err)
	}
	if err := running.stop(t, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(running.logs.String(), key) || strings.Contains(string(b), key) {
		t.Fatal("management key escaped")
	}
}

type adminServer struct {
	addr, key string
	run       *running
}

func serveAdmin(t *testing.T, adminYAML string) adminServer {
	t.Helper()
	up, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile(up.URL)})
	key := rand.Text() + rand.Text()
	t.Setenv("GODWIT_TEST_START_ADMIN", key)
	write(t, d.config, readFile(t, d.config)+"admin:\n  secret_env: GODWIT_TEST_START_ADMIN\n"+adminYAML)
	r := start(t, d.config)
	return adminServer{addr: r.started(t), key: key, run: r}
}

type adminAnswer struct {
	status int
	header http.Header
	body   string
}

func (s adminServer) fetch(t *testing.T, method, path string, modify func(*http.Request)) adminAnswer {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, "http://"+s.addr+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if modify != nil {
		modify(req)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	return adminAnswer{res.StatusCode, res.Header, string(b)}
}

func (s adminServer) bearer(r *http.Request) { r.Header.Set("Authorization", "Bearer "+s.key) }

func checkConsoleWiring(t *testing.T, index string) {
	t.Helper()
	s := serveAdmin(t, "")
	const html = "text/html; charset=utf-8"
	if a := s.fetch(t, "GET", "/admin/", nil); a.status != 200 || a.body != index || a.header.Get("Content-Type") != html || a.header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("/admin/: %d %q %v", a.status, a.header, len(a.body))
	}
	if a := s.fetch(t, "HEAD", "/admin/", nil); a.status != 200 || a.body != "" || a.header.Get("Content-Type") != html || a.header.Get("Content-Length") == "" {
		t.Fatalf("HEAD /admin/: %d %q", a.status, a.body)
	}
	for _, path := range []string{"/admin/calls", "/admin/accounts/codex-lab-2/", "/admin/index.html", "/admin/anything?next=%2Fcalls"} {
		if a := s.fetch(t, "GET", path, nil); a.status != 200 || a.body != index {
			t.Fatalf("%s: %d", path, a.status)
		}
	}
	if a := s.fetch(t, "GET", "/admin", nil); a.status != 302 || a.header.Get("Location") != "/admin/" {
		t.Fatalf("/admin: %d %v", a.status, a.header)
	}
	if a := s.fetch(t, "POST", "/admin", nil); a.status != 405 || strings.Contains(a.header.Get("Content-Type"), "json") {
		t.Fatalf("POST /admin: %d", a.status)
	}
	for _, path := range []string{"/admin/assets/definitely-missing.js", "/admin/package.json", "/admin/.env", "/admin/x.map", "/admin/a%2fb", "/admin/a%5cb", "/admin/%2e%2e/x"} {
		if a := s.fetch(t, "GET", path, nil); a.status != 404 || a.body != "404 page not found\n" {
			t.Fatalf("%s: %d %q", path, a.status, a.body)
		}
	}
	if a := s.fetch(t, "GET", "/admin/", func(r *http.Request) { r.Host = "evil.test" }); a.status != 403 || !strings.Contains(a.body, `"cross_origin"`) {
		t.Fatalf("page Host guard: %d %s", a.status, a.body)
	}
	if a := s.fetch(t, "GET", "/admin/v1/counters", s.bearer); a.status != 200 || !strings.HasPrefix(a.header.Get("Content-Type"), "application/json") || a.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("API: %d %v", a.status, a.header)
	}
	if a := s.fetch(t, "GET", "/admin/v1/unknown", s.bearer); a.status != 404 || !strings.Contains(a.body, `"not_found"`) {
		t.Fatalf("unknown API path: %d %s", a.status, a.body)
	}
	if a := s.fetch(t, "GET", "/admin/v1/counters", nil); a.status != 401 || strings.Contains(a.body, "<") {
		t.Fatalf("API without a key: %d", a.status)
	}
	for _, path := range []string{"/admin/", "/admin/v1/counters", "/admin/missing.js"} {
		a := s.fetch(t, "GET", path, s.bearer)
		if a.header.Get("X-Frame-Options") != "DENY" || a.header.Get("Content-Security-Policy") != "frame-ancestors 'none'" || a.header.Get("X-Content-Type-Options") != "nosniff" || a.header.Get("Referrer-Policy") != "no-referrer" || a.header.Get("Permissions-Policy") != "camera=(), microphone=(), geolocation=()" || a.header.Get("Strict-Transport-Security") != "" {
			t.Fatalf("%s: security headers %v", path, a.header)
		}
	}
	origin := func(r *http.Request) {
		r.Header.Set("Origin", "http://"+s.addr)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	signed := func(r *http.Request) {
		origin(r)
		r.Body = io.NopCloser(strings.NewReader(`{"secret":"` + s.key + `"}`))
	}
	in := s.fetch(t, "POST", "/admin/v1/sign-in", signed)
	cookie := in.header.Get("Set-Cookie")
	token, _, _ := strings.Cut(strings.TrimPrefix(cookie, "godwit_admin_session="), ";")
	if in.status != 200 || len(token) != 64 || !strings.Contains(cookie, "HttpOnly") || !strings.Contains(cookie, "Path=/admin") {
		t.Fatalf("sign-in: %d %q", in.status, cookie)
	}
	withCookie := func(r *http.Request) {
		origin(r)
		r.AddCookie(&http.Cookie{Name: "godwit_admin_session", Value: token}) //nolint:gosec
	}
	if a := s.fetch(t, "GET", "/admin/v1/counters", withCookie); a.status != 200 || a.header.Get("Set-Cookie") == "" {
		t.Fatalf("cookie request: %d", a.status)
	}
	if a := s.fetch(t, "POST", "/admin/v1/sign-out", withCookie); a.status != 200 || !strings.Contains(a.header.Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("sign-out: %d", a.status)
	}
	if a := s.fetch(t, "GET", "/admin/v1/counters", withCookie); a.status != 401 {
		t.Fatalf("signed-out cookie: %d", a.status)
	}
	if strings.Contains(s.run.logs.String(), s.key) || strings.Contains(s.run.logs.String(), token) {
		t.Fatal("secret or session token in the log")
	}
}

func checkAdminDisabled(t *testing.T) {
	t.Helper()
	up, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile(up.URL)})
	r := start(t, d.config)
	off := adminServer{addr: r.started(t), run: r}
	for _, path := range []string{"/admin", "/admin/", "/admin/v1/counters", "/admin/calls"} {
		if a := off.fetch(t, "GET", path, nil); a.status != 404 || a.body != "404 page not found\n" {
			t.Fatalf("%s with admin off: %d %q", path, a.status, a.body)
		}
	}
	if status, _, err := postChat(off.addr); err != nil || status != 200 {
		t.Fatal("model routing changed", status, err)
	}
}

func checkRemoteTransportAndProxyLog(t *testing.T) {
	t.Helper()
	logLine := "management trusts loopback and private-network proxies"
	for name, tc := range map[string]struct {
		yaml    string
		logged  bool
		proxied int
	}{
		"remote with the default list": {"  allow_remote: true\n", true, 200},
		"remote with an empty list":    {"  allow_remote: true\n  trusted_proxies: []\n", false, 403},
		"remote with a list":           {"  allow_remote: true\n  trusted_proxies: [\"127.0.0.0/8\"]\n", false, 200},
		"local default":                {"", false, 403},
		"local with a list":            {"  trusted_proxies: [\"10.0.0.0/8\"]\n", false, 403},
	} {
		t.Run(name, func(t *testing.T) {
			s := serveAdmin(t, tc.yaml)
			if got := strings.Count(s.run.logs.String(), logLine); (got == 1) != tc.logged || got > 1 {
				t.Fatalf("default-list notice logged %d times", got)
			}
			remote := strings.Contains(tc.yaml, "allow_remote: true")
			plain := s.fetch(t, "GET", "/admin/", nil)
			if remote && (plain.status != 403 || !strings.Contains(plain.body, `"insecure_transport"`)) || !remote && plain.status != 200 {
				t.Fatalf("plain page request: %d %s", plain.status, plain.body)
			}
			proxied := s.fetch(t, "GET", "/admin/", func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") })
			if remote && proxied.status != tc.proxied || !remote && proxied.status != 200 {
				t.Fatalf("proxied page request: %d", proxied.status)
			}
		})
	}
}
