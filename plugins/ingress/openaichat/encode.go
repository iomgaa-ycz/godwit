package openaichat

import (
	"fmt"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type encoder struct {
	s   *streamWriter
	err error
}

func (e *encoder) event(v any) {
	if e.err != nil {
		return
	}
	var b []byte
	if s, ok := v.(string); ok {
		b = []byte(s)
	} else if b, e.err = marshal(v); e.err != nil {
		return
	}
	e.err = write(e.s.w, frame(b))
}

func (e *encoder) chunk(delta map[string]any, finish any, usage any) {
	choices := []map[string]any{}
	if delta != nil || finish != nil {
		if delta == nil {
			delta = map[string]any{}
		}
		choices = append(choices, map[string]any{"index": 0, "delta": delta, "finish_reason": finish})
	}
	e.event(map[string]any{
		"id": e.s.id, "object": "chat.completion.chunk", "created": e.s.created,
		"model": e.s.model, "choices": choices, "usage": usage,
	})
}

func (e *encoder) start(ev chat.Event) {
	if e.s.started {
		return
	}
	e.s.started = true
	e.s.id, e.s.created = ev.MsgID, time.Now().Unix()
	if e.s.id == "" {
		e.s.id = "chatcmpl-" + newID()
	}
	if !strings.HasPrefix(e.s.id, "chatcmpl-") {
		e.s.id = "chatcmpl-" + e.s.id
	}
	if ev.Model != "" {
		e.s.model = ev.Model
	}
	e.chunk(map[string]any{"role": "assistant", "content": ""}, nil, nil)
}

func (s *streamWriter) encode(ev contract.Event) error {
	p, ok := payloadEvent(ev.Payload)
	if !ok && ev.Class != contract.EventEnd {
		return fmt.Errorf("%s: the event's payload is a %T, not a chat event", ID, ev.Payload)
	}
	e := &encoder{s: s}
	s.usage.Add(p.Usage)
	if ev.Class == contract.EventEnd {
		want, err := wantsUsage(s.call)
		if err != nil {
			return fmt.Errorf("%s: %w", ID, err)
		}
		e.start(chat.Event{})
		if !e.s.finished {
			e.chunk(nil, stopToChat(p.Stop), nil)
		}
		if want {
			e.chunk(nil, nil, usageChat(e.s.usage))
		}
		e.event("[DONE]")
		return e.err
	}
	if p.Kind != chat.KStart {
		e.start(chat.Event{})
	}
	switch p.Kind {
	case chat.KStart:
		e.start(p)
	case chat.KText:
		if p.Text != "" {
			e.chunk(map[string]any{"content": p.Text}, nil, nil)
		}
	case chat.KThink:
		if p.Text != "" {
			e.chunk(map[string]any{"reasoning_content": p.Text}, nil, nil)
		}
	case chat.KRefusal:
		if p.Text != "" {
			e.chunk(map[string]any{"refusal": p.Text}, nil, nil)
		}
	case chat.KToolStart:
		e.s.tool++
		id := p.ID
		if id == "" {
			id = "call_" + newID()
		}

		e.chunk(map[string]any{"tool_calls": []map[string]any{{
			"index": e.s.tool, "id": id, "type": "function",
			"function": map[string]any{"name": p.Name, "arguments": p.Text},
		}}}, nil, nil)
	case chat.KToolArgs:
		if e.s.tool >= 0 && p.Text != "" {
			e.chunk(map[string]any{"tool_calls": []map[string]any{{
				"index": e.s.tool, "function": map[string]any{"arguments": p.Text},
			}}}, nil, nil)
		}
	case chat.KStop:
		e.chunk(nil, stopToChat(p.Stop), nil)
		e.s.finished = true
	case chat.KUsage:

	}
	return e.err
}

func stopToChat(s string) string {
	switch s {
	case "length":
		return "length"
	case "tool":
		return "tool_calls"
	case "filter":
		return "content_filter"
	}
	return "stop"
}

func usageChat(u chat.Usage) map[string]any {
	in := u.Input + u.CacheRead + u.CacheWrite
	return map[string]any{
		"prompt_tokens": in, "completion_tokens": u.Output, "total_tokens": in + u.Output,
		"prompt_tokens_details": map[string]any{"cached_tokens": u.CacheRead, "cache_write_tokens": u.CacheWrite},
	}
}

func renderChat(res chat.Result, model string) ([]byte, error) {
	msg := map[string]any{"role": "assistant", "content": nil}
	var calls []map[string]any
	var text, think, refusal strings.Builder
	hasText := false
	for _, p := range res.Parts {
		switch p.Kind {
		case chat.Text:
			hasText = true
			text.WriteString(p.Text)
		case chat.Thinking:
			think.WriteString(p.Text)
		case chat.Refusal:
			refusal.WriteString(p.Text)
		case chat.ToolCall:
			id := p.ID
			if id == "" {
				id = "call_" + newID()
			}
			args := string(p.Args)
			if len(p.Args) == 0 {
				args = "{}"
			}
			calls = append(calls, map[string]any{
				"id": id, "type": "function",
				"function": map[string]any{"name": p.Name, "arguments": args},
			})
		}
	}
	if hasText {
		msg["content"] = text.String()
	}
	if len(calls) > 0 {
		msg["tool_calls"] = calls
	}
	if t := think.String(); t != "" {
		msg["reasoning_content"] = t
	}
	if t := refusal.String(); t != "" {
		msg["refusal"] = t
	}
	id := res.ID
	if id == "" {
		id = newID()
	}
	if !strings.HasPrefix(id, "chatcmpl-") {
		id = "chatcmpl-" + id
	}
	if res.Model != "" {
		model = res.Model
	}
	return marshal(map[string]any{
		"id": id, "object": "chat.completion", "created": time.Now().Unix(), "model": model,
		"choices": []map[string]any{{"index": 0, "message": msg, "finish_reason": stopToChat(res.Stop)}},
		"usage":   usageChat(res.Usage),
	})
}
