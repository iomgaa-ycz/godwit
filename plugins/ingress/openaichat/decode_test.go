package openaichat

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func decode(t *testing.T, body string) (contract.Decoded, *chat.Request) {
	t.Helper()
	d, err := newIngress(bodyLimit).Decode(context.Background(), &contract.Envelope{}, []byte(body))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	r, ok := d.IR.(*chat.Request)
	if !ok {
		t.Fatalf("IR is a %T, want *chat.Request", d.IR)
	}
	return d, r
}

func TestDecodeValid(t *testing.T) {
	body := `{"model":" glm-5 ","stream":true,"stream_options":{"include_usage":true},
	"messages":[
		{"role":"system","content":"be brief"},
		{"role":"developer","content":[{"type":"text","text":"and kind"}]},
		{"role":"user","content":"hi"},
		{"role":"assistant","content":"hello","reasoning_content":"think",
		 "tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{\"a\":1}"}}]},
		{"role":"tool","tool_call_id":"c1","content":"42"}
	],
	"max_tokens":10,"max_completion_tokens":20,"stop":"END","tool_choice":{"type":"function","function":{"name":"f"}}}`
	d, r := decode(t, body)
	if d.Model != "glm-5" || r.Model != "glm-5" || !d.Stream || !r.Stream || !r.IncludeUsage {
		t.Fatalf("model %q/%q stream %v/%v include_usage %v", d.Model, r.Model, d.Stream, r.Stream, r.IncludeUsage)
	}

	if want := "godwit-ae760f5ba03c31ac30c2aa67"; d.Session != want {
		t.Errorf("session %q, want %q", d.Session, want)
	}
	want := []chat.Message{
		{Role: "user", Parts: []chat.Part{{Kind: chat.Text, Text: "hi"}}},
		{Role: "assistant", Parts: []chat.Part{
			{Kind: chat.Thinking, Text: "think"},
			{Kind: chat.Text, Text: "hello"},
			{Kind: chat.ToolCall, ID: "c1", Name: "f", Args: json.RawMessage(`{"a":1}`)},
		}},
		{Role: "user", Parts: []chat.Part{{Kind: chat.ToolResult, CallID: "c1", Text: "42"}}},
	}
	if !reflect.DeepEqual(r.Messages, want) {
		t.Errorf("messages\n got %+v\nwant %+v", r.Messages, want)
	}
	if r.System != "be brief\n\nand kind" {
		t.Errorf("system %q", r.System)
	}
	if r.MaxTokens != 20 || !reflect.DeepEqual(r.Stop, []string{"END"}) || r.ToolChoice != "name:f" {
		t.Errorf("max %d stop %v tool_choice %q", r.MaxTokens, r.Stop, r.ToolChoice)
	}
	if r.Extra != nil {
		t.Errorf("extra %v, want none", r.Extra)
	}
}

func TestDecodeInvalid(t *testing.T) {
	cases := map[string]string{
		"not json":         `hello`,
		"broken json":      `{"model":"m",`,
		"null":             `null`,
		"array":            `[]`,
		"empty":            ``,
		"no model":         `{"messages":[{"role":"user","content":"hi"}]}`,
		"blank model":      `{"model":"  ","messages":[{"role":"user","content":"hi"}]}`,
		"model not string": `{"model":5,"messages":[{"role":"user","content":"hi"}]}`,
		"messages empty":   `{"model":"m","messages":[]}`,
		"messages absent":  `{"model":"m"}`,
		"messages object":  `{"model":"m","messages":{}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := newIngress(bodyLimit).Decode(context.Background(), &contract.Envelope{}, []byte(body))
			if rej := asReject(t, err); rej.Status != http.StatusBadRequest || rej.Validate() != nil {
				t.Errorf("status %d, want an explicit 400", rej.Status)
			}
		})
	}
}

func TestEncodeInverse(t *testing.T) {
	bodies := map[string]string{
		"plain": `{"model":"m","messages":[{"role":"user","content":"hi"}]}`,
		"tools": `{"model":"m","stream":true,"messages":[
			{"role":"system","content":"s1"},{"role":"system","content":""},
			{"role":"user","content":[{"type":"text","text":"a"},{"type":"text","text":""}]},
			{"role":"assistant","content":null,"tool_calls":[
				{"id":"c1","type":"function","function":{"name":"f","arguments":"{\"x\":\"<&>\"}"}},
				{"type":"function","function":{"name":"g","arguments":"not json"}},
				{"id":"c3","type":"function","function":{"name":"h"}}]},
			{"role":"tool","tool_call_id":"c1","content":"out"},
			{"role":"tool","tool_call_id":"c2","content":[{"type":"text","text":"seen"},
				{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}},
				{"type":"image","source":{"media_type":"image/jpeg","data":"BBBB"}}]},
			{"role":"assistant","content":"done","reasoning":"why"}],
			"tools":[{"type":"function","function":{"name":"f","description":"d","parameters":{"type":"object"},"strict":true}},
				{"type":"function","function":{"name":"g"}},
				{"type":"web_search"}],
			"tool_choice":"required","parallel_tool_calls":false,
			"max_completion_tokens":100,"temperature":0.5,"top_p":1,"stop":["a","b"],
			"reasoning_effort":"high","service_tier":"flex","prompt_cache_key":"pk",
			"response_format":{"type":"json_object"},
			"stream_options":{"include_usage":true,"include_obfuscation":false}}`,
		"images and files": `{"model":"m","messages":[{"role":"user","content":[
			{"type":"text","text":"look"},
			{"type":"image_url","image_url":{"url":"https://example.com/a.png","detail":"high"}},
			{"type":"image_url","image_url":{"url":"data:image/webp;base64,CCCC"}},
			{"type":"file","file":{"file_data":"data:application/pdf;base64,DDDD","filename":"a.pdf"}},
			{"type":"file","file":{"file_data":"EEEE","filename":"b.pdf"}},
			{"type":"file","file":{"file_id":"file-1","filename":"c.pdf"}},
			{"type":"file","file":{"file_id":"file-2"}}]},
			{"role":"assistant","content":[{"type":"text","text":"x"},{"type":"image_url","image_url":{"url":"https://example.com/b.png"}}]}]}`,
		"unknown fields": `{"model":"m","messages":[{"role":"user","content":"hi"}],
			"web_search_options":{},"user":"u-1","seed":7,"logprobs":true,"metadata":{"k":"v"},
			"stream_options":{"include_usage":false},"n":null}`,
		"odd stream_options": `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream_options":"x"}`,
	}
	in := newIngress(bodyLimit)
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			_, first := decode(t, body)
			b, err := in.Encode(context.Background(), &contract.Call{}, first)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			_, second := decode(t, string(b))
			if !reflect.DeepEqual(first, second) {
				t.Errorf("IR changed through Encode\nfirst  %+v\nsecond %+v\nbody %s", first, second, b)
			}

			b2, err := in.Encode(context.Background(), &contract.Call{}, *first)
			if err != nil || string(b2) != string(b) {
				t.Errorf("Encode of a value: %v, %s", err, b2)
			}
		})
	}
}

func TestDecodeExtra(t *testing.T) {
	_, r := decode(t, `{"model":"m","messages":[{"role":"user","content":"hi"}],
		"user":"u-1","seed":7,"metadata":{"k":"v"},"stream_options":{"include_usage":true,"include_obfuscation":false}}`)
	want := map[string]json.RawMessage{
		"user":           json.RawMessage(`"u-1"`),
		"seed":           json.RawMessage(`7`),
		"metadata":       json.RawMessage(`{"k":"v"}`),
		"stream_options": json.RawMessage(`{"include_obfuscation":false}`),
	}
	if !reflect.DeepEqual(r.Extra, want) || !r.IncludeUsage {
		t.Errorf("extra %s include_usage %v", r.Extra, r.IncludeUsage)
	}
	b, err := newIngress(bodyLimit).Encode(context.Background(), &contract.Call{}, r)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatalf("Encode wrote bad JSON: %v", err)
	}
	for _, k := range []string{"user", "seed", "metadata"} {
		if string(top[k]) != string(want[k]) {
			t.Errorf("%s = %s, want %s", k, top[k], want[k])
		}
	}
	if string(top["stream_options"]) != `{"include_obfuscation":false,"include_usage":true}` {
		t.Errorf("stream_options = %s", top["stream_options"])
	}
}

func TestEncodeRefuses(t *testing.T) {
	in := newIngress(bodyLimit)
	bad := []any{
		&chat.Request{Model: "m", Messages: []chat.Message{{Role: "tool"}}},
		&chat.Request{Model: "m", Messages: []chat.Message{{Role: "user", Parts: []chat.Part{{Kind: chat.ToolCall}}}}},
		&chat.Request{Model: "m", Extra: map[string]json.RawMessage{"model": json.RawMessage(`"x"`)}},
		"not a request",
		(*chat.Request)(nil),
	}
	for i, ir := range bad {
		if _, err := in.Encode(context.Background(), &contract.Call{}, ir); err == nil {
			t.Errorf("case %d: Encode took %+v", i, ir)
		}
	}
}
