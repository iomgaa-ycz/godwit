package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

func TestPassBody(t *testing.T) {
	in := `{"model":"gpt-5","stream":false,"store":true,"instructions":"Be brief.","include":["reasoning.encrypted_content"],"reasoning":{"effort":"high"},` +
		`"input":[{"role":"developer","content":"d"},{"role":"user","content":"hi"},{"role":"assistant","\u0069d":"msg_2","\u0063ontent":"x"}],"client_\u006detadata":{"a":"b"},` +
		`"max_output_tokens":100,"max_completion_tokens":100,"\u0074emperature":0.2,"top_p":0.9,"user":"u-1","safety_identifier":"u1","previous_response_id":"",` +
		`"prompt_cache_options":{"ttl":"24h"},"prompt_cache_retention":"24h","truncation":"auto","context_management":[{"type":"compaction"}],` +
		`"stream_options":{"include_usage":true},"conversation":null,"background":false,"service_tier":"flex","tools":[]}`
	out, key, err := passBody([]byte(in), "gpt-5-codex")
	if err != nil {
		t.Fatal(err)
	}
	var input []any
	if err := json.Unmarshal([]byte(gjson.Get(in, "input").Raw), &input); err != nil {
		t.Fatal(err)
	}
	want, _ := cacheKey("Be brief.", input)
	if key == "" || key != want || gjson.GetBytes(out, "prompt_cache_key").String() != want {
		t.Fatalf("cache key %q, want %q over the caller's instructions", key, want)
	}
	var order []string
	gjson.ParseBytes(out).ForEach(func(k, _ gjson.Result) bool { order = append(order, k.Str); return true })
	if got := strings.Join(order, ","); got != "model,stream,store,instructions,include,reasoning,input,client_metadata,tools,prompt_cache_key" {
		t.Errorf("keys %s: the caller's order must be kept and only refused fields removed", got)
	}
	for path, v := range map[string]string{
		"model": `"gpt-5-codex"`, "stream": "true", "store": "false", "instructions": `"Be brief."`,
		"include": `["reasoning.encrypted_content"]`, "reasoning": `{"effort":"high"}`, "client_metadata": `{"a":"b"}`, "input.0.content": `"d"`,
		"input.2": `{"role":"assistant","\u0063ontent":"x"}`,
	} {
		if got := gjson.GetBytes(out, path).Raw; got != v {
			t.Errorf("%s = %s, want %s", path, got, v)
		}
	}
	if !strings.Contains(string(out), `"client_\u006detadata":{"a":"b"}`) {
		t.Errorf("a kept key must keep the caller's spelling: %s", out)
	}
	for _, tier := range []string{"priority", "ultrafast"} {
		out, _, _ := passBody([]byte(`{"model":"m","input":[],"service_tier":"`+tier+`"}`), "m")
		if gjson.GetBytes(out, "service_tier").Str != tier {
			t.Errorf("service_tier %s must be kept: %s", tier, out)
		}
	}
}

func TestPassBodyInput(t *testing.T) {
	out, key, _ := passBody([]byte(`{"model":"m","input":"just text","prompt_cache_key":""}`), "m")
	if gjson.GetBytes(out, "input").Raw != `[{"type":"message","role":"user","content":[{"type":"input_text","text":"just text"}]}]` || gjson.GetBytes(out, "instructions").Raw != `""` || key == "" {
		t.Fatalf("string input: key %q, body %s", key, out)
	}
	out, key, _ = passBody([]byte(`{"model":"m","input":[{"role":"user","content":"u"}],"prompt_cache_key":"conv-1"}`), "m")
	if key != "conv-1" || gjson.GetBytes(out, "prompt_cache_key").String() != "conv-1" {
		t.Fatalf("caller key must be kept: %q %s", key, out)
	}
	items := `[{"type":"message","id":"msg_1","role":"system","content":"s"},{"type":"item_reference","id":"rs_9"},` +
		`{"type":"reasoning","id":"rs_1","encrypted_content":"e"},{"type":"function_call","id":"fc_1","call_id":"c1","name":"f","arguments":"{}"},` +
		`{"type":"function_call_output","id":"fo_1","call_id":"c1","output":"ok"},{"type":"function_call_output","id":"note_1","output":"n"}]`
	out, _, _ = passBody([]byte(`{"model":"m","instructions":null,"input":`+items+`}`), "m")
	want := `[{"type":"message","role":"developer","content":"s"},{"type":"reasoning","encrypted_content":"e"},` +
		`{"type":"function_call","call_id":"c1","name":"f","arguments":"{}"},{"type":"function_call_output","call_id":"c1","output":"ok"},` +
		`{"type":"function_call_output","id":"note_1","output":"n"}]`
	if got := gjson.GetBytes(out, "input").Raw; got != want {
		t.Fatalf("input items:\n got %s\nwant %s", got, want)
	}
	if gjson.GetBytes(out, "instructions").Raw != `""` {
		t.Fatalf("null instructions must become an empty string: %s", out)
	}
	object := `{"type":"message","role":"system","id":"x","content":"s"}`
	out, _, _ = passBody([]byte(`{"model":"m","input":`+object+`,"prompt_cache_key":"k"}`), "m")
	if got := gjson.GetBytes(out, "input").Raw; got != object {
		t.Fatalf("an object input must stay as it is: %s", got)
	}
	out, key, _ = passBody([]byte(`{"model":"m","input":[{"role":"user","content":"u"}],"prompt_cache_key":123}`), "m")
	if key == "" || key == "123" || gjson.GetBytes(out, "prompt_cache_key").Str != key {
		t.Fatalf("a key that is not a string must be made anew: %q %s", key, out)
	}
}

func TestPassBodyAppendsMissingFields(t *testing.T) {
	out, _, _ := passBody([]byte(`{"input":[{"role":"user","content":"u"}]}`), "m")
	var order []string
	gjson.ParseBytes(out).ForEach(func(k, _ gjson.Result) bool { order = append(order, k.Str); return true })
	if got := strings.Join(order, ","); got != "input,model,stream,store,instructions,prompt_cache_key" {
		t.Errorf("keys %s: missing fields are appended after the caller's", got)
	}
	for path, v := range map[string]string{"model": `"m"`, "stream": "true", "store": "false", "instructions": `""`} {
		if got := gjson.GetBytes(out, path).Raw; got != v {
			t.Errorf("%s = %s, want %s", path, got, v)
		}
	}
}

func TestPassBodyCustomToolOutputKeepsNoteID(t *testing.T) {
	in := `{"model":"m","input":[{"type":"custom_tool_call_output","id":"n1","output":"x"},{"type":"custom_tool_call_output","id":"n2","call_id":"c","output":"y"}]}`
	out, _, _ := passBody([]byte(in), "m")
	if got, want := gjson.GetBytes(out, "input").Raw, `[{"type":"custom_tool_call_output","id":"n1","output":"x"},{"type":"custom_tool_call_output","call_id":"c","output":"y"}]`; got != want {
		t.Errorf("input\n got %s\nwant %s", got, want)
	}
}

func TestPassBodyCacheKeyOverRewrittenInput(t *testing.T) {
	in := `{"model":"m","input":[{"id":"x","role":"system","content":"s"},{"role":"user","content":"u"}]}`
	_, key, _ := passBody([]byte(in), "m")
	var rewritten, original []any
	if err := json.Unmarshal([]byte(`[{"role":"developer","content":"s"},{"role":"user","content":"u"}]`), &rewritten); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(gjson.Get(in, "input").Raw), &original); err != nil {
		t.Fatal(err)
	}
	want, _ := cacheKey("", rewritten)
	if other, _ := cacheKey("", original); key != want || key == other {
		t.Errorf("cache key %q, want %q over the rewritten input (the caller's own would give %q)", key, want, other)
	}
}

func TestPassBodyKeepsUntouchedBytes(t *testing.T) {
	in := `{"model": "alias", "instructions": "S\u00e9 \/ <b>", "text": {"n": 1.50, "e": 1E+2},
  "input": [ {"role": "user", "content": [ {"type": "input_text", "text": "\ud83d\ude42"} ]} ],
  "tools": [ {"type": "function", "name": "f"} ], "prompt_cache_key": "k"}`
	out, _, err := passBody([]byte(in), "m")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"instructions", "text", "input", "tools"} {
		if a, b := gjson.Get(in, k).Raw, gjson.GetBytes(out, k).Raw; a != b {
			t.Errorf("%s changed\n in %s\nout %s", k, a, b)
		}
	}
}

func TestPassBodyLinearCost(t *testing.T) {
	alloc := func(items int) int64 {
		var b strings.Builder
		b.WriteString(`{"model":"m","prompt_cache_key":"k","input":[`)
		text := strings.Repeat("a", 2_000_000/items)
		for i := range items {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, `{"type":"message","id":"msg_%d","role":"user","content":[{"type":"input_text","text":"%s"}]}`, i, text)
		}
		b.WriteString(`]}`)
		body := []byte(b.String())
		return testing.Benchmark(func(b *testing.B) {
			for b.Loop() {
				if _, _, err := passBody(body, "m"); err != nil {
					b.Fatal(err)
				}
			}
		}).AllocedBytesPerOp()
	}
	few, many := alloc(20), alloc(2000)
	if few == 0 || many > 3*few {
		t.Fatalf("passBody allocates %d bytes for 2000 items and %d for 20 items of the same total size", many, few)
	}
}

func TestPassBodyStreamOptions(t *testing.T) {
	for in, want := range map[string]string{
		`{"include_usage":true}`: "",
		`{"include_usage":true,"reasoning_summary_delivery":"inline"}`: `{"reasoning_summary_delivery":"inline"}`,
		`{"reasoning_summary_delivery":{"mode":"x"}}`:                  `{"reasoning_summary_delivery":{"mode":"x"}}`,
		`null`: "",
	} {
		out, _, err := passBody([]byte(`{"model":"m","stream_options":`+in+`,"input":[]}`), "m")
		if err != nil {
			t.Fatal(err)
		}
		if got := gjson.GetBytes(out, "stream_options").Raw; got != want {
			t.Errorf("stream_options %s became %q, want %q", in, got, want)
		}
		if want != "" && !strings.HasPrefix(string(out), `{"model":"m","stream_options":`) {
			t.Errorf("stream_options %s moved: %s", in, out)
		}
	}
}

func TestPassBodyCacheBreakpoints(t *testing.T) {
	items := `[{"type":"message","role":"user","content":[{"type":"input_text","text":"a","prompt_cache_breakpoint":{"type":"ephemeral"}},{"type":"input_text","text":"b"}]},` +
		`{"type":"function_call_output","call_id":"c1","output":[{"type":"input_text","text":"o","prompt_cache_breakpoint":true}]},` +
		`{"type":"message","role":"user","content":"c","prompt_cache_breakpoint":{"type":"ephemeral"}},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"d"}],"metadata":{"prompt_cache_breakpoint":1}}]`
	out, _, err := passBody([]byte(`{"model":"m","input":`+items+`}`), "m")
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"type":"message","role":"user","content":[{"type":"input_text","text":"a"},{"type":"input_text","text":"b"}]},` +
		`{"type":"function_call_output","call_id":"c1","output":[{"type":"input_text","text":"o"}]},` +
		`{"type":"message","role":"user","content":"c"},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"d"}],"metadata":{"prompt_cache_breakpoint":1}}]`
	if got := gjson.GetBytes(out, "input").Raw; got != want {
		t.Fatalf("input items:\n got %s\nwant %s", got, want)
	}
}

func TestPassBodyBlankArguments(t *testing.T) {
	items := `[{"type":"function_call","call_id":"c1","name":"now","arguments":""},{"type":"function_call","call_id":"c2","name":"now","arguments":"  \n"},` +
		`{"type":"function_call","call_id":"c3","name":"f","arguments":"{bad"},{"type":"function_call","call_id":"c4","name":"f","arguments":null},` +
		`{"type":"custom_tool_call","call_id":"c5","name":"g","input":"","arguments":""}]`
	out, _, err := passBody([]byte(`{"model":"m","input":`+items+`}`), "m")
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"type":"function_call","call_id":"c1","name":"now","arguments":"{}"},{"type":"function_call","call_id":"c2","name":"now","arguments":"{}"},` +
		`{"type":"function_call","call_id":"c3","name":"f","arguments":"{bad"},{"type":"function_call","call_id":"c4","name":"f","arguments":null},` +
		`{"type":"custom_tool_call","call_id":"c5","name":"g","input":"","arguments":""}]`
	if got := gjson.GetBytes(out, "input").Raw; got != want {
		t.Fatalf("input items:\n got %s\nwant %s", got, want)
	}
}

func TestPassBodyWebSearchAliases(t *testing.T) {
	in := `{"model":"m","input":[],"tools":[{"type":"web_search_preview","search_context_size":"low"},{"type":"web_search_preview_2025_03_11"},{"type":"web_search"},{"type":"function","name":"web_search_preview"}],` +
		`"tool_choice":{"type":"allowed_tools","mode":"auto","tools":[{"type":"web_search_preview"},{"type":"function","name":"f"}]}}`
	out, _, err := passBody([]byte(in), "m")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"tools":             `[{"type":"web_search","search_context_size":"low"},{"type":"web_search"},{"type":"web_search"},{"type":"function","name":"web_search_preview"}]`,
		"tool_choice.tools": `[{"type":"web_search"},{"type":"function","name":"f"}]`,
		"tool_choice.type":  `"allowed_tools"`,
	} {
		if got := gjson.GetBytes(out, path).Raw; got != want {
			t.Errorf("%s = %s, want %s", path, got, want)
		}
	}
	out, _, _ = passBody([]byte(`{"model":"m","input":[],"tool_choice":{"type":"web_search_preview"},"tools":"x"}`), "m")
	if gjson.GetBytes(out, "tool_choice.type").Str != "web_search" || gjson.GetBytes(out, "tools").Raw != `"x"` {
		t.Fatalf("tool_choice.type must be renamed and a non-list tools left alone: %s", out)
	}
}

func TestPassBodyDropsOtherTiersAndNulls(t *testing.T) {
	for _, tier := range []string{`"flex"`, `"auto"`, `"default"`, `"fast"`, `"PRIORITY"`, `null`, `1`} {
		out, _, err := passBody([]byte(`{"model":"m","input":[],"service_tier":`+tier+`}`), "m")
		if err != nil || gjson.GetBytes(out, "service_tier").Exists() {
			t.Errorf("service_tier %s must be dropped: %s %v", tier, out, err)
		}
	}
	out, _, err := passBody([]byte(`{"model":"m","previous_response_id":null,"conversation":null,"background":null,"input":[]}`), "m")
	if err != nil || strings.Contains(string(out), "previous_response_id") || strings.Contains(string(out), "conversation") || strings.Contains(string(out), "background") {
		t.Fatalf("null fields must be dropped: %s %v", out, err)
	}
}

var passResp = []string{
	`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","status":"in_progress","model":"gpt-test","output":[]}}`,
	`{"type":"response.in_progress","sequence_number":1,"response":{"id":"resp_1","object":"response","status":"in_progress","model":"gpt-test","output":[]}}`,
	`{"type":"response.output_item.added","sequence_number":2,"output_index":0,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}}`,
	`{"type":"response.content_part.added","sequence_number":3,"item_id":"msg_1","output_index":0,"content_index":0,"part":{"type":"output_text","text":"","annotations":[]}}`,
	`{"type":"response.output_text.delta","sequence_number":4,"item_id":"msg_1","output_index":0,"content_index":0,"delta":"Hello"}`,
	`{"type":"response.output_text.done","sequence_number":5,"item_id":"msg_1","output_index":0,"content_index":0,"text":"Hello"}`,
	`{"type":"response.output_item.done","sequence_number":6,"output_index":0,"item":{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Hello","annotations":[]}]}}`,
	`{"type":"response.completed","sequence_number":7,"response":` + wholeResponse + `}`,
}

const wholeResponse = `{"id":"resp_1","object":"response","status":"completed","model":"gpt-test","output":[{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Hello","annotations":[]}]}],"usage":{"input_tokens":23,"input_tokens_details":{"cached_tokens":7},"output_tokens":9,"total_tokens":32}}`

func respSSE(frames ...string) string {
	var b strings.Builder
	for _, f := range frames {
		b.WriteString("event: " + gjson.Get(f, "type").String() + "\ndata: " + f + "\n\n")
	}
	return b.String()
}

type codexRequest struct {
	header http.Header
	body   []byte
}

func codexPass(t *testing.T, instructions string, status int, reply string) (*adapter, contract.UpstreamAccount, <-chan codexRequest) {
	t.Helper()
	seen := make(chan codexRequest, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		seen <- codexRequest{r.Header.Clone(), b}
		w.Header().Set("Content-Type", map[bool]string{true: "text/event-stream", false: "application/json"}[status == http.StatusOK])
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(s.Close)
	a, acct := newTestAdapter(t, s, &fakeTokens{})
	set, err := a.ParseAccount(json.RawMessage(`{"base_url":"` + s.URL + `","instructions":"` + instructions + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	acct.Settings = set
	return a, acct, seen
}

func passAttempt(body string) *contract.Attempt {
	return &contract.Attempt{Target: contract.Target{Model: "gpt-5.2-codex"}, Request: contract.AttemptRequest{Body: []byte(body), Protocol: Protocol}}
}

func passEvents(t *testing.T, s contract.EventStream) []contract.Event {
	t.Helper()
	defer func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}()
	var out []contract.Event
	for {
		ev, err := s.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, ev)
		if ev.Class == contract.EventEnd || ev.Class == contract.EventError {
			return out
		}
	}
}

func TestPassStreamCarriesEveryFrameOnce(t *testing.T) {
	multi := "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"sequence_number\":4,\ndata: \"item_id\":\"msg_1\",\"output_index\":0,\"content_index\":0,\"delta\":\"Hello\"}\n\n"
	a, acct, _ := codexPass(t, "empty", http.StatusOK, respSSE(passResp[:4]...)+multi+respSSE(passResp[5:]...))
	rep, err := a.Send(context.Background(), &contract.Call{Protocol: Protocol, Stream: true}, passAttempt(`{"model":"m","input":"hi"}`), acct)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Concat(passResp[:4], []string{"{\"type\":\"response.output_text.delta\",\"sequence_number\":4,\n\"item_id\":\"msg_1\",\"output_index\":0,\"content_index\":0,\"delta\":\"Hello\"}"}, passResp[5:])
	var raws []string
	completedAt, endAt := -1, -1
	for i, ev := range passEvents(t, rep.Stream) {
		if p, _ := ev.Payload.(ir.Event); ev.Class != contract.EventError && p.Kind == ir.KPass {
			if ev.Class != contract.EventMetadata || ev.Protocol != Protocol || len(ev.Usage) > 0 {
				t.Errorf("carrier %d: class %v protocol %q usage %v", i, ev.Class, ev.Protocol, ev.Usage)
			}
			raws = append(raws, string(ev.Raw))
			if gjson.GetBytes(ev.Raw, "type").Str == "response.completed" {
				completedAt = i
			}
			continue
		}
		if ev.Protocol != Protocol || len(ev.Raw) > 0 {
			t.Errorf("semantic event %d: class %v protocol %q raw %q", i, ev.Class, ev.Protocol, ev.Raw)
		}
		if ev.Class == contract.EventEnd {
			endAt = i
			if p, _ := ev.Payload.(ir.Event); ev.FinishReason != "completed" || p.FinishRaw != "completed" || p.Stop != "stop" {
				t.Errorf("end event finish %q, payload %+v", ev.FinishReason, p)
			}
		}
	}
	if !slices.Equal(raws, want) || completedAt < 0 || endAt < completedAt {
		t.Fatalf("carriers %q, completed at %d, end at %d", raws, completedAt, endAt)
	}
}

func TestPassUsageMatchesTranslated(t *testing.T) {
	got := map[string][]contract.Usage{}
	for _, protocol := range []string{Protocol, "openai-chat"} {
		a, acct, _ := codexPass(t, "empty", http.StatusOK, respSSE(passResp...))
		try := passAttempt(`{"model":"m","input":"hi"}`)
		try.Request.Protocol = protocol
		rep, err := a.Send(context.Background(), &contract.Call{Protocol: protocol, Stream: true}, try, acct)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range passEvents(t, rep.Stream) {
			if len(ev.Usage) > 0 {
				got[protocol] = append(got[protocol], ev.Usage)
			}
		}
	}
	if len(got[Protocol]) == 0 || !reflect.DeepEqual(got[Protocol], got["openai-chat"]) {
		t.Fatalf("usage events differ\n passthrough %v\n  translated %v", got[Protocol], got["openai-chat"])
	}
}

func TestPassWholeResponse(t *testing.T) {
	incomplete := `{"type":"response.incomplete","sequence_number":5,"response":{"id":"resp_1","object":"response","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"model":"gpt-test","output":[],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}}`
	for _, tc := range []struct{ name, reply, whole, message, finish string }{
		{"completed", respSSE(passResp...), wholeResponse, "", "completed"},
		{"incomplete", respSSE(append(slices.Clone(passResp[:5]), incomplete)...), gjson.Get(incomplete, "response").Raw, "", "max_output_tokens"},
		{"a response that is no object", respSSE(append(slices.Clone(passResp[:7]), `{"type":"response.completed","sequence_number":7,"response":"done"}`)...), "", "the Codex stream ended without a complete response object", ""},
		{"cut before the terminal frame", respSSE(passResp[:7]...), "", "upstream stream closed before its end event", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, acct, _ := codexPass(t, "empty", http.StatusOK, tc.reply)
			rep, err := a.Send(context.Background(), &contract.Call{Protocol: Protocol}, passAttempt(`{"model":"m","input":"hi"}`), acct)
			if tc.message != "" {
				var f *contract.Failure
				if !errors.As(err, &f) || f.Category != contract.Transient || f.Status != http.StatusBadGateway || f.Message != tc.message {
					t.Fatalf("err %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := rep.Result.Payload.(ir.Result); !ok || rep.Result.Protocol != Protocol || string(rep.Result.Raw) != tc.whole {
				t.Fatalf("result %T %q %s", rep.Result.Payload, rep.Result.Protocol, rep.Result.Raw)
			}
			if r, _ := rep.Result.Payload.(ir.Result); rep.Result.FinishReason != tc.finish || r.FinishRaw != tc.finish {
				t.Fatalf("finish %q, payload finish %q, want %q", rep.Result.FinishReason, r.FinishRaw, tc.finish)
			}
		})
	}
}

func TestPassSendRewritesOnlyTheBackendCopy(t *testing.T) {
	const body = `{"model":"alias","stream":false,"instructions":"Be brief.","input":"just text","prompt_cache_options":{"ttl":"24h"},"include":["reasoning.encrypted_content"]}`
	a, acct, seen := codexPass(t, "codex", http.StatusOK, respSSE(passResp...))
	try := passAttempt(body)
	if _, err := a.Send(context.Background(), &contract.Call{Protocol: Protocol}, try, acct); err != nil {
		t.Fatal(err)
	}
	want, key, err := passBody([]byte(body), "gpt-5.2-codex")
	if err != nil {
		t.Fatal(err)
	}
	got := <-seen
	if string(got.body) != string(want) || gjson.GetBytes(got.body, "instructions").Str != "Be brief." {
		t.Fatalf("upstream body\n got %s\nwant %s", got.body, want)
	}
	if key == "" || got.header.Get("session-id") != key || got.header.Get("thread-id") != key {
		t.Fatalf("session-id %q thread-id %q, want %q", got.header.Get("session-id"), got.header.Get("thread-id"), key)
	}
	if string(try.Request.Body) != body {
		t.Fatalf("the caller's body changed: %s", try.Request.Body)
	}

	a, acct, seen = codexPass(t, "codex", http.StatusOK, respSSE(passResp...))
	translated := passAttempt(`{"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}]}`)
	translated.Request.Protocol = "openai-chat"
	if _, err := a.Send(context.Background(), &contract.Call{Protocol: "openai-chat"}, translated, acct); err != nil {
		t.Fatal(err)
	}
	if n := len(gjson.GetBytes((<-seen).body, "instructions").Str); n < 1000 {
		t.Fatalf("a translated call must keep the account's instructions, got %d characters", n)
	}
}

func TestErrorMessageSources(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"error.message", `{"error":{"message":"Unsupported parameter: truncation","type":"invalid_request_error"}}`, "Unsupported parameter: truncation"},
		{"error as a string", `{"error":"Unsupported parameter: user"}`, "Unsupported parameter: user"},
		{"detail", `{"detail":"Unsupported parameter: top_p"}`, "Unsupported parameter: top_p"},
		{"top-level message", `{"code":null,"message":"Codex: Unsupported parameter: prompt_cache_retention","param":null,"type":"invalid_request_error"}`, "Codex: Unsupported parameter: prompt_cache_retention"},
		{"an empty detail falls through", `{"detail":"","message":"later"}`, "later"},
		{"none", `{"error":{"type":"invalid_request_error"}}`, "Bad Request"},
	} {
		for _, protocol := range []string{Protocol, "openai-chat"} {
			t.Run(tc.name+"/"+protocol, func(t *testing.T) {
				a, acct, _ := codexPass(t, "empty", http.StatusBadRequest, tc.body)
				try := passAttempt(`{"model":"m","input":"hi"}`)
				try.Request.Protocol = protocol
				_, err := a.Send(context.Background(), &contract.Call{Protocol: protocol}, try, acct)
				var f *contract.Failure
				if !errors.As(err, &f) || f.Status != http.StatusBadRequest || f.Message != tc.want {
					t.Fatalf("err %v", err)
				}
			})
		}
	}
}
