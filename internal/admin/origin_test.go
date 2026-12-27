package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func originRequest(t *testing.T, host string, header http.Header) *http.Request {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/admin/v1/counters", nil)
	r.Host = host
	r.Header = header
	return r
}

func TestSameOriginMatrix(t *testing.T) {
	for _, tc := range []struct {
		name   string
		host   string
		secure bool
		header http.Header
		want   bool
	}{
		{"plain match", "localhost", false, http.Header{"Origin": {"http://localhost"}}, true},
		{"host port 80", "localhost:80", false, http.Header{"Origin": {"http://localhost"}}, true},
		{"origin port 80", "localhost", false, http.Header{"Origin": {"http://localhost:80"}}, true},
		{"non-default port", "localhost:8317", false, http.Header{"Origin": {"http://localhost:8317"}}, true},
		{"mixed case host", "LocalHost:8317", false, http.Header{"Origin": {"http://localhost:8317"}}, true},
		{"mixed case origin", "localhost", false, http.Header{"Origin": {"http://LocalHost"}}, true},
		{"padded origin", "localhost", false, http.Header{"Origin": {"  http://localhost\t"}}, true},
		{"trailing crlf", "localhost", false, http.Header{"Origin": {"http://localhost\r\n"}}, false},
		{"leading lf", "localhost", false, http.Header{"Origin": {"\nhttp://localhost"}}, false},
		{"empty fragment", "localhost", false, http.Header{"Origin": {"http://localhost#"}}, false},
		{"trailing slash", "localhost", false, http.Header{"Origin": {"http://localhost/"}}, true},
		{"ipv6", "[::1]:8317", false, http.Header{"Origin": {"http://[::1]:8317"}}, true},
		{"ipv6 default port", "[::1]", false, http.Header{"Origin": {"http://[::1]:80"}}, true},
		{"https match", "admin.example", true, http.Header{"Origin": {"https://admin.example"}}, true},
		{"https default port", "admin.example:443", true, http.Header{"Origin": {"https://admin.example"}}, true},
		{"https port", "admin.example:8443", true, http.Header{"Origin": {"https://admin.example:8443"}}, true},
		{"fetch same-origin", "localhost", false, http.Header{"Sec-Fetch-Site": {"same-origin"}}, true},
		{"fetch none", "localhost", false, http.Header{"Sec-Fetch-Site": {"none"}}, true},
		{"fetch odd key case", "localhost", false, http.Header{"sec-fetch-site": {"same-origin"}}, true},
		{"origin odd key case", "localhost", false, http.Header{"origin": {"http://localhost"}}, true},
		{"both", "localhost", false, http.Header{"Origin": {"http://localhost"}, "Sec-Fetch-Site": {"same-origin"}}, true},
		{"scheme differs", "admin.example", true, http.Header{"Origin": {"http://admin.example"}}, false},
		{"https origin on http", "admin.example", false, http.Header{"Origin": {"https://admin.example"}}, false},
		{"host differs", "localhost", false, http.Header{"Origin": {"http://127.0.0.1"}}, false},
		{"port differs", "localhost:8317", false, http.Header{"Origin": {"http://localhost:8318"}}, false},
		{"default port against other", "localhost:8080", false, http.Header{"Origin": {"http://localhost"}}, false},
		{"https on port 80", "admin.example:80", true, http.Header{"Origin": {"https://admin.example"}}, false},
		{"same-site", "localhost", false, http.Header{"Sec-Fetch-Site": {"same-site"}}, false},
		{"cross-site", "localhost", false, http.Header{"Sec-Fetch-Site": {"cross-site"}}, false},
		{"unknown fetch value", "localhost", false, http.Header{"Sec-Fetch-Site": {"Same-Origin"}}, false},
		{"empty fetch value", "localhost", false, http.Header{"Sec-Fetch-Site": {""}}, false},
		{"fetch comma", "localhost", false, http.Header{"Sec-Fetch-Site": {"same-origin,none"}}, false},
		{"fetch twice", "localhost", false, http.Header{"Sec-Fetch-Site": {"none", "none"}}, false},
		{"fetch twice by case", "localhost", false, http.Header{"Sec-Fetch-Site": {"none"}, "sec-fetch-site": {"none"}}, false},
		{"fetch empty list", "localhost", false, http.Header{"Sec-Fetch-Site": {}}, false},
		{"origin twice", "localhost", false, http.Header{"Origin": {"http://localhost", "http://localhost"}}, false},
		{"origin twice by case", "localhost", false, http.Header{"Origin": {"http://localhost"}, "origin": {"http://localhost"}}, false},
		{"origin comma", "localhost", false, http.Header{"Origin": {"http://localhost,http://localhost"}}, false},
		{"origin empty", "localhost", false, http.Header{"Origin": {""}}, false},
		{"origin blank", "localhost", false, http.Header{"Origin": {"  "}}, false},
		{"origin null", "localhost", false, http.Header{"Origin": {"null"}}, false},
		{"origin file", "localhost", false, http.Header{"Origin": {"file://"}}, false},
		{"origin ftp", "localhost", false, http.Header{"Origin": {"ftp://localhost"}}, false},
		{"origin CRLF", "localhost", false, http.Header{"Origin": {"http://localhost\r\nX: 1"}}, false},
		{"origin user info", "localhost", false, http.Header{"Origin": {"http://user@localhost"}}, false},
		{"origin path", "localhost", false, http.Header{"Origin": {"http://localhost/admin"}}, false},
		{"origin query", "localhost", false, http.Header{"Origin": {"http://localhost?x=1"}}, false},
		{"origin fragment", "localhost", false, http.Header{"Origin": {"http://localhost#x"}}, false},
		{"origin wildcard", "localhost", false, http.Header{"Origin": {"http://*.localhost"}}, false},
		{"origin empty host", "localhost", false, http.Header{"Origin": {"http://"}}, false},
		{"origin percent host", "localhost", false, http.Header{"Origin": {"http://local%68ost"}}, false},
		{"origin trailing colon", "localhost", false, http.Header{"Origin": {"http://localhost:"}}, false},
		{"trailing dot", "localhost", false, http.Header{"Origin": {"http://localhost."}}, false},
		{"trailing dot host", "localhost.", false, http.Header{"Origin": {"http://localhost"}}, false},
		{"punycode against unicode", "xn--bcher-kva.example", false, http.Header{"Origin": {"http://bücher.example"}}, false},
		{"unicode against punycode", "bücher.example", false, http.Header{"Origin": {"http://xn--bcher-kva.example"}}, false},
		{"unicode both", "bücher.example", false, http.Header{"Origin": {"http://bücher.example"}}, true},
		{"port zero", "localhost:0", false, http.Header{"Origin": {"http://localhost:0"}}, false},
		{"port too large", "localhost:70000", false, http.Header{"Origin": {"http://localhost:70000"}}, false},
		{"port leading zero", "localhost:0443", false, http.Header{"Origin": {"http://localhost:0443"}}, false},
		{"port letters", "localhost:ab", false, http.Header{"Origin": {"http://localhost:ab"}}, false},
		{"port 65535", "localhost:65535", false, http.Header{"Origin": {"http://localhost:65535"}}, true},
		{"port 65536", "localhost:65536", false, http.Header{"Origin": {"http://localhost:65536"}}, false},
		{"missing host", "", false, http.Header{"Origin": {"http://localhost"}}, false},
		{"host user info", "user@localhost", false, http.Header{"Origin": {"http://localhost"}}, false},
		{"host path", "localhost/x", false, http.Header{"Origin": {"http://localhost"}}, false},
		{"host query", "localhost?x=1", false, http.Header{"Origin": {"http://localhost"}}, false},
		{"host fragment", "localhost#x", false, http.Header{"Origin": {"http://localhost"}}, false},
		{"host wildcard", "*.localhost", false, http.Header{"Origin": {"http://*.localhost"}}, false},
		{"host space", "local host", false, http.Header{"Origin": {"http://localhost"}}, false},
		{"host header twice", "localhost", false, http.Header{"Origin": {"http://localhost"}, "Host": {"localhost", "evil.test"}}, false},
		{"fetch ok but origin wrong", "localhost", false, http.Header{"Sec-Fetch-Site": {"same-origin"}, "Origin": {"http://evil.test"}}, false},
		{"origin ok but fetch wrong", "localhost", false, http.Header{"Sec-Fetch-Site": {"cross-site"}, "Origin": {"http://localhost"}}, false},
		{"referer is not a fallback", "localhost", false, http.Header{"Referer": {"http://localhost/admin/"}, "Sec-Fetch-Site": {"cross-site"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sameOrigin(originRequest(t, tc.host, tc.header), tc.secure); got != tc.want {
				t.Fatalf("sameOrigin = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestOriginHeaderCollectionAndNonBrowserShape(t *testing.T) {
	if values, present := headerValues(http.Header{"origin": {"a"}, "ORIGIN": {"b", "c"}, "Other": {"z"}}, "Origin"); !present || len(values) != 3 {
		t.Fatal(values, present)
	}
	if _, present := headerValues(http.Header{"Other": {"z"}}, "Origin"); present {
		t.Fatal("phantom header")
	}
	for name, header := range map[string]http.Header{
		"mode only":    {"Sec-Fetch-Mode": {"cors"}},
		"referer only": {"Referer": {"http://localhost/"}},
		"nothing":      {},
	} {
		if hasBrowserHeaders(header) {
			t.Fatal(name, "counted as a browser request")
		}
	}
	if !hasBrowserHeaders(http.Header{"sec-fetch-site": {""}}) || !hasBrowserHeaders(http.Header{"ORIGIN": nil}) {
		t.Fatal("empty or oddly cased browser headers were missed")
	}
}

func TestCrossOriginPrecedesCredentialsAndCountsNothing(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	for _, header := range []string{"Origin", "Sec-Fetch-Site"} {
		for _, value := range []string{"https://evil.example", "http://localhost.evil.example", "null", "cross-site", "same-site"} {
			w := request(t, h, key, "GET", "/admin/v1/counters", "", func(r *http.Request) { r.Header.Set(header, value) })
			wantCode(t, w, 403, "cross_origin")
			noSetCookie(t, w)
		}
	}
	if h.loopback.failures != 0 || len(h.peers) != 0 {
		t.Fatal("origin rejections created failure state")
	}
	for _, path := range []string{"/admin/v1/counters", "/admin/v1/sign-in", "/admin/v1/nope"} {
		w := request(t, h, "wrong", "POST", path, "x", func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") })
		wantCode(t, w, 403, "cross_origin")
		if strings.Contains(w.Body.String(), "wrong") || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatal("rejection leaked or opened CORS")
		}
	}
}
