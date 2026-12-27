package anthropic

import (
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestEmptyToolArgumentDeltaSequence(t *testing.T) {
	for _, tc := range []struct {
		name            string
		fragments, want []string
	}{
		{"one empty", []string{""}, []string{"", "{}"}},
		{"multiple empty", []string{"", "", ""}, []string{"", "", "", "{}"}},
		{"whitespace", []string{" \t"}, []string{" \t", "{}"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d decoder
			if _, err := d.frame([]byte(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tool","name":"read","input":{}}}`)); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, fragment := range tc.fragments {

				data := `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":` + strconv.Quote(fragment) + `}}`
				evs, err := d.frame([]byte(data))
				if err != nil {
					t.Fatal(err)
				}
				for _, ev := range evs {
					p := payload(t, ev)
					if p.Kind != ir.KToolArgs || p.ArgsForm != ir.ArgsString {
						t.Fatal("argument delta shape changed")
					}
					got = append(got, p.Text)
				}
			}
			evs, err := d.frame([]byte(`{"type":"content_block_stop","index":0}`))
			if err != nil {
				t.Fatal(err)
			}
			for _, ev := range evs {
				p := payload(t, ev)
				if p.Kind != ir.KToolArgs || p.ArgsForm != ir.ArgsString {
					t.Fatal("block stop argument shape changed")
				}
				got = append(got, p.Text)
			}
			if !reflect.DeepEqual(got, tc.want) || strings.TrimSpace(strings.Join(got, "")) != "{}" {
				t.Error("empty fragments and closing object differ from the hand-written sequence")
			}
		})
	}
}

func TestClientToolStopNormalizationKeepsRaw(t *testing.T) {
	for _, tc := range []struct{ name, block, raw, want string }{
		{"client end turn", `{"type":"tool_use","id":"tool","name":"read","input":{"path":"a"}}`, "end_turn", "tool"},
		{"client message stop", `{"type":"tool_use","id":"tool","name":"read","input":{"path":"a"}}`, "", "tool"},
		{"client length", `{"type":"tool_use","id":"tool","name":"read","input":{"path":"a"}}`, "max_tokens", "length"},
		{"client filter", `{"type":"tool_use","id":"tool","name":"read","input":{"path":"a"}}`, "content_filter", "filter"},
		{"server end turn", `{"type":"server_tool_use","id":"tool","name":"search","input":{}}`, "end_turn", "stop"},
		{"server message stop", `{"type":"server_tool_use","id":"tool","name":"search","input":{}}`, "", "stop"},
		{"text end turn", `{"type":"text","text":"Hello"}`, "end_turn", "stop"},
		{"text message stop", `{"type":"text","text":"Hello"}`, "", "stop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			last := endFrame
			if tc.raw != "" {
				last = `{"type":"message_delta","delta":{"stop_reason":"` + tc.raw + `"}}`
			}
			evs := events(t, sse(startFrame, `{"type":"content_block_start","index":0,"content_block":`+tc.block+`}`, `{"type":"content_block_stop","index":0}`, last))
			end := evs[len(evs)-1]
			p := payload(t, end)
			if end.Class != contract.EventEnd || p.Kind != ir.KStop || p.Stop != tc.want || p.FinishRaw != tc.raw || end.FinishReason != tc.raw {
				t.Error("normalized stop or original finish reason changed")
			}
		})
	}
}

func TestOptionalNullErrorField(t *testing.T) {
	var normal []string
	for _, frame := range []string{startFrame, helloFrame, bangFrame, stopFrame, endFrame} {
		normal = append(normal, strings.TrimSuffix(frame, "}")+`,"error":null}`)
	}
	for _, streaming := range []bool{false, true} {
		name := "whole"
		if streaming {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			rep, err := send(t, server(t, http.StatusOK, sse(normal...)), streaming)
			if err != nil {
				t.Fatal("normal null error field failed the request")
			}
			var res ir.Result
			if streaming {
				var col ir.Collector
				for _, ev := range drain(t, rep.Stream) {
					if ev.Class == contract.EventError {
						t.Fatal("normal null error field emitted an error")
					}
					col.Add(payload(t, ev))
				}
				res = col.Finish()
			} else {
				res = rep.Result.Payload.(ir.Result)
			}
			if len(res.Parts) != 1 || res.Parts[0].Text != "Cloud bird." || res.Stop != "stop" || res.FinishRaw != "end_turn" || res.Usage != (ir.Usage{Input: 37, Output: 19}) {
				t.Error("normal null error field changed the successful reply")
			}
			for _, tc := range []struct{ name, body string }{
				{"event", "event: error\ndata: {\"type\":\"future_event\",\"error\":null}\n\n"},
				{"type", sse(`{"type":"error","error":null}`)},
			} {
				t.Run(tc.name, func(t *testing.T) {
					rep, err := send(t, server(t, http.StatusOK, tc.body), streaming)
					if !streaming {
						if f := failure(t, err); f.Category != contract.Transient || f.Status != http.StatusBadGateway {
							t.Error("explicit null error changed failure classification")
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					evs := drain(t, rep.Stream)
					if evs[len(evs)-1].Class != contract.EventError {
						t.Fatal("explicit error with null payload was accepted")
					}
					if f := failure(t, evs[len(evs)-1].Err); f.Category != contract.Transient || f.Status != http.StatusBadGateway {
						t.Error("explicit null error changed failure classification")
					}
				})
			}
		})
	}
}
