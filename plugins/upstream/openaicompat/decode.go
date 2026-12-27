package openaicompat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type cToolCall struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string          `json:"name,omitempty"`
		Arguments json.RawMessage `json:"arguments,omitempty"`
	} `json:"function"`
}

func (tc cToolCall) args() (string, ir.ArgsForm) {
	raw := bytes.TrimSpace(tc.Function.Arguments)
	switch {
	case len(raw) == 0:
		return "", ir.ArgsAbsent
	case string(raw) == "null":
		return "", ir.ArgsNull
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, ir.ArgsString
	}
	return string(raw), ir.ArgsAbsent
}

type chunk struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Index        json.RawMessage `json:"index"`
		Delta        json.RawMessage `json:"delta"`
		FinishReason string          `json:"finish_reason"`
	} `json:"choices"`
	Usage *cUsage `json:"usage"`
}

type delta struct {
	Content          json.RawMessage `json:"content"`
	ReasoningContent string          `json:"reasoning_content"`
	Reasoning        string          `json:"reasoning"`
	Refusal          string          `json:"refusal"`
	ToolCalls        []cToolCall     `json:"tool_calls"`
}

var modelled = map[string]bool{"role": true, "name": true, "content": true, "reasoning_content": true, "reasoning": true, "refusal": true, "tool_calls": true}

func otherText(raw json.RawMessage) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	for k, v := range m {
		if k == "role" || k == "name" || k == "tool_calls" {
			continue
		}
		var s *string
		if modelled[k] && json.Unmarshal(v, &s) == nil {
			continue
		}
		var x any
		if json.Unmarshal(v, &x) == nil && hasString(x) {
			return true
		}
	}
	return false
}

func hasString(v any) bool {
	switch t := v.(type) {
	case string:
		return t != ""
	case map[string]any:
		for _, x := range t {
			if hasString(x) {
				return true
			}
		}
	case []any:
		for _, x := range t {
			if hasString(x) {
				return true
			}
		}
	}
	return false
}

func text(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

type decoder struct {
	started bool
	tool    int
	toolID  string
	choice  string
	usage   cUsage

	stop      string
	finishRaw string

	sawFinish  bool
	usageAfter bool
}

type part struct {
	class   contract.EventClass
	payload ir.Event
	usage   contract.Usage
}

func stopFromChat(s string) string {
	switch s {
	case "length":
		return "length"
	case "tool_calls", "function_call":
		return "tool"
	case "content_filter":
		return "filter"
	}
	return "stop"
}

func (d *decoder) end() contract.Event {
	return contract.Event{
		Class:        contract.EventEnd,
		Raw:          []byte(doneMarker),
		Protocol:     Protocol,
		Payload:      ir.Event{Kind: ir.KStop, Stop: d.stop, FinishRaw: d.finishRaw},
		FinishReason: d.finishRaw,
	}
}

func (d *decoder) frame(data []byte) ([]contract.Event, error) {
	var ch chunk
	if err := json.Unmarshal(data, &ch); err != nil {
		return nil, fmt.Errorf("decode a stream chunk: %w", err)
	}
	var parts []part
	first := !d.started
	if first {
		d.started, d.tool = true, -1
	}
	stopAt := -1
	other := false
	for _, c := range ch.Choices {

		if index, ok := chatChoiceIndex(c.Index); ok {
			if d.choice == "" {
				d.choice = index
			} else if index != d.choice {
				continue
			}
		}
		var dl delta
		if len(c.Delta) > 0 && string(c.Delta) != "null" {
			if err := json.Unmarshal(c.Delta, &dl); err != nil {
				return nil, fmt.Errorf("decode a stream chunk's delta: %w", err)
			}
			other = other || otherText(c.Delta)
		}

		t := dl.ReasoningContent
		if t == "" {
			t = dl.Reasoning
		}
		if t != "" {
			parts = append(parts, part{class: contract.EventThinking, payload: ir.Event{Kind: ir.KThink, Text: t}})
		}
		if s := text(dl.Content); s != "" {
			parts = append(parts, part{class: contract.EventContent, payload: ir.Event{Kind: ir.KText, Text: s}})
		}
		if dl.Refusal != "" {
			parts = append(parts, part{class: contract.EventContent, payload: ir.Event{Kind: ir.KRefusal, Text: dl.Refusal}})
		}
		for i, tc := range dl.ToolCalls {
			idx := i
			if tc.Index != nil {
				idx = *tc.Index
			}
			args, form := tc.args()

			if idx != d.tool || (tc.ID != "" && tc.ID != d.toolID) {
				d.tool, d.toolID = idx, tc.ID
				parts = append(parts, part{class: contract.EventIrreversible, payload: ir.Event{
					Kind: ir.KToolStart, ID: tc.ID, Name: tc.Function.Name, ToolType: tc.Type, ArgsForm: form, Text: args,
				}})
				continue
			}
			parts = append(parts, part{class: contract.EventContent, payload: ir.Event{Kind: ir.KToolArgs, Text: args, ArgsForm: form, ToolType: tc.Type}})
		}
		if c.FinishReason != "" {
			d.stop, d.finishRaw, d.sawFinish = stopFromChat(c.FinishReason), c.FinishReason, true
			stopAt = len(parts)
			parts = append(parts, part{class: contract.EventMetadata, payload: ir.Event{Kind: ir.KStop, Stop: d.stop, FinishRaw: c.FinishReason}})
		}
	}
	var use contract.Usage
	var irUse ir.Usage
	if ch.Usage.counted() {
		d.usage.merge(*ch.Usage)
		irUse = d.usage.usage()
		use = measured(irUse)
		if d.sawFinish {
			d.usageAfter = true
		}
	}
	switch {
	case len(ch.Choices) == 0 && ch.Usage != nil:

		parts = []part{{class: contract.EventUsage, payload: ir.Event{Kind: ir.KUsage, Usage: irUse}, usage: use}}
	case stopAt >= 0:

		parts[stopAt].payload.Usage, parts[stopAt].usage = irUse, use
	case len(parts) == 0:

		p := ir.Event{Kind: ir.KUsage, Usage: irUse}
		if first {
			p = ir.Event{Kind: ir.KStart, MsgID: ch.ID, Model: ch.Model, Usage: irUse}
		}
		parts = append(parts, part{class: contract.EventMetadata, payload: p, usage: use})
	case use != nil:

		parts = append(parts, part{class: contract.EventMetadata, payload: ir.Event{Kind: ir.KUsage, Usage: irUse}, usage: use})
	}
	if other {
		parts[0].payload.OtherText = true
	}
	if first && parts[0].payload.Kind != ir.KStart {
		parts = append([]part{{class: contract.EventMetadata, payload: ir.Event{Kind: ir.KStart, MsgID: ch.ID, Model: ch.Model}}}, parts...)
	}
	return d.place(data, parts), nil
}

func (*decoder) place(data []byte, parts []part) []contract.Event {
	out := make([]contract.Event, len(parts))
	for i, p := range parts {
		out[i] = contract.Event{Class: p.class, Protocol: Protocol, Payload: p.payload, Usage: p.usage}
	}
	rawAt := 0
	if len(parts) > 1 && parts[0].payload.Kind == ir.KStart {
		rawAt = 1
	}
	out[rawAt].Raw = append([]byte(nil), data...)
	return out
}

func chatChoiceIndex(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		raw = json.RawMessage(s)
	}
	var n json.Number
	if json.Unmarshal(raw, &n) != nil {
		return "", false
	}
	index, err := n.Int64()
	if err != nil {
		var f float64
		if json.Unmarshal(raw, &f) != nil || f < 0 || f != float64(int64(f)) {
			return "", false
		}
		index = int64(f)
	}
	if index < 0 {
		return "", false
	}
	return fmt.Sprint(index), true
}

func isDone(data string) bool { return strings.TrimSpace(data) == doneMarker }
