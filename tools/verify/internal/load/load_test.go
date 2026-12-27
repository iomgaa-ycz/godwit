package load

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

func ticker() func() int64 {
	var n int64
	return func() int64 { n += int64(time.Second); return n }
}

func response(status int, contentType, body string) *http.Response {
	h := http.Header{}
	h.Set("Content-Type", contentType)
	h.Set("X-Godwit-Call-Id", "call-1")
	h.Set("X-Godwit-Project", "team")
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func read(ingress string, status int, contentType, body string) record.Client {
	line := record.Client{Ingress: ingress}
	resp := response(status, contentType, body)
	defer func() { _ = resp.Body.Close() }()
	Read(&line, resp, ticker())
	return line
}

const sse = "text/event-stream"

func TestStreamTerminalsFollowTheProtocol(t *testing.T) {
	cases := []struct {
		name, ingress, body, terminal string
		content                       int
	}{
		{"chat done", IngressChat, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n", TerminalDone, 5},
		{"chat without terminal", IngressChat, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n", TerminalEOF, 5},
		{"chat data after done", IngressChat, "data: [DONE]\n\ndata: {\"choices\":[]}\n\n", TerminalBadTerminal, 0},
		{"chat malformed", IngressChat, "data: {\"choices\":\n\ndata: [DONE]\n\n", TerminalMalformed, 0},
		{"chat error then done", IngressChat, "data: {\"error\":{\"message\":\"m\",\"type\":\"t\",\"code\":\"stalled\"}}\n\ndata: [DONE]\n\n", TerminalBadTerminal, 0},
		{"messages done", IngressMessages, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"hey\"}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", TerminalDone, 3},
		{"messages with chat terminal", IngressMessages, "data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"hey\"}}\n\ndata: [DONE]\n\n", TerminalBadTerminal, 3},
		{"messages data after stop", IngressMessages, "data: {\"type\":\"message_stop\"}\n\ndata: {\"type\":\"ping\"}\n\n", TerminalBadTerminal, 0},
		{"responses done", IngressResponses, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"abcd\"}\n\ndata: {\"type\":\"response.completed\"}\n\n", TerminalDone, 4},
		{"responses incomplete", IngressResponses, "data: {\"type\":\"response.incomplete\"}\n\n", TerminalIncomplete, 0},
		{"responses with chat terminal", IngressResponses, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"abcd\"}\n\ndata: [DONE]\n\n", TerminalBadTerminal, 4},
		{"responses two terminals", IngressResponses, "data: {\"type\":\"response.completed\"}\n\ndata: {\"type\":\"response.completed\"}\n\n", TerminalBadTerminal, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := read(tc.ingress, 200, sse, tc.body)
			if l.Terminal != tc.terminal || l.ContentBytes != tc.content {
				t.Fatalf("terminal %s content %d, want %s %d", l.Terminal, l.ContentBytes, tc.terminal, tc.content)
			}
		})
	}
	if l := read(IngressChat, 200, sse, "data: [DONE]\n\n"); l.ProjectEcho != "team" || l.CallID != "call-1" {
		t.Fatalf("headers not captured: project echo %q call %q", l.ProjectEcho, l.CallID)
	}
	if l := read(IngressChat, 200, "application/json", `{"choices":[{"message":{"content":"x"}}]}`); l.Terminal != TerminalNonSSE {
		t.Fatalf("a JSON answer to a streaming call ended %s", l.Terminal)
	}
}

func TestKeepalivesAndGapsCountOnlyCommentAndDataLines(t *testing.T) {
	l := read(IngressMessages, 200, sse, ": keepalive\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"a\"}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	if len(l.KeepaliveNS) != 1 || l.KeepaliveNS[0] != int64(2*time.Second) {
		t.Fatalf("keepalives %v", l.KeepaliveNS)
	}
	if l.MaxGapNS != int64(3*time.Second) || l.FirstContentNS != int64(5*time.Second) || l.HeaderNS != int64(time.Second) {
		t.Fatalf("gap %d first content %d header %d", l.MaxGapNS, l.FirstContentNS, l.HeaderNS)
	}
}

func TestErrorShapesAndCodesPerProtocol(t *testing.T) {
	cases := []struct {
		name, ingress string
		status        int
		body, code    string
		shape         bool
	}{
		{"chat http", IngressChat, 503, `{"error":{"message":"m","type":"server_error","code":"no_sources"}}`, "no_sources", true},
		{"chat http without message", IngressChat, 503, `{"error":{"type":"server_error","code":"no_sources"}}`, "no_sources", false},
		{"chat http without type", IngressChat, 503, `{"error":{"message":"m","code":"no_sources"}}`, "no_sources", false},
		{"responses http without type", IngressResponses, 504, `{"error":{"message":"m","code":"deadline_exceeded"}}`, "deadline_exceeded", false},
		{"messages http", IngressMessages, 503, `{"type":"error","error":{"type":"overloaded_error","message":"m","details":{"error_code":"no_sources"}}}`, "no_sources", true},
		{"messages http without envelope type", IngressMessages, 503, `{"error":{"type":"overloaded_error","message":"m","details":{"error_code":"no_sources"}}}`, "no_sources", false},
		{"messages http in chat shape", IngressMessages, 503, `{"error":{"message":"m","type":"t","code":"no_sources"}}`, "", false},
		{"responses http", IngressResponses, 504, `{"error":{"message":"m","type":"timeout","code":"deadline_exceeded"}}`, "deadline_exceeded", true},
		{"not json", IngressChat, 502, `<html>bad gateway</html>`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := read(tc.ingress, tc.status, "application/json", tc.body)
			if l.Terminal != TerminalError || l.ErrorCode != tc.code || l.ErrorShape != tc.shape || l.CallID != "call-1" {
				t.Fatalf("%+v", l)
			}
		})
	}
	streams := []struct {
		name, ingress, body, code string
		shape                     bool
	}{
		{"chat", IngressChat, `data: {"error":{"message":"m","type":"t","code":"stalled"}}`, "stalled", true},
		{"messages", IngressMessages, `data: {"type":"error","error":{"type":"t","message":"m","details":{"error_code":"stalled"}}}`, "stalled", true},
		{"responses", IngressResponses, `data: {"type":"response.failed","sequence_number":3,"response":{"status":"failed","error":{"message":"m","code":"stalled"}}}`, "stalled", true},
		{"responses failed without status", IngressResponses, `data: {"type":"response.failed","response":{"error":{"message":"m","code":"stalled"}}}`, "stalled", false},
		{"responses bare error event", IngressResponses, `data: {"type":"error","error":{"message":"m","code":"stalled"}}`, "", false},
	}
	for _, tc := range streams {
		t.Run("in-stream "+tc.name, func(t *testing.T) {
			l := read(tc.ingress, 200, sse, tc.body+"\n\n")
			if l.Terminal != TerminalError || l.ErrorCode != tc.code || l.ErrorShape != tc.shape {
				t.Fatalf("%+v", l)
			}
		})
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	followed := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed = true
			w.Header().Set("Content-Type", sse)
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	out, err := record.Create(root, "client.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	intents, err := record.Create(root, "intents.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	clock := record.NewClock(time.Now())
	r := New(srv.URL, "k", "0000abcd", clock, out, intents, 1, 4)
	line := r.call(context.Background(), Job{Name: "j", Ingress: IngressChat, Model: "m"}, 0, 0, "s", "@@vfy:0000abcd:j:0:0@@")
	if followed || line.Status != http.StatusTemporaryRedirect || line.Terminal != TerminalError {
		t.Fatalf("redirect followed=%v status %d terminal %s", followed, line.Status, line.Terminal)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	if err := intents.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPromptCarriesTheMarkerOnEveryIngress(t *testing.T) {
	marker := "@@vfy:0000abcd:j:0:7@@"
	for _, in := range []string{IngressChat, IngressMessages, IngressResponses} {
		_, body, _ := Build(Job{Name: "j", Ingress: in, Model: "m"}, 0, 7, "k", marker)
		if strings.Count(string(body), marker) != 1 {
			t.Fatalf("%s body %s carries the marker %d times", in, body, strings.Count(string(body), marker))
		}
	}
}

func TestATransportErrorAfterATerminalIsNotAccepted(t *testing.T) {
	for _, tc := range []struct {
		err      error
		terminal string
	}{{io.ErrUnexpectedEOF, TerminalNetErr}, {context.Canceled, TerminalCanceled}} {
		line := record.Client{Ingress: IngressChat}
		resp := response(200, sse, "")
		resp.Body = io.NopCloser(io.MultiReader(strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n"), iotest.ErrReader(tc.err)))
		Read(&line, resp, ticker())
		_ = resp.Body.Close()
		if line.Terminal != tc.terminal || line.ContentBytes != 5 {
			t.Fatalf("after %v the stream ended %s with %d content bytes, want %s", tc.err, line.Terminal, line.ContentBytes, tc.terminal)
		}
	}
}

func TestOnlyTheEventStreamMediaTypeIsAStream(t *testing.T) {
	for contentType, want := range map[string]string{
		"text/event-stream":                TerminalDone,
		"Text/Event-Stream; charset=utf-8": TerminalDone,
		"text/event-streaming":             TerminalNonSSE,
		"text/event-stream-invalid":        TerminalNonSSE,
		"":                                 TerminalNonSSE,
	} {
		if l := read(IngressChat, 200, contentType, "data: [DONE]\n\n"); l.Terminal != want {
			t.Errorf("content type %q ended %s, want %s", contentType, l.Terminal, want)
		}
	}
}

func TestAnUnfinishedTerminalEventIsNotAccepted(t *testing.T) {
	for name, tc := range map[string]struct{ ingress, body string }{
		"chat":            {IngressChat, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n"},
		"messages":        {IngressMessages, "data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"hey\"}}\n\ndata: {\"type\":\"message_stop\"}\n"},
		"responses":       {IngressResponses, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"abcd\"}\n\ndata: {\"type\":\"response.completed\"}\n"},
		"chat error":      {IngressChat, "data: {\"error\":{\"message\":\"m\",\"type\":\"t\",\"code\":\"no_sources\"}}\n"},
		"messages error":  {IngressMessages, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"t\",\"message\":\"m\",\"details\":{\"error_code\":\"no_sources\"}}}\n"},
		"responses error": {IngressResponses, "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"no_sources\",\"message\":\"m\"}}}\n"},
		"incomplete":      {IngressResponses, "data: {\"type\":\"response.incomplete\"}\n"},
	} {
		if l := read(tc.ingress, 200, sse, tc.body); l.Terminal != TerminalEOF {
			t.Errorf("%s: a terminal event without its blank line ended %s, want %s", name, l.Terminal, TerminalEOF)
		}
	}
}

func TestTwoDataLinesInOneEventAreMalformed(t *testing.T) {
	for name, tc := range map[string]struct{ ingress, body string }{
		"chat":      {IngressChat, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\ndata: [DONE]\n\n"},
		"messages":  {IngressMessages, "data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"hey\"}}\ndata: {\"type\":\"message_stop\"}\n\n"},
		"responses": {IngressResponses, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"abcd\"}\ndata: {\"type\":\"response.completed\"}\n\n"},
	} {
		if l := read(tc.ingress, 200, sse, tc.body); l.Terminal != TerminalMalformed {
			t.Errorf("%s: two data lines without a blank line ended %s, want %s", name, l.Terminal, TerminalMalformed)
		}
	}
}
