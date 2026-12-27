package openaicompat

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type dashReply struct {
	meta    map[string]any
	choices map[int]*dashChoice
	usage   map[string]any
}

type dashChoice struct {
	Index        int            `json:"index"`
	Message      map[string]any `json:"message"`
	FinishReason any            `json:"finish_reason"`
	Logprobs     any            `json:"logprobs,omitempty"`
	tools        map[int]map[string]any
	text         map[string]*strings.Builder
	toolText     map[int]map[string]*strings.Builder
}

func (d *dashReply) add(raw []byte) error {
	var frame struct {
		ID, Model string
		Choices   []struct {
			Index        json.RawMessage
			Delta        map[string]any
			FinishReason *string `json:"finish_reason"`
			Logprobs     json.RawMessage
		}
		Usage map[string]any
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return fmt.Errorf("decode collected Chat frame: %w", err)
	}
	if d.meta == nil {
		d.meta = map[string]any{"object": "chat.completion"}
		d.choices = make(map[int]*dashChoice)
	}
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return fmt.Errorf("decode collected Chat metadata: %w", err)
	}
	for key, value := range metadata {
		switch key {
		case "object", "choices", "usage":

			continue
		case "id":
			if frame.ID == "" {
				continue
			}
		case "model":
			if frame.Model == "" {
				continue
			}
		}

		if string(value) != "null" || d.meta[key] == nil {
			d.meta[key] = value
		}
	}
	for _, choice := range frame.Choices {
		key, ok := chatChoiceIndex(choice.Index)
		if !ok {
			return errors.New("collected Chat choice has no readable index")
		}
		index, err := strconv.Atoi(key)
		if err != nil {
			return fmt.Errorf("decode collected Chat choice index: %w", err)
		}
		c := d.choices[index]
		if c == nil {
			c = &dashChoice{Index: index, Message: map[string]any{"role": "assistant", "content": nil}, tools: make(map[int]map[string]any), text: make(map[string]*strings.Builder), toolText: make(map[int]map[string]*strings.Builder)}
			d.choices[index] = c
		}
		if choice.FinishReason != nil {
			c.FinishReason = *choice.FinishReason
		}
		if len(choice.Logprobs) > 0 {
			var fields map[string]any
			if err := json.Unmarshal(choice.Logprobs, &fields); err != nil {
				return fmt.Errorf("decode collected Chat logprobs: %w", err)
			}
			target, _ := c.Logprobs.(map[string]any)
			if fields != nil {
				if target == nil {
					target = make(map[string]any)
				}
				for field, value := range fields {
					if entries, ok := value.([]any); ok {
						if prior, exists := target[field].([]any); exists {
							target[field] = append(prior, entries...)
						} else {
							target[field] = entries
						}
					} else if _, present := target[field]; value != nil || !present {
						target[field] = value
					}
				}
				c.Logprobs = target
			} else if c.Logprobs == nil {
				c.Logprobs = json.RawMessage("null")
			}
		}
		for key, value := range choice.Delta {
			switch key {
			case "content", "reasoning_content", "reasoning", "refusal":
				if value == nil {
					continue
				}
				if fragments, ok := value.([]any); ok && key == "content" {
					if c.text[key] != nil {
						return errors.New("collected Chat content changed shape")
					}
					prior, _ := c.Message[key].([]any)
					c.Message[key] = append(prior, fragments...)
				} else if fragment, ok := value.(string); ok {
					if _, array := c.Message[key].([]any); array {
						return errors.New("collected Chat content changed shape")
					}
					appendDashText(c.text, key, fragment)
				} else {
					return errors.New("collected Chat text delta has an unsupported shape")
				}
			case "tool_calls":
				if value == nil {
					continue
				}
				tools, ok := value.([]any)
				if !ok {
					return errors.New("collected Chat tool delta is not an array")
				}
				for _, value := range tools {
					tool, ok := value.(map[string]any)
					if !ok {
						return errors.New("collected Chat tool delta is not an object")
					}
					numeric, ok := tool["index"].(float64)
					if !ok || numeric < 0 || numeric != float64(int(numeric)) {
						return errors.New("collected Chat tool delta has no readable index")
					}
					idx := int(numeric)
					if c.tools[idx] == nil {
						c.tools[idx] = make(map[string]any)
						c.toolText[idx] = make(map[string]*strings.Builder)
					}
					for key, value := range tool {
						switch key {
						case "index":
						case "function":
							function, ok := value.(map[string]any)
							if !ok {
								return errors.New("collected Chat function delta is not an object")
							}
							target, _ := c.tools[idx][key].(map[string]any)
							if target == nil {
								target = make(map[string]any)
								c.tools[idx][key] = target
							}
							for field, value := range function {
								if fragment, ok := value.(string); ok {
									appendDashText(c.toolText[idx], field, fragment)
								} else {
									target[field] = value
								}
							}
						default:
							c.tools[idx][key] = value
						}
					}
				}
			default:
				c.Message[key] = value
			}
		}
	}
	if frame.Usage != nil {
		if d.usage == nil {
			d.usage = make(map[string]any)
		}
		mergeDashUsage(d.usage, frame.Usage)
	}
	return nil
}

func mergeDashUsage(dst, src map[string]any) {
	for key, value := range src {
		switch value := value.(type) {
		case map[string]any:
			target, _ := dst[key].(map[string]any)
			if target == nil {
				target = make(map[string]any)
				dst[key] = target
			}
			mergeDashUsage(target, value)
		case float64:
			old, exists := dst[key].(float64)
			if key == "prompt_tokens" || key == "completion_tokens" || key == "total_tokens" {
				dst[key] = max(old, value)
			} else if value > 0 || !exists {
				dst[key] = value
			}
		default:
			dst[key] = value
		}
	}
}

func (d *dashReply) finish() ([]byte, error) {
	if d.meta == nil {
		return nil, errors.New("upstream stream contained no Chat frames")
	}
	indexes := make([]int, 0, len(d.choices))
	for index := range d.choices {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	choices := make([]*dashChoice, 0, len(indexes))
	for _, index := range indexes {
		c := d.choices[index]
		for field, text := range c.text {
			c.Message[field] = text.String()
		}
		tools := make([]int, 0, len(c.tools))
		for index := range c.tools {
			tools = append(tools, index)
		}
		sort.Ints(tools)
		if len(tools) > 0 {
			calls := make([]map[string]any, 0, len(tools))
			for _, index := range tools {
				function, _ := c.tools[index]["function"].(map[string]any)
				for field, text := range c.toolText[index] {
					function[field] = text.String()
				}
				calls = append(calls, c.tools[index])
			}
			c.Message["tool_calls"] = calls
		}
		choices = append(choices, c)
	}
	output, _ := d.usage["completion_tokens"].(float64)

	for i, c := range choices {
		if c.FinishReason == "network_error" || c.FinishReason == "error" {
			if i > 0 {
				return nil, c.failure(output)
			}
			break
		}
	}
	if len(choices) > 0 && choices[0].failure(output) == nil {
		for _, c := range choices[1:] {
			if f := c.failure(output); f != nil {
				return nil, f
			}
		}
	}
	d.meta["choices"] = choices
	if d.usage != nil {
		d.meta["usage"] = d.usage
	}
	b, err := json.Marshal(d.meta)
	if err != nil {
		return nil, fmt.Errorf("encode collected Chat reply: %w", err)
	}
	return b, nil
}

func (c *dashChoice) failure(outputTokens float64) *contract.Failure {
	fail := func(category contract.Category, message string) *contract.Failure {
		return &contract.Failure{Category: category, Message: message}
	}
	finish, _ := c.FinishReason.(string)
	if finish == "network_error" || finish == "error" {
		return fail(contract.Transient, "upstream_finish_error: a collected choice ended with an upstream error")
	}
	truncated := finish == "length" || finish == "max_tokens" || finish == "model_context_window_exceeded"
	seen := make(map[string]bool)
	toolsOK, nullOnly := true, true
	for _, tool := range c.tools {
		id, _ := tool["id"].(string)
		function, _ := tool["function"].(map[string]any)
		name, _ := function["name"].(string)
		args, exists := function["arguments"]
		_, isString := args.(string)
		shapeOK := id != "" && !seen[id] && tool["type"] == "function" && name != ""
		toolsOK = toolsOK && shapeOK && isString
		nullOnly = nullOnly && shapeOK && (isString || exists && args == nil)
		seen[id] = true
	}
	if !toolsOK {
		switch {
		case truncated:
			return fail(contract.ResultInvalid, "tool_truncated: a collected tool call was cut off by the length limit")
		case nullOnly:
			return fail(contract.ResultInvalid, "tool_arguments_null: a collected tool call came with null arguments")
		default:
			return fail(contract.Transient, "tool_incomplete: a collected tool call came without its id, type, name or arguments")
		}
	}
	content, _ := c.Message["content"].(string)
	if strings.TrimSpace(content) != "" || len(c.tools) > 0 {
		return nil
	}
	if truncated {
		return fail(contract.ResultInvalid, "length_without_content: a collected choice was cut off before any text")
	}
	if finish == "content_filter" || finish == "refusal" || finish == "sensitive" {
		f := fail(contract.ResultInvalid, "filtered_without_content: a collected choice was filtered before any text")
		f.Refused = true
		return f
	}
	anyOutput := false
	for field, value := range c.Message {
		if field != "role" && field != "name" && field != "tool_calls" {
			anyOutput = anyOutput || hasString(value)
		}
	}
	if finish != "" && (anyOutput || outputTokens > 0) {
		return nil
	}
	return fail(contract.Transient, "empty_completion: a collected choice produced nothing usable")
}

func appendDashText(fields map[string]*strings.Builder, field, fragment string) {
	if fields[field] == nil {
		fields[field] = new(strings.Builder)
	}
	_, _ = fields[field].WriteString(fragment)
}
