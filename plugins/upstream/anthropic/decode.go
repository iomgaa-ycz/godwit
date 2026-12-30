package anthropic

import (
	"encoding/json"
	"fmt"
	"strings"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type decoder struct {
	server     map[int]bool
	whole      map[int]bool
	emptyInput map[int]bool
	clientTool bool
	write1h    int
	finish     string
	pass       bool
}

type frame struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage aUsage `json:"usage"`
	} `json:"message"`
	ContentBlock struct {
		Type     string          `json:"type"`
		ID       string          `json:"id"`
		Name     string          `json:"name"`
		Text     string          `json:"text"`
		Thinking string          `json:"thinking"`
		Input    json.RawMessage `json:"input"`
	} `json:"content_block"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage aUsage `json:"usage"`
}

func (d *decoder) frame(data []byte) ([]contract.Event, error) {
	var f frame
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("decode Messages frame: %w", err)
	}
	var out []contract.Event
	emit := func(class contract.EventClass, p ir.Event) {
		e := contract.Event{Class: class, Protocol: Protocol, Payload: p}
		if class == contract.EventMetadata || class == contract.EventUsage {
			e.Usage = measured(p.Usage)
		}
		out = append(out, e)
	}
	switch f.Type {
	case "message_start":
		emit(contract.EventMetadata, ir.Event{Kind: ir.KStart, MsgID: f.Message.ID, Model: f.Message.Model, Usage: d.usage(f.Message.Usage)})
	case "content_block_start":
		if d.server == nil {
			d.server, d.whole, d.emptyInput = map[int]bool{}, map[int]bool{}, map[int]bool{}
		}
		b := f.ContentBlock
		d.server[f.Index], d.whole[f.Index], d.emptyInput[f.Index] = b.Type == "server_tool_use", false, false
		switch b.Type {
		case "tool_use":
			d.clientTool = true
			emit(contract.EventIrreversible, ir.Event{Kind: ir.KToolStart, ID: b.ID, Name: b.Name, ToolType: "function"})
			var input map[string]json.RawMessage
			if json.Unmarshal(b.Input, &input) == nil && input != nil {
				if len(input) > 0 {
					d.whole[f.Index] = true
					emit(contract.EventIrreversible, ir.Event{Kind: ir.KToolArgs, Text: string(b.Input), ArgsForm: ir.ArgsString})
				} else {
					d.emptyInput[f.Index] = true
				}
			}
		case "text":
			if b.Text != "" {
				emit(contract.EventContent, ir.Event{Kind: ir.KText, Text: b.Text})
			}
		case "thinking":
			if b.Thinking != "" {
				emit(contract.EventThinking, ir.Event{Kind: ir.KThink, Text: b.Thinking})
			}
		}
	case "content_block_delta":
		if d.server[f.Index] {
			break
		}
		switch f.Delta.Type {
		case "text_delta":
			emit(contract.EventContent, ir.Event{Kind: ir.KText, Text: f.Delta.Text})
		case "thinking_delta":
			emit(contract.EventThinking, ir.Event{Kind: ir.KThink, Text: f.Delta.Thinking})
		case "input_json_delta":
			if strings.TrimSpace(f.Delta.PartialJSON) != "" {
				delete(d.emptyInput, f.Index)
			}
			if !d.whole[f.Index] {
				emit(contract.EventIrreversible, ir.Event{Kind: ir.KToolArgs, Text: f.Delta.PartialJSON, ArgsForm: ir.ArgsString})
			}
		}
	case "content_block_stop":

		if d.emptyInput[f.Index] {
			emit(contract.EventIrreversible, ir.Event{Kind: ir.KToolArgs, Text: "{}", ArgsForm: ir.ArgsString})
		}
		delete(d.emptyInput, f.Index)
	case "message_delta":

		emit(contract.EventUsage, ir.Event{Kind: ir.KUsage, Usage: d.usage(f.Usage)})
		if f.Delta.StopReason != "" {
			d.finish = f.Delta.StopReason
			if !d.pass {
				emit(contract.EventEnd, ir.Event{Kind: ir.KStop, Stop: d.stop(), FinishRaw: d.finish})
			}
		}
	case "message_stop":
		emit(contract.EventEnd, ir.Event{Kind: ir.KStop, Stop: d.stop(), FinishRaw: d.finish})
	}
	if len(out) > 0 {
		if !d.pass {
			out[0].Raw = data
		}
		if out[len(out)-1].Class == contract.EventEnd {
			out[len(out)-1].FinishReason = d.finish
		}
	}
	return out, nil
}

func (d *decoder) stop() string {
	stop := stopFromAnthropic(d.finish)
	if stop == "stop" && d.clientTool {
		return "tool"
	}
	return stop
}

func stopFromAnthropic(s string) string {
	switch s {
	case "max_tokens", "model_context_window_exceeded", "length":
		return "length"
	case "tool_use", "tool_calls", "function_call":
		return "tool"
	case "refusal", "content_filter":
		return "filter"
	}
	return "stop"
}

type aUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheCreation            *struct {
		Ephemeral5m int `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

func (u aUsage) usage() ir.Usage {
	out := ir.Usage{Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CacheReadInputTokens, CacheWrite: u.CacheCreationInputTokens}
	if c := u.CacheCreation; c != nil {
		out.CacheWrite = max(out.CacheWrite, c.Ephemeral5m+c.Ephemeral1h)
		out.CacheWrite1h = max(min(c.Ephemeral1h, out.CacheWrite), 0)
	}
	return out
}

func (d *decoder) usage(u aUsage) ir.Usage {
	out := u.usage()
	if out.CacheWrite <= 0 {
		return out
	}
	if out.CacheWrite1h == 0 {
		out.CacheWrite1h = min(d.write1h, out.CacheWrite)
	}
	d.write1h = out.CacheWrite1h
	return out
}

func measured(u ir.Usage) contract.Usage {
	if u == (ir.Usage{}) {
		return nil
	}
	q := func(n int) contract.Quantity {
		return contract.Quantity{Value: float64(n), Source: contract.SourceMeasured}
	}
	out := contract.Usage{"input_tokens": q(u.Input), "output_tokens": q(u.Output), "cache_read_tokens": q(u.CacheRead), "cache_write_tokens": q(u.CacheWrite)}
	if u.CacheWrite1h > 0 {
		out["cache_write_1h_tokens"] = q(u.CacheWrite1h)
	}
	return out
}
