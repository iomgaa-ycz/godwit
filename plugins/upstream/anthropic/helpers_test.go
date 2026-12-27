package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const testKey = "made-up-anthropic-test-key"

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func account(t *testing.T, base string) contract.UpstreamAccount {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"base_url": base})
	if err != nil {
		t.Fatal(err)
	}
	settings, err := (&adapter{}).ParseAccount(raw)
	if err != nil {
		t.Fatal(err)
	}
	return contract.UpstreamAccount{ID: "a", Adapter: Name, Settings: settings, Credential: contract.NewCredential([]byte(testKey))}
}

func attempt(body, model string) *contract.Attempt {
	return &contract.Attempt{Target: contract.Target{AccountID: "a", Adapter: Name, Model: model}, Request: contract.AttemptRequest{Body: []byte(body), Protocol: Protocol}}
}

func testCall(stream bool) *contract.Call {
	return &contract.Call{Kind: "chat", Protocol: "openai-chat", Stream: stream}
}

func server(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Request-Id", "upstream-request")
		w.WriteHeader(status)
		if _, err := io.WriteString(w, body); err != nil {
			t.Errorf("write fake response: %v", err)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func send(t *testing.T, s *httptest.Server, stream bool) (contract.Reply, error) {
	t.Helper()
	a := newAdapter()
	t.Cleanup(a.client.CloseIdleConnections)
	return a.Send(context.Background(), testCall(stream), attempt(`{"model":"alias","messages":[]}`, "glm-5.3"), account(t, s.URL))
}

func events(t *testing.T, body string) []contract.Event {
	t.Helper()
	rep, err := send(t, server(t, 200, body), true)
	if err != nil {
		t.Fatal(err)
	}
	return drain(t, rep.Stream)
}

func drain(t *testing.T, stream contract.EventStream) []contract.Event {
	t.Helper()
	s := contract.CheckStream(stream)
	defer func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}()
	var out []contract.Event
	for {
		ev, err := s.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		var internal *contract.InternalError
		if errors.As(ev.Err, &internal) {
			t.Fatal("stream violated contract")
		}
		out = append(out, ev)
	}
	if len(out) == 0 || (out[len(out)-1].Class != contract.EventEnd && out[len(out)-1].Class != contract.EventError) {
		t.Fatal("no terminal event")
	}
	for _, ev := range out[:len(out)-1] {
		if ev.Class == contract.EventEnd || ev.Class == contract.EventError {
			t.Fatal("early terminal event")
		}
	}
	return out
}

func payload(t *testing.T, ev contract.Event) ir.Event {
	t.Helper()
	p, ok := ev.Payload.(ir.Event)
	if !ok {
		t.Fatal("event has no Chat IR")
	}
	return p
}

func failure(t *testing.T, err error) *contract.Failure {
	t.Helper()
	var f *contract.Failure
	if !errors.As(err, &f) {
		t.Fatalf("want Failure, got %T", err)
	}
	if err := f.Validate(); err != nil {
		t.Fatalf("invalid failure: %v", err)
	}
	if strings.Contains(f.Error(), testKey) || strings.Contains(string(f.Raw), testKey) || strings.Contains(f.Type+f.Code+f.Param, testKey) {
		t.Fatal("key leaked")
	}
	return f
}

func sse(frames ...string) string {
	var b strings.Builder
	for _, frame := range frames {
		b.WriteString("data: ")
		b.WriteString(frame)
		b.WriteString("\n\n")
	}
	return b.String()
}

const (
	startFrame = `{"type":"message_start","message":{"id":"msg_fixture_b7","type":"message","role":"assistant","content":[],"model":"test-model-b7","usage":{"input_tokens":37,"output_tokens":3}}}`
	helloFrame = `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Cloud"}}`
	bangFrame  = `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":" bird."}}`
	stopFrame  = `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":19}}`
	endFrame   = `{"type":"message_stop"}`
)

func textStream() string { return sse(startFrame, helloFrame, bangFrame, stopFrame, endFrame) }
