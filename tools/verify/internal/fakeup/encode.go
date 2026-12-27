package fakeup

import (
	"encoding/json"
	"strconv"
	"strings"
)

type encoder struct {
	proto string
	id    string
	model string
	seq   int
}

func token(i int) string { return "w" + strconv.Itoa(i) + " " }

func text(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(token(i))
	}
	return b.String()
}

func js(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func data(v any) string { return "data: " + js(v) + "\n\n" }

func event(name string, v any) string { return "event: " + name + "\ndata: " + js(v) + "\n\n" }

func (e *encoder) chunk(delta map[string]any, finish any, usage any) map[string]any {
	c := map[string]any{
		"id": "chatcmpl-" + e.id, "object": "chat.completion.chunk", "created": 1767225600, "model": e.model,
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
	}
	if usage != nil {
		c["usage"] = usage
	}
	return c
}

func (e *encoder) next() int {
	n := e.seq
	e.seq++
	return n
}

func (e *encoder) open() string {
	switch e.proto {
	case "messages":
		return event("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": "msg_" + e.id, "type": "message", "role": "assistant", "model": e.model, "content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": map[string]any{"input_tokens": 20, "output_tokens": 1}}}) +
			event("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
	case "responses":
		item := map[string]any{"id": "msg_" + e.id, "type": "message", "status": "in_progress", "role": "assistant", "content": []any{}}
		return event("response.created", map[string]any{"type": "response.created", "sequence_number": e.next(), "response": e.response("in_progress", nil, 0)}) +
			event("response.output_item.added", map[string]any{"type": "response.output_item.added", "sequence_number": e.next(), "output_index": 0, "item": item}) +
			event("response.content_part.added", map[string]any{"type": "response.content_part.added", "sequence_number": e.next(), "item_id": "msg_" + e.id, "output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}})
	}
	return data(e.chunk(map[string]any{"role": "assistant", "content": ""}, nil, nil))
}

func (e *encoder) delta(i int) string {
	switch e.proto {
	case "messages":
		return event("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": token(i)}})
	case "responses":
		return event("response.output_text.delta", map[string]any{"type": "response.output_text.delta", "sequence_number": e.next(), "item_id": "msg_" + e.id, "output_index": 0, "content_index": 0, "delta": token(i)})
	}
	return data(e.chunk(map[string]any{"content": token(i)}, nil, nil))
}

func (e *encoder) response(status string, output []any, n int) map[string]any {
	r := map[string]any{"id": "resp_" + e.id, "object": "response", "created_at": 1767225600, "status": status, "model": e.model, "output": output}
	if output == nil {
		r["output"] = []any{}
	}
	if status == "completed" {
		r["usage"] = map[string]any{"input_tokens": 20, "output_tokens": n, "total_tokens": 20 + n}
	}
	return r
}

func (e *encoder) close(n int) string {
	full := text(n)
	switch e.proto {
	case "messages":
		return event("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0}) +
			event("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil}, "usage": map[string]any{"output_tokens": n}}) +
			event("message_stop", map[string]any{"type": "message_stop"})
	case "responses":
		item := map[string]any{"id": "msg_" + e.id, "type": "message", "status": "completed", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": full, "annotations": []any{}}}}
		return event("response.output_text.done", map[string]any{"type": "response.output_text.done", "sequence_number": e.next(), "item_id": "msg_" + e.id, "output_index": 0, "content_index": 0, "text": full}) +
			event("response.content_part.done", map[string]any{"type": "response.content_part.done", "sequence_number": e.next(), "item_id": "msg_" + e.id, "output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": full, "annotations": []any{}}}) +
			event("response.output_item.done", map[string]any{"type": "response.output_item.done", "sequence_number": e.next(), "output_index": 0, "item": item}) +
			event("response.completed", map[string]any{"type": "response.completed", "sequence_number": e.next(), "response": e.response("completed", []any{item}, n)})
	}
	usage := map[string]any{"prompt_tokens": 20, "completion_tokens": n, "total_tokens": 20 + n}
	return data(e.chunk(map[string]any{}, "stop", usage)) + "data: [DONE]\n\n"
}

func (e *encoder) whole(n int) string {
	full := text(n)
	switch e.proto {
	case "messages":
		return js(map[string]any{"id": "msg_" + e.id, "type": "message", "role": "assistant", "model": e.model, "content": []any{map[string]any{"type": "text", "text": full}}, "stop_reason": "end_turn", "stop_sequence": nil, "usage": map[string]any{"input_tokens": 20, "output_tokens": n}})
	case "responses":
		item := map[string]any{"id": "msg_" + e.id, "type": "message", "status": "completed", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": full, "annotations": []any{}}}}
		return js(e.response("completed", []any{item}, n))
	}
	return js(map[string]any{
		"id": "chatcmpl-" + e.id, "object": "chat.completion", "created": 1767225600, "model": e.model,
		"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": full}, "finish_reason": "stop"}},
		"usage":   map[string]any{"prompt_tokens": 20, "completion_tokens": n, "total_tokens": 20 + n},
	})
}
