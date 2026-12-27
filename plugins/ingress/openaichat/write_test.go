package openaichat

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func readSSE(r io.Reader, fn func(event, data string) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 32<<20)
	var event string
	var data []string
	flush := func() error {
		if len(data) == 0 {
			event = ""
			return nil
		}
		err := fn(event, strings.Join(data, "\n"))
		event, data = "", nil
		return err
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if err := flush(); err != nil {
				return err
			}
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[6:])
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(line[5:], " "))
		}
	}
	if err := flush(); err != nil {
		return err
	}
	return sc.Err() //nolint:wrapcheck
}

func datas(t *testing.T, body string) []string {
	t.Helper()
	var out []string
	if err := readSSE(strings.NewReader(body), func(_, d string) error {
		out = append(out, d)
		return nil
	}); err != nil {
		t.Fatalf("readSSE: %v", err)
	}
	return out
}

func callFor(includeUsage bool) *contract.Call {
	return &contract.Call{ID: "1", Model: "m", Stream: true, IR: &chat.Request{Model: "m", Stream: true, IncludeUsage: includeUsage}}
}

func openStream(t *testing.T, in *ingress, w http.ResponseWriter, call *contract.Call) contract.StreamWriter {
	t.Helper()
	sw, err := in.OpenStream(context.Background(), w, call)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	return sw
}

func writeEvents(t *testing.T, in *ingress, call *contract.Call, evs ...contract.Event) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	sw := openStream(t, in, w, call)
	defer sw.Close()
	for i, ev := range evs {
		if err := sw.Event(context.Background(), ev); err != nil {
			t.Fatalf("Event %d: %v", i, err)
		}
	}
	return w
}

func TestWriteEventRaw(t *testing.T) {
	in := newIngress(bodyLimit)
	raw := `{"choices":[{"index":0,"delta":{"content":"hi"}}]}`
	w := writeEvents(t, in, callFor(false), contract.Event{Class: contract.EventContent, Raw: []byte(raw), Protocol: Protocol})
	if got := w.Body.String(); got != "data: "+raw+"\n\n" {
		t.Errorf("wrote %q", got)
	}
	if !w.Flushed {
		t.Error("not flushed")
	}
}

func TestWriteEventRawLines(t *testing.T) {
	in := newIngress(bodyLimit)
	raws := []string{"line one\nline two\n\nline four", "trailing\n", "\n", "[DONE]"}
	for _, raw := range raws {
		w := writeEvents(t, in, callFor(false), contract.Event{Class: contract.EventContent, Raw: []byte(raw), Protocol: Protocol})
		got := datas(t, w.Body.String())
		if len(got) != 1 || got[0] != raw {
			t.Errorf("raw %q read back as %q (wrote %q)", raw, got, w.Body.String())
		}
	}
	w := writeEvents(t, in, callFor(false), contract.Event{Class: contract.EventContent, Raw: []byte("a\nb"), Protocol: Protocol})
	if w.Body.String() != "data: a\ndata: b\n\n" {
		t.Errorf("wrote %q", w.Body.String())
	}
}

func TestWriteEventSplitFrame(t *testing.T) {
	in := newIngress(bodyLimit)
	w := writeEvents(t, in, callFor(true),
		contract.Event{Class: contract.EventMetadata, Protocol: Protocol, Payload: chat.Event{Kind: chat.KStop, Stop: "stop"}},
		contract.Event{Class: contract.EventUsage, Protocol: Protocol, Payload: chat.Event{Kind: chat.KUsage}},
	)
	if w.Body.Len() != 0 {
		t.Errorf("wrote %q", w.Body.String())
	}
}

func TestWriteEventUsage(t *testing.T) {
	in := newIngress(bodyLimit)
	usage := contract.Event{Class: contract.EventUsage, Raw: []byte(`{"choices":[],"usage":{"prompt_tokens":1}}`), Protocol: Protocol}
	meta := contract.Event{Class: contract.EventMetadata, Raw: []byte(`{"choices":[{"finish_reason":"stop"}],"usage":{"prompt_tokens":1}}`), Protocol: Protocol}
	w := writeEvents(t, in, callFor(false), usage, meta)
	if got := datas(t, w.Body.String()); !reflect.DeepEqual(got, []string{string(meta.Raw)}) {
		t.Errorf("caller without usage got %q", got)
	}
	w = writeEvents(t, in, callFor(true), usage, meta)
	if got := datas(t, w.Body.String()); !reflect.DeepEqual(got, []string{string(usage.Raw), string(meta.Raw)}) {
		t.Errorf("caller with usage got %q", got)
	}

	value := callFor(true)
	value.IR = *value.IR.(*chat.Request)
	if err := openStream(t, in, httptest.NewRecorder(), value).Event(context.Background(), usage); err != nil {
		t.Errorf("IR value: %v", err)
	}
	if err := openStream(t, in, httptest.NewRecorder(), &contract.Call{}).Event(context.Background(), usage); err == nil {
		t.Error("a call without a chat IR was taken")
	}
}

type chunk struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Model   string `json:"model"`
	Choices []struct {
		Delta        map[string]any `json:"delta"`
		FinishReason *string        `json:"finish_reason"`
	} `json:"choices"`
	Usage map[string]any `json:"usage"`
}

func chunks(t *testing.T, ds []string) []chunk {
	t.Helper()
	out := make([]chunk, len(ds))
	for i, d := range ds {
		if d == "[DONE]" {
			continue
		}
		if err := json.Unmarshal([]byte(d), &out[i]); err != nil {
			t.Fatalf("frame %d %q: %v", i, d, err)
		}
	}
	return out
}

func TestWriteEventEncoded(t *testing.T) {
	evs := []contract.Event{
		{Class: contract.EventMetadata, Payload: chat.Event{Kind: chat.KStart, MsgID: "abc", Model: "up-model"}},
		{Class: contract.EventThinking, Payload: chat.Event{Kind: chat.KThink, Text: "hmm"}},
		{Class: contract.EventContent, Payload: chat.Event{Kind: chat.KText, Text: "hi"}},
		{Class: contract.EventIrreversible, Payload: chat.Event{Kind: chat.KToolStart, ID: "c1", Name: "f", Text: `{"a"`}},
		{Class: contract.EventIrreversible, Payload: &chat.Event{Kind: chat.KToolArgs, Text: `:1}`}},
		{Class: contract.EventUsage, Payload: chat.Event{Kind: chat.KUsage, Usage: chat.Usage{Input: 10, Output: 5, CacheRead: 2}}},
		{Class: contract.EventEnd, Payload: chat.Event{Kind: chat.KStop, Stop: "tool", FinishRaw: "tool_calls"}},
	}
	for _, want := range []bool{false, true} {
		in := newIngress(bodyLimit)
		call := callFor(want)
		w := httptest.NewRecorder()
		sw := openStream(t, in, w, call)
		for i, ev := range evs {
			if err := sw.Event(context.Background(), ev); err != nil {
				t.Fatalf("Event %d: %v", i, err)
			}
		}
		ds := datas(t, w.Body.String())
		n := 7
		if want {
			n++
		}
		if len(ds) != n || ds[n-1] != "[DONE]" {
			t.Fatalf("include_usage %v: frames %q", want, ds)
		}
		cs := chunks(t, ds)
		if cs[0].ID != "chatcmpl-abc" || cs[0].Model != "up-model" || cs[0].Object != "chat.completion.chunk" || cs[0].Choices[0].Delta["role"] != "assistant" {
			t.Errorf("first chunk %+v", cs[0])
		}
		if cs[1].Choices[0].Delta["reasoning_content"] != "hmm" || cs[2].Choices[0].Delta["content"] != "hi" {
			t.Errorf("think/text chunks %+v %+v", cs[1], cs[2])
		}
		tc := cs[3].Choices[0].Delta["tool_calls"].([]any)[0].(map[string]any)
		if tc["id"] != "c1" || tc["index"] != float64(0) || tc["function"].(map[string]any)["arguments"] != `{"a"` {
			t.Errorf("tool start %+v", tc)
		}
		ta := cs[4].Choices[0].Delta["tool_calls"].([]any)[0].(map[string]any)
		if ta["function"].(map[string]any)["arguments"] != `:1}` {
			t.Errorf("tool args %+v", ta)
		}
		if fr := cs[5].Choices[0].FinishReason; fr == nil || *fr != "tool_calls" {
			t.Errorf("finish chunk %+v", cs[5])
		}
		if want {
			u := cs[6].Usage

			if len(cs[6].Choices) != 0 || u["prompt_tokens"] != float64(12) || u["completion_tokens"] != float64(5) || u["total_tokens"] != float64(17) {
				t.Errorf("usage chunk %+v", cs[6])
			}
		}

		sw.Close()
		if s := sw.(*streamWriter); s.w != nil || s.call != nil {
			t.Error("the writer still holds the response writer or the call after Close")
		}
	}
}

func TestWriteEventEncodedFinishFirst(t *testing.T) {
	in := newIngress(bodyLimit)
	w := writeEvents(t, in, callFor(false),
		contract.Event{Class: contract.EventContent, Payload: chat.Event{Kind: chat.KText, Text: "x"}},
		contract.Event{Class: contract.EventMetadata, Payload: chat.Event{Kind: chat.KStop, Stop: "length"}},
		contract.Event{Class: contract.EventEnd, Payload: chat.Event{Kind: chat.KStop, Stop: "length"}},
	)
	ds := datas(t, w.Body.String())
	if len(ds) != 4 || ds[3] != "[DONE]" {
		t.Fatalf("frames %q", ds)
	}
	cs := chunks(t, ds)
	if !strings.HasPrefix(cs[0].ID, "chatcmpl-") || cs[0].Model != "m" {
		t.Errorf("made-up head %+v", cs[0])
	}
	if fr := cs[2].Choices[0].FinishReason; fr == nil || *fr != "length" {
		t.Errorf("finish chunk %+v", cs[2])
	}
}

func TestWriteEventRefuses(t *testing.T) {
	in := newIngress(bodyLimit)
	for _, ev := range []contract.Event{
		{Class: contract.EventError, Err: &contract.InternalError{Message: "x"}},
		{Class: contract.EventContent, Raw: []byte("x"), Protocol: "other"},
		{Class: contract.EventContent, Payload: "not an event"},
	} {
		if err := openStream(t, in, httptest.NewRecorder(), callFor(false)).Event(context.Background(), ev); err == nil {
			t.Errorf("took %+v", ev)
		}
	}
}

func TestOpenStreamAndKeepAlive(t *testing.T) {
	in := newIngress(bodyLimit)
	w := httptest.NewRecorder()
	sw := openStream(t, in, w, callFor(false))
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") ||
		w.Header().Get("Cache-Control") != "no-cache" || !w.Flushed {
		t.Errorf("head %d %v flushed %v", w.Code, w.Header(), w.Flushed)
	}
	if err := sw.KeepAlive(context.Background()); err != nil {
		t.Fatal(err)
	}
	if w.Body.String() != ": keepalive\n" {
		t.Errorf("keepalive %q", w.Body.String())
	}
	if ds := datas(t, w.Body.String()); len(ds) != 0 {
		t.Errorf("a reader saw an event in a keepalive: %q", ds)
	}
}

func TestStreamFail(t *testing.T) {
	in := newIngress(bodyLimit)
	call := callFor(false)
	w := httptest.NewRecorder()
	sw := openStream(t, in, w, call)
	if err := sw.Event(context.Background(), contract.Event{Class: contract.EventContent, Payload: chat.Event{Kind: chat.KText, Text: "x"}}); err != nil {
		t.Fatal(err)
	}
	if err := sw.Fail(context.Background(), contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: "truncated"}); err != nil {
		t.Fatal(err)
	}
	ds := datas(t, w.Body.String())
	last := ds[len(ds)-1]
	for _, d := range ds {
		if d == "[DONE]" {
			t.Errorf("[DONE] after a stream error: %q", ds)
		}
	}
	var e struct {
		Error struct{ Message, Type string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(last), &e); err != nil || e.Error.Message != "truncated" || e.Error.Type != "invalid_request_error" {
		t.Errorf("error frame %q (%v)", last, err)
	}
	if !strings.HasSuffix(w.Body.String(), "\n\n") {
		t.Errorf("error frame not ended: %q", w.Body.String())
	}
	sw.Close()
	if s := sw.(*streamWriter); s.w != nil || s.call != nil {
		t.Error("the writer still holds the response writer or the call after Close")
	}
}

func TestWriteOutcome(t *testing.T) {
	cases := []struct {
		o          contract.Outcome
		status     int
		typ, code  string
		msg        string
		retryAfter string
	}{
		{
			contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, Message: "no account", RetryAfter: 1200 * time.Millisecond},
			503, "server_error", "no_sources", "no account", "2",
		},
		{contract.Outcome{Kind: contract.OutcomeExhausted, RetryAfter: 2 * time.Second}, 503, "server_error", "internal_server_error", "Service Unavailable", "2"},
		{contract.Outcome{Kind: contract.OutcomeStalled, RetryAfter: 400 * time.Millisecond}, 503, "server_error", "stalled", "call stalled without progress", "1"},
		{contract.Outcome{Kind: contract.OutcomeExhausted, RetryAfter: 1800 * time.Second}, 503, "server_error", "internal_server_error", "Service Unavailable", "1800"},
		{contract.Outcome{Kind: contract.OutcomeExhausted}, 503, "server_error", "internal_server_error", "Service Unavailable", ""},
		{contract.Outcome{Kind: contract.OutcomeRefused, Status: 401, Message: "unknown key"}, 401, "authentication_error", "invalid_api_key", "unknown key", ""},
		{contract.Outcome{Kind: contract.OutcomeRefused, Status: 400, Message: "bad"}, 400, "invalid_request_error", "", "bad", ""},
		{contract.Outcome{Kind: contract.OutcomeRefused}, 403, "permission_error", "insufficient_quota", "Forbidden", ""},
		{contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 429, Message: "slow"}, 429, "rate_limit_error", "rate_limit_exceeded", "slow", ""},
		{contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 404, Message: "nope"}, 404, "invalid_request_error", "model_not_found", "nope", ""},
		{contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: "empty"}, 422, "invalid_request_error", "result_invalid", "empty", ""},
		{contract.Outcome{Kind: contract.OutcomeDeadline}, 504, "server_error", "deadline_exceeded", "call deadline exceeded", ""},
		{contract.Outcome{Kind: contract.OutcomeInternal}, 500, "server_error", "internal_error", "internal error", ""},
	}
	in := newIngress(bodyLimit)
	for _, c := range cases {
		w := httptest.NewRecorder()
		if err := in.WriteOutcome(context.Background(), w, c.o); err != nil {
			t.Fatal(err)
		}
		var e struct {
			Error map[string]any `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
			t.Fatalf("%+v: body %q: %v", c.o, w.Body.String(), err)
		}
		code, hasCode := e.Error["code"]
		if w.Code != c.status || e.Error["type"] != c.typ || e.Error["message"] != c.msg ||
			(c.code == "" && hasCode) || (c.code != "" && code != c.code) {
			t.Errorf("%+v: status %d body %s", c.o, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Retry-After"); got != c.retryAfter {
			t.Errorf("%+v: Retry-After %q, want %q", c.o, got, c.retryAfter)
		}
		if w.Header().Get("Content-Type") != "application/json" {
			t.Errorf("content type %q", w.Header().Get("Content-Type"))
		}
	}
}

func TestWriteResult(t *testing.T) {
	in := newIngress(bodyLimit)
	raw := []byte(`{"id":"x","choices":[{"message":{"content":"<hi>"}}],  "usage":{}}`)
	w := httptest.NewRecorder()
	if err := in.WriteResult(context.Background(), w, callFor(false), &contract.Result{Raw: raw, Protocol: Protocol}); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || w.Body.String() != string(raw) || w.Header().Get("Content-Type") != "application/json" {
		t.Errorf("raw result %d %q", w.Code, w.Body.String())
	}

	res := chat.Result{ID: "r1", Parts: []chat.Part{
		{Kind: chat.Thinking, Text: "t"},
		{Kind: chat.Text, Text: "a"},
		{Kind: chat.Text, Text: "b"},
		{Kind: chat.ToolCall, ID: "c1", Name: "f", Args: json.RawMessage(`{"x":1}`)},
	}, Stop: "tool", Usage: chat.Usage{Input: 3, Output: 4, CacheWrite: 1}}
	w = httptest.NewRecorder()
	if err := in.WriteResult(context.Background(), w, callFor(false), &contract.Result{Payload: res}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content          *string `json:"content"`
				ReasoningContent string  `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Function struct{ Name, Arguments string }
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage map[string]any `json:"usage"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("%q: %v", w.Body.String(), err)
	}
	m := got.Choices[0].Message
	if got.ID != "chatcmpl-r1" || got.Object != "chat.completion" || got.Model != "m" || m.Content == nil || *m.Content != "ab" ||
		m.ReasoningContent != "t" || len(m.ToolCalls) != 1 || m.ToolCalls[0].Function.Arguments != `{"x":1}` ||
		got.Choices[0].FinishReason != "tool_calls" || got.Usage["prompt_tokens"] != float64(4) || got.Usage["total_tokens"] != float64(8) {
		t.Errorf("rendered %s", w.Body.String())
	}

	w = httptest.NewRecorder()
	if err := in.WriteResult(context.Background(), w, callFor(false), &contract.Result{Payload: &chat.Result{Stop: "stop", Parts: []chat.Part{{Kind: chat.Refusal, Text: "no"}}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.Body.String(), `"content":null`) || !strings.Contains(w.Body.String(), `"refusal":"no"`) {
		t.Errorf("rendered %s", w.Body.String())
	}
	if err := in.WriteResult(context.Background(), httptest.NewRecorder(), callFor(false), &contract.Result{Payload: "x"}); err == nil {
		t.Error("a non-chat payload was taken")
	}
}
