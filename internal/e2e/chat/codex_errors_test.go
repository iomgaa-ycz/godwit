package chat_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestCodexErrorsUseChatEncoding(t *testing.T) {
	for _, upstreamStream := range []bool{false, true} {
		for _, callerStream := range []bool{false, true} {
			name := "http"
			if upstreamStream {
				name = "sse"
			}
			if callerStream {
				name += "-chat-stream"
			} else {
				name += "-chat-whole"
			}
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				s, n := codexServer(t, func(w http.ResponseWriter, _ *http.Request, _ int32) {
					if upstreamStream {
						sse(w, "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"context_length_exceeded\",\"message\":\"too long\"}},\"responses_private_marker\":true}\n\n")
						return
					}
					w.WriteHeader(400)
					_, _ = io.WriteString(w, `{"error":{"code":"context_length_exceeded","message":"too long"},"responses_private_marker":true}`)
				})
				w := newWorld(t, codexOptions(t, dir, codexAccount(t, dir, s.URL, true)))
				got := w.call(request(callerStream, ""))
				if got.status != 400 || n.Load() != 1 || gjson.GetBytes(got.body, "error.code").String() != "context_length_exceeded" || strings.Contains(string(got.body), "responses_private_marker") {
					t.Fatal("Responses error was not rebuilt as Chat", got.status, n.Load())
				}
			})
		}
	}
}
