package codex

import (
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

func TestToolDeltasRemainOpenAcrossOtherContent(t *testing.T) {
	for _, terminalOnly := range []bool{false, true} {
		d := decoder{}
		var col ir.Collector
		feed := func(frame string) []contract.Event {
			evs := d.frame(gjson.Parse(frame))
			for _, e := range evs {
				if e.Class == contract.EventError {
					t.Fatal(e.Err)
				}
				col.Add(e.Payload.(ir.Event))
			}
			return evs
		}
		feed(`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"i0","call_id":"c0","name":"first"}}`)

		first := feed(`{"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"a\":"}`)
		if len(first) != 1 || first[0].Payload.(ir.Event).Kind != ir.KToolArgs {
			t.Fatal("arguments did not stream immediately")
		}
		for _, typ := range []string{"response.output_text.delta", "response.reasoning_text.delta", "response.reasoning_summary_text.delta", "response.refusal.delta"} {
			if got := feed(`{"type":"` + typ + `","output_index":2,"delta":"kept"}`); len(got) != 0 {
				t.Fatal("content closed an unfinished tool")
			}
		}
		feed(`{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","call_id":"c1","name":"second"}}`)
		feed(`{"type":"response.function_call_arguments.done","output_index":1,"arguments":"{\"b\":2}"}`)
		last := feed(`{"type":"response.function_call_arguments.delta","output_index":0,"delta":"1}"}`)
		if len(last) != 1 || last[0].Payload.(ir.Event).Text != "1}" {
			t.Fatal("argument tail was lost or delayed")
		}
		if !terminalOnly {
			feed(`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"i0","call_id":"c0","name":"first","arguments":"{\"a\":1}"}}`)
		}
		feed(`{"type":"response.completed","response":{"usage":{"output_tokens":1}}}`)
		r := col.Finish()
		if len(r.Parts) != 5 || r.Parts[0].ID != "c0" || string(r.Parts[0].Args) != `{"a":1}` || r.Parts[1].Text != "kept" || r.Parts[2].Text != "keptkept" || r.Parts[3].Text != "kept" || r.Parts[4].ID != "c1" || string(r.Parts[4].Args) != `{"b":2}` {
			t.Fatalf("interleaved content corrupted (terminalOnly=%t): %+v", terminalOnly, r.Parts)
		}
	}
}
