package chatanthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"reflect"
	"strings"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

func translated(t *testing.T, r *ir.Request, model string) gjson.Result {
	t.Helper()
	b, err := (translator{}).Request(context.Background(), nil, &contract.Attempt{
		Target: contract.Target{Model: model}, Request: contract.AttemptRequest{IR: r},
	}, []byte(`{"model":"body-must-not-be-read","n":9}`))
	if err != nil {
		t.Fatalf("translate request: %v", err)
	}
	if !json.Valid(b) {
		t.Fatal("request is not JSON")
	}
	return gjson.ParseBytes(b)
}

func equalJSON(t *testing.T, got gjson.Result, want string) {
	t.Helper()
	var expected any
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatalf("invalid expected JSON: %v", err)
	}
	if !reflect.DeepEqual(got.Value(), expected) {
		t.Errorf("JSON mismatch at assertion: got %s; want %s", got.Raw, want)
	}
}

func absent(t *testing.T, body gjson.Result, fields ...string) {
	t.Helper()
	for _, field := range fields {
		if body.Get(field).Exists() {
			t.Errorf("unexpected field %s", field)
		}
	}
}

func TestRequestSystemAndMessages(t *testing.T) {
	r := &ir.Request{
		Model: "caller-alias", System: "System instructions.\n\nDeveloper instructions.", Stream: true,
		Messages: []ir.Message{
			{Role: "user", Parts: []ir.Part{{Kind: ir.Text, Text: "first"}, {Kind: ir.Text, Text: " \t\n"}}},
			{Role: "user", Parts: []ir.Part{{Kind: ir.Text, Text: "second"}}},
			{Role: "assistant", Parts: []ir.Part{{Kind: ir.Thinking, Text: "unsigned"}, {Kind: ir.Text, Text: "answer"}}},
			{Role: "assistant", Parts: []ir.Part{{Kind: ir.Thinking, Text: "unsigned only"}}},
			{Role: "tool", Parts: []ir.Part{{Kind: ir.Text, Text: "next"}}},
		},
	}
	before, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	body := translated(t, r, "claude-sonnet-4-5")
	equalJSON(t, body.Get("system"), `[{"type":"text","text":"System instructions.\n\nDeveloper instructions.","cache_control":{"type":"ephemeral"}}]`)
	equalJSON(t, body.Get("messages"), `[
  {"role":"user","content":[{"type":"text","text":"first"},{"type":"text","text":"second"}]},
  {"role":"assistant","content":[{"type":"text","text":"answer"}]},
  {"role":"user","content":[{"type":"text","text":"next","cache_control":{"type":"ephemeral"}}]}
 ]`)
	if body.Get("model").String() != "claude-sonnet-4-5" || !body.Get("stream").Bool() {
		t.Error("target model or stream lost")
	}
	after, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("translation modified shared request IR")
	}
}

func TestRequestImagesAndAttachments(t *testing.T) {
	r := &ir.Request{Messages: []ir.Message{{Role: "user", Parts: []ir.Part{
		{Kind: ir.Image, MediaType: "image/png", Data: "aW1hZ2U="},
		{Kind: ir.Image, URL: "https://example.com/image.png"},
		{Kind: ir.File, MediaType: "application/pdf", URL: "https://example.com/manual.pdf"},
		{Kind: ir.File, MediaType: "text/plain", Data: "ZmlsZQ=="},
	}}}}
	body := translated(t, r, "messages-model")
	equalJSON(t, body.Get("messages.0.content"), `[
 {"type":"image","source":{"type":"base64","media_type":"image/png","data":"aW1hZ2U="}},
 {"type":"image","source":{"type":"url","url":"https://example.com/image.png"}},
 {"type":"text","text":"[attachment application/pdf: https://example.com/manual.pdf]"},
 {"type":"text","text":"[attachment text/plain]","cache_control":{"type":"ephemeral"}}
 ]`)
}

func TestRequestToolChoices(t *testing.T) {
	for _, tc := range []struct {
		name, choice, want string
		parallel           *bool
	}{
		{name: "default"},
		{name: "auto", choice: "auto"},
		{name: "required", choice: "required", want: `{"type":"any"}`},
		{name: "none", choice: "none", want: `{"type":"none"}`},
		{name: "named", choice: "name:Exact.Tool", want: `{"type":"tool","name":"Exact.Tool"}`},
		{name: "auto serial", choice: "auto", parallel: boolPtr(false), want: `{"type":"auto","disable_parallel_tool_use":true}`},
		{name: "default serial", parallel: boolPtr(false), want: `{"type":"auto","disable_parallel_tool_use":true}`},
		{name: "required serial", choice: "required", parallel: boolPtr(false), want: `{"type":"any","disable_parallel_tool_use":true}`},
		{name: "none serial", choice: "none", parallel: boolPtr(false), want: `{"type":"none"}`},
		{name: "named serial", choice: "name:Exact.Tool", parallel: boolPtr(false), want: `{"type":"tool","name":"Exact.Tool","disable_parallel_tool_use":true}`},
		{name: "auto parallel", choice: "auto", parallel: boolPtr(true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &ir.Request{Tools: []ir.Tool{{Name: "Exact.Tool", Description: "Runs the function."}}, ToolChoice: tc.choice, Parallel: tc.parallel}
			body := translated(t, r, "messages-model")
			equalJSON(t, body.Get("tools.0.input_schema"), `{"type":"object","properties":{}}`)
			if body.Get("tools.0.name").String() != "Exact.Tool" || body.Get("tools.0.description").String() != "Runs the function." {
				t.Error("tool name or description altered")
			}
			if tc.want == "" {
				absent(t, body, "tool_choice")
			} else {
				equalJSON(t, body.Get("tool_choice"), tc.want)
			}
		})
	}
	body := translated(t, &ir.Request{ToolChoice: "required", Parallel: boolPtr(false)}, "messages-model")
	absent(t, body, "tools", "tool_choice")
}

func boolPtr(v bool) *bool        { return &v }
func floatPtr(v float64) *float64 { return &v }

func TestRequestToolCallIDs(t *testing.T) {
	for _, tc := range []struct{ id, want string }{
		{"call_ABC-123", "call_ABC-123"},
		{"Bash:0#x", "mp_QmFzaDowI3g"},
		{"mp_call", "mp_bXBfY2FsbA"},
		{"", ""},
	} {
		t.Run(tc.id, func(t *testing.T) {
			r := &ir.Request{Messages: []ir.Message{
				{Role: "assistant", Parts: []ir.Part{{Kind: ir.ToolCall, ID: tc.id, Name: "f"}}},
				{Role: "user", Parts: []ir.Part{{Kind: ir.ToolResult, CallID: tc.id, Text: "ok"}}},
			}}
			b := translated(t, r, "messages-model")
			if b.Get("messages.0.content.0.id").String() != tc.want || b.Get("messages.1.content.0.tool_use_id").String() != tc.want {
				t.Error("call and result IDs do not match fixed expected encoding")
			}
			equalJSON(t, b.Get("messages.0.content.0.input"), `{}`)
		})
	}
}

func TestRequestPairToolBlocks(t *testing.T) {
	for _, tc := range []struct {
		name     string
		messages []ir.Message
		want     string
	}{
		{name: "missing result at end", messages: []ir.Message{
			{Role: "assistant", Parts: []ir.Part{{Kind: ir.ToolCall, ID: "c", Name: "f", Args: json.RawMessage(`{"x":1}`)}}},
		}, want: `[
   {"role":"assistant","content":[{"type":"tool_use","id":"c","name":"f","input":{"x":1}}]},
   {"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":"[The result of this tool call is unavailable: the turn was interrupted.]","is_error":true,"cache_control":{"type":"ephemeral"}}]}
  ]`},
		{name: "missing result before text", messages: []ir.Message{
			{Role: "assistant", Parts: []ir.Part{{Kind: ir.ToolCall, ID: "c", Name: "f"}}},
			{Role: "user", Parts: []ir.Part{{Kind: ir.Text, Text: "continue"}}},
		}, want: `[
   {"role":"assistant","content":[{"type":"tool_use","id":"c","name":"f","input":{}}]},
   {"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":"[The result of this tool call is unavailable: the turn was interrupted.]","is_error":true},{"type":"text","text":"continue","cache_control":{"type":"ephemeral"}}]}
  ]`},
		{name: "orphan text", messages: []ir.Message{{Role: "user", Parts: []ir.Part{{Kind: ir.ToolResult, CallID: "gone", Text: "kept"}}}}, want: `[
   {"role":"user","content":[{"type":"text","text":"kept","cache_control":{"type":"ephemeral"}}]}
  ]`},
		{name: "empty orphan", messages: []ir.Message{{Role: "user", Parts: []ir.Part{{Kind: ir.ToolResult, CallID: "gone", Text: " "}}}}, want: `[
   {"role":"user","content":[{"type":"text","text":"Tool result received.","cache_control":{"type":"ephemeral"}}]}
  ]`},
		{name: "duplicate result", messages: []ir.Message{
			{Role: "assistant", Parts: []ir.Part{{Kind: ir.ToolCall, ID: "c", Name: "f"}}},
			{Role: "user", Parts: []ir.Part{{Kind: ir.ToolResult, CallID: "c", Text: "first"}, {Kind: ir.ToolResult, CallID: "c", Text: "second"}}},
		}, want: `[
   {"role":"assistant","content":[{"type":"tool_use","id":"c","name":"f","input":{}}]},
   {"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":"first","cache_control":{"type":"ephemeral"}}]}
  ]`},
		{name: "orphan images", messages: []ir.Message{{Role: "user", Parts: []ir.Part{{Kind: ir.ToolResult, CallID: "gone", Text: "kept", Images: []ir.Part{{Kind: ir.Image, URL: "https://example.com/image.png"}}}}}}, want: `[
   {"role":"user","content":[{"type":"text","text":"kept"},{"type":"image","source":{"type":"url","url":"https://example.com/image.png"},"cache_control":{"type":"ephemeral"}}]}
  ]`},
		{name: "results precede user text", messages: []ir.Message{
			{Role: "assistant", Parts: []ir.Part{{Kind: ir.ToolCall, ID: "c", Name: "f"}}},
			{Role: "user", Parts: []ir.Part{{Kind: ir.Text, Text: "after"}, {Kind: ir.ToolResult, CallID: "c", Text: "ok"}}},
		}, want: `[
   {"role":"assistant","content":[{"type":"tool_use","id":"c","name":"f","input":{}}]},
   {"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":"ok"},{"type":"text","text":"after","cache_control":{"type":"ephemeral"}}]}
  ]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := translated(t, &ir.Request{Messages: tc.messages}, "messages-model")
			equalJSON(t, b.Get("messages"), tc.want)
		})
	}
}

func TestRequestToolResultImages(t *testing.T) {
	r := &ir.Request{Messages: []ir.Message{
		{Role: "assistant", Parts: []ir.Part{{Kind: ir.ToolCall, ID: "c", Name: "f"}}},
		{Role: "user", Parts: []ir.Part{{Kind: ir.ToolResult, CallID: "c", Text: "picture", Images: []ir.Part{{Kind: ir.Image, MediaType: "image/png", Data: "aW1n"}}}}},
	}}
	b := translated(t, r, "messages-model")
	equalJSON(t, b.Get("messages.1.content.0.content"), `[{"type":"text","text":"picture"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"aW1n"}}]`)
}

func TestRequestCacheBreakpoints(t *testing.T) {
	for _, system := range []string{"instructions", ""} {
		t.Run(system, func(t *testing.T) {
			r := &ir.Request{System: system, Tools: []ir.Tool{{Name: "first"}, {Name: "last"}}, Messages: []ir.Message{
				{Role: "user", Parts: []ir.Part{{Kind: ir.Text, Text: "old"}}},
				{Role: "assistant", Parts: []ir.Part{{Kind: ir.Text, Text: "last text"}, {Kind: ir.Thinking, Text: "unsigned"}}},
			}}
			b := translated(t, r, "messages-model")
			if b.Get("messages.1.content.0.cache_control.type").String() != "ephemeral" {
				t.Error("last non-thinking block is not marked")
			}
			absent(t, b, "messages.0.content.0.cache_control", "tools.0.cache_control")
			if system != "" {
				if b.Get("system.0.cache_control.type").String() != "ephemeral" {
					t.Error("system not marked")
				}
				absent(t, b, "tools.1.cache_control")
			} else {
				if b.Get("tools.1.cache_control.type").String() != "ephemeral" {
					t.Error("last tool not marked without system")
				}
				absent(t, b, "system")
			}
			if count := strings.Count(b.Raw, `"cache_control"`); count != 2 || count > 4 {
				t.Errorf("cache marks=%d, want exactly 2 (at most 4)", count)
			}
		})
	}
}

func TestRequestThinkingEfforts(t *testing.T) {
	for _, tc := range []struct {
		name, model, effort, thinking, outputEffort string
		cap, wantMax                                int
	}{
		{name: "none", model: "claude-sonnet-4-5", effort: "none", thinking: `{"type":"disabled"}`, wantMax: 16384},
		{name: "none normalized", model: "claude-opus-4-6", effort: " NONE ", thinking: `{"type":"disabled"}`, wantMax: 16384},
		{name: "adaptive high", model: "claude-opus-4-6", effort: "high", thinking: `{"type":"adaptive","display":"summarized"}`, outputEffort: "high", wantMax: 16384},
		{name: "adaptive xhigh 4.6", model: "claude-opus-4-6", effort: "xhigh", thinking: `{"type":"adaptive","display":"summarized"}`, outputEffort: "max", wantMax: 16384},
		{name: "adaptive xhigh 4.7", model: "claude-opus-4-7", effort: "xhigh", thinking: `{"type":"adaptive","display":"summarized"}`, outputEffort: "xhigh", wantMax: 16384},
		{name: "low", model: "claude-sonnet-4-5", effort: "low", thinking: `{"type":"enabled","budget_tokens":4096}`, wantMax: 16384},
		{name: "medium", model: "claude-sonnet-4-5", effort: "medium", thinking: `{"type":"enabled","budget_tokens":10000}`, wantMax: 16384},
		{name: "high", model: "claude-sonnet-4-5", effort: "high", thinking: `{"type":"enabled","budget_tokens":24000}`, wantMax: 28096},
		{name: "xhigh", model: "claude-sonnet-4-5", effort: "xhigh", thinking: `{"type":"enabled","budget_tokens":32000}`, wantMax: 36096},
		{name: "max", model: "claude-sonnet-4-5", effort: "max", thinking: `{"type":"enabled","budget_tokens":32000}`, wantMax: 36096},
		{name: "minimal", model: "claude-sonnet-4-5", effort: "minimal", thinking: `{"type":"enabled","budget_tokens":4096}`, wantMax: 16384},
		{name: "ultra", model: "claude-sonnet-4-5", effort: "ultra", thinking: `{"type":"enabled","budget_tokens":32000}`, wantMax: 36096},
		{name: "capped", model: "claude-sonnet-4-5", effort: "high", cap: 8000, thinking: `{"type":"enabled","budget_tokens":6976}`, wantMax: 8000},
		{name: "too small", model: "claude-sonnet-4-5", effort: "high", cap: 2000, wantMax: 2000},
		{name: "boundary too small", model: "claude-sonnet-4-5", effort: "high", cap: 2048, wantMax: 2048},
		{name: "first budget cap", model: "claude-sonnet-4-5", effort: "high", cap: 2049, thinking: `{"type":"enabled","budget_tokens":1025}`, wantMax: 2049},
		{name: "GLM 5.3", model: "glm-5.3", effort: "high", thinking: `{"type":"enabled","budget_tokens":24000}`, outputEffort: "high", wantMax: 28096},
		{name: "GLM 5.2", model: "GLM-5.2:latest", effort: "minimal", thinking: `{"type":"enabled","budget_tokens":4096}`, outputEffort: "low", wantMax: 16384},
		{name: "GLM other", model: "glm-5.1", effort: "high", thinking: `{"type":"enabled","budget_tokens":24000}`, wantMax: 28096},
		{name: "unknown model", model: "unrecognized-model", effort: "high", thinking: `{"type":"enabled","budget_tokens":24000}`, wantMax: 28096},
		{name: "unknown effort", model: "claude-opus-4-6", effort: "unknown", wantMax: 16384},
		{name: "absent effort", model: "claude-opus-4-6", wantMax: 16384},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &ir.Request{Model: "caller-alias", Effort: tc.effort, MaxTokens: tc.cap}
			b := translated(t, r, tc.model)
			if tc.thinking != "" {
				equalJSON(t, b.Get("thinking"), tc.thinking)
			} else {
				absent(t, b, "thinking")
			}
			if tc.outputEffort != "" {
				if b.Get("output_config.effort").String() != tc.outputEffort {
					t.Errorf("effort=%q want %q", b.Get("output_config.effort").String(), tc.outputEffort)
				}
			} else {
				absent(t, b, "output_config.effort")
			}
			if b.Get("max_tokens").Int() != int64(tc.wantMax) {
				t.Errorf("max_tokens=%d want %d", b.Get("max_tokens").Int(), tc.wantMax)
			}
			if b.Get("model").String() != tc.model || r.Model != "caller-alias" || r.Effort != tc.effort {
				t.Error("target or input IR altered")
			}
		})
	}
}

func TestRequestClaudeVersionSpellings(t *testing.T) {
	for _, model := range []string{"claude-opus-4-6", "claude-sonnet-4.6", "anthropic.claude-opus-4-6-v1:0", "claude-4-6-opus", "claude-fable-5-1", "claude-mythos-5", "claude-sonnet-5-5@20261001"} {
		t.Run(model, func(t *testing.T) {
			b := translated(t, &ir.Request{Effort: "high"}, model)
			if b.Get("thinking.type").String() != "adaptive" {
				t.Error("model not recognized as adaptive")
			}
		})
	}
	for _, model := range []string{"claude-sonnet-4-5", "glm-5.3", "other-model"} {
		t.Run(model, func(t *testing.T) {
			b := translated(t, &ir.Request{Effort: "high"}, model)
			if b.Get("thinking.type").String() != "enabled" {
				t.Error("nonadaptive model became adaptive")
			}
		})
	}
}

func TestRequestSampling(t *testing.T) {
	for _, tc := range []struct {
		name, effort, model string
		temp, top           *float64
		cap                 int
		wantTemp, wantTop   bool
	}{
		{name: "temperature wins", temp: floatPtr(0.2), top: floatPtr(0.8), wantTemp: true},
		{name: "top p alone", top: floatPtr(0.8), wantTop: true},
		{name: "neither"},
		{name: "budget thinking", effort: "high", temp: floatPtr(0.2), top: floatPtr(0.8)},
		{name: "adaptive thinking", model: "claude-opus-4-6", effort: "high", temp: floatPtr(0.2), top: floatPtr(0.8)},
		{name: "disabled", effort: "none", temp: floatPtr(0.2), top: floatPtr(0.8), wantTemp: true},
		{name: "cap prevents thinking", effort: "high", cap: 2000, temp: floatPtr(0.2), top: floatPtr(0.8), wantTemp: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := translated(t, &ir.Request{Effort: tc.effort, MaxTokens: tc.cap, Temp: tc.temp, TopP: tc.top}, tc.model)
			if b.Get("temperature").Exists() != tc.wantTemp || b.Get("top_p").Exists() != tc.wantTop {
				t.Error("sampling presence does not follow thinking/priority rules")
			}
			if tc.wantTemp && b.Get("temperature").Float() != 0.2 {
				t.Error("temperature changed")
			}
			if tc.wantTop && b.Get("top_p").Float() != 0.8 {
				t.Error("top_p changed")
			}
		})
	}
}

func TestRequestFormatStopAndDefault(t *testing.T) {
	r := &ir.Request{Effort: "high", Stop: []string{"END", "STOP"}, Format: json.RawMessage(`{"type":"json_schema","json_schema":{"name":"a","strict":true,"schema":{"type":"object","properties":{"ok":{"type":"boolean"}}}}}`)}
	b := translated(t, r, "claude-opus-4-6")
	equalJSON(t, b.Get("output_config"), `{"effort":"high","format":{"type":"json_schema","schema":{"type":"object","properties":{"ok":{"type":"boolean"}}}}}`)
	equalJSON(t, b.Get("stop_sequences"), `["END","STOP"]`)
	absent(t, b, "stop", "response_format", "system")
	b = translated(t, &ir.Request{}, "messages-model")
	if b.Get("max_tokens").Int() != 16384 || b.Get("stream").Bool() {
		t.Error("default output or nonstream flag changed")
	}
	for _, format := range []string{`{"type":"json_object"}`, `{"type":"json_schema"}`, `{"type":"json_schema","json_schema":{"schema":null}}`} {
		t.Run(format, func(t *testing.T) {
			r := &ir.Request{System: "first", Format: json.RawMessage(format)}
			b := translated(t, r, "messages-model")
			if b.Get("system.0.text").String() != "first\n\nRespond with a single JSON object and nothing else." {
				t.Error("JSON instruction not appended")
			}
			absent(t, b, "output_config", "response_format")
			if r.System != "first" || string(r.Format) != format {
				t.Error("format fallback mutated IR")
			}
		})
	}
	b = translated(t, &ir.Request{Format: json.RawMessage(`{"type":"json_object"}`)}, "messages-model")
	if b.Get("system.0.text").String() != "Respond with a single JSON object and nothing else." {
		t.Error("no-system JSON fallback changed")
	}
	for _, format := range []string{`{"type":"text"}`, `{"type":"unknown"}`, `null`} {
		b := translated(t, &ir.Request{Format: json.RawMessage(format)}, "messages-model")
		absent(t, b, "system", "output_config")
	}
}

func TestRequestUnsupportedFeatures(t *testing.T) {
	for _, tc := range []struct{ field, value string }{
		{"n", "2"}, {"logprobs", "true"}, {"top_logprobs", "0"}, {"logit_bias", `{"42":-100}`}, {"modalities", `["text","audio"]`}, {"audio", `{"voice":"alloy","format":"wav"}`},
	} {
		t.Run(tc.field, func(t *testing.T) {
			r := &ir.Request{Extra: map[string]json.RawMessage{tc.field: json.RawMessage(tc.value)}}
			b, err := (translator{}).Request(context.Background(), nil, &contract.Attempt{Request: contract.AttemptRequest{IR: r}}, nil)
			var unsupported *contract.Unsupported
			if !errors.As(err, &unsupported) || unsupported.Feature != tc.field || b != nil {
				t.Error("expected Unsupported naming the requested field")
			}
		})
	}
	for _, tc := range []struct{ field, value string }{{"n", "1"}, {"logprobs", "false"}, {"logit_bias", `{}`}, {"modalities", `["text"]`}} {
		t.Run(tc.field+" allowed", func(t *testing.T) {
			translated(t, &ir.Request{Extra: map[string]json.RawMessage{tc.field: json.RawMessage(tc.value)}}, "messages-model")
		})
	}
	r := &ir.Request{Extra: map[string]json.RawMessage{"n": json.RawMessage("2"), "audio": json.RawMessage(`{}`)}}
	_, err := (translator{}).Request(context.Background(), nil, &contract.Attempt{Request: contract.AttemptRequest{IR: r}}, nil)
	var u *contract.Unsupported
	if !errors.As(err, &u) || u.Feature != "n" {
		t.Error("multiple unsupported features did not use fixed first field")
	}
}

func TestRequestDroppedFields(t *testing.T) {
	for _, field := range []string{"seed", "presence_penalty", "frequency_penalty", "user", "store", "metadata", "prompt_cache_key", "service_tier", "tools.strict", "stream_options"} {
		t.Run(field, func(t *testing.T) {
			var log bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { slog.SetDefault(old) })
			r := &ir.Request{Extra: map[string]json.RawMessage{}, Messages: []ir.Message{{Role: "user", Parts: []ir.Part{{Kind: ir.Text, Text: "private-body-marker"}}}}}
			switch field {
			case "prompt_cache_key":
				r.CacheKey = "private-value-marker"
			case "service_tier":
				r.Tier = "private-value-marker"
			case "tools.strict":
				r.Tools = []ir.Tool{{Name: "f", Strict: true}}
			case "stream_options":
				r.IncludeUsage = true
			default:
				r.Extra[field] = json.RawMessage(`"private-value-marker"`)
			}
			b := translated(t, r, "messages-model")
			absent(t, b, field, "seed", "presence_penalty", "frequency_penalty", "user", "store", "metadata", "prompt_cache_key", "service_tier", "stream_options", "tools.0.strict", "speed")
			var record struct{ Level, Field string }
			if err := json.Unmarshal(bytes.TrimSpace(log.Bytes()), &record); err != nil {
				t.Fatalf("expected one debug record: %v", err)
			}
			if record.Level != "DEBUG" || record.Field != field {
				t.Error("dropped field did not log its name at Debug")
			}
			if strings.Contains(log.String(), "private-value-marker") || strings.Contains(log.String(), "private-body-marker") {
				t.Error("log exposed request values")
			}
		})
	}
}

func TestRequestDroppedStreamOptions(t *testing.T) {
	for _, includeUsage := range []bool{false, true} {
		name := "extra only"
		if includeUsage {
			name = "include usage and extra"
		}
		t.Run(name, func(t *testing.T) {
			var log bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { slog.SetDefault(old) })
			r := &ir.Request{
				IncludeUsage: includeUsage,
				Extra:        map[string]json.RawMessage{"stream_options": json.RawMessage(`{"include_obfuscation":false}`)},
				Messages:     []ir.Message{{Role: "user", Parts: []ir.Part{{Kind: ir.Text, Text: "private-body-marker"}}}},
			}
			body := translated(t, r, "messages-model")
			absent(t, body, "stream_options")
			var record struct{ Level, Field string }
			if err := json.Unmarshal(bytes.TrimSpace(log.Bytes()), &record); err != nil {
				t.Fatalf("expected one debug record: %v", err)
			}
			if record.Level != "DEBUG" || record.Field != "stream_options" {
				t.Error("dropped stream_options did not log its name at Debug")
			}
			for _, value := range []string{"include_obfuscation", "false", "include_usage", "private-body-marker"} {
				if strings.Contains(log.String(), value) {
					t.Error("log exposed request values")
				}
			}
		})
	}
}

func TestRequestIRAndRenderErrors(t *testing.T) {
	for _, request := range []any{nil, "wrong", ir.Request{}, (*ir.Request)(nil)} {
		b, err := (translator{}).Request(context.Background(), nil, &contract.Attempt{Request: contract.AttemptRequest{IR: request}}, nil)
		var internal *contract.InternalError
		if !errors.As(err, &internal) || b != nil {
			t.Error("wrong request IR did not produce InternalError")
		}
	}
	b, err := (translator{}).Request(context.Background(), nil, nil, nil)
	var internal *contract.InternalError
	if !errors.As(err, &internal) || b != nil {
		t.Error("nil attempt did not produce InternalError")
	}
	for _, r := range []*ir.Request{
		{Temp: floatPtr(math.NaN())},
		{Tools: []ir.Tool{{Name: "f", Schema: json.RawMessage(`{"anyOf":`)}}},
		{Messages: []ir.Message{{Role: "assistant", Parts: []ir.Part{{Kind: ir.ToolCall, ID: "c", Name: "f", Args: json.RawMessage(`{`)}}}}},
	} {
		b, err := (translator{}).Request(context.Background(), nil, &contract.Attempt{Request: contract.AttemptRequest{IR: r}}, nil)
		if !errors.As(err, &internal) || b != nil {
			t.Error("malformed IR serialization did not produce InternalError")
		}
	}
}
