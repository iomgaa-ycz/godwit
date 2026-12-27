package chat_test

import (
	"io"
	"net/http"
	"testing"

	"github.com/tidwall/gjson"
)

func TestQwenRejectsBrokenSecondaryChoices(t *testing.T) {
	for _, tc := range []struct {
		name, delta, finish string
		status              int
	}{
		{"upstream error", `{"content":"partial"}`, "network_error", 503},
		{"error alias", `{"content":"partial"}`, "error", 503},
		{"missing arguments", `{"tool_calls":[{"index":0,"id":"c","type":"function","function":{"name":"f"}}]}`, "tool_calls", 503},
		{"null arguments", `{"tool_calls":[{"index":0,"id":"c","type":"function","function":{"name":"f","arguments":null}}]}`, "tool_calls", 422},
		{"truncated tool", `{"tool_calls":[{"index":0,"id":"c","type":"function","function":{"name":"f"}}]}`, "length", 422},
		{"empty length", `{}`, "length", 422},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := qwenWorld(t, "dashscope.aliyuncs.com", func(rw http.ResponseWriter, _ *http.Request) {
				sse(rw, `data: {"choices":[{"index":0,"delta":{"content":"valid"},"finish_reason":"stop"},{"index":1,"delta":`+tc.delta+`,"finish_reason":"`+tc.finish+`"}],"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9}}`+"\n\n", "data: [DONE]\n\n")
			})
			rep := w.call(`{"model":"qwen3.6-plus","messages":[{"role":"user","content":"hello"}],"n":2}`)
			if rep.status != tc.status {
				t.Fatalf("status %d, want %d: %s", rep.status, tc.status, rep.body)
			}
			wantTokens(t, w.settledOnce(), tokens{in: 7, out: 2})
		})
	}
}

func TestQwenCollectionErrorRetainsDecodedUsage(t *testing.T) {
	w := qwenWorld(t, "dashscope.aliyuncs.com", func(rw http.ResponseWriter, _ *http.Request) {
		sse(rw, `data: {"choices":[{"index":0,"delta":{"content":"partial"},"finish_reason":"stop"},{"index":1,"delta":{"content":42},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9}}`+"\n\n", "data: [DONE]\n\n")
	})
	rep := w.call(`{"model":"qwen3.6-plus","messages":[{"role":"user","content":"hello"}],"n":2}`)
	if rep.status != 503 {
		t.Fatalf("status %d: %s", rep.status, rep.body)
	}
	wantTokens(t, w.settledOnce(), tokens{in: 7, out: 2})
}

func TestQwenCollectsLogprobsPerChoice(t *testing.T) {
	w := qwenWorld(t, "dashscope.aliyuncs.com", func(rw http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if !gjson.GetBytes(body, "logprobs").Bool() || gjson.GetBytes(body, "top_logprobs").Int() != 1 || !gjson.GetBytes(body, "stream").Bool() {
			t.Errorf("request changed: %s", body)
		}
		sse(rw,
			`data: {"choices":[{"index":1,"delta":{"content":"other"},"logprobs":{"content":[{"token":"other","logprob":-0.3,"bytes":null,"top_logprobs":[]}]}},{"index":0,"delta":{"content":"hello"},"logprobs":{"content":[{"token":"hello","logprob":-0.1,"bytes":[104,101,108,108,111],"top_logprobs":[{"token":"hello","logprob":-0.1,"bytes":[104,101,108,108,111]}]}]}}]}`+"\n\n",
			`data: {"choices":[{"index":0,"delta":{"content":" world"},"finish_reason":"stop","logprobs":{"content":[{"token":" world","logprob":-0.2,"bytes":[32,119,111,114,108,100],"top_logprobs":[{"token":" world","logprob":-0.2,"bytes":[32,119,111,114,108,100]}]}],"refusal":[]}},{"index":1,"delta":{},"finish_reason":"stop","logprobs":null}],"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9}}`+"\n\n", "data: [DONE]\n\n")
	})
	rep := w.call(`{"model":"qwen3.6-plus","messages":[{"role":"user","content":"hello"}],"n":2,"logprobs":true,"top_logprobs":1}`)
	if rep.status != 200 {
		t.Fatalf("status %d: %s", rep.status, rep.body)
	}
	compareQwenJSON(t, gjson.GetBytes(rep.body, "choices.0.logprobs").Raw, `{"content":[{"token":"hello","logprob":-0.1,"bytes":[104,101,108,108,111],"top_logprobs":[{"token":"hello","logprob":-0.1,"bytes":[104,101,108,108,111]}]},{"token":" world","logprob":-0.2,"bytes":[32,119,111,114,108,100],"top_logprobs":[{"token":" world","logprob":-0.2,"bytes":[32,119,111,114,108,100]}]}],"refusal":[]}`)
	compareQwenJSON(t, gjson.GetBytes(rep.body, "choices.1.logprobs").Raw, `{"content":[{"token":"other","logprob":-0.3,"bytes":null,"top_logprobs":[]}]}`)
	if gjson.GetBytes(rep.body, "choices.0.message.content").String() != "hello world" {
		t.Fatalf("lost content: %s", rep.body)
	}
	wantTokens(t, w.settledOnce(), tokens{in: 7, out: 2})
}
