package chat_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

func TestQwenToolNullFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name, initial, later string
		status               int
		outcome              contract.OutcomeKind
	}{
		{"null", `,"arguments":null`, `,"arguments":null`, 422, contract.OutcomeResultInvalid},
		{"absent", "", "", 503, contract.OutcomeExhausted},
		{"null then string", `,"arguments":null`, `,"arguments":"{}"`, 200, contract.OutcomeSuccess},
		{"string then null", `,"arguments":"{}"`, `,"arguments":null`, 200, contract.OutcomeSuccess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := qwenWorld(t, "dashscope.aliyuncs.com", func(rw http.ResponseWriter, _ *http.Request) {
				sse(rw,
					`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"noop"`+tc.initial+`}}]}}]}`+"\n\n",
					`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{`+strings.TrimPrefix(tc.later, ",")+`}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9}}`+"\n\n",
					"data: [DONE]\n\n",
				)
			})
			rep := w.call(`{"model":"qwen3.6-plus","messages":[{"role":"user","content":"hello"}],"tools":[{"type":"function","function":{"name":"noop","parameters":{"type":"object"}}}]}`)
			if rep.status != tc.status {
				t.Fatalf("status %d, want %d: %s", rep.status, tc.status, rep.body)
			}
			if tc.outcome == contract.OutcomeSuccess {
				if gjson.GetBytes(rep.body, "choices.0.message.tool_calls.0.function.arguments").String() != "{}" {
					t.Fatalf("lost string arguments: %s", rep.body)
				}
				if failures := w.failures(); len(failures) != 0 {
					t.Fatalf("unexpected failure: %+v", failures)
				}
			} else {
				w.wantFailures(tc.outcome)
				if tc.status == 422 && !strings.Contains(string(rep.body), "tool_arguments_null") {
					t.Fatalf("lost null failure reason: %s", rep.body)
				}
			}
		})
	}
}
