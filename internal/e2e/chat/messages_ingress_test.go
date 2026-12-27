package chat_test

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/anthropicmessages"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"
	"github.com/iomgaa-ycz/godwit/plugins/observer/ledger"
	"github.com/iomgaa-ycz/godwit/plugins/policy/experiment"
	"github.com/iomgaa-ycz/godwit/plugins/policy/online"
	"github.com/iomgaa-ycz/godwit/plugins/translate/chatanthropic"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/anthropic"
)

var msgFrames = []string{
	`{"type":"message_start","message":{"id":"msg_ok","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":12,"cache_read_input_tokens":3,"cache_creation_input_tokens":2,"output_tokens":1}}}`,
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

const msgWhole = `{"id":"msg_ok","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"thinking","thinking":"Let me think.","signature":"sig-abc"},{"type":"text","text":"Hello"},{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"city":"Paris"}}],"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":12,"cache_read_input_tokens":3,"cache_creation_input_tokens":2,"output_tokens":20}}`

const betaRejected = `{"type":"error","error":{"type":"invalid_request_error","message":"Unexpected value(s) ` + "`frob-2026-01-01`" + ` for the ` + "`anthropic-beta`" + ` header. Please consult our documentation at docs.anthropic.com or try again without the header."},"request_id":"req_011"}`

var claudeHeaders = map[string]string{
	"x-api-key":         callerKey,
	"anthropic-version": "2023-06-01",
	"anthropic-beta":    "interleaved-thinking-2025-05-14, oauth-2025-04-20,context-1m-2025-08-07",
}

func withHeaders(extra map[string]string) map[string]string {
	h := maps.Clone(claudeHeaders)
	maps.Copy(h, extra)
	return h
}

func messagesAccount(id, base string) account.Account {
	a := account1(id, base, upKey)
	a.Adapter = anthropic.Name
	a.UpstreamNames = map[string]string{model: "claude-sonnet-4-5"}
	return a
}

func messagesUp(t *testing.T, h func(http.ResponseWriter, *http.Request)) *upstreamLog {
	t.Helper()
	return recordingUpstream(t, "/v1/messages", h)
}

func streaming(frames ...string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) { sse(w, sseJoin(frames...)) }
}

func messagesWorld(t *testing.T, o options, accts ...account.Account) *world {
	t.Helper()
	o.accounts = append(o.accounts, accts...)
	o.enabled = append(o.enabled, anthropicmessages.ID, anthropic.ID)
	return newWorld(t, o)
}

func messagesBody(stream bool) string {
	return `{"model":"` + model + `","max_tokens":64,"stream":` + map[bool]string{true: "true", false: "false"}[stream] + `,"messages":[{"role":"user","content":"weather?"}]}`
}

func (w *world) messages(stream bool, hdr map[string]string) reply {
	w.t.Helper()
	return w.send(anthropicmessages.Path, messagesBody(stream), hdr)
}

func fire(w *world, body string, hdr map[string]string) reply {
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, w.srv.URL+anthropicmessages.Path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := w.srv.Client().Do(req)
	if err != nil {
		return reply{body: []byte(err.Error())}
	}
	b, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	return reply{status: res.StatusCode, header: res.Header, body: b}
}

func callOf(w *world) *contract.CallRecord {
	var call *contract.CallRecord
	for _, r := range w.records() {
		if r.Call != nil {
			call = r.Call
		}
	}
	return call
}

func tail(b []byte, prefix string) string {
	if s, ok := strings.CutPrefix(string(b), prefix); ok {
		return s
	}
	return "<prefix differs>" + string(b)
}

func TestMessagesPassthrough(t *testing.T) {
	for _, auth := range []map[string]string{{"x-api-key": callerKey}, {"Authorization": "Bearer " + callerKey}} {
		for _, stream := range []bool{true, false} {
			name := slices.Collect(maps.Keys(auth))[0] + map[bool]string{true: "/stream", false: "/whole"}[stream]
			t.Run(name, func(t *testing.T) {
				up := messagesUp(t, streaming(msgFrames...))
				w := messagesWorld(t, options{}, messagesAccount("m1", up.srv.URL))
				hdr := withHeaders(auth)
				if _, bearer := auth["Authorization"]; bearer {
					delete(hdr, "x-api-key")
				}
				got := w.messages(stream, hdr)
				switch {
				case got.status != 200:
					t.Fatalf("status %d body %s logs %s", got.status, got.body, w.logs.String())
				case stream && (string(got.body) != sseJoin(msgFrames...) || got.header.Get("Content-Type") != "text/event-stream; charset=utf-8"):
					t.Fatalf("stream not passed through byte for byte\n got %q", got.body)
				case !stream:
					jsonEqual(t, got.body, msgWhole)
				}
				heads, bodies := up.seen()
				h, b := heads[0], bodies[0]
				if h.Get("Anthropic-Beta") != "interleaved-thinking-2025-05-14,context-1m-2025-08-07" || h.Get("Anthropic-Version") != "2023-06-01" {
					t.Fatalf("anthropic headers %q %q", h.Get("Anthropic-Beta"), h.Get("Anthropic-Version"))
				}
				if h.Get("X-Api-Key") != upKey || strings.Contains(strings.Join(headerLines(h), "|"), callerKey) {
					t.Fatalf("the upstream must see the account key and never the caller key: %v", headerLines(h))
				}
				if gjson.GetBytes(b, "model").String() != "claude-sonnet-4-5" || !gjson.GetBytes(b, "stream").Bool() || gjson.GetBytes(b, "messages").Raw != `[{"role":"user","content":"weather?"}]` {
					t.Fatalf("upstream body %s", b)
				}
				wantTokens(t, w.settledOnce(), tokens{in: 12, out: 20, cacheRead: 3, cacheWrite: 2})
				w.wantFailures()
				if c := callOf(w); c == nil || c.Protocol != anthropicmessages.Protocol || c.Ingress != anthropicmessages.ID || c.CallKind != "chat" || c.Stream != stream {
					t.Fatalf("call record %+v", c)
				}
			})
		}
	}
}

func TestMessagesSwitchBeforeFirstToken(t *testing.T) {
	var n atomic.Int32
	handler := func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			sse(w, sseJoin(
				`{"type":"message_start","message":{"id":"msg_first","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":1}}}`,
				`{"type":"ping"}`,
				`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
			))
			return
		}
		streaming(msgFrames...)(w, r)
	}
	a, b := messagesUp(t, handler), messagesUp(t, handler)
	w := messagesWorld(t, options{}, messagesAccount("m1", a.srv.URL), messagesAccount("m2", b.srv.URL))
	got := w.messages(true, claudeHeaders)
	if got.status != 200 || string(got.body) != sseJoin(msgFrames...) || n.Load() != 2 {
		t.Fatalf("status %d after %d upstream calls: the client must see only the second account's frames\n%s", got.status, n.Load(), got.body)
	}
	wantTokens(t, w.settledOnce(), tokens{in: 12, out: 20, cacheRead: 3, cacheWrite: 2})
	w.wantFailures()
}

func TestMessagesErrorInStream(t *testing.T) {
	head := msgFrames[:8]
	for _, tc := range []struct{ name, failure, want string }{
		{
			"retryable", `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
			`{"type":"error","error":{"type":"api_error","message":"no account can serve this model now","details":{"error_code":"no_sources"}}}`,
		},
		{
			"rejected", `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long"},"request_id":"req_stream"}`,
			`{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long"},"request_id":"req_stream"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := messagesUp(t, streaming(append(slices.Clone(head), tc.failure)...))
			w := messagesWorld(t, options{}, messagesAccount("m1", up.srv.URL))
			got := w.messages(true, claudeHeaders)
			rest := tail(got.body, sseJoin(head...))
			data, ok := strings.CutPrefix(rest, "event: error\ndata: ")
			if got.status != 200 || !ok || !strings.HasSuffix(data, "\n\n") || up.calls() != 1 {
				t.Fatalf("status %d after %d upstream calls, tail %q", got.status, up.calls(), rest)
			}
			jsonEqual(t, []byte(strings.TrimSuffix(data, "\n\n")), tc.want)
		})
	}
}

func TestMessagesOnlyOtherProtocolIsNotFound(t *testing.T) {
	w := messagesWorld(t, options{}, account1("c1", neverCalled(t, "openai-compat").base(), upKey))
	got := w.messages(true, claudeHeaders)
	if got.status != 404 {
		t.Fatalf("status %d: %s", got.status, got.body)
	}
	jsonEqual(t, got.body, `{"type":"error","error":{"type":"not_found_error","message":"model \"`+model+`\" is not served by this gateway","details":{"error_code":"model_not_found"}}}`)
	if c := callOf(w); c == nil || len(c.Skips) != 0 || len(c.Attempts) != 0 || w.count(engine.SlotEngine, "", engine.EventTranslatorMissing) != 0 {
		t.Fatalf("call record %+v", c)
	}
}

func TestNoTranslatorFromMessages(t *testing.T) {
	var translators []string
	for _, m := range contract.Registered() {
		if slices.Contains(m.Slots, "translator") {
			translators = append(translators, m.ID)
		}
	}
	w := messagesWorld(t, options{enabled: translators})
	set, done := w.rt.Acquire()
	defer done()
	if _, ok := set.Translator(openaichat.Protocol, anthropicmessages.Protocol); !ok || len(translators) == 0 {
		t.Fatalf("the translator lookup finds nothing among %v", translators)
	}
	targets := []string{"", "openai-chat", "anthropic-messages", "openai-responses", "typesafe-systemone"}
	for _, to := range set.UpstreamProtocols() {
		targets = append(targets, to)
	}
	for _, to := range targets {
		if _, ok := set.Translator(anthropicmessages.Protocol, to); ok {
			t.Errorf("a translator from %s to %q is in the plugin set", anthropicmessages.Protocol, to)
		}
	}
}

func TestMessagesClaudeCodeRoutesAndSession(t *testing.T) {
	up := messagesUp(t, streaming(msgFrames...))
	w := messagesWorld(t, options{}, messagesAccount("m1", up.srv.URL))
	if got := w.send(anthropicmessages.Path+"?beta=true", messagesBody(true), withHeaders(map[string]string{"x-claude-code-session-id": "cc-sess-1"})); got.status != 200 || string(got.body) != sseJoin(msgFrames...) {
		t.Fatalf("?beta=true: %d %s", got.status, got.body)
	}
	if got := w.send("/v1/messages/count_tokens", `{"model":"`+model+`","messages":[]}`, claudeHeaders); got.status != 404 || up.calls() != 1 {
		t.Fatalf("count_tokens: %d after %d upstream calls", got.status, up.calls())
	}
	if c := callOf(w); c == nil || c.Session != "cc-sess-1" {
		t.Fatalf("call record %+v", c)
	}
}

func TestMessagesAfterKeepalive(t *testing.T) {
	late := func(t *testing.T, h func(http.ResponseWriter, *http.Request)) *world {
		t.Parallel()
		up := messagesUp(t, func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(16 * time.Second)
			h(w, r)
		})
		return messagesWorld(t, options{}, messagesAccount("m1", up.srv.URL))
	}
	rejected := func(body string) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) { jsonReply(w, http.StatusBadRequest, body) }
	}
	t.Run("frames", func(t *testing.T) {
		got := late(t, streaming(msgFrames...)).messages(true, claudeHeaders)
		if got.status != 200 || string(got.body) != ": keepalive\n"+sseJoin(msgFrames...) {
			t.Fatalf("keepalive\n got %q", got.body)
		}
	})
	t.Run("400/stream", func(t *testing.T) {
		got := late(t, rejected(betaRejected)).messages(true, claudeHeaders)
		evs := sseParse(t, got.body)
		if got.status != 200 || !strings.HasPrefix(string(got.body), ": keepalive\n") || len(evs) != 1 || evs[0].event != "error" || evs[0].data != betaRejected {
			t.Fatalf("status %d body %q: after the keepalive the rejection goes into the stream as the upstream wrote it", got.status, got.body)
		}
	})
	t.Run("400/whole", func(t *testing.T) {
		got := late(t, rejected(betaRejected)).messages(false, claudeHeaders)
		if got.status != 400 || string(got.body) != betaRejected {
			t.Fatalf("status %d body %q: a non-streaming caller gets no keepalive and the upstream 400 as it came", got.status, got.body)
		}
	})
	t.Run("400 without a top-level type/stream", func(t *testing.T) {
		zhipu := `{"error":{"code":"1210","message":"bad parameter"}}`
		got := late(t, rejected(zhipu)).messages(true, claudeHeaders)
		evs := sseParse(t, got.body)
		if got.status != 200 || len(evs) != 1 || evs[0].event != "error" || evs[0].data != zhipu {
			t.Fatalf("status %d body %q: the upstream body goes into the stream as it came, under event: error", got.status, got.body)
		}
	})
	t.Run("400 without an error object/stream", func(t *testing.T) {
		got := late(t, rejected(`{"detail":"bad beta"}`)).messages(true, claudeHeaders)
		evs := sseParse(t, got.body)
		if got.status != 200 || len(evs) != 1 || evs[0].event != "error" || gjson.Get(evs[0].data, "type").String() != "error" || gjson.Get(evs[0].data, "error.type").String() != "invalid_request_error" {
			t.Fatalf("status %d body %q: the stream needs a rebuilt error body", got.status, got.body)
		}
	})
}

func TestMessagesUpstreamErrors(t *testing.T) {
	for _, stream := range []bool{true, false} {
		for _, body := range []string{betaRejected, `{"detail":"bad beta"}`} {
			up := messagesUp(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Request-Id", "req_011")
				jsonReply(w, http.StatusBadRequest, body)
			})
			w := messagesWorld(t, options{}, messagesAccount("m1", up.srv.URL))
			if got := w.messages(stream, claudeHeaders); got.status != 400 || string(got.body) != body || got.header.Get("Request-Id") != "req_011" {
				t.Fatalf("stream=%v: the upstream 400 must reach the caller unchanged: %d %v %s", stream, got.status, got.header, got.body)
			}
		}
	}
	up := messagesUp(t, func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, 529, strings.Replace(betaRejected, "invalid_request_error", "overloaded_error", 1))
	})
	w := messagesWorld(t, options{}, messagesAccount("m1", up.srv.URL))
	got := w.messages(false, claudeHeaders)
	if got.status != 503 || up.calls() < 2 {
		t.Fatalf("a retryable upstream error: %d after %d upstream calls %s", got.status, up.calls(), got.body)
	}
	jsonEqual(t, got.body, `{"type":"error","error":{"type":"api_error","message":"retry budget exhausted","details":{"error_code":"retry_exhausted"}}}`)
}

func TestMessagesRefusal(t *testing.T) {
	start := `{"type":"message_start","message":{"id":"msg_r","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":5,"output_tokens":1}}}`
	text := []string{
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"I can"}}`,
		`{"type":"content_block_stop","index":0}`,
	}
	end := []string{`{"type":"message_delta","delta":{"stop_reason":"refusal","stop_sequence":null},"usage":{"output_tokens":3}}`, `{"type":"message_stop"}`}
	after := slices.Concat([]string{start}, text, end)
	a, b := messagesUp(t, streaming(after...)), messagesUp(t, streaming(after...))
	w := messagesWorld(t, options{}, messagesAccount("m1", a.srv.URL), messagesAccount("m2", b.srv.URL))
	if got := w.messages(true, claudeHeaders); got.status != 200 || string(got.body) != sseJoin(after...) || a.calls()+b.calls() != 1 {
		t.Fatalf("after release: %d after %d upstream calls, tail %q", got.status, a.calls()+b.calls(), tail(got.body, sseJoin(after...)))
	}
	before := slices.Concat([]string{start}, end)
	a, b = messagesUp(t, streaming(before...)), messagesUp(t, streaming(before...))
	w = messagesWorld(t, options{}, messagesAccount("m1", a.srv.URL), messagesAccount("m2", b.srv.URL))
	got := w.messages(true, claudeHeaders)
	if got.status != 400 || gjson.GetBytes(got.body, "type").String() != "error" || gjson.GetBytes(got.body, "error.type").String() != "invalid_request_error" || a.calls() != 1 || b.calls() != 1 {
		t.Fatalf("before release: %d after %d+%d upstream calls: %s", got.status, a.calls(), b.calls(), got.body)
	}
}

func TestMessagesNoContinuation(t *testing.T) {
	half := "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_del"
	up := messagesUp(t, func(w http.ResponseWriter, _ *http.Request) { sse(w, sseJoin(msgFrames[:8]...)+half) })
	w := messagesWorld(t, options{}, messagesAccount("m1", up.srv.URL))
	got := w.messages(true, claudeHeaders)
	evs := sseParse(t, got.body)
	if got.status != 200 || up.calls() != 1 || len(evs) != 9 || evs[8].event != "error" || !gjson.Valid(evs[8].data) {
		t.Fatalf("a stream cut after release: %d after %d upstream calls, tail %q", got.status, up.calls(), tail(got.body, sseJoin(msgFrames[:8]...)))
	}
	empty := []string{
		`{"type":"message_start","message":{"id":"msg_e","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":5,"output_tokens":0}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":0}}`,
		`{"type":"message_stop"}`,
	}
	var n atomic.Int32
	handler := func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			streaming(empty...)(w, r)
			return
		}
		streaming(msgFrames...)(w, r)
	}
	a, b := messagesUp(t, handler), messagesUp(t, handler)
	w = messagesWorld(t, options{}, messagesAccount("m1", a.srv.URL), messagesAccount("m2", b.srv.URL))
	if got := w.messages(true, claudeHeaders); got.status != 200 || string(got.body) != sseJoin(msgFrames...) || a.calls() != 1 || b.calls() != 1 {
		t.Fatalf("an empty reply: %d after %d+%d upstream calls\n%s", got.status, a.calls(), b.calls(), got.body)
	}
}

func TestMessagesFrameShapes(t *testing.T) {
	t.Run("multi-line data", func(t *testing.T) {
		multi := "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\ndata: \"delta\":{\"type\":\"text_delta\",\"text\":\"Hello\"}}\n\n"
		up := messagesUp(t, func(w http.ResponseWriter, _ *http.Request) {
			sse(w, sseJoin(msgFrames[:7]...)+multi+sseJoin(msgFrames[8:]...))
		})
		got := messagesWorld(t, options{}, messagesAccount("m1", up.srv.URL)).messages(true, claudeHeaders)
		evs := sseParse(t, got.body)
		if got.status != 200 || len(evs) != len(msgFrames) || slices.ContainsFunc(evs, func(e sseEvent) bool { return !gjson.Valid(e.data) }) {
			t.Fatalf("status %d, events %q", got.status, evs)
		}
	})
	frames := slices.Clone(msgFrames)
	frames[7] = `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"你好🙂"}}`
	crlf := strings.ReplaceAll(sseJoin(frames...), "\n", "\r\n")
	for _, stream := range []bool{true, false} {
		t.Run(map[bool]string{true: "crlf bytes/stream", false: "crlf bytes/whole"}[stream], func(t *testing.T) {
			up := messagesUp(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				for i := range len(crlf) {
					_, _ = w.Write([]byte{crlf[i]})
					w.(http.Flusher).Flush()
				}
			})
			got := messagesWorld(t, options{}, messagesAccount("m1", up.srv.URL)).messages(stream, claudeHeaders)
			if !stream {
				jsonEqual(t, got.body, strings.Replace(msgWhole, `"text":"Hello"`, `"text":"你好🙂"`, 1))
				return
			}
			evs := sseParse(t, got.body)
			if got.status != 200 || len(evs) != len(frames) {
				t.Fatalf("status %d, %d events, want %d", got.status, len(evs), len(frames))
			}
			for i, e := range evs {
				if e.data != frames[i] || e.event != gjson.Get(frames[i], "type").String() {
					t.Errorf("event %d is %q %q, want the upstream's frame %q", i, e.event, e.data, frames[i])
				}
			}
		})
	}
}

func TestMessagesSharedCooldown(t *testing.T) {
	limited := func(n *atomic.Int32, gate <-chan struct{}) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) {
			n.Add(1)
			if gate != nil {
				<-gate
			}
			w.Header().Set("Retry-After", "30")
			jsonReply(w, http.StatusTooManyRequests, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`)
		}
	}
	t.Run("chat then messages", func(t *testing.T) {
		var n atomic.Int32
		up := messagesUp(t, limited(&n, nil))
		w := messagesWorld(t, options{enabled: []string{chatanthropic.ID}}, messagesAccount("m1", up.srv.URL))
		if got := w.call(request(false, "")); n.Load() != 1 || got.status < 400 {
			t.Fatalf("chat call: status %d, %d upstream requests", got.status, n.Load())
		}
		if got := w.messages(true, claudeHeaders); n.Load() != 1 || got.status != 503 || got.header.Get("Retry-After") == "" || gjson.GetBytes(got.body, "error.details.error_code").String() != "no_sources" {
			t.Fatalf("the Messages call must see the account cooling down: status %d, %d upstream requests", got.status, n.Load())
		}
	})
	t.Run("one batch of 429", func(t *testing.T) {
		var n atomic.Int32
		gate := make(chan struct{})
		up := messagesUp(t, limited(&n, gate))
		w := messagesWorld(t, options{}, messagesAccount("m1", up.srv.URL))
		got := make([]reply, 2)
		var wg sync.WaitGroup
		for i := range got {
			wg.Go(func() { got[i] = fire(w, messagesBody(true), claudeHeaders) })
		}
		for end := time.Now().Add(10 * time.Second); n.Load() < 2 && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		close(gate)
		wg.Wait()
		cooling := w.acct.Snapshot(time.Now()).Cooldowns
		if got[0].status != 503 || got[1].status != 503 || n.Load() != 2 || len(cooling) != 1 || cooling[0].AccountID != "m1" || !cooling[0].RateLimit || cooling[0].RateCount != 1 {
			t.Fatalf("statuses %d %d after %d upstream requests, cooldowns %+v", got[0].status, got[1].status, n.Load(), cooling)
		}
	})
}

func TestMessagesMixedPoolWaitsLikePurePool(t *testing.T) {
	run := func(mixed bool) (int, int, string) {
		var n atomic.Int32
		up := messagesUp(t, func(w http.ResponseWriter, r *http.Request) {
			if n.Add(1) == 1 {
				w.Header().Set("Retry-After", "2")
				jsonReply(w, http.StatusTooManyRequests, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`)
				return
			}
			streaming(msgFrames...)(w, r)
		})
		accts := []account.Account{messagesAccount("m1", up.srv.URL)}
		if mixed {
			accts = append(accts, account1("c1", neverCalled(t, "openai-compat").base(), upKey))
		}
		got := messagesWorld(t, options{}, accts...).messages(true, claudeHeaders)
		return got.status, int(n.Load()), got.header.Get("Retry-After")
	}
	ps, pn, pr := run(false)
	ms, mn, mr := run(true)
	if ps != ms || pn != mn || pr != mr || ps != 503 || pn != 1 || pr == "" {
		t.Fatalf("pure %d/%d/%q, mixed %d/%d/%q", ps, pn, pr, ms, mn, mr)
	}
}

func TestMessagesDuplicateTopLevelKeysRefusedOnce(t *testing.T) {
	for _, tc := range []struct {
		mode     string
		rejected int
	}{{"", 1}, {online.ID, 1}, {experiment.ID, 15}} {
		t.Run(cmp.Or(tc.mode, "standard"), func(t *testing.T) {
			up := messagesUp(t, func(w http.ResponseWriter, _ *http.Request) { jsonReply(w, http.StatusBadRequest, betaRejected) })
			w := messagesWorld(t, options{enabled: []string{online.ID, experiment.ID}}, messagesAccount("m1", up.srv.URL))
			hdr := maps.Clone(claudeHeaders)
			if tc.mode != "" {
				hdr[contract.HeaderPolicy] = tc.mode
			}
			if got := w.messages(false, hdr); got.status != 400 || up.calls() != tc.rejected {
				t.Fatalf("control: an upstream 400 ends with %d after %d upstream requests, want %d", got.status, up.calls(), tc.rejected)
			}
			for key, body := range map[string]string{
				"temperature": `{"model":"` + model + `","max_tokens":64,"temperature":1,"messages":[],"temperature":0}`,
				"stream":      `{"model":"` + model + `","max_tokens":64,"messages":[],"stream":true,"str\u0065am":false}`,
			} {
				got := w.send(anthropicmessages.Path, body, hdr)
				if got.status != 400 || up.calls() != tc.rejected {
					t.Fatalf("%s twice: status %d, %d upstream requests", key, got.status, up.calls())
				}
				jsonEqual(t, got.body, `{"type":"error","error":{"type":"invalid_request_error","message":"not a Messages request: the top-level key \"`+key+`\" appears more than once"}}`)
			}
			if c := callOf(w); c == nil || len(c.Attempts) != 0 || c.Model != "" {
				t.Fatalf("call record %+v", c)
			}
		})
	}
}

func TestMessagesProjectSettings(t *testing.T) {
	a, b := messagesUp(t, streaming(msgFrames...)), messagesUp(t, streaming(msgFrames...))
	deadline := 90 * time.Second
	w := messagesWorld(t, options{
		enabled: []string{online.ID},
		authCfg: `{"no_project":"reject","keys":[{"id":"test-identity","key":"fake-test-caller","projects":["eval","lab","slow","listed","other"]}]}`,
		eng: engine.Options{Projects: map[string]engine.Project{
			"lab": {Models: []string{"else"}}, "slow": {Policy: online.ID, Deadline: &deadline},
			"listed": {Accounts: []string{"m2"}}, "other": {Accounts: []string{"c1"}},
		}},
	}, messagesAccount("m1", a.srv.URL), messagesAccount("m2", b.srv.URL), account1("c1", neverCalled(t, "openai-compat").base(), upKey))
	as := func(project string) map[string]string {
		h := withHeaders(map[string]string{"x-api-key": "fake-test-caller"})
		if project != "" {
			h[contract.HeaderProject] = project
		}
		return h
	}
	r := w.messages(true, as(""))
	if r.status != 400 {
		t.Fatalf("project_required: %d %s", r.status, r.body)
	}
	jsonEqual(t, r.body, `{"type":"error","error":{"type":"invalid_request_error","message":"this key must name a project in X-Godwit-Project","details":{"error_code":"project_required"}}}`)
	if r = w.messages(true, as("lab")); r.status != 403 || gjson.GetBytes(r.body, "error.details.error_code").String() != "model_not_allowed" || gjson.GetBytes(r.body, "error.type").String() != "permission_error" {
		t.Fatalf("model_not_allowed: %d %s", r.status, r.body)
	}
	if r = w.messages(true, as("eval")); r.status != 200 || r.header.Get("X-Godwit-Project") != "eval" || string(r.body) != sseJoin(msgFrames...) {
		t.Fatalf("named project: %d %v", r.status, r.header)
	}
	before, listed := a.calls(), b.calls()
	for range 3 {
		if r = w.messages(false, as("listed")); r.status != 200 {
			t.Fatalf("listed: %d %s", r.status, r.body)
		}
	}
	if a.calls() != before || b.calls() != listed+3 {
		t.Fatalf("an account outside the project list was used: m1 %d→%d, m2 %d→%d", before, a.calls(), listed, b.calls())
	}
	list := w.get("/v1/models", map[string]string{"Authorization": "Bearer fake-test-caller", contract.HeaderProject: "other"})
	if list.status != 200 || gjson.GetBytes(list.body, `data.#(id=="`+model+`").id`).String() != model {
		t.Fatalf("model list of a project listing only the OpenAI-compatible account: %d %s", list.status, list.body)
	}
	if r = w.messages(true, as("other")); r.status != 404 || gjson.GetBytes(r.body, "error.details.error_code").String() != "model_not_found" {
		t.Fatalf("other: %d %s", r.status, r.body)
	}
	if r = w.messages(false, as("slow")); r.status != 200 {
		t.Fatalf("slow: %d %s", r.status, r.body)
	}
	if c := callOf(w); c == nil || c.Project != "slow" || c.Policy != online.ID || c.PolicySource != contract.PolicyFromProject || c.Deadline != deadline || c.DeadlineSource != contract.DeadlineFromProject {
		t.Fatalf("project defaults: %+v", c)
	}
}

func TestMessagesProjectFull(t *testing.T) {
	entered, release := make(chan struct{}, 3), make(chan struct{})
	let := sync.OnceFunc(func() { close(release) })
	defer let()
	up := messagesUp(t, func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
		streaming(msgFrames...)(w, r)
	})
	w := messagesWorld(t, options{
		authCfg: `{"keys":[{"id":"test-identity","key":"fake-test-caller","projects":["eval"]}]}`,
		eng:     engine.Options{Projects: map[string]engine.Project{"eval": {Limits: admission.Limits{MaxConcurrency: 1, QueueLimit: 1}, Written: engine.LimitFields{MaxConcurrency: true, QueueLimit: true}}}},
	}, messagesAccount("m1", up.srv.URL))
	hdr := withHeaders(map[string]string{"x-api-key": "fake-test-caller", contract.HeaderProject: "eval"})
	done := make(chan reply, 3)
	go func() { done <- fire(w, messagesBody(true), hdr) }()
	within(t, entered, "the first call reaching the upstream")
	for range 2 {
		go func() { done <- fire(w, messagesBody(true), hdr) }()
	}
	refused := within(t, done, "the refusal")
	let()
	for range 2 {
		if r := within(t, done, "a held or queued call"); r.status != 200 {
			t.Fatalf("a held or queued call got %d %s", r.status, r.body)
		}
	}
	if refused.status != 429 || refused.header.Get("Retry-After") != "1" || refused.header.Get("X-Godwit-Project") != "eval" {
		t.Fatalf("status %d headers %v", refused.status, refused.header)
	}
	jsonEqual(t, refused.body, `{"type":"error","error":{"type":"rate_limit_error","message":"project \"eval\" is at its concurrency limit and its queue is full","details":{"error_code":"project_full"}}}`)
}

func TestMessagesLedgerClassifies(t *testing.T) {
	up := messagesUp(t, streaming(msgFrames...))
	cfg := map[string]json.RawMessage{ledger.ID: json.RawMessage(`{"dir":` + strconv.Quote(t.TempDir()) + `}`)}
	w := messagesWorld(t, options{enabled: []string{chatanthropic.ID, ledger.ID}, pluginConfig: cfg}, messagesAccount("m1", up.srv.URL))
	if m, c := w.messages(false, claudeHeaders), w.call(request(false, "")); m.status != 200 || c.status != 200 {
		t.Fatalf("messages %d %s, chat %d %s", m.status, m.body, c.status, c.body)
	}
	ask := func(q ledgerapi.Request) ledgerapi.Result {
		set, done := w.rt.Acquire()
		defer done()
		svc, _ := set.Service(ledgerapi.ServiceName)
		q.Window, q.UntilGiven = ledgerapi.Window{From: time.Now().Add(-time.Hour), Until: time.Now().Add(time.Hour)}, true
		res, err := svc.(ledgerapi.Service).Query(t.Context(), ledgerapi.QueryContext{Now: time.Now()}, q)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	var calls []ledgerapi.Summary
	for end := time.Now().Add(10 * time.Second); len(calls) < 2 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		calls = ask(ledgerapi.Request{Kind: "calls", Limit: 10}).Calls
	}
	mine := ask(ledgerapi.Request{Kind: "calls", Limit: 10, Filter: ledgerapi.Filter{Ingress: anthropicmessages.ID}}).Calls
	if len(calls) != 2 || len(mine) != 1 {
		t.Fatalf("%d calls in the ledger, %d of them from %s", len(calls), len(mine), anthropicmessages.ID)
	}
	if c := mine[0].Record.Call; c == nil || c.Protocol != anthropicmessages.Protocol || c.CallKind != "chat" || mine[0].Record.Usage["input_tokens"].Value != 12 {
		t.Fatalf("ledger record %+v", mine[0].Record)
	}
	stats := ask(ledgerapi.Request{Kind: "stats", Dimension: "model"})
	if stats.Overall.Calls != 2 || !slices.Equal(stats.Overall.UsageKinds["input_tokens"], []string{"chat"}) {
		t.Fatalf("stats %+v", stats.Overall)
	}
}
