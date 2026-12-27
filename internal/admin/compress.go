package admin

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

const minGzip = 1024

func acceptsGzip(r *http.Request) bool {
	named, star := 0, 0
	for _, line := range r.Header.Values("Accept-Encoding") {
		for _, item := range strings.Split(line, ",") {
			coding, params, _ := strings.Cut(item, ";")
			verdict := 1
			for params != "" {
				var param string
				param, params, _ = strings.Cut(params, ";")
				if name, value, _ := strings.Cut(param, "="); strings.EqualFold(strings.TrimSpace(name), "q") {
					if positive, valid := qvalue(strings.TrimSpace(value)); !valid || !positive {
						verdict = -1
					}
				}
			}
			switch strings.ToLower(strings.TrimSpace(coding)) {
			case "gzip":
				named = verdict
			case "*":
				star = verdict
			}
		}
	}
	return named > 0 || named == 0 && star > 0
}

type gzipWriter struct{ http.ResponseWriter }

func (g gzipWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func gzipped(body []byte, level int) ([]byte, bool) {
	var out bytes.Buffer
	z, err := gzip.NewWriterLevel(&out, level)
	if err != nil {
		return nil, false
	}
	if _, err := z.Write(body); err != nil || z.Close() != nil {
		return nil, false
	}
	return out.Bytes(), true
}

func sendBody(w http.ResponseWriter, status int, kind string, body []byte) error {
	h := w.Header()
	h.Set("Content-Type", kind)
	if len(body) >= minGzip {
		h.Add("Vary", "Accept-Encoding")
		if _, ok := w.(gzipWriter); ok {
			if z, ok := gzipped(body, gzip.BestSpeed); ok {
				body = z
				h.Set("Content-Encoding", "gzip")
			}
		}
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		return fmt.Errorf("management response body: %w", err)
	}
	return nil
}
