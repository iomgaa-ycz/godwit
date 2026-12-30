package chat

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func continuationKind(t *testing.T) contract.ContinuableKind {
	t.Helper()
	k, ok := any(kind{}).(contract.ContinuableKind)
	if !ok {
		t.Fatal("chat kind does not implement ContinuableKind")
	}
	return k
}

func continueChat(t *testing.T, request *ir.Request, forwarded []contract.Event) (*ir.Request, contract.EventFilter) {
	t.Helper()
	next, filter, err := continuationKind(t).Continue(context.Background(), &contract.Call{IR: request}, forwarded)
	if err != nil {
		t.Fatalf("continue: %v", err)
	}
	r, ok := next.(*ir.Request)
	if !ok || r == nil || filter == nil {
		t.Fatalf("continuation returned request %T and filter present %v", next, filter != nil)
	}
	return r, filter
}

func continuationEvent(p ir.Event) contract.Event {
	return contract.Event{Class: classOf(p.Kind), Payload: p}
}

func TestContinueRequest(t *testing.T) {
	for _, tc := range []struct {
		name  string
		text  string
		parts []ir.Part
	}{
		{"thinking and text", "hel", []ir.Part{{Kind: ir.Thinking, Text: "think-1"}, {Kind: ir.Text, Text: "hel"}}},
		{"trailing newline", "hel\n", []ir.Part{{Kind: ir.Thinking, Text: "think-1"}, {Kind: ir.Text, Text: "hel"}}},
		{"unicode whitespace", "hel\u2003\t\n", []ir.Part{{Kind: ir.Thinking, Text: "think-1"}, {Kind: ir.Text, Text: "hel"}}},
		{"thinking alone", "", []ir.Part{{Kind: ir.Thinking, Text: "think-1"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			messages := make([]ir.Message, 1, 3)
			messages[0] = ir.Message{Role: "user", Parts: []ir.Part{{Kind: ir.Text, Text: "question"}}}
			request := &ir.Request{Model: "alias", System: "system", Messages: messages, Stream: true, MaxTokens: 123, Extra: map[string]json.RawMessage{"seed": json.RawMessage("42")}}
			before := *request
			backing := slices.Clone(messages[:cap(messages)])
			forwarded := []contract.Event{continuationEvent(think("think-")), continuationEvent(think("1")), continuationEvent(text(tc.text))}
			next, _ := continueChat(t, request, forwarded)
			want := before
			want.Resume = true
			want.Messages = append(slices.Clone(before.Messages), ir.Message{Role: "assistant", Parts: tc.parts})
			if !reflect.DeepEqual(next, &want) || next == request {
				t.Fatalf("continuation = %#v, want %#v in a new request", next, &want)
			}
			if !reflect.DeepEqual(request, &before) || !reflect.DeepEqual(messages[:cap(messages)], backing) {
				t.Fatal("original request or message backing array changed")
			}
			next.Messages[0] = ir.Message{Role: "replacement"}
			if request.Messages[0].Role != "user" {
				t.Fatal("continuation shares the original message slice")
			}
		})
	}
}

func TestContinueRequestUsesFilteredHistory(t *testing.T) {
	request := &ir.Request{}
	forwarded := []contract.Event{continuationEvent(think("think-1")), continuationEvent(text("hel"))}
	_, filter := continueChat(t, request, forwarded)
	for _, p := range []ir.Event{think("think-2"), text("hel"), text("lo")} {
		out, err := filter(continuationEvent(p))
		if err != nil {
			t.Fatal(err)
		}
		forwarded = append(forwarded, out...)
	}
	next, _ := continueChat(t, request, forwarded)
	want := []ir.Part{{Kind: ir.Thinking, Text: "think-1"}, {Kind: ir.Text, Text: "hello"}}
	if !reflect.DeepEqual(next.Messages[0].Parts, want) {
		t.Fatalf("second prefill = %#v, want %#v", next.Messages[0].Parts, want)
	}
}

func TestContinuationUnecho(t *testing.T) {
	for _, tc := range []struct {
		echo   string
		chunks []string
		want   string
	}{
		{"hel", []string{"lo"}, "lo"},
		{"hel", []string{"hel", "lo"}, "lo"},
		{"hel", []string{"h", "e", "llo"}, "lo"},
		{"hel", []string{"he", "lp"}, "p"},
		{"hel", []string{"x", "yz"}, "xyz"},
		{"hel", []string{"hel"}, ""},
		{"hel", []string{"he"}, ""},
		{"", []string{"hel"}, "hel"},
	} {
		t.Run(strings.Join(tc.chunks, "/"), func(t *testing.T) {
			_, filter := continueChat(t, &ir.Request{}, []contract.Event{continuationEvent(text(tc.echo))})
			var got strings.Builder
			for _, chunk := range tc.chunks {
				out, err := filter(continuationEvent(text(chunk)))
				if err != nil {
					t.Fatal(err)
				}
				for _, ev := range out {
					if ev.Class != contract.EventContent {
						t.Fatalf("text class changed to %s", ev.Class)
					}
					got.WriteString(ev.Payload.(ir.Event).Text)
				}
			}
			if got.String() != tc.want {
				t.Fatalf("unecho(%q, %v) = %q, want %q", tc.echo, tc.chunks, got.String(), tc.want)
			}
		})
	}
}

func TestContinuationFilterFraming(t *testing.T) {
	_, filter := continueChat(t, &ir.Request{}, []contract.Event{continuationEvent(text("hel"))})
	for _, ev := range []contract.Event{continuationEvent(think("new thought")), continuationEvent(text("he"))} {
		out, err := filter(ev)
		if err != nil || len(out) != 0 {
			t.Fatalf("thought/prefix = %#v, %v, want no events", out, err)
		}
	}
	for _, ev := range []contract.Event{
		{Class: contract.EventMetadata, Payload: ir.Event{Kind: ir.KStart, MsgID: "message", Model: "model"}, Raw: []byte("start")},
		{Class: contract.EventEnd, Payload: ir.Event{Kind: ir.KStop, Stop: "stop"}},
	} {
		out, err := filter(ev)
		if err != nil || !reflect.DeepEqual(out, []contract.Event{ev}) {
			t.Fatalf("framing = %#v, %v, want unchanged %#v", out, err, ev)
		}
	}
}

func continuationUsage(u ir.Usage) contract.Usage {
	out := contract.Usage{
		InputTokens:      {Value: float64(u.Input), Source: contract.SourceMeasured},
		OutputTokens:     {Value: float64(u.Output), Source: contract.SourceEstimated},
		CacheReadTokens:  {Value: float64(u.CacheRead), Source: contract.SourceMeasured},
		CacheWriteTokens: {Value: float64(u.CacheWrite), Source: contract.SourceMeasured},
	}
	if u.CacheWrite1h > 0 {
		out[CacheWrite1hTokens] = contract.Quantity{Value: float64(u.CacheWrite1h), Source: contract.SourceMeasured}
	}
	return out
}

func assertContinuationUsage(t *testing.T, ev contract.Event, want ir.Usage) {
	t.Helper()
	if got := ev.Payload.(ir.Event).Usage; got != want || !reflect.DeepEqual(ev.Usage, continuationUsage(want)) {
		t.Fatalf("payload usage = %+v, contract usage = %+v; want %+v with original sources", got, ev.Usage, want)
	}
}

func TestContinuationUsageSumsTries(t *testing.T) {
	_, filter := continueChat(t, &ir.Request{}, []contract.Event{continuationEvent(ir.Event{Kind: ir.KStart, Usage: ir.Usage{Input: 7}})})
	var merged ir.Usage
	for i, tc := range []struct {
		kind        ir.EventKind
		usage, want ir.Usage
	}{
		{ir.KStart, ir.Usage{Input: 11}, ir.Usage{Input: 18}},
		{ir.KUsage, ir.Usage{Output: 4}, ir.Usage{Output: 4}},
	} {
		ev := continuationEvent(ir.Event{Kind: tc.kind, Usage: tc.usage})
		ev.Usage = continuationUsage(tc.usage)
		out, err := filter(ev)
		if err != nil || len(out) != 1 {
			t.Fatalf("event %d = %#v, %v", i, out, err)
		}
		assertContinuationUsage(t, out[0], tc.want)
		merged.Add(out[0].Payload.(ir.Event).Usage)
		assertContinuationUsage(t, ev, tc.usage)
	}
	if merged != (ir.Usage{Input: 18, Output: 4}) {
		t.Fatalf("merged = %+v, want input 18 output 4", merged)
	}
}

func TestContinuationUsageAllMeasures(t *testing.T) {
	forwarded := []contract.Event{
		continuationEvent(ir.Event{Kind: ir.KStart, Usage: ir.Usage{Input: 7, Output: 2, CacheRead: 3, CacheWrite: 5}}),
		continuationEvent(ir.Event{Kind: ir.KUsage, Usage: ir.Usage{Output: 4}}),
	}
	for _, tc := range []struct {
		name        string
		kind        ir.EventKind
		usage, want ir.Usage
	}{
		{"start only", ir.KStart, ir.Usage{}, ir.Usage{Input: 7, Output: 4, CacheRead: 3, CacheWrite: 5}},
		{"start with usage", ir.KStart, ir.Usage{Input: 11, Output: 1, CacheRead: 2, CacheWrite: 3}, ir.Usage{Input: 18, Output: 5, CacheRead: 5, CacheWrite: 8}},
		{"zero input update", ir.KUsage, ir.Usage{Output: 6}, ir.Usage{Output: 10}},
		{"all positive update", ir.KUsage, ir.Usage{Input: 11, Output: 1, CacheRead: 2, CacheWrite: 3}, ir.Usage{Input: 18, Output: 5, CacheRead: 5, CacheWrite: 8}},
		{"text with usage", ir.KText, ir.Usage{Output: 1}, ir.Usage{Output: 5}},
		{"stop with usage", ir.KStop, ir.Usage{Output: 1}, ir.Usage{Output: 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, filter := continueChat(t, &ir.Request{}, forwarded)
			ev := continuationEvent(ir.Event{Kind: tc.kind, Text: "new text", Usage: tc.usage})
			ev.Usage = continuationUsage(tc.usage)
			out, err := filter(ev)
			if err != nil || len(out) != 1 {
				t.Fatalf("filter = %#v, %v", out, err)
			}
			assertContinuationUsage(t, out[0], tc.want)
			assertContinuationUsage(t, ev, tc.usage)
		})
	}
	_, filter := continueChat(t, &ir.Request{}, forwarded)
	ev := continuationEvent(ir.Event{Kind: ir.KStart, Usage: ir.Usage{Input: 11}})
	out, err := filter(ev)
	if err != nil || len(out) != 1 || out[0].Usage != nil || out[0].Payload.(ir.Event).Usage.Input != 18 {
		t.Fatalf("missing contract usage = %#v, %v; must remain absent", out, err)
	}
}

func TestContinuationCacheWrite1hSumsTries(t *testing.T) {
	first := []contract.Event{continuationEvent(ir.Event{Kind: ir.KStart, Usage: ir.Usage{Input: 7, CacheWrite: 5, CacheWrite1h: 4}})}
	plain := []contract.Event{continuationEvent(ir.Event{Kind: ir.KStart, Usage: ir.Usage{Input: 7, CacheWrite: 5}})}
	for _, tc := range []struct {
		name        string
		before      []contract.Event
		kind        ir.EventKind
		usage, want ir.Usage
	}{
		{"both tries", first, ir.KStart, ir.Usage{Input: 1, CacheWrite: 3, CacheWrite1h: 2}, ir.Usage{Input: 8, CacheWrite: 8, CacheWrite1h: 6}},
		{"first try only", first, ir.KStart, ir.Usage{Input: 1, CacheWrite: 3}, ir.Usage{Input: 8, CacheWrite: 8, CacheWrite1h: 4}},
		{"second try only", plain, ir.KStart, ir.Usage{Input: 1, CacheWrite: 3, CacheWrite1h: 2}, ir.Usage{Input: 8, CacheWrite: 8, CacheWrite1h: 2}},
		{"neither try", plain, ir.KStart, ir.Usage{Input: 1, CacheWrite: 3}, ir.Usage{Input: 8, CacheWrite: 8}},
		{"later update", first, ir.KUsage, ir.Usage{CacheWrite: 3, CacheWrite1h: 2}, ir.Usage{CacheWrite: 8, CacheWrite1h: 6}},
		{"update without writes", first, ir.KUsage, ir.Usage{Output: 6}, ir.Usage{Output: 6}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, filter := continueChat(t, &ir.Request{}, tc.before)
			ev := continuationEvent(ir.Event{Kind: tc.kind, Usage: tc.usage})
			ev.Usage = continuationUsage(tc.usage)
			out, err := filter(ev)
			if err != nil || len(out) != 1 {
				t.Fatalf("filter = %#v, %v", out, err)
			}
			assertContinuationUsage(t, out[0], tc.want)
			assertContinuationUsage(t, ev, tc.usage)
		})
	}
}

func TestContinuationInvalidIR(t *testing.T) {
	k := continuationKind(t)
	for _, call := range []*contract.Call{nil, {}, {IR: "wrong"}, {IR: ir.Request{}}, {IR: (*ir.Request)(nil)}} {
		_, _, err := k.Continue(context.Background(), call, nil)
		var internal *contract.InternalError
		if !errors.As(err, &internal) {
			t.Fatalf("invalid call = %v, want InternalError", err)
		}
	}
	for _, payload := range []any{nil, "wrong", (*ir.Event)(nil), &ir.Event{}} {
		ev := contract.Event{Class: contract.EventContent, Payload: payload}
		_, _, err := k.Continue(context.Background(), &contract.Call{IR: &ir.Request{}}, []contract.Event{ev})
		var internal *contract.InternalError
		if !errors.As(err, &internal) {
			t.Fatalf("invalid history = %v, want InternalError", err)
		}
		_, filter := continueChat(t, &ir.Request{}, nil)
		out, err := filter(ev)
		if !errors.As(err, &internal) || len(out) != 0 {
			t.Fatalf("invalid payload = %#v, %v", out, err)
		}
	}
}
