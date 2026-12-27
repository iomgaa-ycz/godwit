package openaicompat

import (
	"context"
	"io"
	"net/http"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/tidwall/gjson"
)

func TestDashScopeMeasuredStructureAndRequestIsolation(t *testing.T) {
	answer := sse(
		`{"id":"synthetic","model":"qwen3.6-plus","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"thought","content":"answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20,"prompt_tokens_details":{"text_tokens":12},"completion_tokens_details":{"reasoning_tokens":5,"text_tokens":3}}}`,
		"[DONE]",
	)
	a, track := localDashAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if !gjson.GetBytes(b, "stream").Bool() || !gjson.GetBytes(b, "stream_options.include_usage").Bool() || gjson.GetBytes(b, "enable_thinking").Bool() || gjson.GetBytes(b, "top_p").Float() != 0.123 {
			t.Errorf("changed sampling/thinking or missing upstream stream: %s", b)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, answer) //nolint:errcheck,gosec
	})
	body := `{"model":"qwen3.6-plus","messages":[],"stream":false,"stream_options":{"include_usage":false},"enable_thinking":false,"top_p":0.123}`
	try := attempt(body, "qwen3.6-plus")
	rep, err := a.Send(context.Background(), call(false), try, account("https://dashscope.aliyuncs.com/compatible-mode/v1"))
	if err != nil {
		t.Fatal(err)
	}
	if string(try.Request.Body) != body {
		t.Fatal("mutated request shared with later attempts")
	}
	if rep.Stream != nil || rep.Result == nil || usageOf(rep.Result.Usage) != [4]int{12, 8, 0, 0} || rep.Result.FinishReason != "stop" {
		t.Fatalf("unexpected result: %+v", rep)
	}
	result := rep.Result.Payload.(ir.Result)
	var text, think string
	for _, part := range result.Parts {
		switch part.Kind {
		case ir.Text:
			text += part.Text
		case ir.Thinking:
			think += part.Text
		}
	}
	if text != "answer" || think != "thought" || result.Usage.Output != 8 {
		t.Fatalf("lost measured structure: %+v", result)
	}
	if track.opened.Load() != track.closed.Load() {
		t.Fatal("body leaked")
	}
}

func TestDashScopeInterleavedToolIndexes(t *testing.T) {
	answer := sse(
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"first","arguments":"{"}},{"index":1,"id":"call_b","type":"function","function":{"name":"second","arguments":"{"}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}},{"index":1,"function":{"arguments":"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":40,"completion_tokens":5,"total_tokens":45}}`,
		"[DONE]",
	)
	a, _ := localDashAdapter(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, answer) //nolint:errcheck,gosec
	})
	rep, err := a.Send(context.Background(), call(false), attempt(`{"model":"m","messages":[],"parallel_tool_calls":true}`, "m"), account("https://dashscope.aliyuncs.com/v1"))
	if err != nil {
		t.Fatal(err)
	}
	r := rep.Result.Payload.(ir.Result)
	if len(r.Parts) != 2 {
		t.Fatalf("split parallel calls into %d parts: %+v", len(r.Parts), r.Parts)
	}
	for i, part := range r.Parts {
		names := []string{"first", "second"}
		ids := []string{"call_a", "call_b"}
		if part.Kind != ir.ToolCall || part.ID != ids[i] || part.Name != names[i] || string(part.Args) != "{}" || part.ArgsForm != ir.ArgsString {
			t.Fatalf("broken parallel call: %+v", part)
		}
	}
	if rep.Result.FinishReason != "tool_calls" || usageOf(rep.Result.Usage) != [4]int{40, 5, 0, 0} {
		t.Fatalf("lost finish/usage: %+v", rep.Result)
	}
}
