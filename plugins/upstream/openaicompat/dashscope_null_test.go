package openaicompat

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/tidwall/gjson"
)

func TestDashScopeToolArgumentForms(t *testing.T) {
	for _, tc := range []struct {
		name, initial, later, raw string
		form                      ir.ArgsForm
	}{
		{"null", `,"arguments":null`, `,"arguments":null`, "null", ir.ArgsNull},
		{"absent", "", "", "", ir.ArgsAbsent},
		{"null then string", `,"arguments":null`, `,"arguments":"{}"`, `"{}"`, ir.ArgsString},
		{"string then null", `,"arguments":"{}"`, `,"arguments":null`, `"{}"`, ir.ArgsString},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer := sse(
				`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"noop"`+tc.initial+`}}]}}]}`,
				`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{`+strings.TrimPrefix(tc.later, ",")+`}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9}}`,
				"[DONE]",
			)
			a, _ := localDashAdapter(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, answer) //nolint:errcheck,gosec
			})
			rep, err := a.Send(context.Background(), call(false), attempt(`{"model":"m","messages":[]}`, "m"), account("https://dashscope.aliyuncs.com/v1"))
			if err != nil {
				t.Fatal(err)
			}
			r := rep.Result.Payload.(ir.Result)
			if len(r.Parts) != 1 || r.Parts[0].ArgsForm != tc.form {
				t.Fatalf("wrong argument form: %+v", r.Parts)
			}
			if got := gjson.GetBytes(rep.Result.Raw, "choices.0.message.tool_calls.0.function.arguments").Raw; got != tc.raw {
				t.Fatalf("raw argument %q, want %q", got, tc.raw)
			}
		})
	}
}
