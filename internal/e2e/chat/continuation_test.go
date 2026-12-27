package chat_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

const (
	continueStart = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"cut\",\"model\":\"claude-sonnet-4-5\",\"usage\":{\"input_tokens\":7,\"output_tokens\":0}}}\n\n"
	continueNext  = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"next\",\"model\":\"claude-sonnet-4-5\",\"usage\":{\"input_tokens\":11,\"output_tokens\":0}}}\n\n"
	continueHel   = "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hel\"}}\n\n"
	continueLo    = "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"lo\"}}\n\n"
	continueEnd   = "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":4}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	continueEmpty = "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
)

type continuationResponse struct {
	body   string
	cut    bool
	status int
}

type continuationServer struct {
	srv       *httptest.Server
	mu        sync.Mutex
	bodies    [][]byte
	responses []continuationResponse
}

func newContinuationServer(t *testing.T, responses ...continuationResponse) *continuationServer {
	t.Helper()
	u := &continuationServer{responses: responses}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error("read continuation request:", err)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" || r.Header.Get("X-Api-Key") != upKey || r.Header.Get("Authorization") != "Bearer "+upKey || r.Header.Get("Anthropic-Version") != "2023-06-01" {
			t.Error("incorrect Messages request boundary")
		}
		if !gjson.ValidBytes(body) || !gjson.GetBytes(body, "stream").Bool() || gjson.GetBytes(body, "model").String() != "claude-sonnet-4-5" {
			t.Error("incorrect Messages stream request or target model")
		}
		u.mu.Lock()
		n := len(u.bodies)
		u.bodies = append(u.bodies, body)
		u.mu.Unlock()
		if n >= len(u.responses) {
			t.Error("unexpected extra upstream request")
			jsonReply(w, http.StatusBadRequest, `{"error":{"type":"invalid_request_error","message":"unexpected extra request"}}`)
			return
		}
		res := u.responses[n]
		if res.status != 0 {
			jsonReply(w, res.status, res.body)
			return
		}
		if res.cut {
			w.Header().Set("Content-Length", strconv.Itoa(len(res.body)+100))
		}
		sse(w, res.body)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *continuationServer) requests() [][]byte {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.bodies)
}

func wantContinuationRequests(t *testing.T, u *continuationServer, n int, prefill string) {
	t.Helper()
	bodies := u.requests()
	if len(bodies) != n {
		t.Fatalf("upstream requests = %d, want %d", len(bodies), n)
	}
	for i, body := range bodies {
		msgs := gjson.GetBytes(body, "messages").Array()
		if i == 1 && prefill != "" {
			if len(msgs) != 2 || msgs[1].Get("role").String() != "assistant" || msgs[1].Get("content.#").Int() != 1 || msgs[1].Get("content.0.type").String() != "text" || msgs[1].Get("content.0.text").String() != prefill || msgs[1].Get("content.0.cache_control.type").String() != "ephemeral" {
				t.Fatal("continuation did not carry the single expected assistant prefill")
			}
		} else if len(msgs) != 1 || msgs[0].Get("role").String() != "user" {
			t.Fatal("request unexpectedly gained an assistant message")
		}
	}
}

func wantContinuationFrames(t *testing.T, got reply, id string, deltas []string, prompt int, before, after int64) {
	t.Helper()
	if got.status != http.StatusOK || !strings.HasPrefix(got.header.Get("Content-Type"), "text/event-stream") {
		t.Fatal("continuation did not return a Chat stream")
	}
	want := []string{`{"choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}],"usage":null}`}
	for _, delta := range deltas {
		want = append(want, `{"choices":[{"index":0,"delta":`+delta+`,"finish_reason":null}],"usage":null}`)
	}
	want = append(want,
		`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":null}`,
		fmt.Sprintf(`{"choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":4,"total_tokens":%d,"prompt_tokens_details":{"cached_tokens":0,"cache_write_tokens":0}}}`, prompt, prompt+4))
	fs := frames(got.body)
	if len(fs) != len(want)+1 || fs[len(fs)-1] != "data: [DONE]\n\n" {
		t.Fatalf("Chat frame count = %d, want %d with final DONE", len(fs), len(want)+1)
	}
	var stamp int64
	for i, expected := range want {
		if !strings.HasPrefix(fs[i], "data: ") || !strings.HasSuffix(fs[i], "\n\n") {
			t.Fatalf("frame %d is not a Chat SSE data frame", i)
		}
		body := []byte(strings.TrimSuffix(strings.TrimPrefix(fs[i], "data: "), "\n\n"))
		expected = `{"id":"chatcmpl-` + id + `","object":"chat.completion.chunk","created":0,"model":"claude-sonnet-4-5",` + expected[1:]
		wantAnthropicChatJSON(t, body, expected, before, after)
		created := gjson.GetBytes(body, "created").Int()
		if i == 0 {
			stamp = created
		} else if created != stamp {
			t.Fatal("Chat timestamp changed during continuation")
		}
	}
}

func TestAnthropicContinuationChatFrames(t *testing.T) {
	for _, cut := range []bool{true, false} {
		t.Run(map[bool]string{true: "truncated body", false: "missing stop"}[cut], func(t *testing.T) {
			u := newContinuationServer(t, continuationResponse{body: continueStart + continueHel, cut: cut}, continuationResponse{body: continueNext + continueLo + continueEnd})
			o := anthropicOptions(anthropicAccount("a1", u.srv))
			o.eng.ExposeAccountHeader = true
			w := newWorld(t, o)
			before := time.Now().Unix()
			got := w.call(request(true, `,"stream_options":{"include_usage":true}`))
			after := time.Now().Unix()
			if got.header.Get("X-Godwit-Model") != model || got.header.Get("X-Godwit-Upstream-Model") != "claude-sonnet-4-5" || got.header.Get("X-Godwit-Account") != "a1" || got.header.Get("X-Godwit-Outcome") != "" {
				t.Fatal("continuation identity", got.header)
			}
			wantContinuationRequests(t, u, 2, "hel")
			wantContinuationFrames(t, got, "cut", []string{`{"content":"hel"}`, `{"content":"lo"}`}, 18, before, after)
			w.wantFailures()
			m := w.m.snapshot()
			if len(m.recorded) != 2 || len(m.settled) != 1 || m.refunds != 0 {
				t.Fatal("continuation was not metered as two attempts and one settlement")
			}
			wantTokens(t, m.recorded[0], tokens{in: 7})
			wantTokens(t, m.recorded[1], tokens{in: 11, out: 4})
		})
	}
}

func TestAnthropicContinuationTrimsPrefillWhitespace(t *testing.T) {
	head := strings.Replace(continueHel, `"hel"`, `"hel\n"`, 1)
	u := newContinuationServer(t, continuationResponse{body: continueStart + head, cut: true}, continuationResponse{body: continueNext + continueLo + continueEnd})
	w := newWorld(t, anthropicOptions(anthropicAccount("a1", u.srv)))
	before := time.Now().Unix()
	got := w.call(request(true, `,"stream_options":{"include_usage":true}`))
	after := time.Now().Unix()
	wantContinuationRequests(t, u, 2, "hel")
	wantContinuationFrames(t, got, "cut", []string{`{"content":"hel\n"}`, `{"content":"lo"}`}, 18, before, after)
	w.wantFailures()
}

func TestAnthropicContinuationDropsEcho(t *testing.T) {
	u := newContinuationServer(t, continuationResponse{body: continueStart + continueHel, cut: true}, continuationResponse{body: continueNext + continueHel + continueLo + continueEnd})
	w := newWorld(t, anthropicOptions(anthropicAccount("a1", u.srv)))
	before := time.Now().Unix()
	got := w.call(request(true, `,"stream_options":{"include_usage":true}`))
	after := time.Now().Unix()
	wantContinuationRequests(t, u, 2, "hel")
	wantContinuationFrames(t, got, "cut", []string{`{"content":"hel"}`, `{"content":"lo"}`}, 18, before, after)
	w.wantFailures()
}

func TestAnthropicContinuationAfterThinking(t *testing.T) {
	const thought = "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"think-1\"}}\n\n"
	const rethink = "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"rethink\"}}\n\n"
	const done = "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"done\"}}\n\n"
	u := newContinuationServer(t, continuationResponse{body: continueStart + thought, cut: true}, continuationResponse{body: continueNext + rethink + done + continueEnd})
	w := newWorld(t, anthropicOptions(anthropicAccount("a1", u.srv)))
	before := time.Now().Unix()
	got := w.call(request(true, `,"stream_options":{"include_usage":true}`))
	after := time.Now().Unix()
	wantContinuationRequests(t, u, 2, "")
	wantContinuationFrames(t, got, "cut", []string{`{"reasoning_content":"think-1"}`, `{"content":"done"}`}, 18, before, after)
	w.wantFailures()
}

func wantContinuationCutError(t *testing.T, got reply) {
	t.Helper()
	if got.status != http.StatusOK || !strings.HasPrefix(got.header.Get("Content-Type"), "text/event-stream") {
		t.Fatal("cut reply did not remain a Chat stream")
	}
	fs := frames(got.body)
	errors := 0
	for i, frame := range fs {
		data := strings.TrimSpace(strings.TrimPrefix(frame, "data: "))
		if data == "[DONE]" || !gjson.Valid(data) || gjson.Get(data, "choices.0.finish_reason").Type == gjson.String {
			t.Fatal("cut stream emitted a successful ending or invalid frame")
		}
		if gjson.Get(data, "error").Exists() {
			errors++
			if i != len(fs)-1 || gjson.Get(data, "error.message").String() != "no account can serve this model now" {
				t.Fatal("cut stream did not end with the original failure")
			}
		}
	}
	if errors != 1 {
		t.Fatal("cut stream must contain exactly one final error")
	}
}

func TestAnthropicContinuationStopsAfterToolStart(t *testing.T) {
	const tool = "data: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tool_cut\",\"name\":\"get_weather\",\"input\":{}}}\n\n"
	u := newContinuationServer(t, continuationResponse{body: continueStart + continueHel + tool, cut: true})
	w := newWorld(t, anthropicOptions(anthropicAccount("a1", u.srv)))
	got := w.call(request(true, anthropicTools))
	wantContinuationRequests(t, u, 1, "")
	wantContinuationCutError(t, got)
	if !strings.Contains(string(got.body), `"content":"hel"`) || !strings.Contains(string(got.body), `"id":"tool_cut"`) {
		t.Fatal("caller did not receive the text and irreversible tool start")
	}
	w.wantFailures(contract.OutcomeExhausted)
}

func TestAnthropicContinuationRemembersPrefillRefusal(t *testing.T) {
	const refused = `{"type":"error","error":{"type":"invalid_request_error","message":"This model does not support assistant message prefill. The conversation must end with a user message."}}`
	u := newContinuationServer(t, continuationResponse{body: continueStart + continueHel, cut: true}, continuationResponse{body: refused, status: 400}, continuationResponse{body: continueStart + continueHel, cut: true})
	w := newWorld(t, anthropicOptions(anthropicAccount("a1", u.srv)))
	first := w.call(request(true, ""))
	wantContinuationRequests(t, u, 2, "hel")
	wantContinuationCutError(t, first)
	second := w.call(request(true, ""))
	wantContinuationRequests(t, u, 3, "hel")
	wantContinuationCutError(t, second)
	for _, got := range []reply{first, second} {
		if strings.Contains(string(got.body), "prefill") || strings.Contains(string(got.body), "invalid_request_error") {
			t.Fatal("the private continuation refusal reached the caller")
		}
	}
	if w.count(engine.SlotEngine, "", engine.EventContinuationRefused) != 1 || w.count(engine.SlotEngine, "", engine.EventContinuation) != 1 {
		t.Fatal("prefill refusal was not remembered for the next call")
	}
	w.wantFailures(contract.OutcomeExhausted, contract.OutcomeExhausted)
}

func TestAnthropicEmptyReplyReasksSameAttempt(t *testing.T) {
	u := newContinuationServer(t, continuationResponse{body: continueEmpty}, continuationResponse{body: continueNext + continueLo + continueEnd})
	other := newContinuationServer(t)
	w := newWorld(t, anthropicOptions(anthropicAccount("a1", u.srv), anthropicAccount("a2", other.srv)))
	before := time.Now().Unix()
	got := w.call(request(true, `,"stream_options":{"include_usage":true}`))
	after := time.Now().Unix()
	wantContinuationRequests(t, u, 2, "")
	wantContinuationRequests(t, other, 0, "")
	if string(u.requests()[0]) != string(u.requests()[1]) {
		t.Fatal("empty re-ask changed the original request")
	}
	wantContinuationFrames(t, got, "next", []string{`{"content":"lo"}`}, 11, before, after)
	if w.count(engine.SlotEngine, "", engine.EventEmptyReask) != 1 || w.count(engine.SlotEngine, "", engine.EventContinuation) != 0 {
		t.Fatal("empty stream did not re-ask once within the same attempt")
	}
	var attempts []contract.Record
	for _, rec := range w.records() {
		if rec.Kind == contract.RecordAttempt {
			attempts = append(attempts, rec)
		}
	}
	if len(attempts) != 1 || attempts[0].Seq != 1 || attempts[0].AccountID != "a1" || attempts[0].Status != 0 || attempts[0].Category != "" || attempts[0].FirstEvent < 0 {
		t.Fatal("empty re-ask created another attempt record or changed account")
	}
	wantTokens(t, w.settledOnce(), tokens{in: 11, out: 4})
	w.wantFailures()
}

func TestAnthropicContinuationKeepsAccountUsable(t *testing.T) {
	u := newContinuationServer(t, continuationResponse{body: continueStart + continueHel, cut: true}, continuationResponse{body: continueNext + continueLo + continueEnd}, continuationResponse{body: continueNext + continueLo + continueEnd})
	other := newContinuationServer(t)
	w := newWorld(t, anthropicOptions(anthropicAccount("a1", u.srv), anthropicAccount("a2", other.srv)))
	before := time.Now().Unix()
	first := w.call(request(true, `,"stream_options":{"include_usage":true}`))
	after := time.Now().Unix()
	wantContinuationRequests(t, u, 2, "hel")
	wantContinuationFrames(t, first, "cut", []string{`{"content":"hel"}`, `{"content":"lo"}`}, 18, before, after)
	if len(w.acct.Snapshot(time.Now()).Cooldowns) != 0 {
		t.Fatal("successful continuation cooled an account")
	}
	before = time.Now().Unix()
	second := w.call(request(true, `,"stream_options":{"include_usage":true}`))
	after = time.Now().Unix()
	wantContinuationRequests(t, u, 3, "hel")
	wantContinuationRequests(t, other, 0, "")
	wantContinuationFrames(t, second, "next", []string{`{"content":"lo"}`}, 11, before, after)
	w.wantFailures()
}

func TestAnthropicContinuationSkipsUncountedMeterRecord(t *testing.T) {
	const zeroStart = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"cut\",\"model\":\"claude-sonnet-4-5\",\"usage\":{\"input_tokens\":0,\"output_tokens\":0}}}\n\n"
	u := newContinuationServer(t, continuationResponse{body: zeroStart + continueHel, cut: true}, continuationResponse{body: continueNext + continueLo + continueEnd})
	w := newWorld(t, anthropicOptions(anthropicAccount("a1", u.srv)))
	before := time.Now().Unix()
	got := w.call(request(true, `,"stream_options":{"include_usage":true}`))
	after := time.Now().Unix()
	wantContinuationRequests(t, u, 2, "hel")
	wantContinuationFrames(t, got, "cut", []string{`{"content":"hel"}`, `{"content":"lo"}`}, 11, before, after)
	var attempts []contract.Record
	for _, rec := range w.records() {
		if rec.Kind == contract.RecordAttempt {
			attempts = append(attempts, rec)
		}
	}
	if len(attempts) != 2 {
		t.Fatalf("attempt records = %d, want 2", len(attempts))
	}
	if attempts[0].Seq != 1 || attempts[1].Seq != 2 {
		t.Error("observer did not keep both attempt sequence numbers")
	}
	if contract.Counted(attempts[0].Usage) {
		t.Error("zero-usage cut attempt counted tokens")
	}
	if !contract.Counted(attempts[1].Usage) {
		t.Error("successful continuation did not count tokens")
	}
	wantTokens(t, attempts[0].Usage, tokens{})
	wantTokens(t, attempts[1].Usage, tokens{in: 11, out: 4})
	m := w.m.snapshot()
	if len(m.recorded) != 1 {
		t.Errorf("meter records = %d, want 1 for the counted continuation only", len(m.recorded))
	} else {
		wantTokens(t, m.recorded[0], tokens{in: 11, out: 4})
	}
	if m.reserves != 1 {
		t.Errorf("reserves = %d, want 1", m.reserves)
	}
	if len(m.settled) != 1 {
		t.Errorf("settlements = %d, want 1", len(m.settled))
	}
	if m.refunds != 0 {
		t.Errorf("refunds = %d, want 0", m.refunds)
	}
	if !slices.Equal(m.journal, []string{"Reserve", "Record", "Settle"}) {
		t.Errorf("meter journal = %v, want Reserve, Record, Settle", m.journal)
	}
	w.wantFailures()
}
