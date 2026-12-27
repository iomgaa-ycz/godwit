package codex

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/tidwall/gjson"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	itemMsg  = `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Hello","annotations":[]}]}`
	itemCall = `{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"now","arguments":"{}"}`
	itemNote = `{"id":"rs_1","type":"reasoning","summary":[]}`
)

func doneFrame(index, item string) string {
	if index == "" {
		return `{"type":"response.output_item.done","item":` + item + `}`
	}
	return `{"type":"response.output_item.done","output_index":` + index + `,"item":` + item + `}`
}

func TestPassWholeFillsAnEmptyOutput(t *testing.T) {
	head := passResp[:6]
	terminal := func(typ, output string) string {
		return `{"type":"` + typ + `","sequence_number":9,"response":{"id":"resp_1","object":"response","status":"completed"` + output + `,"usage":{"input_tokens":23,"output_tokens":9}}}`
	}
	for _, tc := range []struct{ name, last, want string }{
		{"empty output", terminal("response.completed", `,"output":[]`), `{"id":"resp_1","object":"response","status":"completed","output":[` + itemMsg + `,` + itemCall + `],"usage":{"input_tokens":23,"output_tokens":9}}`},
		{"incomplete", terminal("response.incomplete", `,"output":[]`), `{"id":"resp_1","object":"response","status":"completed","output":[` + itemMsg + `,` + itemCall + `],"usage":{"input_tokens":23,"output_tokens":9}}`},
		{"no output", terminal("response.completed", ``), `{"id":"resp_1","object":"response","status":"completed","usage":{"input_tokens":23,"output_tokens":9},"output":[` + itemMsg + `,` + itemCall + `]}`},
		{"null output", terminal("response.completed", `,"output":null`), `{"id":"resp_1","object":"response","status":"completed","output":[` + itemMsg + `,` + itemCall + `],"usage":{"input_tokens":23,"output_tokens":9}}`},
		{"output given", terminal("response.completed", `,"output":[`+itemNote+`]`), `{"id":"resp_1","object":"response","status":"completed","output":[` + itemNote + `],"usage":{"input_tokens":23,"output_tokens":9}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames := slices.Concat(head, []string{doneFrame("1", itemCall), doneFrame("0", itemMsg), tc.last})
			a, acct, _ := codexPass(t, "empty", http.StatusOK, respSSE(frames...))
			rep, err := a.Send(context.Background(), &contract.Call{Protocol: Protocol}, passAttempt(`{"model":"m","input":"hi"}`), acct)
			if err != nil {
				t.Fatal(err)
			}
			if string(rep.Result.Raw) != tc.want {
				t.Fatalf("result\n got %s\nwant %s", rep.Result.Raw, tc.want)
			}
		})
	}
	t.Run("order", func(t *testing.T) {
		frames := slices.Concat(head, []string{
			doneFrame("", itemNote), doneFrame("2", `"not an object"`), doneFrame("1", itemMsg), doneFrame("0", itemCall), doneFrame("1", itemCall),
			terminal("response.completed", `,"output":[]`),
		})
		a, acct, _ := codexPass(t, "empty", http.StatusOK, respSSE(frames...))
		rep, err := a.Send(context.Background(), &contract.Call{Protocol: Protocol}, passAttempt(`{"model":"m","input":"hi"}`), acct)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := gjson.GetBytes(rep.Result.Raw, "output").Raw, `[`+itemCall+`,`+itemCall+`,`+itemNote+`]`; got != want {
			t.Fatalf("output\n got %s\nwant %s: indexed items by index with the last one winning, then the others as they came", got, want)
		}
	})
}

func TestPassStreamKeepsTheTerminalFrame(t *testing.T) {
	last := `{"type":"response.completed","sequence_number":9,"response":{"id":"resp_1","status":"completed","output":[]}}`
	frames := slices.Concat(passResp[:6], []string{doneFrame("0", itemMsg), last})
	a, acct, _ := codexPass(t, "empty", http.StatusOK, respSSE(frames...))
	rep, err := a.Send(context.Background(), &contract.Call{Protocol: Protocol, Stream: true}, passAttempt(`{"model":"m","input":"hi"}`), acct)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := rep.Stream.(*stream)
	var raws []string
	for _, ev := range passEvents(t, rep.Stream) {
		if len(ev.Raw) > 0 {
			raws = append(raws, string(ev.Raw))
		}
	}
	if !slices.Equal(raws, frames) || s == nil || len(s.items) != 0 {
		t.Fatalf("a streamed reply passes every frame as it came and keeps no items: %q", raws)
	}
}

func TestPassFailureUsageKeepsTheProtocol(t *testing.T) {
	failed := `{"type":"response.failed","sequence_number":5,"response":{"id":"resp_1","status":"failed","error":{"code":"server_error","message":"boom"},"usage":{"input_tokens":23,"input_tokens_details":{"cached_tokens":7},"output_tokens":9}}}`
	for _, protocol := range []string{Protocol, "openai-chat"} {
		t.Run(protocol, func(t *testing.T) {
			a, acct, _ := codexPass(t, "empty", http.StatusOK, respSSE(append(slices.Clone(passResp[:5]), failed)...))
			try := passAttempt(`{"model":"m","input":"hi"}`)
			try.Request.Protocol = protocol
			rep, err := a.Send(context.Background(), &contract.Call{Protocol: protocol, Stream: true}, try, acct)
			if err != nil {
				t.Fatal(err)
			}
			evs := passEvents(t, rep.Stream)
			if len(evs) < 2 {
				t.Fatalf("%d events", len(evs))
			}
			use, end := evs[len(evs)-2], evs[len(evs)-1]
			want := map[bool]string{true: Protocol, false: ""}[protocol == Protocol]
			p, _ := use.Payload.(ir.Event)
			if use.Class != contract.EventUsage || use.Protocol != want || len(use.Raw) > 0 || p.Usage != (ir.Usage{Input: 16, Output: 9, CacheRead: 7}) || use.Usage["input_tokens"].Value != 16 {
				t.Fatalf("usage event %+v", use)
			}
			var f *contract.Failure
			if end.Class != contract.EventError || !errors.As(end.Err, &f) || string(f.Raw) != failed || f.Protocol != Protocol {
				t.Fatalf("error event %+v", end)
			}
		})
	}
}
