package codex

import (
	"strconv"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

type toolState struct {
	id, name                    string
	started, args, done, closed bool
	pending                     []string
}
type decoder struct {
	tools        map[int]*toolState
	aliases      map[string]int
	order        []int
	deferred     []contract.Event
	back         map[string]string
	said, called bool
	usage        ir.Usage
}

func event(p ir.Event) contract.Event {
	class := contract.EventMetadata
	switch p.Kind {
	case ir.KText, ir.KRefusal:
		class = contract.EventContent
	case ir.KThink:
		class = contract.EventThinking
	case ir.KToolStart, ir.KToolArgs:
		class = contract.EventIrreversible
	case ir.KUsage:
		class = contract.EventUsage
	case ir.KStop:
		class = contract.EventEnd
	}
	e := contract.Event{Class: class, Payload: p}
	if class == contract.EventUsage {
		e.Usage = measured(p.Usage)
	}
	if class == contract.EventEnd {
		e.FinishReason = p.FinishRaw
	}
	return e
}

func usage(v gjson.Result) ir.Usage {
	read := max(0, int(v.Get("input_tokens_details.cached_tokens").Int()))
	write := max(0, int(v.Get("input_tokens_details.cache_write_tokens").Int()))
	return ir.Usage{Input: max(0, int(v.Get("input_tokens").Int())-read-write), Output: max(0, int(v.Get("output_tokens").Int())), CacheRead: read, CacheWrite: write}
}

func measured(u ir.Usage) contract.Usage {
	if u == (ir.Usage{}) {
		return nil
	}
	q := func(n int) contract.Quantity {
		return contract.Quantity{Value: float64(n), Source: contract.SourceMeasured}
	}
	return contract.Usage{"input_tokens": q(u.Input), "output_tokens": q(u.Output), "cache_read_tokens": q(u.CacheRead), "cache_write_tokens": q(u.CacheWrite)}
}

func (d *decoder) frame(v gjson.Result) []contract.Event {
	var out []contract.Event
	emit := func(p ir.Event) { out = append(out, event(p)) }
	typ := v.Get("type").String()
	switch typ {
	case "response.created":
		emit(ir.Event{Kind: ir.KStart, MsgID: v.Get("response.id").String(), Model: v.Get("response.model").String()})
	case "response.output_text.delta", "response.refusal.delta", "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		k := ir.KThink
		if typ == "response.output_text.delta" {
			k = ir.KText
		}
		if typ == "response.refusal.delta" {
			k = ir.KRefusal
		}
		text := v.Get("delta").String()
		if (k == ir.KText || k == ir.KRefusal) && text != "" {
			d.said = true
		}

		p := ir.Event{Kind: k, Text: text}
		if len(d.order) > 0 {
			d.deferred = append(d.deferred, event(p))
		} else {
			emit(p)
		}
	case "response.output_item.added", "response.output_item.done", "response.function_call_arguments.delta", "response.function_call_arguments.done":
		it := v.Get("item")
		if (typ == "response.output_item.added" || typ == "response.output_item.done") && it.Get("type").String() != "function_call" {
			break
		}
		t := d.tool(v)
		if t.closed {
			break
		}
		if id := it.Get("call_id").String(); id != "" {
			t.id = id
		}
		if name := it.Get("name").String(); name != "" {
			t.name = name
		}
		if t.id == "" {
			t.id = v.Get("call_id").String()
		}
		if t.name == "" {
			t.name = v.Get("name").String()
		}
		switch typ {
		case "response.output_item.added":
			if s := it.Get("arguments").String(); s != "" && !t.args {
				t.pending = append(t.pending, s)
				t.args = true
			}
		case "response.function_call_arguments.delta":
			if s := v.Get("delta").String(); s != "" {
				t.pending = append(t.pending, s)
				t.args = true
			}
		default:
			if !t.args {
				full := v.Get("arguments").String()
				if typ == "response.output_item.done" {
					full = it.Get("arguments").String()
				}
				if full != "" {
					t.pending = append(t.pending, full)
					t.args = true
				}
			}
			t.done = true
		}
		out = append(out, d.drain()...)
	case "response.completed", "response.incomplete":
		for _, t := range d.tools {
			t.done = true
		}
		out = append(out, d.drain()...)
		u := usage(v.Get("response.usage"))
		d.usage.Add(u)
		emit(ir.Event{Kind: ir.KUsage, Usage: u})
		if typ == "response.completed" && !d.said && d.usage == (ir.Usage{}) {
			out = append(out, contract.Event{Class: contract.EventError, Err: &contract.Failure{Category: contract.Transient, Status: 502, Message: "an empty reply (the model answered nothing; try again)", EmptyReply: true}})
			break
		}
		stop, raw := "stop", "completed"
		if d.called {
			stop = "tool"
		}
		if typ == "response.incomplete" {
			raw = v.Get("response.incomplete_details.reason").String()
			stop = "length"
			if raw == "content_filter" {
				stop = "filter"
			}
		}
		emit(ir.Event{Kind: ir.KStop, Stop: stop, FinishRaw: raw})
	}
	return out
}

func (d *decoder) tool(v gjson.Result) *toolState {
	if d.tools == nil {
		d.tools = map[int]*toolState{}
		d.aliases = map[string]int{}
	}
	index := int(v.Get("output_index").Int())
	alias := v.Get("item_id").String()
	if alias == "" {
		alias = v.Get("item.id").String()
	}
	if !v.Get("output_index").Exists() {
		if n, ok := d.aliases[alias]; ok {
			index = n
		}
	}
	if alias != "" {
		d.aliases[alias] = index
	}
	t := d.tools[index]
	if t == nil {
		t = &toolState{}
		d.tools[index] = t
		d.order = append(d.order, index)
	}
	return t
}

func (d *decoder) drain() []contract.Event {
	var out []contract.Event
	for len(d.order) > 0 {
		i := d.order[0]
		t := d.tools[i]
		if t.name == "" {
			break
		}
		if !t.started {
			id := t.id
			if id == "" {
				id = "call_" + strconv.Itoa(i)
			}
			name := t.name
			if n, ok := d.back[name]; ok {
				name = n
			}
			out = append(out, event(ir.Event{Kind: ir.KToolStart, ID: id, Name: name, ToolType: "function"}))
			t.started = true
			d.called, d.said = true, true
		}
		for _, s := range t.pending {
			out = append(out, event(ir.Event{Kind: ir.KToolArgs, Text: s, ArgsForm: ir.ArgsString}))
		}
		t.pending = nil
		if !t.done {
			break
		}
		t.closed = true
		d.order = d.order[1:]
		out = append(out, d.deferred...)
		d.deferred = nil
	}
	return out
}
