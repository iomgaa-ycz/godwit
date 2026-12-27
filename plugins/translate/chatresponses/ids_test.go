package chatresponses

import (
	"strings"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
)

func TestUnnamedResultsAreConsumedOnce(t *testing.T) {
	call := func(name string) ir.Part { return ir.Part{Kind: ir.ToolCall, Name: name} }
	result := func(text string) ir.Part { return ir.Part{Kind: ir.ToolResult, Text: text} }
	for _, tc := range []struct {
		name    string
		parts   []ir.Part
		outputs map[string]string
		orphans []string
	}{
		{"parallel", []ir.Part{call("first"), call("second"), result("real-first"), result("real-second")}, map[string]string{"first": "real-first", "second": "real-second"}, nil},
		{"extra results", []ir.Part{call("first"), call("second"), result("real-first"), result("real-second"), result("extra-one"), result("extra-two")}, map[string]string{"first": "real-first", "second": "real-second"}, []string{"extra-one", "extra-two"}},
		{"leading orphan", []ir.Part{result("before-call"), call("first"), result("real-first")}, map[string]string{"first": "real-first"}, []string{"before-call"}},
		{"interleaved", []ir.Part{call("first"), result("real-first"), call("second"), result("real-second")}, map[string]string{"first": "real-first", "second": "real-second"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &ir.Request{Messages: []ir.Message{{Role: "assistant", Parts: tc.parts}}}
			out := render(t, r)
			if render(t, r).Raw != out.Raw {
				t.Fatal("history repair is not deterministic")
			}
			ids := map[string]string{}
			outputs := map[string]string{}
			for _, it := range out.Get("input").Array() {
				switch it.Get("type").String() {
				case "function_call":
					ids[it.Get("name").String()] = it.Get("call_id").String()
				case "function_call_output":
					id := it.Get("call_id").String()
					if _, duplicate := outputs[id]; duplicate {
						t.Fatal("different real results share one call ID")
					}
					outputs[id] = it.Get("output").String()
				}
			}
			for name, text := range tc.outputs {
				if outputs[ids[name]] != text {
					t.Errorf("%s lost or mismatched: %s", name, out.Raw)
				}
			}
			for _, text := range tc.orphans {
				if strings.Count(out.Raw, text) != 1 {
					t.Errorf("unmatched real result lost or repeated: %s", out.Raw)
				}
			}
		})
	}
}

func TestGeneratedIDsAvoidExplicitHistoryIDs(t *testing.T) {
	for _, resultOnly := range []bool{false, true} {
		name := "calls and results"
		if resultOnly {
			name = "orphan results"
		}
		t.Run(name, func(t *testing.T) {
			calls := []ir.Part{{Kind: ir.ToolCall, Name: "unnamed"}}
			results := []ir.Part{{Kind: ir.ToolResult, Text: "unnamed output"}}
			for _, id := range []string{"call_1", "call_1_1"} {
				if !resultOnly {
					calls = append(calls, ir.Part{Kind: ir.ToolCall, ID: id, Name: id})
				}
				results = append(results, ir.Part{Kind: ir.ToolResult, CallID: id, Text: id + " output"})
			}
			r := &ir.Request{Messages: []ir.Message{{Role: "assistant", Parts: calls}, {Role: "user", Parts: results}}}
			out := render(t, r)
			if again := render(t, r); again.Raw != out.Raw {
				t.Fatal("ID allocation changed between identical requests")
			}
			items := out.Get("input").Array()
			id := items[0].Get("call_id").String()
			if id == "" || id == "call_1" || id == "call_1_1" {
				t.Fatalf("generated ID collides with explicit history: %q", id)
			}
			if len(items) != len(calls)+len(results) {
				t.Fatalf("history lost an item: %s", out.Raw)
			}
			for i, call := range calls {
				callID := items[i].Get("call_id").String()
				output := items[len(calls)+i]
				if i > 0 && callID != call.ID {
					t.Fatal("explicit call ID changed")
				}
				if output.Get("type").String() != "function_call_output" || output.Get("call_id").String() != callID || output.Get("output").String() != results[i].Text {
					t.Fatalf("tool output paired incorrectly: %s", out.Raw)
				}
			}
			if resultOnly {
				for i, result := range results[1:] {
					if got := items[i+2].Get("content.0.text").String(); got != "[Previous tool result; call_id="+result.CallID+"]: "+result.Text {
						t.Fatalf("orphan result changed: %q", got)
					}
				}
			}
		})
	}
}
