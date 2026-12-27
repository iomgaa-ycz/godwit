package chat

import (
	"context"
	"errors"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
)

func stopOf(raw string) string {
	switch raw {
	case "length":
		return "length"
	case "tool_calls":
		return "tool"
	case "content_filter":
		return "filter"
	}
	return "stop"
}

func fin(raw string) ir.Event { return ir.Event{Kind: ir.KStop, Stop: stopOf(raw), FinishRaw: raw} }

func text(s string) ir.Event    { return ir.Event{Kind: ir.KText, Text: s} }
func think(s string) ir.Event   { return ir.Event{Kind: ir.KThink, Text: s} }
func refusal(s string) ir.Event { return ir.Event{Kind: ir.KRefusal, Text: s} }

func tool(id, typ, name string, form ir.ArgsForm, args string) ir.Event {
	return ir.Event{Kind: ir.KToolStart, ID: id, ToolType: typ, Name: name, ArgsForm: form, Text: args}
}

func goodTool(id string) ir.Event {
	return tool(id, "function", "get_weather", ir.ArgsString, `{"city":"x"}`)
}

func out(n float64, src contract.Source) contract.Usage {
	return contract.Usage{
		"input_tokens":  {Value: 14, Source: contract.SourceMeasured},
		"output_tokens": {Value: n, Source: src},
	}
}

func measured(n float64) contract.Usage { return out(n, contract.SourceMeasured) }

func classOf(k ir.EventKind) contract.EventClass {
	switch k {
	case ir.KText, ir.KRefusal:
		return contract.EventContent
	case ir.KThink:
		return contract.EventThinking
	case ir.KToolStart, ir.KToolArgs:
		return contract.EventIrreversible
	case ir.KUsage:
		return contract.EventUsage
	}
	return contract.EventMetadata
}

func streamed(evs []ir.Event, u contract.Usage) contract.Answer {
	var out []contract.Event
	placed := false
	for _, e := range evs {
		ce := contract.Event{Class: classOf(e.Kind), Payload: e}
		if e.Kind == ir.KStop && u != nil {
			ce.Usage, placed = u, true
		}
		out = append(out, ce)
	}
	if u != nil && !placed {
		out = append(out, contract.Event{Class: contract.EventUsage, Payload: ir.Event{Kind: ir.KUsage}, Usage: u})
	}

	out = append(out, contract.Event{Class: contract.EventEnd, Payload: ir.Event{Kind: ir.KUsage}})
	return contract.Answer{Events: out}
}

func whole(evs []ir.Event, u contract.Usage) contract.Answer {
	var c ir.Collector
	for _, e := range evs {
		c.Add(e)
	}
	return contract.Answer{Result: &contract.Result{Payload: c.Finish(), Usage: u}}
}

const pass contract.Category = ""

type judgeCase struct {
	name  string
	evs   []ir.Event
	usage contract.Usage
	want  contract.Category
}

var judgeCases = []judgeCase{
	{"rule1 network_error with text", []ir.Event{text("hi"), fin("network_error")}, measured(3), contract.Transient},
	{"rule1 error with complete tool", []ir.Event{goodTool("c1"), fin("error")}, measured(3), contract.Transient},

	{"rule2 tool without arguments cut by length", []ir.Event{tool("c1", "function", "f", ir.ArgsAbsent, ""), fin("length")}, measured(3), contract.ResultInvalid},
	{"rule2 null arguments", []ir.Event{tool("c1", "function", "f", ir.ArgsNull, ""), fin("tool_calls")}, measured(3), contract.ResultInvalid},
	{"rule2 null arguments beside a good call", []ir.Event{goodTool("c1"), tool("c2", "function", "f", ir.ArgsNull, ""), fin("tool_calls")}, measured(3), contract.ResultInvalid},
	{"rule2 type not function", []ir.Event{tool("c1", "custom", "f", ir.ArgsString, "{}"), fin("tool_calls")}, measured(3), contract.Transient},
	{"rule2 type missing", []ir.Event{tool("c1", "", "f", ir.ArgsString, "{}"), fin("tool_calls")}, measured(3), contract.Transient},
	{"rule2 null arguments and wrong type", []ir.Event{tool("c1", "custom", "f", ir.ArgsNull, ""), fin("tool_calls")}, measured(3), contract.Transient},
	{"rule2 no id", []ir.Event{tool("", "function", "f", ir.ArgsString, "{}"), fin("tool_calls")}, measured(3), contract.Transient},
	{"rule2 no name", []ir.Event{tool("c1", "function", "", ir.ArgsString, "{}"), fin("tool_calls")}, measured(3), contract.Transient},
	{"rule2 repeated id", []ir.Event{goodTool("c1"), goodTool("c1"), fin("tool_calls")}, measured(3), contract.Transient},
	{"rule2 broken tool beside text", []ir.Event{text("calling"), tool("c1", "function", "f", ir.ArgsAbsent, ""), fin("tool_calls")}, measured(3), contract.Transient},
	{"rule2 broken tool without finish", []ir.Event{tool("c1", "function", "f", ir.ArgsAbsent, "")}, measured(3), contract.Transient},

	{"rule3 text stop", []ir.Event{text("hello"), fin("stop")}, measured(3), pass},
	{"rule3 text cut by length passes", []ir.Event{text("hello"), fin("length")}, measured(3), pass},
	{"rule3 text without finish", []ir.Event{text("hello")}, measured(3), pass},
	{"rule3 text sensitive", []ir.Event{text("hello"), fin("sensitive")}, measured(3), pass},
	{"rule3 complete tool calls", []ir.Event{goodTool("c1"), goodTool("c2"), fin("tool_calls")}, measured(3), pass},
	{"rule3 empty string arguments are complete", []ir.Event{tool("c1", "function", "f", ir.ArgsString, ""), fin("tool_calls")}, measured(3), pass},

	{"rule4 only thinking, length", []ir.Event{think("hmm"), fin("length")}, measured(3), contract.ResultInvalid},
	{"rule4 nothing, content_filter", []ir.Event{fin("content_filter")}, measured(0), contract.ResultInvalid},
	{"rule4 sensitive without text (raw word, normalised stop)", []ir.Event{fin("sensitive")}, measured(3), contract.ResultInvalid},
	{"rule4 whitespace text, length", []ir.Event{text("  \n"), fin("length")}, measured(3), contract.ResultInvalid},
	{"rule4 before rule 6", []ir.Event{fin("length")}, measured(5), contract.ResultInvalid},

	{"rule5 only refusal, stop", []ir.Event{refusal("I can't help with that."), fin("stop")}, measured(3), pass},
	{"rule5 only thinking, stop", []ir.Event{think("hmm"), fin("stop")}, measured(3), pass},
	{"rule5 whitespace text counts as output", []ir.Event{text(" "), fin("stop")}, measured(0), pass},
	{"rule5 other string field", []ir.Event{{Kind: ir.KStop, Stop: "stop", FinishRaw: "stop", OtherText: true}}, measured(0), pass},
	{"rule5 unknown finish word counts as given", []ir.Event{think("hmm"), fin("weird")}, measured(0), pass},
	{"rule5 finish read case sensitive", []ir.Event{think("hmm"), fin("Length")}, measured(0), pass},

	{"rule6 nothing, 3 output tokens", []ir.Event{fin("stop")}, measured(3), pass},

	{"rule7 nothing, 0 output tokens", []ir.Event{fin("stop")}, measured(0), contract.Transient},
	{"rule7 nothing, usage unavailable", []ir.Event{fin("stop")}, out(0, contract.SourceUnavailable), contract.Transient},
	{"rule7 nothing, no usage at all", []ir.Event{fin("stop")}, nil, contract.Transient},
	{"rule7 nothing, output only estimated", []ir.Event{fin("stop")}, out(3, contract.SourceEstimated), contract.Transient},
	{"rule7 only thinking, no finish", []ir.Event{think("hmm")}, measured(3), contract.Transient},
	{"rule7 nothing, no finish, output counted", []ir.Event{{Kind: ir.KStart, MsgID: "m1"}}, measured(3), contract.Transient},
	{"rule7 nothing at all", nil, nil, contract.Transient},
}

func checkVerdict(t *testing.T, ans contract.Answer, got contract.Answer, err error, want contract.Category) {
	t.Helper()
	if want == pass {
		if err != nil {
			t.Fatalf("Complete = %v, want pass", err)
		}
	} else {
		var f *contract.Failure
		if !errors.As(err, &f) {
			t.Fatalf("Complete = %v, want a %s failure", err, want)
		}
		if f.Category != want {
			t.Fatalf("Complete = %v, want category %s", f, want)
		}
		if verr := f.Validate(); verr != nil {
			t.Fatalf("failure does not validate: %v", verr)
		}
		if f.Message == "" {
			t.Error("failure has no message")
		}
	}
	if got.Result != ans.Result || len(got.Events) != len(ans.Events) {
		t.Error("Complete changed the answer")
	}
}

func TestCompleteStreamed(t *testing.T) {
	for _, tc := range judgeCases {
		t.Run(tc.name, func(t *testing.T) {
			ans := streamed(tc.evs, tc.usage)
			got, err := kind{}.Complete(context.Background(), &contract.Call{Stream: true}, ans, nil)
			checkVerdict(t, ans, got, err, tc.want)
		})
	}
}

func TestCompleteWhole(t *testing.T) {
	for _, tc := range judgeCases {
		t.Run(tc.name, func(t *testing.T) {
			ans := whole(tc.evs, tc.usage)
			got, err := kind{}.Complete(context.Background(), &contract.Call{}, ans, nil)
			checkVerdict(t, ans, got, err, tc.want)
		})
	}
}

func TestCompleteWholeBuiltByAdapter(t *testing.T) {
	for _, tc := range []struct {
		name string
		res  ir.Result
		want contract.Category
	}{
		{"null arguments", ir.Result{
			Parts: []ir.Part{{Kind: ir.ToolCall, ID: "c1", ToolType: "function", Name: "f", Args: []byte("{}"), ArgsForm: ir.ArgsNull}},
			Stop:  "tool", FinishRaw: "tool_calls",
		}, contract.ResultInvalid},
		{"network_error normalised to stop", ir.Result{
			Parts: []ir.Part{{Kind: ir.Text, Text: "partial"}}, Stop: "stop", FinishRaw: "network_error",
		}, contract.Transient},
		{"sensitive normalised to stop", ir.Result{Stop: "stop", FinishRaw: "sensitive"}, contract.ResultInvalid},
		{"refusal only", ir.Result{Parts: []ir.Part{{Kind: ir.Refusal, Text: "no"}}, Stop: "stop", FinishRaw: "stop"}, pass},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ans := contract.Answer{Result: &contract.Result{Payload: tc.res, Usage: measured(3)}}
			got, err := kind{}.Complete(context.Background(), &contract.Call{}, ans, nil)
			checkVerdict(t, ans, got, err, tc.want)
		})
	}
}

func TestCompleteStreamedUsageMerged(t *testing.T) {
	ans := streamed([]ir.Event{fin("stop")}, measured(3))
	end := ans.Events[len(ans.Events)-1]
	ans.Events = append(ans.Events[:len(ans.Events)-1],
		contract.Event{Class: contract.EventUsage, Payload: ir.Event{Kind: ir.KUsage}, Usage: measured(0)}, end)
	if _, err := (kind{}).Complete(context.Background(), &contract.Call{Stream: true}, ans, nil); err != nil {
		t.Fatalf("Complete = %v, want pass", err)
	}
}

func TestCompleteStreamedFinishOnEnd(t *testing.T) {
	ans := contract.Answer{Events: []contract.Event{
		{Class: contract.EventThinking, Payload: think("hmm")},
		{Class: contract.EventEnd, Payload: fin("length")},
	}}
	_, err := kind{}.Complete(context.Background(), &contract.Call{Stream: true}, ans, nil)
	var f *contract.Failure
	if !errors.As(err, &f) || f.Category != contract.ResultInvalid {
		t.Fatalf("Complete = %v, want result_invalid", err)
	}
}

func TestCompleteBadPayload(t *testing.T) {
	good := contract.Event{Class: contract.EventContent, Payload: text("hi")}
	for _, tc := range []struct {
		name string
		ans  contract.Answer
	}{
		{"event payload is a pointer", contract.Answer{Events: []contract.Event{
			good, {Class: contract.EventEnd, Payload: &ir.Event{Kind: ir.KStop}},
		}}},
		{"end event without payload", contract.Answer{Events: []contract.Event{good, {Class: contract.EventEnd}}}},
		{"event payload of another kind", contract.Answer{Events: []contract.Event{{Class: contract.EventContent, Payload: "hi"}}}},
		{"result payload is a pointer", contract.Answer{Result: &contract.Result{Payload: &ir.Result{Stop: "stop"}}}},
		{"result without payload", contract.Answer{Result: &contract.Result{}}},
		{"neither result nor events", contract.Answer{}},
		{"both result and events", contract.Answer{
			Result: &contract.Result{Payload: ir.Result{}}, Events: []contract.Event{good},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := kind{}.Complete(context.Background(), &contract.Call{}, tc.ans, nil)
			var ie *contract.InternalError
			if !errors.As(err, &ie) {
				t.Fatalf("Complete = %v, want an internal error", err)
			}
			var f *contract.Failure
			if errors.As(err, &f) {
				t.Fatalf("Complete = %v, a classified failure", err)
			}
		})
	}
}

func TestCompleteRefusal(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, tc := range []struct {
			name    string
			evs     []ir.Event
			want    contract.Category
			refused bool
		}{
			{"filtered empty", []ir.Event{fin("content_filter")}, contract.ResultInvalid, true},
			{"filtered thinking", []ir.Event{think("test thought"), fin("content_filter")}, contract.ResultInvalid, true},
			{"filtered refusal field", []ir.Event{refusal("test refusal"), fin("content_filter")}, contract.ResultInvalid, true},
			{"sensitive empty", []ir.Event{fin("sensitive")}, contract.ResultInvalid, true},
			{"sensitive thinking", []ir.Event{think("test thought"), fin("sensitive")}, contract.ResultInvalid, true},
			{"sensitive refusal field", []ir.Event{refusal("test refusal"), fin("sensitive")}, contract.ResultInvalid, true},
			{"length thinking", []ir.Event{think("test thought"), fin("length")}, contract.ResultInvalid, false},

			{"Messages refusal empty", []ir.Event{fin("refusal")}, contract.ResultInvalid, true},
			{"Messages max_tokens empty", []ir.Event{fin("max_tokens")}, contract.ResultInvalid, false},
			{"Messages model_context_window_exceeded empty", []ir.Event{fin("model_context_window_exceeded")}, contract.ResultInvalid, false},
			{"Messages refusal text", []ir.Event{text("test content"), fin("refusal")}, pass, false},
			{"Messages max_tokens text", []ir.Event{text("test content"), fin("max_tokens")}, pass, false},
			{"Messages model_context_window_exceeded text", []ir.Event{text("test content"), fin("model_context_window_exceeded")}, pass, false},
			{"filtered text", []ir.Event{text("test content"), fin("content_filter")}, pass, false},
			{"stop refusal field", []ir.Event{refusal("test refusal"), fin("stop")}, pass, false},
		} {
			mode := "whole/"
			if stream {
				mode = "stream/"
			}
			t.Run(mode+tc.name, func(t *testing.T) {
				ans := whole(tc.evs, measured(3))
				if stream {
					ans = streamed(tc.evs, measured(3))
				}
				got, err := kind{}.Complete(context.Background(), &contract.Call{Stream: stream}, ans, nil)
				checkVerdict(t, ans, got, err, tc.want)
				var f *contract.Failure
				isRefused := errors.As(err, &f) && f.Refused
				if isRefused != tc.refused {
					t.Fatal("refusal mark differs from expectation")
				}
			})
		}
	}
}
