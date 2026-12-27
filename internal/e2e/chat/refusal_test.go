package chat_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
)

func TestRefusalStreamingAndWholeFailover(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "whole", true: "stream"}[stream], func(t *testing.T) {
			const refusedWhole = `{"id":"refused","model":"claude-x","choices":[{"index":0,"message":{"role":"assistant","reasoning_content":"discarded"},"finish_reason":"content_filter"}]}`
			const refusedStream = "data: {\"id\":\"refused\",\"model\":\"claude-x\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"discarded\"}}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"content_filter\"}]}\n\ndata: [DONE]\n\n"
			const winnerWhole = `{"id":"winner","model":"claude-x","choices":[{"index":0,"message":{"role":"assistant","content":"answer"},"finish_reason":"stop"}]}`
			const winnerStream = "data: {\"id\":\"winner\",\"model\":\"claude-x\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
			first := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				if stream {
					sse(w, refusedStream)
				} else {
					jsonReply(w, 200, refusedWhole)
				}
			})
			second := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				if stream {
					sse(w, winnerStream)
				} else {
					jsonReply(w, 200, winnerWhole)
				}
			})
			a1, a2 := account1("a1", first.base(), upKey), account1("a2", second.base(), upKey)
			a1.UpstreamNames = map[string]string{model: "claude-x"}
			a2.UpstreamNames = map[string]string{model: "claude-x"}
			w := worldOn(t, first, options{accounts: []account.Account{a1, a2}})
			got := w.call(request(stream, ""))
			want := winnerWhole
			if stream {
				want = winnerStream
			}
			if got.status != 200 || string(got.body) != want || first.count() != 1 || second.count() != 1 {
				t.Fatalf("status=%d first=%d second=%d; winner response changed", got.status, first.count(), second.count())
			}
			if strings.Contains(string(got.body), "discarded") {
				t.Fatal("rejected thinking reached caller")
			}
			w.wantFailures()
		})
	}
}

func TestRefusalAllAccountsReturn400(t *testing.T) {
	const failure = `{"error":{"code":"content_filter","message":"filtered"}}`
	first := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { jsonReply(w, 400, failure) })
	second := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Retry-After", "60")
		w.Header().Set("X-Upstream-Request-Id", "refusal-last")
		jsonReply(w, 400, failure)
	})
	w := worldOn(t, first, options{accounts: []account.Account{account1("a1", first.base(), upKey), account1("a2", second.base(), upKey)}})
	got := w.call(request(false, ""))
	if got.status != 400 || string(got.body) != failure || first.count() != 1 || second.count() != 1 || got.header.Get("Retry-After") != "" {
		t.Fatalf("status=%d first=%d second=%d retry_after=%q; refusal response changed", got.status, first.count(), second.count(), got.header.Get("Retry-After"))
	}
	if got.header.Get("X-Upstream-Request-Id") != "refusal-last" {
		t.Fatal("last refusal's request ID was not forwarded")
	}
	w.wantFailures("request_rejected")
}
