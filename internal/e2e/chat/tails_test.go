package chat_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"
)

func dropUsage(t *testing.T, body string) string {
	t.Helper()
	out, err := sjson.Delete(body, "usage")
	if err != nil {
		t.Fatal(err)
	}
	if gjson.Get(out, "usage").Exists() {
		t.Fatalf("usage still in %s", out)
	}
	return out
}

func settledWithoutUsage(w *world) {
	w.t.Helper()
	w.finish()
	if m := w.m.snapshot(); !slices.Equal(m.journal, []string{"Reserve", "Settle"}) {
		w.t.Fatalf("meter journal %v, want Reserve then Settle", m.journal)
	}
}

func TestSuccessWithoutUsageSettles(t *testing.T) {
	t.Run("non-stream", func(t *testing.T) {
		body := dropUsage(t, string(readSample(t, "glm_nonstream.json")))
		u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			jsonReply(w, http.StatusOK, body)
		})
		w := worldOn(t, u, options{})
		r := w.call(request(false, ""))
		if r.status != http.StatusOK || string(r.body) != body {
			t.Fatalf("status %d, body %q; want 200 and the upstream's body", r.status, r.body)
		}
		w.wantFailures()
		settledWithoutUsage(w)
	})
	t.Run("stream", func(t *testing.T) {
		var sent []string
		for _, f := range glmFrames(t) {
			data := strings.TrimSuffix(strings.TrimPrefix(f, "data: "), "\n\n")
			if gjson.Get(data, "usage").Exists() {
				f = "data: " + dropUsage(t, data) + "\n\n"
			}
			sent = append(sent, f)
		}
		u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, sent...) })
		w := worldOn(t, u, options{})
		r := w.call(request(true, ""))
		if want := strings.Join(sent, ""); r.status != http.StatusOK || string(r.body) != want {
			t.Fatalf("status %d, body\n%s\nwant\n%s", r.status, r.body, want)
		}
		w.wantFailures()
		settledWithoutUsage(w)
	})
}

func TestCallerKeyRefused(t *testing.T) {
	for name, auth := range map[string]string{
		"unknown key": "Bearer t-deny",
		"no key":      "",
	} {
		t.Run(name, func(t *testing.T) {
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				jsonReply(w, http.StatusOK, string(readSample(t, "glm_nonstream.json")))
			})
			w := worldOn(t, u, options{})
			req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
				w.srv.URL+openaichat.Path, strings.NewReader(request(false, "")))
			if err != nil {
				t.Fatal(err)
			}
			if auth != "" {
				req.Header.Set("Authorization", auth)
			}
			req.Header.Set("Content-Type", "application/json")
			res, err := w.srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(res.Body)
			if cerr := res.Body.Close(); cerr != nil {
				t.Error(cerr)
			}
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status %d, want 401; body %s", res.StatusCode, b)
			}
			if typ, code := gjson.GetBytes(b, "error.type").String(), gjson.GetBytes(b, "error.code").String(); typ != "authentication_error" || code != "invalid_api_key" {
				t.Fatalf("error.type %q, error.code %q in %s; want authentication_error, invalid_api_key", typ, code, b)
			}
			if n := u.count(); n != 0 {
				t.Fatalf("the upstream got %d requests, want 0", n)
			}
		})
	}
}

func TestStreamCutInLastFrame(t *testing.T) {
	sample := string(readSample(t, "glm_stream.sse"))
	fs := glmFrames(t)
	last := fs[len(fs)-2]
	sent := strings.Join(fs[:len(fs)-2], "") + strings.TrimSuffix(last, "\n")
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		defer func() {
			if err := conn.Close(); err != nil {
				t.Errorf("close: %v", err)
			}
		}()

		head := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nContent-Length: %d\r\n\r\n", len(sent)+100)
		if _, err := buf.WriteString(head + sent); err != nil {
			t.Errorf("write: %v", err)
			return
		}
		if err := buf.Flush(); err != nil {
			t.Errorf("flush: %v", err)
		}
	})
	w := worldOn(t, u, options{})
	r := w.call(request(true, ""))
	if r.status != http.StatusOK || string(r.body) != sample {
		out := frames(r.body)
		t.Errorf("status %d, the body's last frame %q; want the sample, [DONE] last", r.status, out[len(out)-1])
	}
	for _, f := range w.failures() {
		t.Logf("call ended %s, status %d", f.Outcome, f.Status)
	}
	t.Logf("meter journal %v", w.m.snapshot().journal)
	w.wantFailures()

	wantTokens(t, w.settledOnce(), tokens{in: 17, out: 94})
}

func TestStreamCutInDoneLine(t *testing.T) {
	sample := string(readSample(t, "glm_stream.sse"))
	fs := glmFrames(t)
	whole := strings.Join(fs[:len(fs)-1], "")
	for name, cut := range map[string]string{
		"data: [DO": "data: [DO",
		"data: ":    "data: ",
	} {
		t.Run(name, func(t *testing.T) {
			sent := whole + cut
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				conn, buf, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Errorf("hijack: %v", err)
					return
				}
				defer func() {
					if err := conn.Close(); err != nil {
						t.Errorf("close: %v", err)
					}
				}()

				head := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nContent-Length: %d\r\n\r\n", len(sent)+100)
				if _, err := buf.WriteString(head + sent); err != nil {
					t.Errorf("write: %v", err)
					return
				}
				if err := buf.Flush(); err != nil {
					t.Errorf("flush: %v", err)
				}
			})
			w := worldOn(t, u, options{})
			r := w.call(request(true, ""))
			if r.status != http.StatusOK || string(r.body) != sample {
				out := frames(r.body)
				t.Errorf("status %d, the body's last frame %q; want the sample, [DONE] last", r.status, out[len(out)-1])
			}
			for _, f := range w.failures() {
				t.Logf("call ended %s, status %d", f.Outcome, f.Status)
			}
			t.Logf("meter journal %v", w.m.snapshot().journal)
			w.wantFailures()

			wantTokens(t, w.settledOnce(), tokens{in: 17, out: 94})
		})
	}
}
