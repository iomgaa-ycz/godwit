package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestStreamTextExample(t *testing.T) {
	evs := events(t, textStream())
	wantClasses := []contract.EventClass{contract.EventMetadata, contract.EventContent, contract.EventContent, contract.EventUsage, contract.EventEnd}
	wantKinds := []ir.EventKind{ir.KStart, ir.KText, ir.KText, ir.KUsage, ir.KStop}
	if len(evs) != len(wantClasses) {
		t.Fatalf("got %d events", len(evs))
	}
	for i, ev := range evs {
		if ev.Class != wantClasses[i] || payload(t, ev).Kind != wantKinds[i] {
			t.Error("incorrect event order")
		}
		if ev.Protocol != Protocol {
			t.Error("protocol missing")
		}
	}
	if payload(t, evs[0]).MsgID != "msg_fixture_b7" || payload(t, evs[0]).Model != "test-model-b7" {
		t.Error("start metadata missing")
	}
	if payload(t, evs[1]).Text != "Cloud" || payload(t, evs[2]).Text != " bird." {
		t.Error("text fragments changed")
	}
	if evs[0].Usage["input_tokens"].Value != 37 || evs[0].Usage["output_tokens"].Value != 3 || evs[3].Usage["output_tokens"].Value != 19 {
		t.Error("usage changed")
	}
	if evs[4].FinishReason != "end_turn" || payload(t, evs[4]).FinishRaw != "end_turn" || payload(t, evs[4]).Stop != "stop" {
		t.Error("finish reason missing")
	}
	if string(evs[0].Raw) != startFrame || string(evs[1].Raw) != helloFrame || string(evs[2].Raw) != bangFrame || string(evs[3].Raw) != stopFrame || len(evs[4].Raw) != 0 {
		t.Error("frame ownership wrong")
	}
	if evs[4].Usage != nil {
		t.Error("usage must precede end")
	}
}

func TestStreamThinkingSignatureAndIgnoredFrames(t *testing.T) {
	evs := events(t, sse(startFrame,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"initial"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":" more"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-fixture-b7"}}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"sealed"}}`,
		`{"type":"ping"}`, `{"type":"future_event"}`, helloFrame, stopFrame))
	if len(evs) != 6 {
		t.Fatalf("got %d events; ignored frames must emit none", len(evs))
	}
	if evs[1].Class != contract.EventThinking || payload(t, evs[1]).Text != "initial" || evs[2].Class != contract.EventThinking || payload(t, evs[2]).Text != " more" || payload(t, evs[3]).Text != "Cloud" {
		t.Error("thinking/text mapping wrong")
	}
}

func TestStreamToolArgumentFragments(t *testing.T) {
	frames := []string{startFrame, `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_fixture_b7","name":"find_lamp","input":{}}}`}

	fragments := []string{"", `{"shade":`, ` "bl`, `ue am`, `b`, `er"}`}
	for _, fragment := range fragments {
		b, err := json.Marshal(fragment)
		if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":`+string(b)+`}}`)
	}
	frames = append(frames, `{"type":"content_block_stop","index":0}`, `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":47}}`)
	evs := events(t, sse(frames...))
	if len(evs) != 10 || evs[1].Class != contract.EventIrreversible {
		t.Fatalf("tool start/order: %d events", len(evs))
	}
	start := payload(t, evs[1])
	if start.Kind != ir.KToolStart || start.ID != "toolu_fixture_b7" || start.Name != "find_lamp" || start.ToolType != "function" {
		t.Error("tool identity missing")
	}
	for i, want := range fragments {
		got := payload(t, evs[i+2])
		if got.Kind != ir.KToolArgs || got.Text != want || got.ArgsForm != ir.ArgsString {
			t.Error("tool delta buffered or changed")
		}
	}
	var c ir.Collector
	for _, ev := range evs {
		c.Add(payload(t, ev))
	}
	res := c.Finish()
	if len(res.Parts) != 1 || string(res.Parts[0].Args) != `{"shade": "blue amber"}` || res.Parts[0].ArgsForm != ir.ArgsString || res.Stop != "tool" || res.FinishRaw != "tool_use" || res.Usage.Output != 47 {
		t.Error("tool fragments did not assemble")
	}
}

func TestStreamFullToolInputAndServerTool(t *testing.T) {
	evs := events(t, sse(startFrame,
		`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"server","name":"search","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"ignored"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"client","name":"read","input":{"path":"a"}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"ignored"}}`, stopFrame))
	if len(evs) != 5 {
		t.Fatalf("full/server tool: %d events", len(evs))
	}
	if payload(t, evs[1]).ID != "client" || payload(t, evs[2]).Text != `{"path":"a"}` {
		t.Error("whole input not kept")
	}
	if len(evs[1].Raw) == 0 || evs[2].Raw != nil || evs[2].Protocol != Protocol {
		t.Error("tool start duplicated raw")
	}
}

func TestStreamStopReasonsAndCompletionMarkers(t *testing.T) {
	for _, tc := range []struct{ raw, stop string }{
		{"end_turn", "stop"},
		{"max_tokens", "length"},
		{"tool_use", "tool"},
		{"refusal", "filter"},
		{"content_filter", "filter"},
		{"model_context_window_exceeded", "length"},
		{"length", "length"},
		{"tool_calls", "tool"},
		{"function_call", "tool"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			evs := events(t, sse(startFrame, `{"type":"message_delta","delta":{"stop_reason":"`+tc.raw+`"},"usage":{"output_tokens":3}}`))
			if len(evs) != 3 || evs[1].Class != contract.EventUsage || evs[2].Class != contract.EventEnd || evs[2].FinishReason != tc.raw || payload(t, evs[2]).FinishRaw != tc.raw || payload(t, evs[2]).Stop != tc.stop {
				t.Error("stop reason mapping/ordering wrong")
			}
		})
	}
	evs := events(t, sse(startFrame, helloFrame, endFrame))
	if evs[len(evs)-1].Class != contract.EventEnd || string(evs[len(evs)-1].Raw) != endFrame {
		t.Error("message_stop did not finish")
	}

	evs = events(t, sse(startFrame)+"event: message_stop\ndata: {}\n\n")
	if evs[len(evs)-1].Class != contract.EventError {
		t.Error("event label completed a typeless payload")
	}
}

func TestStreamCacheUsageCounts(t *testing.T) {
	for _, tc := range []struct{ creation, want int }{{40, 50}, {60, 60}} {
		f := `{"type":"message_start","message":{"id":"m","model":"glm","usage":{"input_tokens":7,"output_tokens":2,"cache_read_input_tokens":11,"cache_creation_input_tokens":` + strconv.Itoa(tc.creation) + `,"cache_creation":{"ephemeral_5m_input_tokens":30,"ephemeral_1h_input_tokens":20}}}}`
		evs := events(t, sse(f, endFrame))
		p := payload(t, evs[0])
		if p.Usage != (ir.Usage{Input: 7, Output: 2, CacheRead: 11, CacheWrite: tc.want, CacheWrite1h: 20}) {
			t.Error("IR usage differs")
		}
		for name, want := range map[string]int{"input_tokens": 7, "output_tokens": 2, "cache_read_tokens": 11, "cache_write_tokens": tc.want, "cache_write_1h_tokens": 20} {
			if q := evs[0].Usage[name]; q.Value != float64(want) || q.Source != contract.SourceMeasured {
				t.Error("kernel measure differs")
			}
		}
	}
}

func TestCacheWrite1h(t *testing.T) {
	const (
		output = `{"output_tokens":9}`
		none   = `{"cache_creation_input_tokens":300}`
		some   = `{"cache_creation_input_tokens":300,"cache_creation":{"ephemeral_5m_input_tokens":100,"ephemeral_1h_input_tokens":200}}`
	)
	for _, tc := range []struct {
		name, start, delta string
		write, hour        int
	}{
		{"positive", some, output, 300, 200},
		{"absent", none, output, 300, 0},
		{"null", `{"cache_creation_input_tokens":300,"cache_creation":null}`, output, 300, 0},
		{"zero", `{"cache_creation_input_tokens":300,"cache_creation":{"ephemeral_5m_input_tokens":300,"ephemeral_1h_input_tokens":0}}`, output, 300, 0},
		{"above the total", `{"cache_creation_input_tokens":300,"cache_creation":{"ephemeral_5m_input_tokens":-100,"ephemeral_1h_input_tokens":350}}`, output, 300, 300},
		{"no writes", `{"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0}}`, output, 0, 0},
		{"total repeated later", some, none, 300, 200},
		{"smaller total later", some, `{"cache_creation_input_tokens":150}`, 150, 150},
		{"later replaces", some, `{"cache_creation_input_tokens":300,"cache_creation":{"ephemeral_5m_input_tokens":50,"ephemeral_1h_input_tokens":250}}`, 300, 250},
		{"only later", none, some, 300, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := sse(`{"type":"message_start","message":{"id":"m","model":"glm","usage":`+tc.start+`}}`, helloFrame,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":`+tc.delta+`}`, endFrame)
			var streamed contract.Usage
			for _, ev := range events(t, body) {
				streamed = contract.MergeUsage(streamed, ev.Usage)
			}
			rep, err := send(t, server(t, http.StatusOK, body), false)
			if err != nil {
				t.Fatal(err)
			}
			if got := rep.Result.Payload.(ir.Result).Usage; got.CacheWrite != tc.write || got.CacheWrite1h != tc.hour {
				t.Errorf("result IR usage = %+v, want write %d and 1h %d", got, tc.write, tc.hour)
			}
			for name, u := range map[string]contract.Usage{"stream": streamed, "whole": rep.Result.Usage} {
				q, given := u["cache_write_1h_tokens"]
				if given != (tc.hour > 0) || q.Value != float64(tc.hour) || given && q.Source != contract.SourceMeasured || u["cache_write_tokens"].Value != float64(tc.write) {
					t.Errorf("%s usage = %v, want write %d and 1h %d", name, u, tc.write, tc.hour)
				}
			}
		})
	}
}

func TestWholeUsesStreamAndMatchesEvents(t *testing.T) {
	a := newAdapter()
	closed := 0
	a.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, fmt.Errorf("read fake upstream request: %w", err)
		}
		if !strings.Contains(string(b), `"stream":true`) {
			t.Error("non-stream attempt did not ask upstream to stream")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Request-Id": {"request"}}, Body: &countedBody{Reader: strings.NewReader(textStream()), closed: &closed}}, nil
	})
	rep, err := a.Send(context.Background(), testCall(false), attempt(`{"stream":false}`, "glm-5.3"), account(t, "https://relay.example"))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stream != nil || rep.Result == nil || rep.Result.Raw != nil || rep.Result.Protocol != "" || rep.Header.Get("X-Request-Id") != "request" || closed != 1 {
		t.Fatal("whole result shape/closure wrong")
	}
	got := rep.Result.Payload.(ir.Result)
	if len(got.Parts) != 1 || got.Parts[0].Text != "Cloud bird." || got.Usage != (ir.Usage{Input: 37, Output: 19}) || got.FinishRaw != "end_turn" {
		t.Error("whole fixed expectation mismatch")
	}
	var col ir.Collector
	for _, ev := range events(t, textStream()) {
		col.Add(payload(t, ev))
	}
	if !reflect.DeepEqual(got, col.Finish()) {
		t.Error("whole and stream differ")
	}
	if rep.Result.Usage["input_tokens"].Value != 37 || rep.Result.Usage["output_tokens"].Value != 19 {
		t.Error("whole usage missing")
	}
}

func TestWholeRejectsJSONAndPartialStream(t *testing.T) {
	for _, body := range []string{`{"id":"m","content":[{"type":"text","text":"Hello"}]}`, sse(startFrame, helloFrame)} {
		_, err := send(t, server(t, 200, body), false)
		f := failure(t, err)
		if f.Category != contract.Transient || f.Status != 502 || f.Header.Get("X-Request-Id") != "upstream-request" {
			t.Error("partial/JSON whole not failed")
		}
	}

	_, err := send(t, server(t, 200, sse(startFrame, helloFrame)), false)
	if f := failure(t, err); f.Usage["input_tokens"].Value != 37 {
		t.Error("partial whole lost usage")
	}
}

type countedBody struct {
	io.Reader
	closed *int
}

func (b *countedBody) Close() error { *b.closed++; return nil }

type blockedBody struct {
	started chan struct{}
	closed  chan struct{}
	once    sync.Once
}

func (b *blockedBody) Read([]byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	<-b.closed
	return 0, errors.New("closed")
}
func (b *blockedBody) Close() error { close(b.closed); return nil }

func TestStreamCloseUnblocksNextAndIsIdempotent(t *testing.T) {
	b := &blockedBody{started: make(chan struct{}), closed: make(chan struct{})}
	s := newStream(context.Background(), &http.Response{Body: b}, "glm", false, contract.Credential{})
	done := make(chan error, 1)
	go func() { _, err := s.Next(); done <- err }()
	<-b.started
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, io.EOF) {
		t.Error("Next after close is not EOF")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Next(); !errors.Is(err, io.EOF) {
		t.Error("closed stream read again")
	}
	if s.Quota() != nil {
		t.Error("unexpected quota")
	}
}

func TestStreamReadAndContextErrors(t *testing.T) {
	for _, tc := range []struct {
		body io.Reader
		ctx  context.Context
	}{
		{strings.NewReader(`data: {broken`), context.Background()},
		{errorReader{}, context.Background()},
	} {
		s := newStream(tc.ctx, &http.Response{Body: io.NopCloser(tc.body)}, "glm", false, contract.NewCredential([]byte(testKey)))
		evs := drain(t, s)
		if failure(t, evs[len(evs)-1].Err).Category != contract.Transient {
			t.Error("read failure not transient")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := newStream(ctx, &http.Response{Body: io.NopCloser(strings.NewReader(""))}, "glm", false, contract.Credential{})
	if _, err := s.Next(); !errors.Is(err, context.Canceled) {
		t.Error("context failure lost")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, errors.New("read failed " + testKey) }

type usageThenContextBody struct {
	reader  *strings.Reader
	ctx     context.Context
	waiting chan struct{}
}

func (b *usageThenContextBody) Read(p []byte) (int, error) {
	if b.reader.Len() > 0 {
		n, err := b.reader.Read(p)
		if err != nil {
			return n, fmt.Errorf("read usage fixture: %w", err)
		}
		return n, nil
	}
	close(b.waiting)
	<-b.ctx.Done()
	return 0, fmt.Errorf("usage fixture stopped: %w", b.ctx.Err())
}

func (*usageThenContextBody) Close() error { return nil }

func TestWholeContextErrorKeepsUsageAndHeader(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		name := "cancel"
		if deadline {
			name = "deadline"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				b := &usageThenContextBody{reader: strings.NewReader(sse(`{"type":"message_start","message":{"usage":{"input_tokens":7,"output_tokens":2,"cache_read_input_tokens":11,"cache_creation_input_tokens":13}}}`)), ctx: ctx, waiting: make(chan struct{})}
				a := newAdapter()
				a.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: 200, Header: http.Header{"X-Request-Id": {"context-request"}}, Body: b}, nil
				})
				done := make(chan error, 1)
				go func() {
					_, err := a.Send(ctx, testCall(false), attempt(`{}`, "glm"), account(t, "https://relay.example"))
					done <- err
				}()
				<-b.waiting
				want := error(context.Canceled)
				if deadline {
					want = context.DeadlineExceeded
					<-ctx.Done()
				} else {
					cancel()
				}
				err := <-done
				if !errors.Is(err, want) {
					t.Error("context error chain lost")
				}
				f := failure(t, err)
				if f.Header.Get("X-Request-Id") != "context-request" || f.Category != contract.Transient {
					t.Error("failure header/category lost")
				}
				for name, want := range map[string]float64{"input_tokens": 7, "output_tokens": 2, "cache_read_tokens": 11, "cache_write_tokens": 13} {
					if q := f.Usage[name]; q.Value != want || q.Source != contract.SourceMeasured {
						t.Error("received usage lost on context error")
					}
				}
			})
		})
	}
}

func TestEmptyToolArgumentsRequireNormalBlockStop(t *testing.T) {
	for _, tc := range []struct {
		name, input, delta string
		stop               bool
		want               []string
	}{
		{"empty complete", `{}`, "", true, []string{"{}"}},
		{"empty unfinished", `{}`, "", false, nil},
		{"missing input", "", "", true, nil},
		{"null input", `null`, "", true, nil},
		{"empty delta", `{}`, `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":""}}`, true, []string{"", "{}"}},
		{"nonempty complete", `{"path":"a"}`, "", true, []string{`{"path":"a"}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d decoder
			input := ""
			if tc.input != "" {
				input = `,"input":` + tc.input
			}
			evs, err := d.frame([]byte(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tool","name":"read"` + input + `}}`))
			if err != nil {
				t.Fatal(err)
			}
			if tc.input == "{}" && len(evs) != 1 {
				t.Error("empty object emitted before block stop")
			}
			if tc.delta != "" {
				next, err := d.frame([]byte(tc.delta))
				if err != nil {
					t.Fatal(err)
				}
				evs = append(evs, next...)
			}
			if tc.stop {
				next, err := d.frame([]byte(`{"type":"content_block_stop","index":0}`))
				if err != nil {
					t.Fatal(err)
				}
				evs = append(evs, next...)
			}
			count := 0
			for _, ev := range evs {
				if p := payload(t, ev); p.Kind == ir.KToolArgs {
					if count >= len(tc.want) || p.Text != tc.want[count] {
						t.Error("argument fragment differs from the hand-written sequence")
					}
					count++
					if p.ArgsForm != ir.ArgsString {
						t.Error("arguments are not string form")
					}
					if tc.name == "empty complete" && p.Text != "{}" {
						t.Error("empty tool arguments lost")
					}
				}
			}
			if count != len(tc.want) {
				t.Error("unexpected argument events")
			}
		})
	}
}
