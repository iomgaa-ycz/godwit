package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

var passFrames = []string{
	`{"type":"message_start","message":{"id":"msg_ok","type":"message","role":"assistant","model":"glm-5.3","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":12,"cache_read_input_tokens":3,"cache_creation_input_tokens":2,"output_tokens":1}}}`,
	`{"type":"ping"}`,
	`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Let me think."}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-abc"}}`,
	`{"type":"content_block_stop","index":0}`,
	`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Hello"}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"future_delta","x":1}}`,
	`{"type":"future_top_level_event","payload":{"a":[1,2]}}`,
	`{"type":"content_block_stop","index":1}`,
	`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{}}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"city\":"}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"Paris\"}"}}`,
	`{"type":"content_block_stop","index":2}`,
	`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":20}}`,
	`{"type":"message_stop"}`,
}

const wholeMessage = `{"id":"msg_ok","type":"message","role":"assistant","model":"glm-5.3","content":[{"type":"thinking","thinking":"Let me think.","signature":"sig-abc"},{"type":"text","text":"Hello"},{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"city":"Paris"}}],"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":12,"cache_read_input_tokens":3,"cache_creation_input_tokens":2,"output_tokens":20}}`

const passRequest = `{"model":"alias","max_tokens":64,"stream":false,"system":[{"type":"text","text":"sys","cache_control":{"type":"ephemeral"}}],` +
	`"messages":[{"role":"user","content":"q"},{"role":"assistant","content":[{"type":"thinking","thinking":"t","signature":"sig-1"},{"type":"redacted_thinking","data":"r"},{"type":"text","text":"a"}]},{"role":"user","content":"q2"}],` +
	`"tools":[{"name":"f","input_schema":{"type":"object"}}],"metadata":{"user_id":"u"}}`

func eventSSE(frames ...string) string {
	var b strings.Builder
	for _, f := range frames {
		b.WriteString("event: " + gjson.Get(f, "type").String() + "\ndata: " + f + "\n\n")
	}
	return b.String()
}

type upstreamRequest struct {
	header http.Header
	body   []byte
}

func passServer(t *testing.T, write func(http.ResponseWriter)) (*httptest.Server, <-chan upstreamRequest) {
	t.Helper()
	seen := make(chan upstreamRequest, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		seen <- upstreamRequest{r.Header.Clone(), b}
		w.Header().Set("Content-Type", "text/event-stream")
		write(w)
	}))
	t.Cleanup(s.Close)
	return s, seen
}

func writes(body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { _, _ = io.WriteString(w, body) }
}

func passSend(t *testing.T, s *httptest.Server, stream bool, protocol string, h http.Header) (contract.Reply, error) {
	t.Helper()
	a := newAdapter()
	t.Cleanup(a.client.CloseIdleConnections)
	call := &contract.Call{Kind: "chat", Protocol: protocol, Stream: stream}
	try := &contract.Attempt{Target: contract.Target{AccountID: "a", Adapter: Name, Model: "glm-5.3"}, Request: contract.AttemptRequest{Body: []byte(passRequest), Protocol: protocol, IR: &ir.Request{Header: h}}}
	return a.Send(context.Background(), call, try, account(t, s.URL))
}

func carriers(t *testing.T, evs []contract.Event) []string {
	t.Helper()
	var raws []string
	var reason string
	stopAt, endAt := -1, -1
	for i, ev := range evs {
		if payload(t, ev).Kind == ir.KPass {
			if ev.Class != contract.EventMetadata || ev.Protocol != Protocol || len(ev.Usage) > 0 {
				t.Errorf("carrier %d: class %v protocol %q usage %v", i, ev.Class, ev.Protocol, ev.Usage)
			}
			raws = append(raws, string(ev.Raw))
			switch gjson.GetBytes(ev.Raw, "type").Str {
			case "message_stop":
				stopAt = i
			case "message_delta":
				reason = gjson.GetBytes(ev.Raw, "delta.stop_reason").Str
			}
			continue
		}
		if ev.Protocol != Protocol || len(ev.Raw) > 0 {
			t.Errorf("semantic event %d: protocol %q, raw %q", i, ev.Protocol, ev.Raw)
		}
		if ev.Class == contract.EventEnd {
			endAt = i
			if reason == "" || ev.FinishReason != reason || payload(t, ev).FinishRaw != reason {
				t.Errorf("the end event finishes with %q and %q, want the upstream stop_reason %q", ev.FinishReason, payload(t, ev).FinishRaw, reason)
			}
		}
	}
	if stopAt < 0 || endAt < stopAt {
		t.Errorf("the end event is at %d, the message_stop carrier at %d", endAt, stopAt)
	}
	return raws
}

func jsonEqual(t *testing.T, got []byte, want string) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatalf("not JSON: %s", got)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("JSON differs\n got %s\nwant %s", got, want)
	}
}

func TestPassStreamCarriesEveryFrameOnce(t *testing.T) {
	multi := "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\ndata: \"delta\":{\"type\":\"text_delta\",\"text\":\"!\"}}\n\n"
	s, _ := passServer(t, writes(eventSSE(passFrames[:8]...)+multi+eventSSE(passFrames[8:]...)))
	rep, err := passSend(t, s, true, Protocol, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Concat(passFrames[:8], []string{"{\"type\":\"content_block_delta\",\"index\":1,\n\"delta\":{\"type\":\"text_delta\",\"text\":\"!\"}}"}, passFrames[8:])
	if got := carriers(t, drain(t, rep.Stream)); !slices.Equal(got, want) {
		t.Fatalf("carriers\n got %q\nwant %q", got, want)
	}
}

func TestPassStreamCRLFByteByByte(t *testing.T) {
	frames := slices.Clone(passFrames)
	frames[7] = `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"你好🙂"}}`
	crlf := strings.ReplaceAll(eventSSE(frames...), "\n", "\r\n")
	s, _ := passServer(t, func(w http.ResponseWriter) {
		for i := range len(crlf) {
			if _, err := w.Write([]byte{crlf[i]}); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	})
	rep, err := passSend(t, s, true, Protocol, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := carriers(t, drain(t, rep.Stream)); !slices.Equal(got, frames) {
		t.Fatalf("carriers\n got %q\nwant %q", got, frames)
	}
}

func TestPassWholeMessage(t *testing.T) {
	start := `{"type":"message_start","message":{"id":"msg_c","type":"message","role":"assistant","model":"glm-5.3","content":[],"container":{"id":"cnt_1"},"stop_reason":null,"usage":{"input_tokens":12,"output_tokens":1,"cache_creation_input_tokens":12345678901234567}}}`
	cited := []string{
		start,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"pre-"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"a"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"citations_delta","citation":{"type":"char_location","cited_text":"a","document_index":0}}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","container":null},"usage":{"output_tokens":5,"input_tokens":null}}`,
		`{"type":"message_stop"}`,
	}
	citedWhole := `{"id":"msg_c","type":"message","role":"assistant","model":"glm-5.3","content":[{"type":"text","text":"pre-a","citations":[{"type":"char_location","cited_text":"a","document_index":0}]}],"container":{"id":"cnt_1"},"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":5,"cache_creation_input_tokens":12345678901234567}}`
	edited := []string{
		`{"type":"message_start","message":{"id":"msg_e","type":"message","role":"assistant","model":"glm-5.3","content":[],"stop_reason":null,"usage":{"input_tokens":12,"output_tokens":1}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5},"context_management":{"applied_edits":[{"type":"clear_tool_uses_20250919","cleared_tool_uses":2}]},"future":null,"id":"msg_other","role":"user","model":"other","content":[{"type":"text","text":"x"}]}`,
		`{"type":"message_stop"}`,
	}
	editedWhole := `{"id":"msg_e","type":"message","role":"assistant","model":"glm-5.3","content":[],"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":5},"context_management":{"applied_edits":[{"type":"clear_tool_uses_20250919","cleared_tool_uses":2}]}}`
	serverWhole := `{"id":"msg_c","type":"message","role":"assistant","model":"glm-5.3","content":[{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{"q":"x"}}],"container":{"id":"cnt_1"},"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":5,"cache_creation_input_tokens":12345678901234567}}`
	for _, tc := range []struct {
		name, body, whole, message string
	}{
		{"every frame kind, a ping first", eventSSE(append([]string{`{"type":"ping"}`}, passFrames...)...), wholeMessage, ""},
		{"citations, a null container and null usage", eventSSE(cited...), citedWhole, ""},
		{"top-level fields of message_delta", eventSSE(edited...), editedWhole, ""},
		{"only a ping", eventSSE(`{"type":"ping"}`), "", "upstream stream closed before its end marker"},
		{"no message_stop", eventSSE(passFrames[:16]...), "", "upstream stream closed before its end marker"},
		{"tool input with no block stop", eventSSE(slices.Concat(passFrames[:14], passFrames[15:])...), wholeMessage, ""},
		{"cut tool input with no block stop", eventSSE(slices.Concat(passFrames[:13], passFrames[15:])...), "", "upstream stream could not be assembled into a message"},
		{"cut tool input with its block stop", eventSSE(slices.Concat(passFrames[:13], passFrames[14:])...), "", "upstream stream could not be assembled into a message"},
		{"server tool input with no block stop", eventSSE(start, `{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{}}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"q\":\"x\"}"}}`, cited[5], cited[6]), serverWhole, ""},
		{"a block index that skips one", eventSSE(start, `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`, `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`, `{"type":"message_stop"}`), "", "upstream stream could not be assembled into a message"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := passServer(t, writes(tc.body))
			rep, err := passSend(t, s, false, Protocol, nil)
			if tc.message != "" {
				f := failure(t, err)
				if f.Category != contract.Transient || f.Status != http.StatusBadGateway || f.Message != tc.message {
					t.Fatalf("failure %+v", f)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if rep.Result.Protocol != Protocol {
				t.Fatalf("result protocol %q", rep.Result.Protocol)
			}
			r, ok := rep.Result.Payload.(ir.Result)
			if !ok {
				t.Fatalf("result payload %T", rep.Result.Payload)
			}
			if want := gjson.Get(tc.whole, "stop_reason").Str; want == "" || rep.Result.FinishReason != want || r.FinishRaw != want {
				t.Fatalf("finish %q and %q, want the upstream stop_reason %q", rep.Result.FinishReason, r.FinishRaw, want)
			}
			jsonEqual(t, rep.Result.Raw, tc.whole)
			if tc.whole == citedWhole && !strings.Contains(string(rep.Result.Raw), "12345678901234567") {
				t.Fatalf("a large number changed: %s", rep.Result.Raw)
			}
		})
	}
}

func TestPassWholeLinearCost(t *testing.T) {
	alloc := func(deltas int) int64 {
		frames := []string{
			`{"type":"message_start","message":{"id":"msg_l","type":"message","role":"assistant","model":"glm-5.3","content":[],"usage":{"input_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		}
		chunk := strings.Repeat("a", 100)
		for range deltas {
			frames = append(frames,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"`+chunk+`"}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"`+chunk+`"}}`)
		}
		frames = append(frames, `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`, `{"type":"message_stop"}`)
		return testing.Benchmark(func(b *testing.B) {
			for b.Loop() {
				var m message
				for _, f := range frames {
					if err := m.add([]byte(f)); err != nil {
						b.Fatal(err)
					}
				}
				if _, err := m.bytes(); err != nil {
					b.Fatal(err)
				}
			}
		}).AllocedBytesPerOp()
	}
	short, long := alloc(2000), alloc(4000)
	if short == 0 || long > 3*short {
		t.Fatalf("assembling allocates %d bytes for 4000 deltas a block and %d for 2000", long, short)
	}
}

func TestPassUsageMatchesTranslated(t *testing.T) {
	got := map[string][]contract.Usage{}
	for _, protocol := range []string{Protocol, "openai-chat"} {
		s, _ := passServer(t, writes(eventSSE(passFrames...)))
		rep, err := passSend(t, s, true, protocol, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range drain(t, rep.Stream) {
			if len(ev.Usage) > 0 {
				got[protocol] = append(got[protocol], ev.Usage)
			}
		}
	}
	if len(got[Protocol]) == 0 || !reflect.DeepEqual(got[Protocol], got["openai-chat"]) {
		t.Fatalf("usage events differ\n passthrough %v\n  translated %v", got[Protocol], got["openai-chat"])
	}
}

func TestPassEmptyReplyStillFails(t *testing.T) {
	frames := []string{
		`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"glm-5.3","content":[],"usage":{"input_tokens":0,"output_tokens":0}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`,
		`{"type":"message_stop"}`,
	}
	s, _ := passServer(t, writes(eventSSE(frames...)))
	rep, err := passSend(t, s, true, Protocol, nil)
	if err != nil {
		t.Fatal(err)
	}
	evs := drain(t, rep.Stream)
	last := evs[len(evs)-1]
	if last.Class != contract.EventError || !failure(t, last.Err).EmptyReply {
		t.Fatalf("the last event %v %v must be an empty-reply failure", last.Class, last.Err)
	}
	if stop := evs[len(evs)-2]; gjson.GetBytes(stop.Raw, "type").Str != "message_stop" {
		t.Fatalf("the failure must follow the message_stop carrier, not %q", stop.Raw)
	}
}

func TestPassHeaders(t *testing.T) {
	caller := http.Header{
		"anthropic-beta":                            {"interleaved-thinking-2025-05-14, oauth-2025-04-20,context-1m-2025-08-07", " ,fine-grained-tool-streaming-2025-05-14"},
		"Anthropic-Version":                         {"2024-10-22"},
		"Anthropic-Dangerous-Direct-Browser-Access": {"true"},
		"Anthropic-Api-Key":                         {"caller-made-up"},
		"X-Api-Key":                                 {"caller-made-up"},
		"Authorization":                             {"caller-made-up"},
		"X-Other":                                   {"caller-made-up"},
	}
	for _, tc := range []struct {
		name, protocol, beta, version, browser string
		h                                      http.Header
	}{
		{"passthrough", Protocol, "interleaved-thinking-2025-05-14,context-1m-2025-08-07,fine-grained-tool-streaming-2025-05-14", "2024-10-22", "true", caller},
		{"passthrough without caller headers", Protocol, "", "2023-06-01", "", nil},
		{"passthrough with only oauth betas", Protocol, "", "2023-06-01", "", http.Header{"Anthropic-Beta": {"oauth-2025-04-20, ,"}}},
		{"translated", "openai-chat", "", "2023-06-01", "", caller},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, seen := passServer(t, writes(eventSSE(passFrames...)))
			rep, err := passSend(t, s, true, tc.protocol, tc.h)
			if err != nil {
				t.Fatal(err)
			}
			drain(t, rep.Stream)
			h := (<-seen).header
			if _, has := h["Anthropic-Beta"]; has != (tc.beta != "") || h.Get("Anthropic-Beta") != tc.beta {
				t.Errorf("anthropic-beta %q, want %q", h.Values("Anthropic-Beta"), tc.beta)
			}
			if h.Get("Anthropic-Version") != tc.version || h.Get("Anthropic-Dangerous-Direct-Browser-Access") != tc.browser {
				t.Errorf("anthropic-version %q, browser access %q", h.Get("Anthropic-Version"), h.Get("Anthropic-Dangerous-Direct-Browser-Access"))
			}
			if h.Get("X-Api-Key") != testKey || h.Get("X-Other") != "" {
				t.Errorf("x-api-key %q, x-other %q", h.Get("X-Api-Key"), h.Get("X-Other"))
			}
			for name, values := range h {
				if strings.Contains(strings.Join(values, ","), "caller-made-up") {
					t.Errorf("the caller's credential reached the upstream in %s", name)
				}
			}
		})
	}
}

const indentedRequest = `{
  "model": "alias",
  "max_tokens": 64,
  "system": [{"type": "text", "text": "café \/ \u00e9", "cache_control": {"type": "ephemeral"}}],
  "messages": [{"role": "user", "content": "q"}, {"role": "assistant", "content": [{"type": "thinking", "thinking": "t", "signature": "sig-1"}, {"type": "redacted_thinking", "data": "r"}, {"type": "text", "text": "a"}]}],
  "tools": [{"name": "f", "input_schema": {"type": "object", "properties": {"x": {"type": "number", "maximum": 1.50}}}}],
  "metadata": {"user_id": "u"}
}`

const indentedUpstream = `{
  "model": "glm-5.3",
  "max_tokens": 64,
  "system": [{"type": "text", "text": "café \/ \u00e9", "cache_control": {"type": "ephemeral"}}],
  "messages": [{"role": "user", "content": "q"}, {"role": "assistant", "content": [{"type": "thinking", "thinking": "t", "signature": "sig-1"}, {"type": "redacted_thinking", "data": "r"}, {"type": "text", "text": "a"}]}],
  "tools": [{"name": "f", "input_schema": {"type": "object", "properties": {"x": {"type": "number", "maximum": 1.50}}}}],
  "metadata": {"user_id": "u"}
,"stream":true}`

func TestPassRequestBody(t *testing.T) {
	s, seen := passServer(t, writes(eventSSE(passFrames...)))
	a := newAdapter()
	t.Cleanup(a.client.CloseIdleConnections)
	try := &contract.Attempt{Target: contract.Target{AccountID: "a", Adapter: Name, Model: "glm-5.3"}, Request: contract.AttemptRequest{Body: []byte(indentedRequest), Protocol: Protocol, IR: &ir.Request{}}}
	rep, err := a.Send(context.Background(), &contract.Call{Kind: "chat", Protocol: Protocol}, try, account(t, s.URL))
	if err != nil || rep.Result == nil {
		t.Fatal(err)
	}
	if got := (<-seen).body; !bytes.Equal(got, []byte(indentedUpstream)) {
		t.Fatalf("upstream body\n got %s\nwant %s", got, indentedUpstream)
	}
	if string(try.Request.Body) != indentedRequest {
		t.Fatalf("the caller's body changed: %s", try.Request.Body)
	}
}
