package admin

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAcceptEncodingTakesGzipOnlyWithAPositiveWeight(t *testing.T) {
	for header, want := range map[string]bool{
		"": false, "gzip": true, "GZIP": true, "deflate, gzip;q=0.5": true, "gzip;q=0": false, "gzip;q=0.000": false, "gzip; q=1.0": true,
		"br": false, "*": true, "*;q=0": false, "gzip;q=0, *": false, "*, gzip;q=0": false, "identity": false, "gzip;q=2": false, "x-gzip": false,
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/admin/v1/presets", nil)
		if header != "" {
			r.Header.Set("Accept-Encoding", header)
		}
		if got := acceptsGzip(r); got != want {
			t.Errorf("%q: %v want %v", header, got, want)
		}
	}
}

func TestReadAnswersAreCompressedForAClientThatTakesGzip(t *testing.T) {
	h, key, _ := adminFixture(t, false)
	plain := request(t, h, key, http.MethodGet, "/admin/v1/presets", "", nil)
	packed := request(t, h, key, http.MethodGet, "/admin/v1/presets", "", func(r *http.Request) { r.Header.Set("Accept-Encoding", "gzip") })
	if plain.Code != 200 || plain.Header().Get("Content-Encoding") != "" || plain.Header().Get("Vary") != "Accept-Encoding" || plain.Body.Len() < minGzip {
		t.Fatalf("plain answer: %d %v %d bytes", plain.Code, plain.Header(), plain.Body.Len())
	}
	if packed.Code != 200 || packed.Header().Get("Content-Encoding") != "gzip" || packed.Header().Get("Vary") != "Accept-Encoding" || packed.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("packed answer headers: %d %v", packed.Code, packed.Header())
	}
	if got := packed.Header().Get("Content-Length"); got != strconv.Itoa(packed.Body.Len()) {
		t.Errorf("content length %s for %d bytes", got, packed.Body.Len())
	}
	if !bytes.Equal(gunzip(t, packed.Body.Bytes()), plain.Body.Bytes()) {
		t.Error("the compressed answer is not the plain one")
	}
	inner := httptest.NewRecorder()
	if (gzipWriter{inner}).Unwrap() != inner {
		t.Error("the gzip mark hides the response writer it wraps")
	}
	small := request(t, h, key, http.MethodGet, "/admin/v1/nowhere", "", func(r *http.Request) { r.Header.Set("Accept-Encoding", "gzip") })
	if small.Code != 404 || small.Header().Get("Content-Encoding") != "" || small.Header().Get("Vary") != "" {
		t.Errorf("an answer under %d bytes was compressed: %v", minGzip, small.Header())
	}
}

func TestConsoleFilesAreCompressedOnceForAClientThatTakesGzip(t *testing.T) {
	big := strings.Repeat("console.log('godwit');\n", 200)
	assets := fstest.MapFS{"index.html": {Data: []byte(indexHTML)}, "assets/app.js": {Data: []byte(big)}, "assets/font.woff2": {Data: bytes.Repeat([]byte{7}, 4096)}}
	c := NewConsole(assets, []byte(indexHTML), false)
	get := func(method, target, encoding string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), method, target, nil)
		if encoding != "" {
			r.Header.Set("Accept-Encoding", encoding)
		}
		w := httptest.NewRecorder()
		c.ServeHTTP(w, r)
		return w
	}
	plain := get(http.MethodGet, "/admin/assets/app.js", "")
	packed := get(http.MethodGet, "/admin/assets/app.js", "gzip, br")
	head := get(http.MethodHead, "/admin/assets/app.js", "gzip")
	if plain.Body.String() != big || plain.Header().Get("Content-Encoding") != "" || plain.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("plain file: %v", plain.Header())
	}
	if packed.Header().Get("Content-Encoding") != "gzip" || packed.Header().Get("Vary") != "Accept-Encoding" || string(gunzip(t, packed.Body.Bytes())) != big {
		t.Fatalf("packed file: %v", packed.Header())
	}
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(packed.Body.Len()) || head.Header().Get("Content-Encoding") != "gzip" {
		t.Errorf("HEAD: %v", head.Header())
	}
	if again := get(http.MethodGet, "/admin/assets/app.js", "gzip"); !bytes.Equal(again.Body.Bytes(), packed.Body.Bytes()) {
		t.Error("the file was compressed again differently")
	}
	if font := get(http.MethodGet, "/admin/assets/font.woff2", "gzip"); font.Header().Get("Content-Encoding") != "" || font.Header().Get("Vary") != "" {
		t.Errorf("a font was compressed: %v", font.Header())
	}
	long := indexHTML + strings.Repeat(" ", 1024)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/admin/missing.txt", nil)
	r.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	NewConsole(fstest.MapFS{"index.html": {Data: []byte(long)}}, []byte(long), false).ServeHTTP(w, r)
	if w.Code != http.StatusOK || !slices.Equal(w.Header().Values("Vary"), []string{"Accept", "Accept-Encoding"}) {
		t.Errorf("the page for a missing file: %d %v", w.Code, w.Header())
	}
}
