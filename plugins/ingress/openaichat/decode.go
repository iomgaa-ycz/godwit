package openaichat

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/ingresskit/session"
	"github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type cToolCall struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

type cRequest struct {
	Model    string `json:"model"`
	Messages []struct {
		Role             string          `json:"role"`
		Content          json.RawMessage `json:"content"`
		ReasoningContent json.RawMessage `json:"reasoning_content,omitempty"`
		Reasoning        json.RawMessage `json:"reasoning,omitempty"`
		ReasoningDetails json.RawMessage `json:"reasoning_details,omitempty"`
		ToolCalls        []cToolCall     `json:"tool_calls,omitempty"`
		ToolCallID       string          `json:"tool_call_id,omitempty"`
	} `json:"messages"`
	Tools []struct {
		Type     string `json:"type"`
		Function struct {
			Name        string          `json:"name"`
			Description string          `json:"description,omitempty"`
			Parameters  json.RawMessage `json:"parameters,omitempty"`
			Strict      *bool           `json:"strict,omitempty"`
		} `json:"function"`
	} `json:"tools,omitempty"`
	ToolChoice          json.RawMessage `json:"tool_choice,omitempty"`
	MaxTokens           int             `json:"max_tokens,omitempty"`
	MaxCompletionTokens int             `json:"max_completion_tokens,omitempty"`
	Temperature         *float64        `json:"temperature,omitempty"`
	TopP                *float64        `json:"top_p,omitempty"`
	Stop                json.RawMessage `json:"stop,omitempty"`
	Stream              bool            `json:"stream,omitempty"`
	StreamOptions       json.RawMessage `json:"stream_options,omitempty"`
	ReasoningEffort     string          `json:"reasoning_effort,omitempty"`
	ParallelToolCalls   *bool           `json:"parallel_tool_calls,omitempty"`
	ServiceTier         string          `json:"service_tier,omitempty"`
	PromptCacheKey      string          `json:"prompt_cache_key,omitempty"`
	ResponseFormat      json.RawMessage `json:"response_format,omitempty"`
}

var modelled = map[string]bool{
	"model": true, "messages": true, "tools": true, "tool_choice": true,
	"max_tokens": true, "max_completion_tokens": true, "temperature": true,
	"top_p": true, "stop": true, "stream": true, "stream_options": true,
	"reasoning_effort": true, "parallel_tool_calls": true, "service_tier": true,
	"prompt_cache_key": true, "response_format": true,
}

func badRequest(msg string, err error) error {
	return &contract.Reject{Status: http.StatusBadRequest, Message: msg, Err: err}
}

func (*ingress) Decode(_ context.Context, env *contract.Envelope, body []byte) (contract.Decoded, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return contract.Decoded{}, badRequest("invalid request: expected a JSON object", nil)
	}
	var c cRequest
	if err := json.Unmarshal(trimmed, &c); err != nil {
		return contract.Decoded{}, badRequest("invalid request: "+err.Error(), err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &top); err != nil {
		return contract.Decoded{}, badRequest("invalid request: "+err.Error(), err)
	}
	model := strings.TrimSpace(c.Model)
	if model == "" {
		return contract.Decoded{}, badRequest("invalid request: model must be a nonempty string", nil)
	}
	if len(c.Messages) == 0 {
		return contract.Decoded{}, badRequest("invalid request: messages must be a nonempty array", nil)
	}

	r := &chat.Request{
		Model: model, MaxTokens: c.MaxCompletionTokens, Temp: c.Temperature, TopP: c.TopP,
		Stream: c.Stream, Effort: c.ReasoningEffort, Parallel: c.ParallelToolCalls, Tier: c.ServiceTier,
		CacheKey: c.PromptCacheKey, Format: c.ResponseFormat,
	}
	if r.MaxTokens == 0 {
		r.MaxTokens = c.MaxTokens
	}

	var stop string
	if json.Unmarshal(c.Stop, &stop) == nil && stop != "" {
		r.Stop = []string{stop}
	} else if err := json.Unmarshal(c.Stop, &r.Stop); err != nil {
		r.Stop = nil
	}
	var sys []string
	for _, m := range c.Messages {
		switch m.Role {
		case "system", "developer":
			sys = append(sys, stringOrText(m.Content))
		case "user":
			r.Messages = append(r.Messages, chat.Message{Role: "user", Parts: chatParts(m.Content)})
		case "assistant":
			msg := chat.Message{Role: "assistant"}
			if think := reasoningText(m.ReasoningContent, m.Reasoning, m.ReasoningDetails); think != "" {
				msg.Parts = append(msg.Parts, chat.Part{Kind: chat.Thinking, Text: think})
			}
			msg.Parts = append(msg.Parts, chatParts(m.Content)...)
			for _, tc := range m.ToolCalls {
				msg.Parts = append(msg.Parts, chat.Part{Kind: chat.ToolCall, ID: tc.ID, Name: tc.Function.Name, Args: parseArgs(tc.Function.Arguments)})
			}
			r.Messages = append(r.Messages, msg)
		case "tool":
			out, images := toolOutput(m.Content)
			r.Messages = append(r.Messages, chat.Message{Role: "user", Parts: []chat.Part{{Kind: chat.ToolResult, CallID: m.ToolCallID, Text: out, Images: images}}})
		}
	}
	r.System = strings.Join(sys, "\n\n")
	for _, t := range c.Tools {
		if t.Type != "" && t.Type != "function" {
			continue
		}
		r.Tools = append(r.Tools, chat.Tool{Name: t.Function.Name, Description: t.Function.Description, Schema: t.Function.Parameters, Strict: t.Function.Strict != nil && *t.Function.Strict})
	}
	var tc string
	if json.Unmarshal(c.ToolChoice, &tc) == nil {
		r.ToolChoice = tc
	} else {
		var o struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		}
		if json.Unmarshal(c.ToolChoice, &o) == nil && o.Function.Name != "" {
			r.ToolChoice = "name:" + o.Function.Name
		}
	}
	for k, v := range top {
		if !modelled[k] {
			if r.Extra == nil {
				r.Extra = map[string]json.RawMessage{}
			}
			r.Extra[k] = v
		}
	}
	streamOptions(r, c.StreamOptions)
	var header http.Header
	if env != nil {
		header = env.Header
	}
	turn, within := turnIn(r.Messages)
	return contract.Decoded{
		IR: r, Model: model, Stream: r.Stream, Session: session.ID(header, body),
		Turn: turn, WithinTurn: within,
	}, nil
}

func streamOptions(r *chat.Request, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	keep := func(v json.RawMessage) {
		if r.Extra == nil {
			r.Extra = map[string]json.RawMessage{}
		}
		r.Extra["stream_options"] = v
	}
	var o map[string]json.RawMessage
	if json.Unmarshal(raw, &o) != nil || o == nil {
		keep(raw)
		return
	}
	if v, ok := o["include_usage"]; ok {
		var b bool
		if json.Unmarshal(v, &b) != nil || string(bytes.TrimSpace(v)) == "null" {
			keep(raw)
			return
		}
		r.IncludeUsage = b
		delete(o, "include_usage")
	}
	if len(o) > 0 {
		rest, err := json.Marshal(o)
		if err != nil {
			keep(raw)
			return
		}
		keep(rest)
	}
}

func chatParts(raw json.RawMessage) []chat.Part {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return nil
		}
		return []chat.Part{{Kind: chat.Text, Text: s}}
	}
	var items []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL struct {
			URL string `json:"url"`
		} `json:"image_url"`
		File struct {
			FileData string `json:"file_data"`
			FileID   string `json:"file_id"`
			Filename string `json:"filename"`
		} `json:"file"`
	}
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	var out []chat.Part
	for _, it := range items {
		switch it.Type {
		case "text":
			out = append(out, chat.Part{Kind: chat.Text, Text: it.Text})
		case "image_url":
			out = append(out, imagePart(it.ImageURL.URL))
		case "file":
			if p, ok := chatFile(it.File.FileData, it.File.FileID, it.File.Filename); ok {
				out = append(out, p)
			}
		}
	}
	return out
}

func chatFile(data, id, name string) (chat.Part, bool) {
	mt, _, _ := strings.Cut(mime.TypeByExtension(strings.ToLower(path.Ext(name))), ";")
	switch {
	case strings.HasPrefix(data, "data:"):
		if p := imagePart(data); p.Data != "" {
			return chat.Part{Kind: chat.File, MediaType: cmp.Or(p.MediaType, mt, "application/octet-stream"), Data: p.Data}, true
		}
	case data != "":
		return chat.Part{Kind: chat.File, MediaType: cmp.Or(mt, "application/octet-stream"), Data: data}, true
	}
	if id != "" {
		return chat.Part{Kind: chat.File, MediaType: cmp.Or(mt, "application/octet-stream"), URL: id}, true
	}
	return chat.Part{}, false
}

func imagePart(u string) chat.Part {
	if strings.HasPrefix(u, "data:") {
		if meta, data, ok := strings.Cut(strings.TrimPrefix(u, "data:"), ","); ok {
			mt := strings.TrimSuffix(meta, ";base64")
			return chat.Part{Kind: chat.Image, MediaType: mt, Data: data}
		}
	}
	return chat.Part{Kind: chat.Image, URL: u}
}

func dataURL(p chat.Part) string {
	if p.URL != "" && p.Data == "" {
		return p.URL
	}
	return "data:" + p.MediaType + ";base64," + p.Data
}

func parseArgs(s string) json.RawMessage {
	s = strings.TrimSpace(s)
	if s == "" || s == "null" || s == `""` {
		return json.RawMessage("{}")
	}
	if json.Valid([]byte(s)) && strings.HasPrefix(s, "{") {
		return json.RawMessage(s)
	}
	b, err := json.Marshal(map[string]string{"input": s})
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

func stringOrText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var b strings.Builder
	for _, x := range blocks {
		switch x.Type {
		case "text", "input_text", "output_text":
			b.WriteString(x.Text)
		}
	}
	return b.String()
}

func toolOutput(raw json.RawMessage) (string, []chat.Part) {
	text := stringOrText(raw)
	var blocks []struct {
		Type   string `json:"type"`
		Source *struct {
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
			URL       string `json:"url"`
		} `json:"source"`
		ImageURL json.RawMessage `json:"image_url"`
	}
	if len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &blocks) != nil {
		return text, nil
	}
	var images []chat.Part
	for _, b := range blocks {
		switch b.Type {
		case "image":
			if s := b.Source; s != nil && s.Data != "" {
				images = append(images, chat.Part{Kind: chat.Image, MediaType: s.MediaType, Data: s.Data})
			} else if s != nil && s.URL != "" {
				images = append(images, chat.Part{Kind: chat.Image, URL: s.URL})
			}
		case "input_image", "image_url":
			var u string
			if json.Unmarshal(b.ImageURL, &u) != nil {
				var o struct {
					URL string `json:"url"`
				}
				if json.Unmarshal(b.ImageURL, &o) == nil {
					u = o.URL
				}
			}
			if u != "" {
				images = append(images, imagePart(u))
			}
		}
	}
	return text, images
}

func reasoningText(content, reasoning, details json.RawMessage) string {
	for _, f := range []json.RawMessage{content, reasoning} {
		var s string
		if json.Unmarshal(f, &s) == nil && s != "" {
			return s
		}
	}
	var ds []struct {
		Text    string `json:"text"`
		Summary string `json:"summary"`
	}
	if json.Unmarshal(details, &ds) != nil {
		return ""
	}
	var b strings.Builder
	for _, d := range ds {
		if d.Text != "" {
			b.WriteString(d.Text)
		} else {
			b.WriteString(d.Summary)
		}
	}
	return b.String()
}

func requestOf(ir any) (*chat.Request, error) {
	switch r := ir.(type) {
	case *chat.Request:
		if r == nil {
			return nil, errors.New("the IR is a nil *chat.Request")
		}
		return r, nil
	case chat.Request:
		return &r, nil
	}
	return nil, fmt.Errorf("the IR is a %T, not a chat request", ir)
}

func (*ingress) Encode(_ context.Context, _ *contract.Call, ir any) ([]byte, error) {
	r, err := requestOf(ir)
	if err != nil {
		return nil, fmt.Errorf("%s encode: %w", ID, err)
	}
	msgs := []map[string]any{}
	if r.System != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": r.System})
	}
	for i, m := range r.Messages {
		ms, err := encodeMessage(m)
		if err != nil {
			return nil, fmt.Errorf("%s encode: message %d: %w", ID, i, err)
		}
		msgs = append(msgs, ms...)
	}
	out := map[string]any{}
	for k, v := range r.Extra {
		if modelled[k] && k != "stream_options" {
			return nil, fmt.Errorf("%s encode: Extra holds the modelled field %q", ID, k)
		}
		if k != "stream_options" {
			out[k] = v
		}
	}
	out["model"] = r.Model
	out["messages"] = msgs
	out["stream"] = r.Stream
	if so, err := encodeStreamOptions(r); err != nil {
		return nil, fmt.Errorf("%s encode: %w", ID, err)
	} else if so != nil {
		out["stream_options"] = so
	}
	if len(r.Tools) > 0 {
		tools := make([]map[string]any, 0, len(r.Tools))
		for _, t := range r.Tools {
			fn := map[string]any{"name": t.Name, "description": t.Description}
			if len(t.Schema) > 0 {
				fn["parameters"] = t.Schema
			}
			if t.Strict {
				fn["strict"] = true
			}
			tools = append(tools, map[string]any{"type": "function", "function": fn})
		}
		out["tools"] = tools
	}
	switch {
	case strings.HasPrefix(r.ToolChoice, "name:"):
		out["tool_choice"] = map[string]any{"type": "function", "function": map[string]any{"name": strings.TrimPrefix(r.ToolChoice, "name:")}}
	case r.ToolChoice != "":
		out["tool_choice"] = r.ToolChoice
	}
	if r.Parallel != nil {
		out["parallel_tool_calls"] = *r.Parallel
	}
	if r.MaxTokens > 0 {
		out["max_tokens"] = r.MaxTokens
	}
	if r.Temp != nil {
		out["temperature"] = *r.Temp
	}
	if r.TopP != nil {
		out["top_p"] = *r.TopP
	}
	if len(r.Stop) > 0 {
		out["stop"] = r.Stop
	}
	if r.Effort != "" {
		out["reasoning_effort"] = r.Effort
	}
	if r.Tier != "" {
		out["service_tier"] = r.Tier
	}
	if r.CacheKey != "" {
		out["prompt_cache_key"] = r.CacheKey
	}
	if r.Format != nil {
		out["response_format"] = r.Format
	}
	return marshal(out)
}

func encodeStreamOptions(r *chat.Request) (any, error) {
	raw, kept := r.Extra["stream_options"]
	so := map[string]json.RawMessage{}
	if kept {
		if json.Unmarshal(raw, &so) != nil || so == nil {

			if r.IncludeUsage {
				return nil, errors.New("IncludeUsage is set beside a stream_options that is not an object")
			}
			return raw, nil
		}
	}
	if r.IncludeUsage {
		so["include_usage"] = json.RawMessage("true")
	}
	if len(so) == 0 {
		return nil, nil
	}
	return so, nil
}

func encodeMessage(m chat.Message) ([]map[string]any, error) {
	switch m.Role {
	case "assistant":
		am := map[string]any{"role": "assistant"}
		var think strings.Builder
		var content []chat.Part
		var calls []map[string]any
		for _, p := range m.Parts {
			switch p.Kind {
			case chat.Thinking:
				think.WriteString(p.Text)
			case chat.Text, chat.Image, chat.File:
				content = append(content, p)
			case chat.ToolCall:
				args := string(p.Args)
				if len(p.Args) == 0 {
					args = "{}"
				}
				call := map[string]any{"type": "function", "function": map[string]any{"name": p.Name, "arguments": args}}
				if p.ID != "" {
					call["id"] = p.ID
				}
				calls = append(calls, call)
			default:
				return nil, fmt.Errorf("an assistant message cannot hold a %s part", p.Kind)
			}
		}
		if t := think.String(); t != "" {
			am["reasoning_content"] = t
		}
		if c := encodeContent(content); len(content) > 0 || len(calls) == 0 {
			am["content"] = c
		}
		if len(calls) > 0 {
			am["tool_calls"] = calls
		}
		return []map[string]any{am}, nil
	case "user":

		var out []map[string]any
		var content []chat.Part
		for _, p := range m.Parts {
			switch p.Kind {
			case chat.Text, chat.Image, chat.File:
				content = append(content, p)
			case chat.ToolResult:
				out = append(out, map[string]any{"role": "tool", "tool_call_id": p.CallID, "content": toolContent(p)})
			default:
				return nil, fmt.Errorf("a user message cannot hold a %s part", p.Kind)
			}
		}
		if len(content) > 0 || len(out) == 0 {
			out = append(out, map[string]any{"role": "user", "content": encodeContent(content)})
		}
		return out, nil
	}
	return nil, fmt.Errorf("role %q is not user or assistant", m.Role)
}

func encodeContent(parts []chat.Part) any {
	if len(parts) == 0 {
		return ""
	}
	if len(parts) == 1 && parts[0].Kind == chat.Text && parts[0].Text != "" {
		return parts[0].Text
	}
	items := make([]map[string]any, 0, len(parts))
	for _, p := range parts {
		switch p.Kind {
		case chat.Text:
			items = append(items, map[string]any{"type": "text", "text": p.Text})
		case chat.Image:
			items = append(items, map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURL(p)}})
		case chat.File:
			items = append(items, map[string]any{"type": "file", "file": filePart(p)})
		}
	}
	return items
}

func filePart(p chat.Part) map[string]any {
	if p.Data != "" {
		return map[string]any{"file_data": "data:" + p.MediaType + ";base64," + p.Data}
	}
	f := map[string]any{"file_id": p.URL}
	if exts, err := mime.ExtensionsByType(p.MediaType); err == nil && len(exts) > 0 {
		f["filename"] = "file" + exts[0]
	}
	return f
}

func toolContent(p chat.Part) any {
	if len(p.Images) == 0 {
		return p.Text
	}
	var items []map[string]any
	if p.Text != "" {
		items = append(items, map[string]any{"type": "text", "text": p.Text})
	}
	for _, im := range p.Images {
		items = append(items, map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURL(im)}})
	}
	return items
}

func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("%s: encode JSON: %w", ID, err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
