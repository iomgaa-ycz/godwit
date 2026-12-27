package chat_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"
)

func sseFrame(data string) string {
	return "event: " + gjson.Get(data, "type").String() + "\ndata: " + data + "\n\n"
}

func sseJoin(datas ...string) string {
	var b strings.Builder
	for _, d := range datas {
		b.WriteString(sseFrame(d))
	}
	return b.String()
}

type sseEvent struct{ event, data string }

func sseParse(t *testing.T, body []byte) []sseEvent {
	t.Helper()
	text := strings.ReplaceAll(strings.ReplaceAll(string(body), "\r\n", "\n"), "\r", "\n")
	var (
		out  []sseEvent
		ev   string
		data []string
		has  bool
	)
	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			if has {
				out = append(out, sseEvent{event: ev, data: strings.Join(data, "\n")})
			}
			ev, data, has = "", nil, false
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if found {
			value = strings.TrimPrefix(value, " ")
		}
		switch field {
		case "event":
			ev = value
		case "data":
			data, has = append(data, value), true
		}
	}
	return out
}

type upstreamLog struct {
	srv    *httptest.Server
	mu     sync.Mutex
	heads  []http.Header
	bodies [][]byte
}

func recordingUpstream(t *testing.T, path string, h func(http.ResponseWriter, *http.Request)) *upstreamLog {
	t.Helper()
	u := &upstreamLog{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("fake upstream: read the request: %v", err)
		}
		u.mu.Lock()
		u.heads, u.bodies = append(u.heads, r.Header.Clone()), append(u.bodies, b)
		u.mu.Unlock()
		if r.URL.Path != path {
			t.Errorf("fake upstream path %q, want %q", r.URL.Path, path)
		}
		h(w, r)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *upstreamLog) seen() ([]http.Header, [][]byte) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.heads), slices.Clone(u.bodies)
}

func (u *upstreamLog) calls() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.bodies)
}

func (w *world) send(path, body string, hdr map[string]string) reply {
	w.t.Helper()
	return w.exchange(http.MethodPost, path, strings.NewReader(body), hdr)
}

func (w *world) get(path string, hdr map[string]string) reply {
	w.t.Helper()
	return w.exchange(http.MethodGet, path, http.NoBody, hdr)
}

func (w *world) exchange(method, path string, body io.Reader, hdr map[string]string) reply {
	w.t.Helper()
	req, err := http.NewRequestWithContext(w.t.Context(), method, w.srv.URL+path, body)
	if err != nil {
		w.t.Fatal(err)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := w.srv.Client().Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			w.t.Error(err)
		}
	}()
	return w.readAll(res)
}

func jsonEqual(t *testing.T, got []byte, want string) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatalf("not JSON: %s", got)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("JSON differs\n got %s\nwant %s", got, want)
	}
}

func headerLines(h http.Header) []string {
	var out []string
	for k, vs := range h {
		for _, v := range vs {
			out = append(out, k+": "+v)
		}
	}
	slices.Sort(out)
	return out
}
