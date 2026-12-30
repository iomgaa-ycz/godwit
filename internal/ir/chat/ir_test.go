package chat

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestUsageAddReplacesOnlyWithPositive(t *testing.T) {
	t.Parallel()
	u := Usage{Input: 10, CacheRead: 5}
	steps := []struct {
		add  Usage
		want Usage
	}{
		{Usage{Output: 7, CacheWrite: 3}, Usage{Input: 10, Output: 7, CacheRead: 5, CacheWrite: 3}},

		{Usage{Input: 12}, Usage{Input: 12, Output: 7, CacheRead: 5, CacheWrite: 3}},

		{Usage{}, Usage{Input: 12, Output: 7, CacheRead: 5, CacheWrite: 3}},
		{Usage{Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4}, Usage{Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4}},
		{Usage{CacheWrite: 9, CacheWrite1h: 6}, Usage{Input: 1, Output: 2, CacheRead: 3, CacheWrite: 9, CacheWrite1h: 6}},
		{Usage{Output: 3}, Usage{Input: 1, Output: 3, CacheRead: 3, CacheWrite: 9, CacheWrite1h: 6}},
		{Usage{CacheWrite: 5}, Usage{Input: 1, Output: 3, CacheRead: 3, CacheWrite: 5, CacheWrite1h: 5}},
	}
	for i, s := range steps {
		u.Add(s.add)
		if u != s.want {
			t.Fatalf("step %d: Add(%+v) = %+v, want %+v", i, s.add, u, s.want)
		}
	}
}

func collect(evs ...Event) Result {
	var c Collector
	for _, ev := range evs {
		c.Add(ev)
	}
	return c.Finish()
}

func TestCollectorTextAndThinking(t *testing.T) {
	t.Parallel()
	got := collect(
		Event{Kind: KStart, MsgID: "c1", Model: "m", Usage: Usage{Input: 14}},
		Event{Kind: KThink, Text: "a"},
		Event{Kind: KThink, Text: "b"},
		Event{Kind: KText, Text: "Hel"},
		Event{Kind: KText, Text: "lo"},
		Event{Kind: KStop, Stop: "length", FinishRaw: "length"},
		Event{Kind: KUsage, Usage: Usage{Input: 14, Output: 20}},
	)
	want := Result{
		ID: "c1", Model: "m",
		Parts: []Part{
			{Kind: Thinking, Text: "ab"},
			{Kind: Text, Text: "Hello"},
		},
		Stop: "length", FinishRaw: "length",
		Usage: Usage{Input: 14, Output: 20},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestCollectorToolCallsStopBecomesTool(t *testing.T) {
	t.Parallel()
	got := collect(
		Event{Kind: KStart, MsgID: "c2", Model: "m"},
		Event{Kind: KToolStart, ID: "call_1", Name: "get", ToolType: "function", ArgsForm: ArgsString},
		Event{Kind: KToolArgs, Text: `{"a"`, ArgsForm: ArgsString},
		Event{Kind: KToolArgs, Text: `:1}`, ArgsForm: ArgsString},
		Event{Kind: KToolStart, ID: "call_2", Name: "x", ArgsForm: ArgsNull},
		Event{Kind: KStop, Stop: "stop", FinishRaw: "sensitive", Usage: Usage{Output: 9}},
	)
	want := Result{
		ID: "c2", Model: "m",
		Parts: []Part{
			{Kind: ToolCall, ID: "call_1", ToolType: "function", Name: "get", Args: json.RawMessage(`{"a":1}`), ArgsForm: ArgsString},
			{Kind: ToolCall, ID: "call_2", Name: "x", Args: json.RawMessage(`{}`), ArgsForm: ArgsNull},
		},
		Stop: "tool", FinishRaw: "sensitive",
		Usage: Usage{Output: 9},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestCollectorStopRules(t *testing.T) {
	t.Parallel()
	call := Event{Kind: KToolStart, ID: "c", Name: "f", ToolType: "function", ArgsForm: ArgsString}
	cases := []struct {
		name          string
		evs           []Event
		stop, rawStop string
	}{
		{"no finish reason, text", []Event{{Kind: KText, Text: "hi"}}, "stop", ""},
		{"no finish reason, tool call", []Event{call}, "tool", ""},
		{"length with tool call stays length", []Event{call, {Kind: KStop, Stop: "length", FinishRaw: "length"}}, "length", "length"},
		{"tool_calls", []Event{call, {Kind: KStop, Stop: "tool", FinishRaw: "tool_calls"}}, "tool", "tool_calls"},
		{"network_error kept raw", []Event{{Kind: KStop, Stop: "stop", FinishRaw: "network_error"}}, "stop", "network_error"},
		{"filter", []Event{{Kind: KStop, Stop: "filter", FinishRaw: "content_filter"}}, "filter", "content_filter"},
	}
	for _, tc := range cases {
		got := collect(tc.evs...)
		if got.Stop != tc.stop || got.FinishRaw != tc.rawStop {
			t.Errorf("%s: Stop, FinishRaw = %q, %q; want %q, %q", tc.name, got.Stop, got.FinishRaw, tc.stop, tc.rawStop)
		}
	}
}

func TestCollectorArgsForm(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		forms []ArgsForm
		want  ArgsForm
	}{
		{"absent throughout", []ArgsForm{ArgsAbsent, ArgsAbsent}, ArgsAbsent},
		{"null throughout", []ArgsForm{ArgsNull, ArgsNull}, ArgsNull},
		{"null then absent", []ArgsForm{ArgsNull, ArgsAbsent}, ArgsNull},
		{"null then empty string", []ArgsForm{ArgsNull, ArgsString}, ArgsString},
		{"string then null", []ArgsForm{ArgsString, ArgsNull}, ArgsString},
		{"absent then null", []ArgsForm{ArgsAbsent, ArgsNull}, ArgsNull},
	}
	for _, tc := range cases {
		evs := []Event{{Kind: KToolStart, ID: "c", Name: "f", ToolType: "function", ArgsForm: tc.forms[0]}}
		for _, f := range tc.forms[1:] {
			evs = append(evs, Event{Kind: KToolArgs, ArgsForm: f})
		}
		got := collect(evs...)
		if len(got.Parts) != 1 || got.Parts[0].ArgsForm != tc.want || string(got.Parts[0].Args) != "{}" {
			t.Errorf("%s: parts %+v, want one call with ArgsForm %d and Args {}", tc.name, got.Parts, tc.want)
		}
	}
}

func TestCollectorArgsFormResetsPerCall(t *testing.T) {
	t.Parallel()
	got := collect(
		Event{Kind: KToolStart, ID: "a", Name: "f", ToolType: "function", ArgsForm: ArgsString, Text: "{}"},
		Event{Kind: KToolStart, ID: "b", Name: "g", ToolType: "function", ArgsForm: ArgsNull},
	)
	if got.Parts[0].ArgsForm != ArgsString || got.Parts[1].ArgsForm != ArgsNull {
		t.Errorf("forms = %d, %d; want %d, %d", got.Parts[0].ArgsForm, got.Parts[1].ArgsForm, ArgsString, ArgsNull)
	}
}

func TestCollectorToolTypeFromLaterFragment(t *testing.T) {
	t.Parallel()
	got := collect(
		Event{Kind: KToolStart, ID: "a", Name: "f", ArgsForm: ArgsString, Text: `{"x":`},
		Event{Kind: KToolArgs, ToolType: "function", ArgsForm: ArgsString, Text: `2}`},
	)
	want := Part{Kind: ToolCall, ID: "a", ToolType: "function", Name: "f", Args: json.RawMessage(`{"x":2}`), ArgsForm: ArgsString}
	if len(got.Parts) != 1 || !reflect.DeepEqual(got.Parts[0], want) {
		t.Errorf("parts = %+v, want [%+v]", got.Parts, want)
	}
}

func TestCollectorRefusalAndOtherText(t *testing.T) {
	t.Parallel()
	got := collect(
		Event{Kind: KRefusal, Text: "no"},
		Event{Kind: KRefusal, Text: "pe"},
		Event{Kind: KStop, Stop: "stop", FinishRaw: "stop", OtherText: true},
		Event{Kind: KUsage},
	)
	want := Result{
		Parts:     []Part{{Kind: Refusal, Text: "nope"}},
		Stop:      "stop",
		FinishRaw: "stop",
		OtherText: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestCollectorInterleaved(t *testing.T) {
	t.Parallel()
	got := collect(
		Event{Kind: KText, Text: "a"},
		Event{Kind: KToolStart, ID: "c", Name: "f", ToolType: "function", ArgsForm: ArgsString, Text: `{"k"`},
		Event{Kind: KToolArgs, ArgsForm: ArgsString, Text: `:true}`},
		Event{Kind: KText, Text: "b"},
		Event{Kind: KText, Text: "c"},
	)
	want := []Part{
		{Kind: Text, Text: "a"},
		{Kind: ToolCall, ID: "c", ToolType: "function", Name: "f", Args: json.RawMessage(`{"k":true}`), ArgsForm: ArgsString},
		{Kind: Text, Text: "bc"},
	}
	if !reflect.DeepEqual(got.Parts, want) {
		t.Errorf("parts = %+v\nwant %+v", got.Parts, want)
	}
	if got.Stop != "tool" {
		t.Errorf("Stop = %q, want tool", got.Stop)
	}
}
