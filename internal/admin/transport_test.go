package admin

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/config"
)

func prefixesOf(t *testing.T, list *[]string) []netip.Prefix {
	t.Helper()
	prefixes, err := (config.Admin{TrustedProxies: list}).TrustedPrefixes()
	if err != nil {
		t.Fatal(err)
	}
	return prefixes
}

func remoteFixture(t *testing.T, list *[]string) (*Handler, string) {
	t.Helper()
	h, key, _ := adminFixture(t, true)
	h.ConfigureBrowser(BrowserConfig{Page: NewConsole(testAssets(), []byte(indexHTML), false), TrustedProxies: prefixesOf(t, list)})
	return h, key
}

func listOf(entries ...string) *[]string { return &entries }

func viaProxy(host string) func(*http.Request) {
	return func(r *http.Request) {
		r.Host = host
		r.Header.Set("X-Forwarded-Proto", "https")
	}
}

func TestExternalHTTPSDecision(t *testing.T) {
	for _, tc := range []struct {
		name    string
		remote  bool
		peer    string
		proxies *[]string
		header  http.Header
		tls     bool
		want    bool
	}{
		{"default loopback", true, "127.0.0.1:9", nil, http.Header{"X-Forwarded-Proto": {"https"}}, false, true},
		{"default ipv6 loopback", true, "[::1]:9", nil, http.Header{"X-Forwarded-Proto": {"https"}}, false, true},
		{"default private 10", true, "10.1.2.3:9", nil, http.Header{"X-Forwarded-Proto": {"HTTPS"}}, false, true},
		{"default private 172", true, "172.31.0.9:9", nil, http.Header{"X-Forwarded-Proto": {"https"}}, false, true},
		{"default private 192", true, "192.168.1.1:9", nil, http.Header{"X-Forwarded-Proto": {"https"}}, false, true},
		{"default unique local", true, "[fc00::1]:9", nil, http.Header{"X-Forwarded-Proto": {"https"}}, false, true},
		{"default mapped private", true, "[::ffff:10.0.0.1]:9", nil, http.Header{"X-Forwarded-Proto": {"https"}}, false, true},
		{"public peer", true, "192.0.2.1:9", nil, http.Header{"X-Forwarded-Proto": {"https"}}, false, false},
		{"link local peer", true, "169.254.1.1:9", nil, http.Header{"X-Forwarded-Proto": {"https"}}, false, false},
		{"link local v6 peer", true, "[fe80::1]:9", nil, http.Header{"X-Forwarded-Proto": {"https"}}, false, false},
		{"cgnat peer", true, "100.64.0.1:9", nil, http.Header{"X-Forwarded-Proto": {"https"}}, false, false},
		{"explicit empty list", true, "127.0.0.1:9", listOf(), http.Header{"X-Forwarded-Proto": {"https"}}, false, false},
		{"explicit list trusts its member", true, "192.0.2.5:9", listOf("192.0.2.0/24"), http.Header{"X-Forwarded-Proto": {"https"}}, false, true},
		{"explicit list drops defaults", true, "10.0.0.1:9", listOf("192.0.2.0/24"), http.Header{"X-Forwarded-Proto": {"https"}}, false, false},
		{"bare address entry", true, "192.0.2.7:9", listOf("192.0.2.7"), http.Header{"X-Forwarded-Proto": {"https"}}, false, true},
		{"mapped bare entry", true, "192.0.2.7:9", listOf("::ffff:192.0.2.7"), http.Header{"X-Forwarded-Proto": {"https"}}, false, true},
		{"mapped cidr entry", true, "192.0.2.7:9", listOf("::ffff:192.0.2.0/120"), http.Header{"X-Forwarded-Proto": {"https"}}, false, true},
		{"http value", true, "127.0.0.1:9", nil, http.Header{"X-Forwarded-Proto": {"http"}}, false, false},
		{"no header", true, "127.0.0.1:9", nil, http.Header{}, false, false},
		{"empty value", true, "127.0.0.1:9", nil, http.Header{"X-Forwarded-Proto": {""}}, false, false},
		{"padded value", true, "127.0.0.1:9", nil, http.Header{"X-Forwarded-Proto": {" https"}}, false, false},
		{"comma value", true, "127.0.0.1:9", nil, http.Header{"X-Forwarded-Proto": {"https,http"}}, false, false},
		{"appended value", true, "127.0.0.1:9", nil, http.Header{"X-Forwarded-Proto": {"https, https"}}, false, false},
		{"repeated header", true, "127.0.0.1:9", nil, http.Header{"X-Forwarded-Proto": {"https", "https"}}, false, false},
		{"same name other case", true, "127.0.0.1:9", nil, http.Header{"X-Forwarded-Proto": {"https"}, "x-forwarded-proto": {"https"}}, false, false},
		{"odd case single header", true, "127.0.0.1:9", nil, http.Header{"x-forwarded-proto": {"https"}}, false, true},
		{"remote disabled ignores the header", false, "127.0.0.1:9", nil, http.Header{"X-Forwarded-Proto": {"https"}}, false, false},
		{"forwarded headers are not evidence", true, "192.0.2.1:9", nil, http.Header{"Forwarded": {"proto=https"}, "X-Forwarded-For": {"127.0.0.1"}, "X-Real-IP": {"127.0.0.1"}}, false, false},
		{"tls wins over a bad header", true, "192.0.2.1:9", nil, http.Header{"X-Forwarded-Proto": {"http"}}, true, true},
		{"tls with remote disabled", false, "127.0.0.1:9", nil, http.Header{}, true, true},
		{"invalid peer", true, "bogus", nil, http.Header{"X-Forwarded-Proto": {"https"}}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, _ := adminFixture(t, tc.remote)
			h.ConfigureBrowser(BrowserConfig{TrustedProxies: prefixesOf(t, tc.proxies)})
			r := httptest.NewRequestWithContext(t.Context(), "GET", "/admin/", nil)
			r.RemoteAddr, r.Header = tc.peer, tc.header
			if tc.tls {
				r.TLS = &tls.ConnectionState{}
			}
			ip, _ := peer(r.RemoteAddr)
			if got := h.secure(r, ip); got != tc.want {
				t.Fatalf("secure = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestRemoteTransportIsRequiredBeforeAnythingElse(t *testing.T) {
	h, key := remoteFixture(t, nil)
	pages := []struct{ method, path string }{
		{"GET", "/admin"},
		{"GET", "/admin/"},
		{"HEAD", "/admin/"},
		{"POST", "/admin"},
		{"GET", "/admin/calls"},
		{"GET", "/admin/assets/app-abc123.js"},
		{"GET", "/admin/missing.js"},
		{"GET", "/admin/%2e%2e/x"},
		{"DELETE", "/admin/"},
		{"GET", "/missing"},
	}
	for _, p := range pages {
		w := request(t, h, "", p.method, p.path, "", nil)
		wantCode(t, w, 403, "insecure_transport")
		if strings.Contains(w.Body.String(), "console") || w.Header().Get("Location") != "" {
			t.Fatal("page bytes or redirect sent over plain HTTP", p)
		}
	}
	for _, path := range []string{"/admin/v1/sign-in", "/admin/v1/sign-out", "/admin/v1/sign-in?x=1", "/admin/v1/bootstrap", "/admin/v1/my/password", "/admin/v1/my/tokens", "/admin/v1/my/tokens?x=1", "/admin/v1/users", "/admin/v1/users?x=1", "/admin/v1/users/reset-password", "/admin/v1/users/enable"} {
		for _, method := range []string{"GET", "HEAD", "OPTIONS", "POST", "PUT", "DELETE"} {
			wantCode(t, request(t, h, key, method, path, signInBody(fixturePassword), nil), 403, "insecure_transport")
		}
	}
	for name, modify := range map[string]func(*http.Request){
		"origin":         func(r *http.Request) { r.Header.Set("Origin", "http://localhost") },
		"empty origin":   func(r *http.Request) { r.Header.Set("Origin", "") },
		"fetch site":     func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-origin") },
		"cross site":     func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"cookie":         withCookie("abc"),
		"empty cookie":   withCookie(""),
		"two cookies":    func(r *http.Request) { withCookie("a")(r); withCookie("b")(r) },
		"odd header key": func(r *http.Request) { r.Header["cookie"] = []string{sessionCookie + "=x"} },
		"cookie in list": func(r *http.Request) { r.Header.Set("Cookie", "theme=dark; "+sessionCookie+"=x") },
	} {
		t.Run(name, func(t *testing.T) {
			wantCode(t, request(t, h, key, "GET", "/admin/v1/counters", "", modify), 403, "insecure_transport")
		})
	}
	if h.loopback.failures != 0 || len(h.peers) != 0 || h.sessions.size() != 0 {
		t.Fatal("transport rejections left state behind")
	}
	for name, modify := range map[string]func(*http.Request){
		"plain key request":   nil,
		"unrelated cookie":    func(r *http.Request) { r.Header.Set("Cookie", "theme=dark; "+sessionCookie+"2=x") },
		"fetch mode only":     func(r *http.Request) { r.Header.Set("Sec-Fetch-Mode", "cors") },
		"referer only":        func(r *http.Request) { r.Header.Set("Referer", "http://localhost/") },
		"forged forwarded":    func(r *http.Request) { r.Header.Set("Forwarded", "proto=https") },
		"untrusted proxy hdr": func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "http") },
	} {
		t.Run(name, func(t *testing.T) {
			if w := request(t, h, key, "GET", "/admin/v1/counters", "", modify); w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
	wantCode(t, request(t, h, key, "GET", "/admin/v1/missing", "", nil), 404, "not_found")
}

func TestRemoteOrderBansThenTransportThenOriginThenMethod(t *testing.T) {
	h, key := remoteFixture(t, nil)
	h.loopback.bannedUntil = h.now().Add(3600e9)
	wantCode(t, request(t, h, key, "GET", "/admin/", "", nil), 403, "banned")
	wantCode(t, request(t, h, key, "GET", "/admin/v1/sign-in", "", func(r *http.Request) { r.Header.Set("Origin", "http://evil.test") }), 403, "banned")
	h.loopback.bannedUntil = h.now().Add(-1)
	cross := func(r *http.Request) { r.Header.Set("Origin", "https://evil.test"); viaProxy("admin.example")(r) }
	wantCode(t, request(t, h, key, "GET", "/admin/v1/sign-out", "", func(r *http.Request) { r.Header.Set("Origin", "https://evil.test"); r.Host = "admin.example" }), 403, "insecure_transport")
	wantCode(t, request(t, h, key, "GET", "/admin/v1/sign-out", "", cross), 403, "cross_origin")
	wantCode(t, request(t, h, key, "GET", "/admin/v1/sign-out", "", func(r *http.Request) {
		viaProxy("admin.example")(r)
		r.Header.Set("Origin", "https://admin.example")
	}), 405, "method_not_allowed")
	if w := request(t, h, key, "GET", "/admin/", "", viaProxy("admin.example")); w.Code != 200 || w.Body.String() != indexHTML {
		t.Fatal(w.Code)
	}
	if w := request(t, h, key, "GET", "/admin", "", viaProxy("admin.example")); w.Code != 302 {
		t.Fatal(w.Code)
	}
	spoof := func(r *http.Request) {
		viaProxy("admin.example")(r)
		r.RemoteAddr = "192.0.2.1:9"
	}
	wantCode(t, request(t, h, key, "GET", "/admin/", "", spoof), 403, "insecure_transport")
	if h.loopback.failures != 0 || len(h.peers) != 0 {
		t.Fatal("rejections created failure state")
	}
}

func TestSecureAttributeFollowsTheSameDecision(t *testing.T) {
	h, key := remoteFixture(t, nil)
	secure := func(r *http.Request) {
		viaProxy("admin.example")(r)
		r.Header.Set("Origin", "https://admin.example")
	}
	w := signIn(t, h, fixturePassword, secure)
	if w.Code != 200 || !strings.Contains(w.Header().Get("Set-Cookie"), "; Secure") {
		t.Fatal(w.Code, w.Header().Get("Set-Cookie"))
	}
	token := tokenOf(t, w)
	counters := request(t, h, "", "GET", "/admin/v1/counters", "", func(r *http.Request) { secure(r); withCookie(token)(r); r.Header.Set("X-Forwarded-Proto", "https") })
	if counters.Code != 200 || !strings.Contains(counters.Header().Get("Set-Cookie"), "; Secure") {
		t.Fatal(counters.Code, counters.Header().Get("Set-Cookie"))
	}
	out := request(t, h, "", "POST", "/admin/v1/sign-out", "", func(r *http.Request) { secure(r); withCookie(token)(r) })
	if line := out.Header().Get("Set-Cookie"); out.Code != 200 || !strings.Contains(line, "; Secure") || !strings.Contains(line, "Max-Age=0") {
		t.Fatal(out.Code, line)
	}
	tlsDirect := request(t, h, key, "POST", "/admin/v1/sign-in", signInBody(fixturePassword), func(r *http.Request) {
		r.Host, r.TLS, r.RemoteAddr = "admin.example", &tls.ConnectionState{}, "192.0.2.1:9"
		r.Header.Set("Origin", "https://admin.example")
		r.Header.Set("X-Forwarded-Proto", "http")
	})
	if tlsDirect.Code != 200 || !strings.Contains(tlsDirect.Header().Get("Set-Cookie"), "; Secure") {
		t.Fatal(tlsDirect.Code, tlsDirect.Body.String())
	}
	local, _, _ := adminFixture(t, false)
	w = signIn(t, local, fixturePassword, func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") })
	if w.Code != 200 || strings.Contains(w.Header().Get("Set-Cookie"), "Secure") {
		t.Fatal("remote disabled trusted a forwarded protocol", w.Header().Get("Set-Cookie"))
	}
}

func TestEmptyTrustListTrustsNoProxy(t *testing.T) {
	h, key := remoteFixture(t, listOf())
	wantCode(t, request(t, h, key, "GET", "/admin/", "", viaProxy("admin.example")), 403, "insecure_transport")
	if w := request(t, h, key, "GET", "/admin/", "", func(r *http.Request) { r.TLS = &tls.ConnectionState{} }); w.Code != 200 {
		t.Fatal("a direct TLS connection must still count", w.Code)
	}
}
