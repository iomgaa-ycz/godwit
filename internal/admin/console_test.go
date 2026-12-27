package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	indexHTML = "<!doctype html><title>console</title>"
	scriptJS  = "console.log(1)"
)

func testAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html":            {Data: []byte(indexHTML)},
		"assets/app-abc123.js":  {Data: []byte(scriptJS)},
		"assets/app-abc123.css": {Data: []byte("a{}")},
		"favicon.ico":           {Data: []byte("ico")},
		"robots.txt":            {Data: []byte("x")},
		"data.unknown":          {Data: []byte("u")},
		"sub/index.html":        {Data: []byte("<p>sub</p>")},
		"dir.d/inner.txt":       {Data: []byte("inner")},
		"package.json":          {Data: []byte("{}")},
		"package-lock.json":     {Data: []byte("{}")},
		"assets/app.js.map":     {Data: []byte("{}")},
		".env":                  {Data: []byte("secret")},
		".vcs/HEAD":             {Data: []byte("secret")},
		"Cased.html":            {Data: []byte("<p>cased</p>")},
	}
}

func serve(t *testing.T, stub bool, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	w := httptest.NewRecorder()
	NewConsole(testAssets(), []byte(indexHTML), stub).ServeHTTP(w, r)
	return w
}

func TestConsoleLookupAndFallback(t *testing.T) {
	const (
		html  = "text/html; charset=utf-8"
		plain = "text/plain; charset=utf-8"
	)
	for _, tc := range []struct {
		path, kind, cache string
		status            int
		body              string
	}{
		{"/admin/", html, "no-cache", 200, indexHTML},
		{"/admin/index.html", html, "no-cache", 200, indexHTML},
		{"/admin/calls", html, "no-cache", 200, indexHTML},
		{"/admin/accounts/codex-lab-2/", html, "no-cache", 200, indexHTML},
		{"/admin/sub", html, "no-cache", 200, "<p>sub</p>"},
		{"/admin/sub/", html, "no-cache", 200, "<p>sub</p>"},
		{"/admin/assets", html, "no-cache", 200, indexHTML},
		{"/admin/?next=%2Fcalls&x=1", html, "no-cache", 200, indexHTML},
		{"/admin/assets/app-abc123.js", "text/javascript; charset=utf-8", "public, max-age=31536000, immutable", 200, scriptJS},
		{"/admin/assets/app-abc123.css", "text/css; charset=utf-8", "public, max-age=31536000, immutable", 200, "a{}"},
		{"/admin/favicon.ico", "image/x-icon", "public, max-age=3600", 200, "ico"},
		{"/admin/data.unknown", "application/octet-stream", "public, max-age=3600", 200, "u"},
		{"/admin/sub/../index.html", html, "no-cache", 200, indexHTML},
		{"/admin/./calls", html, "no-cache", 200, indexHTML},
		{"/admin/assets/missing.js", plain, "", 404, ""},
		{"/admin/missing.png", plain, "", 404, ""},
		{"/admin/dir.d", plain, "", 404, ""},
		{"/admin/dir.d/", plain, "", 404, ""},
		{"/admin/Cased.html", html, "no-cache", 200, "<p>cased</p>"},
		{"/admin/cased.html", plain, "", 404, ""},
		{"/admin/.env", plain, "", 404, ""},
		{"/admin/.vcs/HEAD", plain, "", 404, ""},
		{"/admin/assets/.hidden/x", plain, "", 404, ""},
		{"/admin/package.json", plain, "", 404, ""},
		{"/admin/PACKAGE-LOCK.JSON", plain, "", 404, ""},
		{"/admin/assets/app.js.map", plain, "", 404, ""},
		{"/admin/assets/app.js.MAP", plain, "", 404, ""},
		{"/admin/%2e%2e/etc/passwd", plain, "", 404, ""},
		{"/admin/../etc/passwd", plain, "", 404, ""},
		{"/admin/../../x", plain, "", 404, ""},
		{"/admin/sub%2findex.html", plain, "", 404, ""},
		{"/admin/sub%2Findex.html", plain, "", 404, ""},
		{"/admin/sub%5cindex.html", plain, "", 404, ""},
		{"/admin/sub%5Cindex.html", plain, "", 404, ""},
		{"/admin/index.html%00", plain, "", 404, ""},
		{"/admin/a%00b", plain, "", 404, ""},
		{"/adminish", plain, "", 404, ""},
		{"/", plain, "", 404, ""},
		{"/admin/v10", html, "no-cache", 200, indexHTML},
		{"/admin/v1x/anything", html, "no-cache", 200, indexHTML},
	} {
		for _, method := range []string{"GET", "HEAD"} {
			t.Run(method+" "+tc.path, func(t *testing.T) {
				w := serve(t, false, method, tc.path)
				if w.Code != tc.status || w.Header().Get("Content-Type") != tc.kind || w.Header().Get("Cache-Control") != tc.cache {
					t.Fatalf("%d %q %q", w.Code, w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"))
				}
				if method == "HEAD" {
					if tc.status == 200 && w.Body.Len() != 0 {
						t.Fatal("HEAD carried a body")
					}
				} else if tc.status == 200 && w.Body.String() != tc.body || tc.status == 404 && strings.TrimSpace(w.Body.String()) != "404 page not found" {
					t.Fatalf("body %q", w.Body.String())
				}
			})
		}
	}
}

func TestConsoleMethodsRedirectAndDecodedPaths(t *testing.T) {
	for _, method := range []string{"GET", "HEAD"} {
		w := serve(t, false, method, "/admin")
		if w.Code != 302 || w.Header().Get("Location") != "/admin/" {
			t.Fatal(method, w.Code, w.Header())
		}
	}
	for _, method := range []string{"POST", "PUT", "DELETE", "PATCH", "OPTIONS"} {
		for _, target := range []string{"/admin", "/admin/", "/admin/assets/app-abc123.js", "/admin/missing.js"} {
			w := serve(t, false, method, target)
			if w.Code != 405 || w.Header().Get("Allow") != "GET, HEAD" || strings.Contains(w.Header().Get("Content-Type"), "json") || w.Header().Get("Location") != "" {
				t.Fatal(method, target, w.Code)
			}
		}
	}
	for _, path := range []string{"/admin/in\\dex.html", "/admin/index.html\x00"} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/admin/index.html", nil)
		r.URL.Path = path
		w := httptest.NewRecorder()
		NewConsole(testAssets(), []byte(indexHTML), false).ServeHTTP(w, r)
		if w.Code != 404 {
			t.Fatalf("decoded %q accepted", path)
		}
	}
}

func TestConsolePlaceholderServesOneDocument(t *testing.T) {
	for _, target := range []string{"/admin/", "/admin/calls", "/admin/accounts/x/", "/admin/index.html", "/admin/anything?q=1"} {
		for _, method := range []string{"GET", "HEAD"} {
			w := serve(t, true, method, target)
			if w.Code != 200 || w.Header().Get("Content-Type") != "text/html; charset=utf-8" || w.Header().Get("Cache-Control") != "no-cache" {
				t.Fatal(method, target, w.Code, w.Header())
			}
			if method == "GET" && w.Body.String() != indexHTML || method == "HEAD" && w.Body.Len() != 0 {
				t.Fatal(method, target, w.Body.String())
			}
		}
	}
	for _, target := range []string{"/admin/assets/app.js", "/admin/assets/app-abc123.js", "/admin/favicon.ico", "/admin/sub/index.html", "/admin/package.json", "/admin/.env", "/admin/%2e%2e/x"} {
		if w := serve(t, true, "GET", target); w.Code != 404 || strings.Contains(w.Body.String(), "console") {
			t.Fatal(target, w.Code)
		}
	}
	if w := serve(t, true, "POST", "/admin"); w.Code != 405 {
		t.Fatal(w.Code)
	}
}

func TestPageAnswersCarryNoSessionCookieAndPublicErrorsStayJSON(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	h.page = NewConsole(testAssets(), []byte(indexHTML), false)
	w := request(t, h, "", "GET", "/admin/", "", nil)
	noSetCookie(t, w)
	if w.Code != 200 || w.Body.String() != indexHTML {
		t.Fatal(w.Code)
	}
	wantCode(t, request(t, h, key, "GET", "/admin/", "", func(r *http.Request) { r.Host = "evil.test" }), 403, "cross_origin")
	wantCode(t, request(t, h, key, "GET", "/admin/", "", func(r *http.Request) { r.RemoteAddr = "192.0.2.1:1" }), 403, "remote_disabled")
	if w := request(t, h, "", "POST", "/admin", "", nil); w.Code != 405 || strings.Contains(w.Header().Get("Content-Type"), "json") {
		t.Fatal(w.Code, w.Header().Get("Content-Type"))
	}
	if w := request(t, h, "", "GET", "/missing", "", nil); w.Code != 404 || strings.Contains(w.Header().Get("Content-Type"), "json") {
		t.Fatal("outside the prefix", w.Code)
	}
	h.page = nil
	if w := request(t, h, "", "GET", "/admin/", "", nil); w.Code != 404 {
		t.Fatal("unconfigured page handler", w.Code)
	}
}

func serveAccept(t *testing.T, stub bool, method, target string, accept ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	for _, line := range accept {
		r.Header.Add("Accept", line)
	}
	w := httptest.NewRecorder()
	NewConsole(testAssets(), []byte(indexHTML), stub).ServeHTTP(w, r)
	return w
}

func wantAnswer(t *testing.T, w *httptest.ResponseRecorder, method, target string, accept []string, page bool) {
	t.Helper()
	h := w.Result().Header
	kind, status := "text/plain; charset=utf-8", 404
	if page {
		kind, status = "text/html; charset=utf-8", 200
	}
	bad := w.Code != status || h.Get("Content-Type") != kind || h.Get("Vary") != "Accept"
	if page {
		n := w.Result().ContentLength
		bad = bad || h.Get("Cache-Control") != "no-cache" || n <= 0 || n != int64(len(indexHTML))
		bad = bad || method == "GET" && w.Body.String() != indexHTML || method == "HEAD" && w.Body.Len() != 0
	} else {
		bad = bad || method == "GET" && strings.TrimSpace(w.Body.String()) != "404 page not found"
	}
	if bad {
		t.Fatalf("%s %s %.100q: %d %v", method, target, strings.Join(accept, " | "), w.Code, h)
	}
}

func TestConsoleFallbackForDottedLastSegmentFollowsAccept(t *testing.T) {
	const browser = "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8"
	routes := []string{"/admin/accounts/glm-5.4", "/admin/accounts/glm-5.4/", "/admin/projects/a.b", "/admin/calls/123@2026-12-17T10:00:00.123456789Z", "/admin/dir.d", "/admin/cased.html", "/admin/missing.png", "/admin/x.y?next=%2Fcalls", "/admin/accounts/package-extra.json", "/admin/Assets/missing.js", "/admin/assets2/missing.js"}
	accepted := [][]string{
		{"text/html"},
		{browser},
		{"TEXT/HTML"},
		{" text/html ; q=0.5"},
		{"application/json, text/html"},
		{"text/html;;"},
		{"text/html;"},
		{"text/html;level=1;q=0.5"},
		{"text/html;q=1"},
		{"text/html;q=1."},
		{"text/html;q=1.000"},
		{"text/html;q=0.001"},
		{"text/html;q=0.999"},
		{"text/html;q= 0.5"},
		{`text/html;profile="a,b";q=0.5`},
		{`text/html;profile="a\",b";q=0.5`},
		{`text/html;profile="a\"";q=0.5`},
		{`application/json;profile="a\\",text/html`},
		{`text/html;profile="q=0"`},
		{`text/html;profile="a;q=0;b"`},
		{"text/html;q*0=0;q=0.5"},
		{"text/html;q*0=1"},
		{"text/html;q=bogus, text/html"},
		{"text/html;q=0;q=1, text/html"},
		{`text/html, application/json;profile="a`},
		{"text/html;q=0, text/html;q=0.5"},
		{"text/html;q=0.5, text/html;q=0"},
		{"text/html;q=0", "text/html;q=0.5"},
		{"text/html;q=0.5", "text/html;q=0"},
		{"application/json", "TEXT/HTML;level=1;Q=0.5"},
		{`application/json;profile="a`, "text/html"},
		{strings.Repeat(",", 1<<16) + "text/html"},
		{"text/html" + strings.Repeat(";", 1<<16)},
	}
	rejected := [][]string{
		nil,
		{""},
		{"*/*"},
		{"application/json"},
		{"image/*"},
		{"text/*"},
		{"text/plain"},
		{"application/xhtml+xml"},
		{"text/htmlx"},
		{"xtext/html"},
		{`"text/html"`},
		{" , ;, "},
		{"text/html;q=0"},
		{"text/html; q=0.000"},
		{"text/html;q=0.0"},
		{"text/html;q=0."},
		{"text/html;Q=0"},
		{"text/html; q = 0"},
		{"text/html;\tQ\t=0"},
		{`application/json;profile="a,text/html,b"`},
		{`application/json;profile="a\",text/html"`},
		{`application/json;profile="\",text/html;x=\""`},
		{`application/json;profile="a,text/html`},
		{`text/html;profile="a`},
		{"text/html;q*0=1;q=0"},
		{"text/html;q=0;q*0=1"},
		{"text/html;q=0.5;q=0.5"},
		{"text/html;q=1;q=0"},
		{"text/html;q=0;q=1"},
		{"text/html;q=0.5;Q=0.5"},
		{"text/html;q"},
		{"text/html;q=0", "text/html;q=0"},
		{"application/json", "text/plain"},
		{strings.Repeat("text/plain,", 4096)},
		{`text/html;profile="` + strings.Repeat(`\`, 1<<16)},
	}
	for _, v := range []string{"", "bogus", "2", "-1", "NaN", "Inf", "0.1234", "1.001", "1.0000", "1e0", "+1", ".5", `"0.5"`, "01"} {
		rejected = append(rejected, []string{"text/html;q=" + v})
	}
	for _, group := range []struct {
		accepts [][]string
		page    bool
	}{{accepted, true}, {rejected, false}} {
		for _, accept := range group.accepts {
			for _, target := range routes {
				for _, method := range []string{"GET", "HEAD"} {
					wantAnswer(t, serveAccept(t, false, method, target, accept...), method, target, accept, group.page)
				}
			}
		}
	}
}

func TestConsoleFallbackNeverOverridesFilesAssetsOrForbiddenPaths(t *testing.T) {
	const (
		html  = "text/html; charset=utf-8"
		plain = "text/plain; charset=utf-8"
	)
	for _, tc := range []struct {
		path, kind, cache string
		status            int
		body              string
	}{
		{"/admin/favicon.ico", "image/x-icon", "public, max-age=3600", 200, "ico"},
		{"/admin/data.unknown", "application/octet-stream", "public, max-age=3600", 200, "u"},
		{"/admin/Cased.html", html, "no-cache", 200, "<p>cased</p>"},
		{"/admin/assets/app-abc123.js", "text/javascript; charset=utf-8", "public, max-age=31536000, immutable", 200, scriptJS},
		{"/admin/assets/app-abc123.css", "text/css; charset=utf-8", "public, max-age=31536000, immutable", 200, "a{}"},
		{"/admin/accounts/codex-lab-2", html, "no-cache", 200, indexHTML},
		{"/admin/accounts/a.b/edit", html, "no-cache", 200, indexHTML},
		{"/admin/projects/a/b", html, "no-cache", 200, indexHTML},
		{"/admin/assets", html, "no-cache", 200, indexHTML},
		{"/admin/assets/", html, "no-cache", 200, indexHTML},
		{"/admin/projects/..", html, "no-cache", 200, indexHTML},
		{"/admin/assets/missing.js", plain, "", 404, ""},
		{"/admin/assets/missing", plain, "", 404, ""},
		{"/admin/assets/deep/missing.png", plain, "", 404, ""},
		{"/admin/.env", plain, "", 404, ""},
		{"/admin/.hidden.html", plain, "", 404, ""},
		{"/admin/projects/.x/y", plain, "", 404, ""},
		{"/admin/projects/x.map", plain, "", 404, ""},
		{"/admin/accounts/a.map", plain, "", 404, ""},
		{"/admin/accounts/a.MAP", plain, "", 404, ""},
		{"/admin/accounts/a.MAP/edit", plain, "", 404, ""},
		{"/admin/accounts/package.json", plain, "", 404, ""},
		{"/admin/accounts/PACKAGE-LOCK.JSON", plain, "", 404, ""},
		{"/admin/package.json", plain, "", 404, ""},
		{"/admin/%2e%2e/etc/passwd", plain, "", 404, ""},
		{"/admin/../x.y", plain, "", 404, ""},
		{"/admin/a%2fb.c", plain, "", 404, ""},
		{"/admin/a%5cb.c", plain, "", 404, ""},
		{"/admin/a%00b.c", plain, "", 404, ""},
	} {
		for _, accept := range [][]string{{"text/html"}, nil} {
			w := serveAccept(t, false, "GET", tc.path, accept...)
			h := w.Result().Header
			if w.Code != tc.status || h.Get("Content-Type") != tc.kind || h.Get("Cache-Control") != tc.cache || h.Get("Vary") != "" {
				t.Fatal(tc.path, accept, w.Code, h)
			}
			if tc.status == 200 && (w.Body.String() != tc.body || w.Result().ContentLength != int64(len(tc.body)) || len(tc.body) == 0) {
				t.Fatal(tc.path, accept, w.Body.String())
			}
		}
	}
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		if w := serveAccept(t, false, method, "/admin/accounts/glm-5.4", "text/html"); w.Code != 405 || w.Result().Header.Get("Vary") != "" {
			t.Fatal(method, w.Code)
		}
	}
}

func TestConsolePlaceholderFallbackForDottedPathFollowsAccept(t *testing.T) {
	const target = "/admin/accounts/glm-5.4"
	for _, method := range []string{"GET", "HEAD"} {
		wantAnswer(t, serveAccept(t, true, method, target, "text/html"), method, target, nil, true)
		for _, accept := range [][]string{nil, {"*/*"}, {`application/json;profile="a,text/html,b"`}} {
			wantAnswer(t, serveAccept(t, true, method, target, accept...), method, target, accept, false)
		}
	}
	for _, path := range []string{"/admin/assets/app.js", "/admin/.env", "/admin/package.json", "/admin/accounts/a.map"} {
		if w := serveAccept(t, true, "GET", path, "text/html"); w.Code != 404 || strings.Contains(w.Body.String(), "console") || w.Result().Header.Get("Vary") != "" {
			t.Fatal(path, w.Code)
		}
	}
}
