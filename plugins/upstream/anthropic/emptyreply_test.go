package anthropic

import (
	"context"
	"strconv"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestUncountedEmptyReplyFails(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		usage      bool
	}{
		{"message_stop only", "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", false},
		{"pings then message_stop", "event: ping\ndata: {\"type\": \"ping\"}\n\n" +
			"event: ping\ndata: {\"type\": \"ping\"}\n\n" +
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", false},
		{"stop_reason with no usage", "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[]}}\n\n" +
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n" +
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", true},
		{"zero usage", "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"claude-fixture\",\"usage\":{\"input_tokens\":0,\"output_tokens\":0}}}\n\n" +
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":0}}\n\n" +
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", true},
	} {
		for _, streaming := range []bool{true, false} {
			t.Run(tc.name+"/stream="+strconv.FormatBool(streaming), func(t *testing.T) {
				rep, err := send(t, server(t, 200, tc.body), streaming)
				if streaming {
					if err != nil {
						t.Fatal(err)
					}
					evs := drain(t, rep.Stream)
					last := evs[len(evs)-1]
					if last.Class != contract.EventError {
						t.Fatal("uncounted empty reply ended successfully")
					}
					if tc.usage && (len(evs) < 2 || evs[len(evs)-2].Class != contract.EventUsage) {
						t.Error("usage must precede the empty reply failure")
					}
					err = last.Err
				}
				f := failure(t, err)
				if f.Category != contract.Transient || !f.EmptyReply || f.Status != 502 || f.Message != "an empty reply (the model answered nothing; try again)" || len(f.Usage) != 0 || (streaming && f.Usage != nil) {
					t.Error("empty reply failure shape differs")
				}
				if !streaming && (rep.Result != nil || f.Header.Get("X-Request-Id") != "upstream-request") {
					t.Error("empty whole reply must fail with its upstream headers")
				}
			})
		}
	}
}

func TestEmptyReplyExceptions(t *testing.T) {
	uncountedEnd := sse(`{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`, endFrame)
	resume := func(role string, parts ...ir.Part) *ir.Request {
		return &ir.Request{Resume: true, Messages: []ir.Message{{Role: role, Parts: parts}}}
	}
	type replyCase struct {
		name, body string
		request    *ir.Request
		empty      bool
	}
	cases := []replyCase{
		{"counted empty end_turn", "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"claude-fixture\",\"usage\":{\"input_tokens\":5,\"output_tokens\":1}}}\n\n" +
			"event: ping\ndata: {\"type\": \"ping\"}\n\n" +
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":3}}\n\n" +
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", nil, false},
		{"text delta", sse(helloFrame) + uncountedEnd, nil, false},
		{"text start", sse(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"hello"}}`) + uncountedEnd, nil, false},
		{"whitespace text", sse(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":" "}}`) + uncountedEnd, nil, false},
		{"empty text", sse(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":""}}`) + uncountedEnd, nil, true},
		{"tool start", sse(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"read","input":{}}}`) + uncountedEnd, nil, false},
		{"thinking only", sse(`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"think"}}`) + uncountedEnd, nil, true},
		{"resume text", uncountedEnd, resume("assistant", ir.Part{Kind: ir.Text, Text: "hel"}), false},
		{"resume thinking and text", uncountedEnd, resume("assistant", ir.Part{Kind: ir.Thinking, Text: "think"}, ir.Part{Kind: ir.Text, Text: "hel"}), false},
		{"resume thinking only", uncountedEnd, resume("assistant", ir.Part{Kind: ir.Thinking, Text: "think"}), true},
		{"resume empty text", uncountedEnd, resume("assistant", ir.Part{Kind: ir.Text}), true},
		{"resume user last", uncountedEnd, resume("user", ir.Part{Kind: ir.Text, Text: "hel"}), true},
		{"resume earlier assistant text", uncountedEnd, &ir.Request{Resume: true, Messages: []ir.Message{{Role: "assistant", Parts: []ir.Part{{Kind: ir.Text, Text: "hel"}}}, {Role: "assistant", Parts: []ir.Part{{Kind: ir.Thinking, Text: "think"}}}}}, true},
		{"ordinary assistant text", uncountedEnd, &ir.Request{Messages: []ir.Message{{Role: "assistant", Parts: []ir.Part{{Kind: ir.Text, Text: "hel"}}}}}, true},
	}
	for _, reason := range []string{"max_tokens", "model_context_window_exceeded", "length", "refusal", "content_filter"} {
		cases = append(cases, replyCase{reason, sse(`{"type":"message_delta","delta":{"stop_reason":"`+reason+`"},"usage":{"input_tokens":0,"output_tokens":0}}`, endFrame), nil, false})
	}
	for _, field := range []string{"input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"} {
		cases = append(cases, replyCase{field, sse(`{"type":"message_start","message":{"usage":{"`+field+`":1}}}`) + uncountedEnd, nil, false})
	}
	for _, tc := range cases {
		for _, streaming := range []bool{true, false} {
			t.Run(tc.name+"/stream="+strconv.FormatBool(streaming), func(t *testing.T) {
				a := newAdapter()
				t.Cleanup(a.client.CloseIdleConnections)
				try := attempt(`{"messages":[{"role":"user","content":"go"}]}`, "fixture")
				if tc.request != nil {
					try.Request.IR = tc.request
				}
				rep, err := a.Send(context.Background(), testCall(streaming), try, account(t, server(t, 200, tc.body).URL))
				var usage contract.Usage
				if streaming {
					if err != nil {
						t.Fatal(err)
					}
					evs := drain(t, rep.Stream)
					last := evs[len(evs)-1]
					err = last.Err
					for _, ev := range evs {
						usage = contract.MergeUsage(usage, ev.Usage)
					}
					if !tc.empty && last.Class != contract.EventEnd {
						t.Fatal("expected a normal end event")
					}
				} else if err == nil {
					usage = rep.Result.Usage
				}
				if tc.empty {
					if f := failure(t, err); !f.EmptyReply || f.Category != contract.Transient || f.Status != 502 {
						t.Error("expected an empty reply failure")
					}
				} else if err != nil {
					t.Fatal(err)
				}
				if tc.name == "counted empty end_turn" && (usage["input_tokens"].Value != 5 || usage["output_tokens"].Value != 3) {
					t.Error("counted empty reply lost usage")
				}
			})
		}
	}
}
