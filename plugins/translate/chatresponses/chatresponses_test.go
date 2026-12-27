package chatresponses

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

func render(t *testing.T, r *ir.Request) gjson.Result {
	t.Helper()
	b, err := (translator{}).Request(context.Background(), nil, &contract.Attempt{Request: contract.AttemptRequest{IR: r}, Target: contract.Target{Model: "routed"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return gjson.ParseBytes(b)
}

func TestMapping(t *testing.T) {
	no := false
	r := &ir.Request{System: "system\n\ndeveloper", CacheKey: "cache", Effort: "xhigh", Parallel: &no, ToolChoice: "name:a.b", Tools: []ir.Tool{{Name: "a.b", Description: "desc", Strict: true}}, Messages: []ir.Message{
		{Role: "user", Parts: []ir.Part{{Kind: ir.Text, Text: "hello"}, {Kind: ir.Image, URL: "https://example.test/im"}, {Kind: ir.Image, MediaType: "image/png", Data: "aW0="}}},
		{Role: "assistant", Parts: []ir.Part{{Kind: ir.Text, Text: "answer"}, {Kind: ir.ToolCall, ID: "c", Name: "a.b", Args: json.RawMessage(`{"x":1}`)}}},
		{Role: "user", Parts: []ir.Part{{Kind: ir.ToolResult, CallID: "c", Text: "result", Images: []ir.Part{{URL: "https://example.test/tool"}}}}},
	}}
	out := render(t, r)
	for path, want := range map[string]string{"model": "routed", "instructions": r.System, "reasoning.effort": "xhigh", "prompt_cache_key": "cache", "tool_choice.type": "function", "tool_choice.name": "a_b_2e7336dc", "tools.0.type": "function", "tools.0.name": "a_b_2e7336dc", "tools.0.description": "desc", "input.0.role": "user", "input.0.content.0.type": "input_text", "input.0.content.1.type": "input_image", "input.0.content.1.detail": "auto", "input.0.content.2.image_url": "data:image/png;base64,aW0=", "input.1.content.0.type": "output_text", "input.2.type": "function_call", "input.2.call_id": "c", "input.2.arguments": `{"x":1}`, "input.3.type": "function_call_output", "input.3.output.0.text": "result", "input.3.output.1.image_url": "https://example.test/tool"} {
		if got := out.Get(path).String(); got != want {
			t.Errorf("%s = %q want %q", path, got, want)
		}
	}
	if !out.Get("tools.0.strict").Bool() || out.Get("parallel_tool_calls").Bool() || out.Get("tools.0.parameters.type").String() != "object" {
		t.Fatal(out.Raw)
	}
	for _, choice := range []string{"auto", "none", "required", ""} {
		r.ToolChoice = choice
		o := render(t, r)
		if choice == "" {
			if o.Get("tool_choice").Exists() {
				t.Fatal(o.Raw)
			}
		} else if o.Get("tool_choice").String() != choice {
			t.Fatal(o.Raw)
		}
	}
	r.Tools = nil
	if render(t, r).Get("parallel_tool_calls").Exists() {
		t.Fatal("parallel calls without tools")
	}
}

func TestFormats(t *testing.T) {
	for _, tc := range []struct {
		format, want string
		absent       bool
	}{
		{`{"type":"text"}`, "", true},
		{`{"type":"json_object"}`, "json_object", false},
		{`{"type":"json_schema","json_schema":{}}`, "json_object", false},
		{`{"type":"json_schema","json_schema":{"schema":{"type":"object"}}}`, "json_schema", false},
	} {
		r := &ir.Request{Format: json.RawMessage(tc.format)}
		o := render(t, r)
		if tc.absent {
			if o.Get("text").Exists() {
				t.Fatal(o.Raw)
			}
		} else if o.Get("text.format.type").String() != tc.want {
			t.Fatal(o.Raw)
		}
		if tc.want == "json_schema" {
			if o.Get("text.format.name").String() != "response" || o.Get("text.format.strict").Exists() || o.Get("text.format.description").Exists() {
				t.Fatal(o.Raw)
			}
		}
	}
	o := render(t, &ir.Request{Format: json.RawMessage(`{"type":"json_schema","json_schema":{"schema":{"type":"object"},"name":"custom","strict":false,"description":"d"}}`)})
	if o.Get("text.format.name").String() != "custom" || o.Get("text.format.description").String() != "d" || !o.Get("text.format.strict").Exists() {
		t.Fatal(o.Raw)
	}
}

func TestIDsArgumentsAndHistory(t *testing.T) {
	long := strings.Repeat("a", 65)
	if got := callID(long, 0); got != "635361c48bb9eab14198e76ea8ab7f1a41685d6ad62aa9146d301d4f17eb0ae0" {
		t.Fatalf("hash %s", got)
	}
	for _, tc := range []struct{ in, want string }{{"", "{}"}, {"null", "{}"}, {`""`, "{}"}, {`{"a":1}`, `{"a":1}`}, {`[1]`, `{"input":"[1]"}`}, {`"foo"`, `{"input":"\"foo\""}`}} {
		if got := arguments(ir.Part{Args: json.RawMessage(tc.in)}); got != tc.want {
			t.Errorf("%q = %q want %q", tc.in, got, tc.want)
		}
	}
	r := &ir.Request{Messages: []ir.Message{
		{Role: "assistant", Parts: []ir.Part{{Kind: ir.ToolCall, ID: long, Name: "tool"}, {Kind: ir.ToolCall, Name: "tool"}, {Kind: ir.ToolCall, ID: "missing", Name: "tool"}}},
		{Role: "user", Parts: []ir.Part{{Kind: ir.ToolResult, CallID: long, Text: "first"}, {Kind: ir.ToolResult, CallID: long, Text: "second"}, {Kind: ir.ToolResult, Text: "unnamed result"}, {Kind: ir.ToolResult, CallID: "orphan", Name: "stray", Text: strings.Repeat("中", 16001)}}},
	}}
	a := render(t, r).Get("input").Array()
	if len(a) != 7 {
		t.Fatalf("items %d %v", len(a), a)
	}
	if a[0].Get("call_id").String() != a[4].Get("call_id").String() || a[1].Get("call_id").String() != a[5].Get("call_id").String() {
		t.Fatal("unpaired IDs")
	}
	if !strings.Contains(a[3].Get("output").String(), "unavailable") || a[4].Get("output").String() != "first" {
		t.Fatal(a)
	}
	text := a[6].Get("content.0.text").String()
	if !strings.Contains(text, "stray result; call_id=orphan") || strings.Count(text, "中") != 16000 {
		t.Fatalf("orphan length %d", len(text))
	}
}

func TestDegradeAndDrop(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	r := &ir.Request{Messages: []ir.Message{{Role: "assistant", Parts: []ir.Part{{Kind: ir.Thinking, Text: "secret thought"}, {Kind: ir.Image, URL: "ignored"}, {Kind: ir.Text, Text: "  "}, {Kind: ir.File, MediaType: "text/plain", URL: "file://test"}}}}, Extra: map[string]json.RawMessage{}}
	fields := []string{"max_tokens", "max_completion_tokens", "temperature", "top_p", "stop", "seed", "presence_penalty", "frequency_penalty", "user", "store", "metadata", "service_tier", "stream_options", "web_search_options"}
	for _, f := range fields {
		r.Extra[f] = json.RawMessage(`1`)
	}
	r.Extra["unknown"] = json.RawMessage(`true`)
	o := render(t, r)
	if o.Get("input.#").Int() != 1 || o.Get("input.0.content.#").Int() != 1 || o.Get("input.0.content.0.text").String() != "[attachment text/plain: file://test]" {
		t.Fatal(o.Raw)
	}
	for _, f := range fields {
		if o.Get(f).Exists() || !strings.Contains(logs.String(), "field="+f) {
			t.Errorf("drop %s body=%s log=%s", f, o.Raw, logs.String())
		}
	}
	if o.Get("unknown").Exists() {
		t.Fatal(o.Raw)
	}
	logs.Reset()
	logDropped(context.Background(), &ir.Request{MaxTokens: 42}, []byte(`{"max_completion_tokens":42}`))
	if !strings.Contains(logs.String(), "field=max_completion_tokens") || strings.Contains(logs.String(), "field=max_tokens") {
		t.Fatal("token limit spelling was lost in dropped-field diagnostics")
	}
}

func TestUnsupportedOrderAndCollisions(t *testing.T) {
	r := &ir.Request{Extra: map[string]json.RawMessage{"n": []byte(`2`), "logprobs": []byte(`true`), "top_logprobs": []byte(`null`), "logit_bias": []byte(`{"1":1}`), "modalities": []byte(`["audio"]`), "audio": []byte(`null`)}, Tools: []ir.Tool{{Name: "a.b"}, {Name: "a_b_2e7336dc"}}}
	for _, f := range []string{"n", "logprobs", "top_logprobs", "logit_bias", "modalities", "audio", "tools"} {
		_, err := (translator{}).Request(context.Background(), nil, &contract.Attempt{Request: contract.AttemptRequest{IR: r}}, nil)
		var u *contract.Unsupported
		if !errors.As(err, &u) || u.Feature != f {
			t.Fatalf("want %s got %v", f, err)
		}
		delete(r.Extra, f)
	}
	r.Tools = []ir.Tool{{Name: "a.b"}}
	r.Messages = []ir.Message{{Parts: []ir.Part{{Kind: ir.ToolCall, Name: "a_b_2e7336dc"}}}}
	if _, err := names(r); err == nil {
		t.Fatal("history-only collision accepted")
	}
	r.Messages = nil
	r.ToolChoice = "name:a_b_2e7336dc"
	if _, err := names(r); err == nil {
		t.Fatal("choice-only collision accepted")
	}
	r.ToolChoice = ""
	r.Tools = []ir.Tool{{Name: "valid_Name-1"}}
	if wireName(r.Tools[0].Name) != "valid_Name-1" || len(wireName(strings.Repeat("z", 70))) != 64 {
		t.Fatal("names")
	}
}

func TestResponseIR(t *testing.T) {
	tr := responseTranslator{}
	evs, err := tr.Event(context.Background(), contract.Event{Class: contract.EventEnd, Payload: ir.Event{Kind: ir.KStop}, Raw: []byte("raw"), Protocol: "p"})
	if err != nil || len(evs) != 1 || len(evs[0].Raw) != 0 || evs[0].Protocol != "" || evs[0].Class != contract.EventEnd {
		t.Fatal(evs, err)
	}
	r, err := tr.Result(context.Background(), &contract.Result{Payload: ir.Result{}, Raw: []byte("raw"), Protocol: "p"})
	if err != nil || r.Protocol != "" || len(r.Raw) != 0 {
		t.Fatal(r, err)
	}
	if _, err := tr.Event(context.Background(), contract.Event{}); err == nil {
		t.Fatal("bad event accepted")
	}
	if _, err := tr.Result(context.Background(), nil); err == nil {
		t.Fatal("nil result accepted")
	}
}
