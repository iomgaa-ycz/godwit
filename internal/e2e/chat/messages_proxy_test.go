package chat_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

type liveMessagesTransport struct {
	inner               http.RoundTripper
	endpoint            *url.URL
	key                 string
	wantKey, wantBearer bool
	mu                  sync.Mutex
	seen                liveMessagesObservation
}

type liveMessagesObservation struct {
	requests, blocked, status, signatures, streamErrors int
	authMatches, stream, cache, high, disabled          bool
	transportError, readError                           bool
	start, delta                                        liveMessagesUsage
}

type liveMessagesUsage struct {
	events, withUsage                             int
	input, output, read, write, split, five, hour bool
}

func (u *liveMessagesUsage) observe(raw gjson.Result) {
	u.events++
	if !raw.Exists() {
		return
	}
	u.withUsage++
	u.input = u.input || raw.Get("input_tokens").Exists()
	u.output = u.output || raw.Get("output_tokens").Exists()
	u.read = u.read || raw.Get("cache_read_input_tokens").Exists()
	u.write = u.write || raw.Get("cache_creation_input_tokens").Exists()
	u.split = u.split || raw.Get("cache_creation").Exists()
	u.five = u.five || raw.Get("cache_creation.ephemeral_5m_input_tokens").Exists()
	u.hour = u.hour || raw.Get("cache_creation.ephemeral_1h_input_tokens").Exists()
}

func (o *liveMessagesTransport) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" || r.URL.RawQuery != "" {
		http.Error(w, "Messages proxy destination changed", http.StatusBadRequest)
		return
	}
	proxy := httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			target := *o.endpoint
			p.Out.URL = &target
			p.Out.Host = target.Host

			p.Out.Header.Del("Accept-Encoding")
		},
		Transport:     o,
		FlushInterval: -1,
		ModifyResponse: func(res *http.Response) error {
			if res.StatusCode >= 300 && res.StatusCode < 400 {
				return errors.New("Messages proxy upstream redirect rejected")
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "Messages proxy upstream request failed", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

func (o *liveMessagesTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.String() != o.endpoint.String() {
		return nil, errors.New("live Messages destination changed")
	}
	o.mu.Lock()
	if o.seen.requests != 0 {
		o.seen.blocked++
		o.mu.Unlock()
		return nil, errors.New("live Messages second request blocked")
	}
	o.seen.requests++
	x, bearer := req.Header.Values("X-Api-Key"), req.Header.Values("Authorization")
	o.seen.authMatches = ((o.wantKey && len(x) == 1 && x[0] == o.key) || (!o.wantKey && len(x) == 0)) &&
		((o.wantBearer && len(bearer) == 1 && bearer[0] == "Bearer "+o.key) || (!o.wantBearer && len(bearer) == 0))
	o.mu.Unlock()
	b, readErr := io.ReadAll(req.Body)
	closeErr := req.Body.Close()
	if readErr != nil || closeErr != nil {
		return nil, errors.New("live Messages request read failed")
	}
	req = req.Clone(req.Context())
	req.Body = io.NopCloser(bytes.NewReader(b))
	req.ContentLength = int64(len(b))
	o.mu.Lock()
	o.seen.stream = gjson.GetBytes(b, "stream").Bool()
	o.seen.high = gjson.GetBytes(b, "thinking.type").String() == "enabled" && gjson.GetBytes(b, "thinking.budget_tokens").Int() > 0
	o.seen.disabled = gjson.GetBytes(b, "thinking.type").String() == "disabled"
	gjson.ParseBytes(b).ForEach(func(_, value gjson.Result) bool {
		o.seen.cache = o.seen.cache || liveHasCacheMark(value)
		return true
	})
	o.mu.Unlock()
	res, err := o.inner.RoundTrip(req)
	o.mu.Lock()
	defer o.mu.Unlock()
	if err != nil {
		o.seen.transportError = true
		return nil, errors.New("live Messages transport failed")
	}
	o.seen.status = res.StatusCode
	res.Body = &liveMessagesBody{ReadCloser: res.Body, observation: o}
	return res, nil
}

func liveHasCacheMark(value gjson.Result) bool {
	if value.Get("cache_control.type").String() == "ephemeral" {
		return true
	}
	found := false
	if value.IsArray() || value.IsObject() {
		value.ForEach(func(_, child gjson.Result) bool {
			found = found || liveHasCacheMark(child)
			return !found
		})
	}
	return found
}

type liveMessagesBody struct {
	io.ReadCloser
	observation *liveMessagesTransport
	pending     []byte
	terminal    bool
	ended       bool
}

func (b *liveMessagesBody) Read(p []byte) (int, error) {
	if b.ended {
		return 0, io.EOF
	}
	n, err := b.ReadCloser.Read(p)
	b.pending = append(b.pending, p[:n]...)
	for {
		line, rest, ok := bytes.Cut(b.pending, []byte{'\n'})
		if !ok {
			break
		}
		b.terminal = b.observation.observeLine(line) || b.terminal
		b.pending = rest

		if b.terminal && len(bytes.TrimSpace(line)) == 0 {
			b.ended = true
			return n, nil
		}
	}
	if err != nil {
		if errors.Is(err, io.EOF) && len(b.pending) > 0 {
			b.observation.observeLine(b.pending)
		}
		b.pending = nil
		if !errors.Is(err, io.EOF) {
			b.observation.mu.Lock()
			b.observation.seen.readError = true
			b.observation.mu.Unlock()
		}
	}
	return n, err //nolint:wrapcheck
}

func (o *liveMessagesTransport) observeLine(line []byte) bool {
	if !bytes.HasPrefix(line, []byte("data:")) {
		return false
	}
	data := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
	o.mu.Lock()
	defer o.mu.Unlock()
	kind := gjson.GetBytes(data, "type").String()
	switch kind {
	case "message_start":
		o.seen.start.observe(gjson.GetBytes(data, "message.usage"))
	case "message_delta":
		o.seen.delta.observe(gjson.GetBytes(data, "usage"))
	case "content_block_delta":
		if gjson.GetBytes(data, "delta.type").String() == "signature_delta" {
			o.seen.signatures++
		}
	case "error":
		o.seen.streamErrors++
	}
	return kind == "message_stop" || kind == "error" || (kind == "message_delta" && gjson.GetBytes(data, "delta.stop_reason").String() != "")
}

func (o *liveMessagesTransport) snapshot() liveMessagesObservation {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.seen
}

func TestMessagesProxyPreservesBoundary(t *testing.T) {
	for _, auth := range []string{"both", "x-api-key", "bearer"} {
		t.Run(auth, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				b, err := io.ReadAll(r.Body)
				if err != nil || r.URL.Path != "/relay/v1/messages" || r.Method != http.MethodPost || r.ContentLength != int64(len(b)) {
					t.Error("forwarder changed the request boundary")
				}
				if (auth != "bearer" && r.Header.Get("X-Api-Key") != upKey) || (auth == "bearer" && r.Header.Get("X-Api-Key") != "") ||
					(auth != "x-api-key" && r.Header.Get("Authorization") != "Bearer "+upKey) || (auth == "x-api-key" && r.Header.Get("Authorization") != "") {
					t.Error("forwarder changed the authentication headers")
				}
				sse(w, anthropicSample(t))
			}))
			defer upstream.Close()
			endpoint, err := url.Parse(upstream.URL + "/relay/v1/messages")
			if err != nil {
				t.Fatal(err)
			}
			client := httpsend.NewClient()
			defer client.CloseIdleConnections()
			o := &liveMessagesTransport{inner: client.Transport, endpoint: endpoint, key: upKey, wantKey: auth != "bearer", wantBearer: auth != "x-api-key"}
			proxy := httptest.NewServer(o)
			defer proxy.Close()
			a := anthropicAccount("a1", proxy)
			a.Settings, err = json.Marshal(map[string]string{"base_url": proxy.URL, "auth_header": auth})
			if err != nil {
				t.Fatal(err)
			}
			world := newWorld(t, anthropicOptions(a))
			got := world.call(request(true, ""))
			world.finish()
			seen := o.snapshot()
			if got.status != http.StatusOK || !bytes.HasSuffix(got.body, []byte("data: [DONE]\n\n")) || calls.Load() != 1 ||
				seen.requests != 1 || !seen.authMatches || !seen.stream || !seen.cache || seen.status != http.StatusOK ||
				seen.start.withUsage != 1 || seen.delta.withUsage != 1 || seen.transportError || seen.readError {
				t.Fatal("local Messages forwarding lost request, response or observation")
			}
			blocked := httptest.NewRecorder()
			o.ServeHTTP(blocked, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(`{}`)))
			if blocked.Code != http.StatusBadGateway || calls.Load() != 1 || o.snapshot().blocked != 1 {
				t.Fatal("observer allowed a second upstream request")
			}
		})
	}
}

func TestMessagesProxyGzipObservation(t *testing.T) {
	const start = "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":11}}}\n\n"
	const signature = "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"signature_delta\",\"signature\":\"synthetic\"}}\n\n"
	const usage = "data: {\"type\":\"message_delta\",\"delta\":{},\"usage\":{\"output_tokens\":4}}\n\n"
	for _, tc := range []struct {
		name, terminal string
		open           bool
	}{
		{"stop/closed", "message_stop", false},
		{"delta/closed", "message_delta", false},
		{"error/closed", "error", false},
		{"stop/open", "message_stop", true},
		{"delta/open", "message_delta", true},
		{"error/open", "error", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			terminal := tc.terminal
			end := "data: {\"type\":\"" + terminal + "\",\"delta\":{\"stop_reason\":\"end_turn\"},\"error\":{\"type\":\"overloaded_error\",\"message\":\"synthetic\"}}\n\n"
			body := start + signature + usage + end
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Accept-Encoding") != "gzip" {
					t.Error("inner transport did not negotiate gzip")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Content-Encoding", "gzip")
				encoded := gzip.NewWriter(w)
				if _, err := io.WriteString(encoded, body); err != nil {
					t.Error(err)
				}
				if tc.open {
					if err := encoded.Flush(); err != nil {
						t.Error(err)
					}
					w.(http.Flusher).Flush()
					<-r.Context().Done()
				}
				if err := encoded.Close(); err != nil && r.Context().Err() == nil {
					t.Error(err)
				}
			}))
			defer upstream.Close()
			endpoint, err := url.Parse(upstream.URL + "/v1/messages")
			if err != nil {
				t.Fatal(err)
			}
			client := httpsend.NewClient()
			defer client.CloseIdleConnections()
			o := &liveMessagesTransport{inner: client.Transport, endpoint: endpoint}
			proxy := httptest.NewServer(o)
			defer proxy.Close()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, proxy.URL+"/v1/messages", strings.NewReader(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Accept-Encoding", "gzip")
			caller := &http.Client{Timeout: time.Second}
			res, err := caller.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			got, readErr := io.ReadAll(res.Body)
			closeErr := res.Body.Close()
			seen := o.snapshot()
			wantErrors, wantDeltas := 0, 1
			if terminal == "error" {
				wantErrors = 1
			}
			if terminal == "message_delta" {
				wantDeltas = 2
			}
			if readErr != nil || closeErr != nil || string(got) != body || res.Header.Get("Content-Encoding") != "" ||
				res.Header.Get("Content-Length") != "" || seen.start.withUsage != 1 || seen.delta.events != wantDeltas ||
				seen.delta.withUsage != 1 || seen.signatures != 1 || seen.streamErrors != wantErrors || seen.readError {
				t.Fatal("gzip SSE lost decoded bytes, headers, usage, signatures, errors or terminal boundary")
			}
		})
	}
}

func TestMessagesProxyRejectsRedirect(t *testing.T) {
	var escaped atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		escaped.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer other.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", other.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer upstream.Close()
	endpoint, err := url.Parse(upstream.URL + "/v1/messages")
	if err != nil {
		t.Fatal(err)
	}
	client := httpsend.NewClient()
	defer client.CloseIdleConnections()
	o := &liveMessagesTransport{inner: client.Transport, endpoint: endpoint}
	proxy := httptest.NewServer(o)
	defer proxy.Close()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, proxy.URL+"/v1/messages", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := proxy.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusBadGateway || escaped.Load() != 0 || o.snapshot().status != http.StatusTemporaryRedirect {
		t.Fatal("observer let a redirect escape its upstream request counter")
	}
}

func TestMessagesProxyStopsAtTerminalFrame(t *testing.T) {
	const body = continueNext + continueLo + continueEmpty
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w, body)
		<-r.Context().Done()
	}))
	defer upstream.Close()
	endpoint, err := url.Parse(upstream.URL + "/v1/messages")
	if err != nil {
		t.Fatal(err)
	}
	client := httpsend.NewClient()
	defer client.CloseIdleConnections()
	o := &liveMessagesTransport{inner: client.Transport, endpoint: endpoint}
	proxy := httptest.NewServer(o)
	defer proxy.Close()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, proxy.URL+"/v1/messages", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	caller := &http.Client{Timeout: time.Second}
	res, err := caller.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(res.Body)
	closeErr := res.Body.Close()
	if readErr != nil || closeErr != nil || string(got) != body || o.snapshot().readError {
		t.Fatal("Messages forwarder kept reading after a complete terminal frame")
	}
}
