package chat_test

import (
	"net/http"
	"testing"
)

func TestFirstContentFramePassthrough(t *testing.T) {
	const sent = "data: {\"id\":\"reply-1\",\"model\":\"upstream-model\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1}}\n\ndata: [DONE]\n\n"
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, sent) })
	w := worldOn(t, u, options{})
	r := w.call(request(true, ""))
	if r.status != http.StatusOK || string(r.body) != sent {
		t.Fatalf("status %d; passthrough bytes differ from upstream", r.status)
	}
	if u.count() != 1 {
		t.Fatalf("upstream attempts %d", u.count())
	}
	w.wantFailures()
	wantTokens(t, w.settledOnce(), tokens{in: 3, out: 1})
}
