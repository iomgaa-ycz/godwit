package codex

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

func decodeFrames(t *testing.T, frames ...string) ([]contract.Event, ir.Result) {
	t.Helper()
	d := decoder{back: map[string]string{"a_b_2e7336dc": "a.b"}}
	var events []contract.Event
	var c ir.Collector
	for _, s := range frames {
		if !gjson.Valid(s) {
			t.Fatal("bad fixture")
		}
		evs := d.frame(gjson.Parse(s))
		events = append(events, evs...)
		for _, ev := range evs {
			if ev.Class != contract.EventError {
				c.Add(ev.Payload.(ir.Event))
			}
		}
	}
	return events, c.Finish()
}

func TestDecoderEventsAndInterleavedTools(t *testing.T) {
	evs, r := decodeFrames(t,
		`{"type":"response.created","response":{"id":"r","model":"m"}}`,
		`{"type":"response.reasoning_text.delta","delta":"thinking"}`,
		`{"type":"response.reasoning_summary_text.delta","delta":"summary"}`,
		`{"type":"response.output_text.delta","delta":"text"}`,
		`{"type":"response.refusal.delta","delta":"refused"}`,
		`{"type":"unknown","delta":"ignored"}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"i0","call_id":"c0","name":"a_b_2e7336dc"}}`,
		`{"type":"response.function_call_arguments.delta","item_id":"i0","delta":"{\"a\":"}`,
		`{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"i1","call_id":"c1","name":"second"}}`,
		`{"type":"response.function_call_arguments.delta","output_index":1,"item_id":"i1","delta":"{\"b\":2}"}`,
		`{"type":"response.function_call_arguments.done","output_index":1,"arguments":"{\"b\":2}"}`,
		`{"type":"response.function_call_arguments.delta","item_id":"i0","delta":"1}"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"i0","call_id":"c0","name":"a_b_2e7336dc","arguments":"{\"a\":1}"}}`,
		`{"type":"response.output_item.done","output_index":1,"item":{"type":"function_call","call_id":"c1","name":"second","arguments":"{\"b\":2}"}}`,
		`{"type":"response.completed","response":{"usage":{"input_tokens":5,"output_tokens":4,"input_tokens_details":{"cached_tokens":4,"cache_write_tokens":3}}}}`)
	if r.ID != "r" || r.Model != "m" || r.Stop != "tool" || r.FinishRaw != "completed" || r.Usage != (ir.Usage{Output: 4, CacheRead: 4, CacheWrite: 3}) {
		t.Fatal(r)
	}
	if len(r.Parts) != 5 || r.Parts[0].Text != "thinkingsummary" || r.Parts[1].Text != "text" || r.Parts[2].Kind != ir.Refusal || r.Parts[3].Name != "a.b" || string(r.Parts[3].Args) != `{"a":1}` || r.Parts[4].Name != "second" || string(r.Parts[4].Args) != `{"b":2}` {
		t.Fatal(r.Parts)
	}
	starts, args := 0, 0
	for _, e := range evs {
		p := e.Payload.(ir.Event)
		if p.Kind == ir.KToolStart {
			starts++
		}
		if p.Kind == ir.KToolArgs {
			args++
		}
		if e.Class == contract.EventEnd && e.FinishReason != "completed" {
			t.Fatal(e)
		}
	}
	if starts != 2 || args != 3 {
		t.Fatal(starts, args)
	}
}

func TestToolDoneFallbackExactlyOnce(t *testing.T) {
	for _, frames := range [][]string{
		{`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","call_id":"c","name":"f"}}`, `{"type":"response.function_call_arguments.done","output_index":0,"arguments":"{}"}`, `{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","call_id":"c","name":"f","arguments":"{}"}}`},
		{`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","call_id":"c","name":"f","arguments":"{}"}}`},
		{`{"type":"response.function_call_arguments.done","output_index":0,"call_id":"c","name":"f","arguments":"{}"}`},
		{`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","call_id":"c","name":"f","arguments":"{}"}}`, `{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","call_id":"c","name":"f","arguments":"{}"}}`},
	} {
		frames = append(frames, `{"type":"response.completed"}`)
		evs, r := decodeFrames(t, frames...)
		starts, args := 0, 0
		for _, ev := range evs {
			if ev.Class == contract.EventError {
				t.Fatal(ev.Err)
			}
			p := ev.Payload.(ir.Event)
			if p.Kind == ir.KToolStart {
				starts++
			}
			if p.Kind == ir.KToolArgs {
				args++
			}
		}
		if starts != 1 || args != 1 || len(r.Parts) != 1 || string(r.Parts[0].Args) != "{}" {
			t.Fatal(starts, args, r)
		}
	}
}

func TestEmptyReplyConditions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		frames    []string
		empty     bool
		stop, raw string
	}{
		{"empty", []string{`{"type":"response.completed"}`}, true, "", ""},
		{"thought only", []string{`{"type":"response.reasoning_text.delta","delta":"thinking"}`, `{"type":"response.completed"}`}, true, "", ""},
		{"text", []string{`{"type":"response.output_text.delta","delta":"ok"}`, `{"type":"response.completed"}`}, false, "stop", "completed"},
		{"refusal", []string{`{"type":"response.refusal.delta","delta":"no"}`, `{"type":"response.completed"}`}, false, "stop", "completed"},
		{"counted", []string{`{"type":"response.completed","response":{"usage":{"input_tokens":1}}}`}, false, "stop", "completed"},
		{"incomplete", []string{`{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`}, false, "length", "max_output_tokens"},
		{"filter", []string{`{"type":"response.incomplete","response":{"incomplete_details":{"reason":"content_filter"}}}`}, false, "filter", "content_filter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evs, r := decodeFrames(t, tc.frames...)
			last := evs[len(evs)-1]
			if tc.empty {
				var f *contract.Failure
				if last.Class != contract.EventError || !errors.As(last.Err, &f) || !f.EmptyReply {
					t.Fatal(last)
				}
			} else if last.Class != contract.EventEnd || r.Stop != tc.stop || r.FinishRaw != tc.raw {
				t.Fatal(last, r)
			}
		})
	}
}

func TestStreamErrorsInterruptionsAndUsage(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		category    contract.Category
		empty       bool
	}{
		{"empty", "data: {\"type\":\"response.completed\"}\n\n", contract.Transient, true},
		{"interrupted", "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n", contract.Transient, false},
		{"bad JSON", "data: {broken}\n\n", contract.Transient, false},
		{"bare JSON", `{"type":"response.completed"}`, contract.Transient, false},
		{"failed", "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"usage_limit_reached\",\"message\":\"limit access-marker\",\"resets_in_seconds\":60},\"usage\":{\"output_tokens\":3}}}\n\n", contract.SourceDead, false},
		{"error", "data: {\"type\":\"error\",\"error\":{\"code\":\"slow_down\"}}\n\n", contract.Transient, false},
	} {
		for _, streaming := range []bool{false, true} {
			t.Run(tc.name+"/"+map[bool]string{true: "stream", false: "whole"}[streaming], func(t *testing.T) {
				s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, tc.reply) }))
				defer s.Close()
				a, acct := newTestAdapter(t, s, &fakeTokens{})
				rep, err := a.Send(context.Background(), &contract.Call{Stream: streaming}, attempt(), acct)
				var use contract.Usage
				if streaming {
					if err != nil {
						t.Fatal(err)
					}
					defer func() {
						if err := rep.Stream.Close(); err != nil {
							t.Error(err)
						}
					}()
					for {
						ev, e := rep.Stream.Next()
						if e != nil {
							t.Fatal(e)
						}
						use = contract.MergeUsage(use, ev.Usage)
						if ev.Class == contract.EventError {
							err = ev.Err
							break
						}
					}
				}
				var f *contract.Failure
				if !errors.As(err, &f) || f.Category != tc.category || f.EmptyReply != tc.empty {
					t.Fatal(err)
				}
				if strings.Contains(string(f.Raw)+f.Message, "access-marker") {
					t.Fatal("stream leaked token")
				}
				if tc.name == "failed" {
					if f.Cooldown == nil || f.Cooldown.Until.Before(time.Now().Add(55*time.Second)) {
						t.Fatal(f)
					}
					if !streaming {
						use = f.Usage
					}
					if use["output_tokens"].Value != 3 {
						t.Fatal(use)
					}
				}
			})
		}
	}
}

func TestHTTPFailureClassification(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		status   int
		body     string
		category contract.Category
		push     bool
		reset    time.Duration
	}{
		{429, `{"error":{"type":"usage_limit_reached","resets_in_seconds":60}}`, contract.SourceDead, false, time.Minute},
		{429, `{"error":{"type":"usage_limit_reached"}}`, contract.SourceDead, false, 15 * time.Minute},
		{429, `{"error":{"type":"rate_limit_exceeded"}}`, contract.Transient, true, 0},
		{500, `{}`, contract.Transient, false, 0},
		{403, `{}`, contract.SourceDead, false, 0},
		{404, `{"error":{"code":"model_not_found"}}`, contract.SourceDead, false, 0},
		{400, `{"error":{"code":"context_length_exceeded"}}`, contract.RequestRejected, false, 0},
		{400, `{"error":{"code":"content_policy_violation","message":"content policy violation"}}`, contract.ResultInvalid, false, 0},
	} {
		f := classify(tc.status, nil, []byte(tc.body), "m")
		if f.Category != tc.category || f.Pushback != tc.push {
			t.Fatalf("%d %s: %v", tc.status, tc.body, f)
		}
		if tc.reset > 0 && (f.Cooldown == nil || f.Cooldown.Until.Before(now.Add(tc.reset-time.Second))) {
			t.Fatal(f)
		}
	}
}
