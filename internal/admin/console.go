package admin

import (
	"compress/gzip"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
)

var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8", ".json": "application/json", ".svg": "image/svg+xml", ".png": "image/png",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".ico": "image/x-icon",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".txt": "text/plain; charset=utf-8",
	".webmanifest": "application/manifest+json",
}

type console struct {
	assets fs.FS
	index  []byte
	stub   bool
	packed map[string][]byte
}

func NewConsole(assets fs.FS, index []byte, stub bool) http.Handler {
	c := &console{assets: assets, index: index, stub: stub, packed: map[string][]byte{}}
	pack := func(rel string, body []byte) {
		if textual(contentTypes[strings.ToLower(path.Ext(rel))]) && len(body) >= minGzip {
			if z, ok := gzipped(body, gzip.BestCompression); ok {
				c.packed[rel] = z
			}
		}
	}
	if stub {
		pack("index.html", index)
		return c
	}
	if err := fs.WalkDir(assets, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || hiddenPath(rel) {
			return nil
		}
		body, err := fs.ReadFile(assets, rel)
		if err != nil {
			return fmt.Errorf("console file %s: %w", rel, err)
		}
		pack(rel, body)
		return nil
	}); err != nil {
		c.packed = map[string][]byte{}
	}
	return c
}

func (c *console) file(rel string) ([]byte, bool) {
	if c.stub {
		return c.index, rel == "index.html"
	}
	info, err := fs.Stat(c.assets, rel)
	if err != nil || info.IsDir() {
		return nil, false
	}
	b, err := fs.ReadFile(c.assets, rel)
	return b, err == nil
}

func hiddenPath(rel string) bool {
	for _, segment := range strings.Split(rel, "/") {
		lower := strings.ToLower(segment)
		if strings.HasPrefix(segment, ".") || lower == "package.json" || lower == "package-lock.json" || strings.HasSuffix(lower, ".map") {
			return true
		}
	}
	return false
}

func (c *console) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == "/admin" {
		http.Redirect(w, r, "/admin/", http.StatusFound)
		return
	}
	escaped := strings.ToLower(r.URL.EscapedPath())
	if strings.Contains(escaped, "%2f") || strings.Contains(escaped, "%5c") || strings.Contains(escaped, "%00") || strings.ContainsAny(r.URL.Path, "\x00\\") {
		http.NotFound(w, r)
		return
	}
	cleaned := path.Clean(r.URL.Path)
	if cleaned != "/admin" && !strings.HasPrefix(cleaned, "/admin/") {
		http.NotFound(w, r)
		return
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(cleaned, "/admin"), "/")
	if hiddenPath(rel) {
		http.NotFound(w, r)
		return
	}
	if rel != "" {
		if body, ok := c.file(rel); ok {
			c.send(w, r, rel, body)
			return
		}
	}
	var fallback []string
	switch {
	case strings.HasPrefix(rel, "assets/"):
	case path.Ext(rel) == "":
		fallback = []string{path.Join(rel, "index.html"), "index.html"}
	default:
		w.Header().Set("Vary", "Accept")
		if acceptsHTML(r) {
			fallback = []string{"index.html"}
		}
	}
	for _, name := range fallback {
		if body, ok := c.file(name); ok {
			c.send(w, r, name, body)
			return
		}
	}
	http.NotFound(w, r)
}

func acceptsHTML(r *http.Request) bool {
	for _, line := range r.Header.Values("Accept") {
		for rest := line; rest != ""; {
			var item string
			var closed bool
			item, rest, closed = cutOutsideQuotes(rest, ',')
			if closed && listsHTML(item) {
				return true
			}
		}
	}
	return false
}

func cutOutsideQuotes(s string, sep byte) (head, tail string, closed bool) {
	quoted := false
	for i := 0; i < len(s); i++ {
		switch {
		case quoted && s[i] == '\\':
			i++
		case s[i] == '"':
			quoted = !quoted
		case !quoted && s[i] == sep:
			return s[:i], s[i+1:], true
		}
	}
	return s, "", !quoted
}

func listsHTML(item string) bool {
	mediaRange, params, _ := cutOutsideQuotes(item, ';')
	if !strings.EqualFold(strings.Trim(mediaRange, " \t"), "text/html") {
		return false
	}
	weight, seen := "1", false
	for params != "" {
		var param string
		param, params, _ = cutOutsideQuotes(params, ';')
		name, value, _ := strings.Cut(param, "=")
		if !strings.EqualFold(strings.Trim(name, " \t"), "q") {
			continue
		}
		if seen {
			return false
		}
		seen, weight = true, strings.Trim(value, " \t")
	}
	positive, valid := qvalue(weight)
	return valid && positive
}

func qvalue(v string) (positive, valid bool) {
	whole, fraction, _ := strings.Cut(v, ".")
	if len(fraction) > 3 || strings.Trim(fraction, "0123456789") != "" {
		return false, false
	}
	switch whole {
	case "0":
		return strings.Trim(fraction, "0") != "", true
	case "1":
		return true, strings.Trim(fraction, "0") == ""
	}
	return false, false
}

func textual(kind string) bool {
	return strings.HasPrefix(kind, "text/") || strings.Contains(kind, "json") || kind == "image/svg+xml"
}

func (c *console) send(w http.ResponseWriter, r *http.Request, name string, body []byte) {
	ext := strings.ToLower(path.Ext(name))
	kind := contentTypes[ext]
	if kind == "" {
		kind = "application/octet-stream"
	}
	cache := "public, max-age=3600"
	switch {
	case ext == ".html":
		cache = "no-cache"
	case strings.HasPrefix(name, "assets/"):
		cache = "public, max-age=31536000, immutable"
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", cache)
	if textual(kind) && len(body) >= minGzip {
		w.Header().Add("Vary", "Accept-Encoding")
		if z, ok := c.packed[name]; ok && acceptsGzip(r) {
			body = z
			w.Header().Set("Content-Encoding", "gzip")
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body) //nolint:gosec
	}
}
