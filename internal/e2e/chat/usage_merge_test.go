package chat_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestStreamUsageMergeMeterAndPassthrough(t *testing.T) {
	const first = `data: {"id":"usage-merge","choices":[{"index":0,"delta":{"role":"assistant","content":"hello"}}],"usage":{"prompt_tokens":1000,"completion_tokens":1,"prompt_tokens_details":{"cached_tokens":800}}}` + "\n\n"
	const finish = `data: {"id":"usage-merge","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"
	const last = `data: {"id":"usage-merge","choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":50}}` + "\n\n"
	const sent = first + finish + last + "data: [DONE]\n\n"
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, sent) })
	w := worldOn(t, u, options{})
	r := w.call(request(true, `,"stream_options":{"include_usage":true}`))
	if r.status != http.StatusOK || string(r.body) != sent {
		t.Fatalf("status %d; body %s, want the upstream's frames", r.status, r.body)
	}
	var lastUsage string
	for _, f := range frames(r.body) {
		data := strings.TrimSpace(strings.TrimPrefix(f, "data: "))
		if gjson.Get(data, "usage").Exists() {
			lastUsage = data
		}
	}
	if got := "data: " + lastUsage + "\n\n"; got != last ||
		gjson.Get(lastUsage, "usage.prompt_tokens").Int() != 1000 ||
		gjson.Get(lastUsage, "usage.completion_tokens").Int() != 50 {
		t.Fatalf("last usage frame %q, want raw prompt 1000 and completion 50", lastUsage)
	}
	if u.count() != 1 {
		t.Fatalf("upstream requests %d, want 1", u.count())
	}

	wantTokens(t, w.settledOnce(), tokens{in: 200, out: 50, cacheRead: 800, cacheWrite: 0})
	w.wantFailures()
}

func TestCacheWrite1hReachesTheMeterOnly(t *testing.T) {
	const split = `"cache_creation_input_tokens":2,"cache_creation":{"ephemeral_5m_input_tokens":1,"ephemeral_1h_input_tokens":1}`
	claude := slices.Clone(msgFrames)
	claude[0] = strings.Replace(claude[0], `"cache_creation_input_tokens":2`, split, 1)
	const usage = `"usage":{"prompt_tokens":17,"completion_tokens":20,"cache_read_input_tokens":3,` + split + `}`
	const relayed = `data: {"id":"relay","choices":[{"index":0,"delta":{"role":"assistant","content":"hello"},"finish_reason":"stop"}]}` + "\n\n" +
		`data: {"id":"relay","choices":[],` + usage + `}` + "\n\ndata: [DONE]\n\n"
	const relayedWhole = `{"id":"relay","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],` + usage + `}`
	want := tokens{in: 12, out: 20, cacheRead: 3, cacheWrite: 2, cacheWrite1h: 1}
	for _, stream := range []bool{true, false} {
		name := map[bool]string{true: "/stream", false: "/whole"}[stream]
		t.Run("messages passthrough"+name, func(t *testing.T) {
			w := messagesWorld(t, options{}, messagesAccount("m1", messagesUp(t, streaming(claude...)).srv.URL))
			got := w.messages(stream, claudeHeaders)
			if stream && string(got.body) != sseJoin(claude...) {
				t.Fatalf("stream not passed through byte for byte: %q", got.body)
			}
			if !stream {
				jsonEqual(t, got.body, strings.Replace(msgWhole, `"cache_creation_input_tokens":2`, split, 1))
			}
			wantTokens(t, w.settledOnce(), want)
		})
		t.Run("chat over messages"+name, func(t *testing.T) {
			s, _ := anthropicServer(t, sseJoin(claude...))
			w := newWorld(t, anthropicOptions(anthropicAccount("a1", s)))
			got := w.call(request(stream, `,"stream_options":{"include_usage":true}`))
			if got.status != http.StatusOK || !strings.Contains(string(got.body), `"cache_write_tokens":2`) || strings.Contains(string(got.body), "1h") {
				t.Fatalf("status %d body %s", got.status, got.body)
			}
			wantTokens(t, w.settledOnce(), want)
		})
		t.Run("openai-compat relay"+name, func(t *testing.T) {
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				if stream {
					sse(w, relayed)
					return
				}
				jsonReply(w, http.StatusOK, relayedWhole)
			})
			w := worldOn(t, u, options{})
			got := w.call(request(stream, `,"stream_options":{"include_usage":true}`))
			if sent := map[bool]string{true: relayed, false: relayedWhole}[stream]; string(got.body) != sent {
				t.Fatalf("body %s, want %s", got.body, sent)
			}
			wantTokens(t, w.settledOnce(), want)
		})
	}
}
