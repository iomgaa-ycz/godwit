package chatresponses

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/responses"
)

func wireName(name string) string { return responses.ToolName(name) }
func callID(id string, pos int) string {
	if id == "" {
		return fmt.Sprintf("call_%d", pos)
	}
	if utf8.RuneCountInString(id) <= 64 {
		return id
	}
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:])
}

func toolIDs(messages []ir.Message) map[int]string {
	ids := map[int]string{}
	used := map[string]bool{}
	var missing []int
	pos := 0
	for _, m := range messages {
		for _, p := range m.Parts {
			pos++
			var id string
			switch p.Kind {
			case ir.ToolCall:
				id = p.ID
			case ir.ToolResult:
				id = p.CallID
			default:
				continue
			}
			if id == "" {
				missing = append(missing, pos)
			} else {
				ids[pos] = callID(id, pos)
				used[ids[pos]] = true
			}
		}
	}
	for _, at := range missing {
		id := callID("", at)
		for suffix := 1; used[id]; suffix++ {
			id = fmt.Sprintf("call_%d_%d", at, suffix)
		}
		ids[at] = id
		used[id] = true
	}
	return ids
}

type item map[string]any

func textMessage(role, typ, text string) item {
	return item{"type": "message", "role": role, "content": []item{{"type": typ, "text": text}}}
}

func image(p ir.Part) item {
	u := p.URL
	if u == "" {
		u = "data:" + p.MediaType + ";base64," + p.Data
	}
	return item{"type": "input_image", "image_url": u, "detail": "auto"}
}

func arguments(p ir.Part) string {
	s := strings.TrimSpace(string(p.Args))
	if s == "" || s == "null" || s == `""` {
		return "{}"
	}
	var v map[string]json.RawMessage
	if json.Unmarshal([]byte(s), &v) == nil && v != nil {
		return s
	}
	b, _ := json.Marshal(map[string]string{"input": string(p.Args)})
	return string(b)
}

func requestBody(r *ir.Request, model string) ([]byte, error) {
	input := []item{}
	ids := toolIDs(r.Messages)

	pos := 0
	var unnamed []int
	for _, m := range r.Messages {
		var content []item
		flush := func() {
			if len(content) > 0 {
				input = append(input, item{"type": "message", "role": m.Role, "content": content})
				content = nil
			}
		}
		for _, p := range m.Parts {
			pos++
			switch p.Kind {
			case ir.Text, ir.Refusal:
				if strings.TrimSpace(p.Text) != "" {
					typ := "input_text"
					if m.Role == "assistant" {
						typ = "output_text"
					}
					content = append(content, item{"type": typ, "text": p.Text})
				}
			case ir.Image:
				if m.Role != "assistant" {
					content = append(content, image(p))
				}
			case ir.File:
				s := "[attachment " + p.MediaType + "]"
				if p.URL != "" {
					s = "[attachment " + p.MediaType + ": " + p.URL + "]"
				}
				typ := "input_text"
				if m.Role == "assistant" {
					typ = "output_text"
				}
				content = append(content, item{"type": typ, "text": s})
			case ir.ToolCall:
				flush()
				if p.ID == "" {
					unnamed = append(unnamed, pos)
				}
				input = append(input, item{"type": "function_call", "call_id": ids[pos], "name": wireName(p.Name), "arguments": arguments(p)})
			case ir.ToolResult:
				flush()
				var output any = p.Text
				if len(p.Images) > 0 {
					parts := []item{{"type": "input_text", "text": p.Text}}
					for _, im := range p.Images {
						parts = append(parts, image(im))
					}
					output = parts
				}
				at := pos
				if p.CallID == "" && len(unnamed) > 0 {
					at, unnamed = unnamed[0], unnamed[1:]
				}
				input = append(input, item{"type": "function_call_output", "call_id": ids[at], "output": output, "name": p.Name})
			}
		}
		flush()
	}
	input = pair(input)
	out := item{"model": model, "input": input}
	if r.System != "" {
		out["instructions"] = r.System
	}
	if r.CacheKey != "" {
		out["prompt_cache_key"] = r.CacheKey
	}
	if r.Effort != "" {
		out["reasoning"] = item{"effort": r.Effort}
	}
	if len(r.Tools) > 0 {
		tools := []item{}
		for _, t := range r.Tools {
			s := t.Schema
			if len(s) == 0 || string(s) == "null" {
				s = json.RawMessage(`{"type":"object","properties":{}}`)
			}
			tools = append(tools, item{"type": "function", "name": wireName(t.Name), "description": t.Description, "parameters": s, "strict": t.Strict})
		}
		out["tools"] = tools
		if r.Parallel != nil {
			out["parallel_tool_calls"] = *r.Parallel
		}
	}
	if r.ToolChoice != "" {
		if n, ok := strings.CutPrefix(r.ToolChoice, "name:"); ok {
			out["tool_choice"] = item{"type": "function", "name": wireName(n)}
		} else {
			out["tool_choice"] = r.ToolChoice
		}
	}
	if len(r.Format) > 0 {
		var f struct {
			Type   string                     `json:"type"`
			Schema map[string]json.RawMessage `json:"json_schema"`
		}
		if err := json.Unmarshal(r.Format, &f); err != nil {
			return nil, fmt.Errorf("decode response format: %w", err)
		}
		switch f.Type {
		case "json_object":
			out["text"] = item{"format": item{"type": "json_object"}}
		case "json_schema":
			s := f.Schema
			format := item{"type": "json_object"}
			if len(s["schema"]) > 0 && string(s["schema"]) != "null" {
				format = item{"type": "json_schema", "schema": s["schema"], "name": "response"}
				for _, k := range []string{"name", "strict", "description"} {
					if v, ok := s[k]; ok {
						format[k] = v
					}
				}
			}
			out["text"] = item{"format": format}
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode Responses request: %w", err)
	}
	return b, nil
}

func pair(input []item) []item {
	calls := map[string]bool{}
	answered := map[string]bool{}
	for _, it := range input {
		if it["type"] == "function_call" {
			calls[it["call_id"].(string)] = true
		}
	}
	out := []item{}
	for _, it := range input {
		if it["type"] != "function_call_output" {
			out = append(out, it)
			continue
		}
		id := it["call_id"].(string)
		if answered[id] {
			continue
		}
		answered[id] = true
		if !calls[id] {
			text, ok := it["output"].(string)
			if !ok {
				b, _ := json.Marshal(it["output"])
				text = string(b)
			}
			chars := []rune(text)
			if len(chars) > 16000 {
				text = string(chars[:16000]) + "\n...[truncated]"
			}
			name, _ := it["name"].(string)
			if name == "" {
				name = "tool"
			}
			out = append(out, textMessage("assistant", "output_text", "[Previous "+name+" result; call_id="+id+"]: "+text))
			continue
		}
		delete(it, "name")
		out = append(out, it)
	}

	fixed := []item{}
	for _, it := range out {
		fixed = append(fixed, it)
		if it["type"] == "function_call" {
			id := it["call_id"].(string)
			if !answered[id] {
				fixed = append(fixed, item{"type": "function_call_output", "call_id": id, "output": "[The result of this tool call is unavailable: the turn was interrupted.]"})
				answered[id] = true
			}
		}
	}
	return fixed
}
