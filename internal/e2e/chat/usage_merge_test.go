package chat_test

import (
	"net/http"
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
