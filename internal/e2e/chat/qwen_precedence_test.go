package chat_test

import (
	"net/http"
	"sync/atomic"
	"testing"
)

func TestQwenMixedChoiceFailurePrecedence(t *testing.T) {
	nullTool := `{"tool_calls":[{"index":0,"id":"c","type":"function","function":{"name":"f","arguments":null}}]}`
	for _, tc := range []struct {
		name, primary, finish, secondary, secondaryFinish string
		thirdError                                        bool
	}{
		{"primary network error", `{"content":"partial"}`, "network_error", nullTool, "tool_calls", false},
		{"primary error alias", `{"content":"partial"}`, "error", nullTool, "tool_calls", false},
		{"primary error before empty length", `{"content":"partial"}`, "network_error", `{}`, "length", false},
		{"primary incomplete before null", `{"tool_calls":[{"index":0,"id":"c","type":"function","function":{"name":"f"}}]}`, "tool_calls", nullTool, "tool_calls", false},
		{"third choice error before null", `{"content":"valid"}`, "stop", nullTool, "tool_calls", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			w := qwenWorld(t, "dashscope.aliyuncs.com", func(rw http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				choices := `{"index":0,"delta":` + tc.primary + `,"finish_reason":"` + tc.finish + `"},{"index":1,"delta":` + tc.secondary + `,"finish_reason":"` + tc.secondaryFinish + `"}`
				if tc.thirdError {
					choices += `,{"index":2,"delta":{"content":"partial"},"finish_reason":"network_error"}`
				}
				sse(rw, `data: {"choices":[`+choices+`],"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9}}`+"\n\n", "data: [DONE]\n\n")
			})
			rep := w.call(`{"model":"qwen3.6-plus","messages":[{"role":"user","content":"hello"}],"n":3}`)
			if rep.status != 503 {
				t.Fatalf("status %d, want 503: %s", rep.status, rep.body)
			}
			wantTokens(t, w.settledOnce(), tokens{in: 7, out: 2})
			if !tc.thirdError && calls.Load() != 1 {
				t.Fatalf("primary completion changed its non-retrying path: %d calls", calls.Load())
			}
			if tc.thirdError && calls.Load() <= 1 {
				t.Fatal("secondary upstream error did not enter the existing transient retry path")
			}
			recorded := w.m.snapshot().recorded
			if len(recorded) != int(calls.Load()) {
				t.Fatalf("lost measured attempt usage: %d records for %d calls", len(recorded), calls.Load())
			}
			for _, usage := range recorded {
				wantTokens(t, usage, tokens{in: 7, out: 2})
			}
		})
	}
}
