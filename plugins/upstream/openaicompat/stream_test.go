package openaicompat

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func payload(t *testing.T, ev contract.Event) ir.Event {
	t.Helper()
	p, ok := ev.Payload.(ir.Event)
	if !ok {
		t.Fatalf("payload of a %s event is %T, want chat.Event", ev.Class, ev.Payload)
	}
	return p
}

func TestStreamGLMSample(t *testing.T) {
	sample, err := os.ReadFile("testdata/glm_stream.sse")
	if err != nil {
		t.Fatal(err)
	}
	s, tr := openStream(t, streamServer(t, string(sample)))
	evs := drain(t, s)
	want := "metadata " + strings.TrimSpace(strings.Repeat("thinking ", 91)+"content metadata end")
	if got := classes(evs); got != want {
		t.Fatalf("classes\n got %s\nwant %s", got, want)
	}
	meta := evs[93]
	if got := usageOf(meta.Usage); got != [4]int{17, 94, 0, 0} {
		t.Errorf("metadata usage %v, want [17 94 0 0]", got)
	}
	if p := payload(t, meta); p.Kind != ir.KStop || p.Stop != "stop" || p.FinishRaw != "stop" || p.Usage != (ir.Usage{Input: 17, Output: 94}) {
		t.Errorf("metadata payload %+v", p)
	}
	end := evs[94]
	if string(end.Raw) != doneMarker || end.FinishReason != "stop" {
		t.Errorf("end raw %q finish %q", end.Raw, end.FinishReason)
	}
	if p := payload(t, end); p.Kind != ir.KStop || p.Stop != "stop" || p.FinishRaw != "stop" {
		t.Errorf("end payload %+v", p)
	}
	if p := payload(t, evs[92]); p.Kind != ir.KText || p.Text != "好" {
		t.Errorf("content payload %+v", p)
	}

	var frames []string
	for _, block := range strings.Split(strings.TrimSpace(string(sample)), "\n\n") {
		frames = append(frames, strings.TrimPrefix(block, "data: "))
	}
	var raws []string
	for _, ev := range evs {
		if ev.Protocol != Protocol {
			t.Errorf("%s event protocol %q", ev.Class, ev.Protocol)
		}
		if len(ev.Raw) > 0 {
			raws = append(raws, string(ev.Raw))
		}
	}
	if strings.Join(raws, "\n") != strings.Join(frames, "\n") {
		t.Errorf("the events' raw frames are not the sample's frames, each once (%d vs %d)", len(raws), len(frames))
	}
	if tr.opened.Load() != 1 || tr.closed.Load() != 1 {
		t.Errorf("opened %d bodies, closed %d", tr.opened.Load(), tr.closed.Load())
	}
}

func TestStreamRoleWithContent(t *testing.T) {
	first := `{"id":"c1","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"Hi"}}]}`
	evs := drain(t, must(openStream(t, streamServer(t, sse(first, doneMarker)))))
	if got := classes(evs); got != "metadata content end" {
		t.Fatalf("classes %s", got)
	}
	if string(evs[1].Raw) != first {
		t.Errorf("raw %q", evs[1].Raw)
	}
}

func must(s contract.EventStream, _ *tracked) contract.EventStream { return s }

func TestStreamContentFinishUsage(t *testing.T) {
	f := `{"choices":[{"index":0,"delta":{"content":"done"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`
	evs := drain(t, must(openStream(t, streamServer(t, sse(f, doneMarker)))))
	if got := classes(evs); got != "metadata content metadata end" {
		t.Fatalf("classes %s", got)
	}
	if string(evs[1].Raw) != f || evs[1].Usage != nil {
		t.Errorf("content event raw %q usage %v", evs[1].Raw, evs[1].Usage)
	}
	if evs[2].Raw != nil || evs[2].Protocol != Protocol || usageOf(evs[2].Usage) != [4]int{5, 2, 0, 0} {
		t.Errorf("metadata event raw %q protocol %q usage %v", evs[2].Raw, evs[2].Protocol, evs[2].Usage)
	}
}

func TestStreamOpenAIUsageFrame(t *testing.T) {
	evs := drain(t, must(openStream(t, streamServer(t, sse(
		`{"choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`,
		`{"choices":[{"index":0,"delta":{"content":"Hello"}}]}`,
		`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":1,"total_tokens":10}}`,
		doneMarker,
	)))))
	if got := classes(evs); got != "metadata content metadata usage end" {
		t.Fatalf("classes %s", got)
	}
	if p := payload(t, evs[0]); p.Kind != ir.KStart {
		t.Errorf("head payload %+v", p)
	}
	if evs[2].Usage != nil {
		t.Errorf("finish metadata carries usage %v", evs[2].Usage)
	}
	if usageOf(evs[3].Usage) != [4]int{9, 1, 0, 0} {
		t.Errorf("usage %v", evs[3].Usage)
	}
}

func TestStreamToolCall(t *testing.T) {
	evs := drain(t, must(openStream(t, streamServer(t, sse(
		`{"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get","arguments":""}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"a\""}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":":1}"}}]}}]}`,
		`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":3,"completion_tokens":4}}`,
		doneMarker,
	)))))
	if got := classes(evs); got != "metadata irreversible content content metadata end" {
		t.Fatalf("classes %s", got)
	}
	if p := payload(t, evs[1]); p.Kind != ir.KToolStart || p.ID != "call_1" || p.Name != "get" || p.ToolType != "function" || p.ArgsForm != ir.ArgsString {
		t.Errorf("tool start %+v", p)
	}
	var c ir.Collector
	for _, ev := range evs {
		c.Add(payload(t, ev))
	}
	res := c.Finish()
	if res.Stop != "tool" || res.FinishRaw != "tool_calls" || len(res.Parts) != 1 || string(res.Parts[0].Args) != `{"a":1}` {
		t.Errorf("collected %+v", res)
	}
	if evs[5].FinishReason != "tool_calls" {
		t.Errorf("end finish %q", evs[5].FinishReason)
	}
}

func TestStreamReasoning(t *testing.T) {
	evs := drain(t, must(openStream(t, streamServer(t, sse(
		`{"choices":[{"index":0,"delta":{"reasoning_content":"hmm"}}]}`,
		`{"choices":[{"index":0,"delta":{"reasoning":"so"}}]}`,
		`{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
		doneMarker,
	)))))
	if got := classes(evs); got != "metadata thinking thinking content metadata end" {
		t.Fatalf("classes %s", got)
	}
	if p := payload(t, evs[1]); p.Kind != ir.KThink || p.Text != "hmm" {
		t.Errorf("payload %+v", p)
	}
}

func TestStreamNoUsage(t *testing.T) {
	evs := drain(t, must(openStream(t, streamServer(t, sse(
		`{"choices":[{"index":0,"delta":{"content":"ok"}}]}`,
		`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":null}`,
		doneMarker,
	)))))
	if got := classes(evs); got != "metadata content metadata end" {
		t.Fatalf("classes %s", got)
	}
	for _, ev := range evs {
		if ev.Usage != nil {
			t.Errorf("%s event carries usage %v", ev.Class, ev.Usage)
		}
	}
}

func TestStreamNoDone(t *testing.T) {
	content := `{"choices":[{"index":0,"delta":{"content":"ok"}}]}`
	finish := `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	finishUsage := `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`
	usage := `{"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":1}}`
	for name, tc := range map[string]struct {
		body string
		want string
	}{
		"finish then usage":        {sse(content, finish, usage), "metadata content metadata usage end"},
		"finish and usage":         {sse(content, finishUsage), "metadata content metadata end"},
		"finish, no usage":         {sse(content, finish), "metadata content metadata error"},
		"usage before finish":      {sse(content, usage, finish), "metadata content usage metadata error"},
		"nothing":                  {"", "error"},
		"content only":             {sse(content), "metadata content error"},
		"last frame no blank line": {"data: " + content + "\n\ndata: " + finishUsage, "metadata content metadata end"},
	} {
		t.Run(name, func(t *testing.T) {
			evs := drain(t, must(openStream(t, streamServer(t, tc.body))))
			if got := classes(evs); got != tc.want {
				t.Fatalf("classes %s, want %s", got, tc.want)
			}
			last := evs[len(evs)-1]
			switch last.Class {
			case contract.EventEnd:
				if string(last.Raw) != doneMarker || last.Protocol != Protocol || last.FinishReason != "stop" {
					t.Errorf("supplied end %+v", last)
				}
				if p := payload(t, last); p.Kind != ir.KStop || p.FinishRaw != "stop" {
					t.Errorf("end payload %+v", p)
				}
			case contract.EventError:
				if f := failureOf(t, last.Err); f.Category != contract.Transient {
					t.Errorf("failure %v", f)
				}
			}
		})
	}
}

func TestStreamStopsAtDone(t *testing.T) {
	hold := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`, doneMarker)) //nolint:errcheck,gosec
		w.(http.Flusher).Flush()
		select {
		case <-hold:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(hold); srv.Close() })
	s, tr := openStream(t, srv)
	evs := drain(t, s)
	if got := classes(evs); got != "metadata content metadata end" {
		t.Fatalf("classes %s", got)
	}
	if tr.closed.Load() != 1 {
		t.Errorf("response body not closed")
	}
	if _, err := s.Next(); !errors.Is(err, io.EOF) {
		t.Errorf("Next after Close: %v, want io.EOF", err)
	}
}

func TestStreamCloseUnblocks(t *testing.T) {
	hold := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		select {
		case <-hold:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(hold); srv.Close() })
	a, _ := testAdapter()
	rep, err := a.Send(context.Background(), call(true), attempt(`{"model":"m"}`, "m"), account(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		_, err := rep.Stream.Next()
		got <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if err := rep.Stream.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	select {
	case err := <-got:
		if !errors.Is(err, io.EOF) {
			t.Errorf("Next: %v, want io.EOF", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Next did not return after Close")
	}
}

func TestStreamContextDone(t *testing.T) {
	hold := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		select {
		case <-hold:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(hold); srv.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	a, _ := testAdapter()
	rep, err := a.Send(ctx, call(true), attempt(`{"model":"m"}`, "m"), account(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Stream.Close() //nolint:errcheck
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := rep.Stream.Next(); !errors.Is(err, context.Canceled) {
		t.Errorf("Next: %v, want context.Canceled", err)
	}
}

func TestStreamBadAndErrorFrames(t *testing.T) {
	content := `{"choices":[{"index":0,"delta":{"content":"ok"}}]}`
	for name, tc := range map[string]struct {
		body     string
		status   int
		category contract.Category
	}{
		"incomplete JSON":   {sse(content, `{"choices":[{"index":0,"delta":{"content":"o`), 502, contract.Transient},
		"status in frame":   {sse(content, `{"error":{"message":"slow down"},"status":429}`), 429, contract.Transient},
		"error.status":      {sse(content, `{"error":{"message":"no access","status":403}}`), 403, contract.SourceDead},
		"rate type, mapped": {sse(content, `{"error":{"message":"too fast","type":"rate_limit_error"}}`), 429, contract.Transient},
		"context, mapped":   {sse(content, `{"error":{"message":"context_length_exceeded","code":"context_length_exceeded"}}`), 400, contract.RequestRejected},
		"unknown, mapped":   {sse(content, `{"error":{"message":"boom","type":"server_error"}}`), 502, contract.Transient},
		"event: error":      {"data: " + content + "\n\nevent: error\ndata: {\"message\":\"x\"}\n\n", 502, contract.Transient},
		"unreadable chunk":  {sse(content, `{"choices":[{"index":0,"finish_reason":7}]}`), 502, contract.Transient},
	} {
		t.Run(name, func(t *testing.T) {
			evs := drain(t, must(openStream(t, streamServer(t, tc.body))))
			if got := classes(evs); got != "metadata content error" {
				t.Fatalf("classes %s", got)
			}
			f := failureOf(t, evs[2].Err)
			if f.Status != tc.status || f.Category != tc.category {
				t.Errorf("failure %+v, want %d %s", f, tc.status, tc.category)
			}
		})
	}
}

func TestStreamSplitFrame(t *testing.T) {
	f := `{"choices":[{"index":0,"delta":{"refusal":"no","tool_calls":[{"index":0,"id":"a","type":"function","function":{"name":"x","arguments":null}},{"index":1,"id":"b","type":"function","function":{"name":"y","arguments":"{}"}}]}}]}`
	evs := drain(t, must(openStream(t, streamServer(t, sse(
		`{"choices":[{"index":0,"delta":{"role":"assistant"}}]}`,
		f,
		`{"choices":[{"index":0,"delta":{}}]}`,
		`{"choices":[{"index":1,"delta":{"content":"other choice"}}]}`,
		doneMarker,
	)))))
	if got := classes(evs); got != "metadata content irreversible irreversible metadata metadata end" {
		t.Fatalf("classes %s", got)
	}
	if string(evs[1].Raw) != f || evs[2].Raw != nil || evs[3].Raw != nil {
		t.Errorf("raw not on the first event only")
	}
	if p := payload(t, evs[2]); p.ArgsForm != ir.ArgsNull {
		t.Errorf("null arguments read as %v", p.ArgsForm)
	}
	if p := payload(t, evs[1]); p.Kind != ir.KRefusal {
		t.Errorf("refusal payload %+v", p)
	}

	if len(evs[5].Raw) == 0 {
		t.Errorf("the other choice's frame was dropped")
	}
}

func TestStreamOtherText(t *testing.T) {
	evs := drain(t, must(openStream(t, streamServer(t, sse(
		`{"choices":[{"index":0,"delta":{"role":"assistant","audio_transcript":"hello"}}]}`,
		doneMarker,
	)))))
	if p := payload(t, evs[0]); !p.OtherText {
		t.Errorf("payload %+v, want OtherText", p)
	}
}

func TestStreamBareJSONBody(t *testing.T) {
	for name, tc := range map[string]struct {
		body     string
		status   int
		category contract.Category
	}{
		"rate error":        {`{"error":{"message":"Rate limit reached","type":"rate_limit_error"}}`, 429, contract.Transient},
		"pretty, credit":    {"{\n  \"error\": {\n    \"code\": \"1113\",\n    \"message\": \"余额不足或无可用资源包,请充值。\"\n  }\n}\n", 502, contract.SourceDead},
		"not an error body": {`{"choices":[]}`, 502, contract.Transient},
	} {
		t.Run(name, func(t *testing.T) {
			evs := drain(t, must(openStream(t, streamServer(t, tc.body))))
			if got := classes(evs); got != "error" {
				t.Fatalf("classes %s", got)
			}
			if f := failureOf(t, evs[0].Err); f.Status != tc.status || f.Category != tc.category {
				t.Errorf("failure %+v, want %d %s", f, tc.status, tc.category)
			}
		})
	}
}

const quotaIn200 = `{"error":{"message":"You have used up your daily quota","type":"rate_limit_error"}}`

var windowHeader = http.Header{"X-Ratelimit-Reset-Requests": {"2s"}}

func TestStreamErrorIn200IgnoresHeaders(t *testing.T) {
	for name, body := range map[string]string{
		"error frame": sse(`{"choices":[{"index":0,"delta":{"content":"ok"}}]}`, quotaIn200),
		"bare body":   quotaIn200,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Ratelimit-Reset-Requests", "2s")
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, body) //nolint:errcheck,gosec
			}))
			t.Cleanup(srv.Close)
			evs := drain(t, must(openStream(t, srv)))
			last := evs[len(evs)-1]
			if last.Class != contract.EventError {
				t.Fatalf("classes %s, want an error last", classes(evs))
			}
			f := failureOf(t, last.Err)
			if f.Category != contract.SourceDead || f.Cooldown == nil || f.Cooldown.Scope != contract.CooldownAccount {
				t.Fatalf("failure %+v, want an account cooldown", f)
			}
			if got := time.Until(f.Cooldown.Until); !near(got, 15*time.Minute) {
				t.Errorf("cooldown %v, want 15m", got)
			}
			if f.RetryAfter != 0 {
				t.Errorf("RetryAfter %v, want none", f.RetryAfter)
			}
		})
	}
}

func truncServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, body) //nolint:errcheck,gosec
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		if err := conn.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestStreamCutAfterUsage(t *testing.T) {
	content := `{"choices":[{"index":0,"delta":{"content":"ok"}}]}`
	finish := `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	usage := `{"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":1}}`
	for name, tc := range map[string]struct {
		body string
		want string
	}{
		"finish then usage": {sse(content, finish, usage), "metadata content metadata usage end"},
		"finish, no usage":  {sse(content, finish), "metadata content metadata error"},
	} {
		t.Run(name, func(t *testing.T) {
			evs := drain(t, must(openStream(t, truncServer(t, tc.body))))
			if got := classes(evs); got != tc.want {
				t.Fatalf("classes %s, want %s", got, tc.want)
			}
			last := evs[len(evs)-1]
			if last.Class == contract.EventError {
				if f := failureOf(t, last.Err); f.Category != contract.Transient {
					t.Errorf("failure %v", f)
				}
			} else if last.FinishReason != "stop" {
				t.Errorf("supplied end %+v", last)
			}
		})
	}
}

func TestStreamTypedPartsOtherText(t *testing.T) {
	evs := drain(t, must(openStream(t, streamServer(t, sse(
		`{"choices":[{"index":0,"delta":{"role":"assistant","content":[{"type":"text","text":"hi"}]}}]}`,
		doneMarker,
	)))))
	if p := payload(t, evs[0]); !p.OtherText {
		t.Errorf("payload %+v, want OtherText", p)
	}
}
