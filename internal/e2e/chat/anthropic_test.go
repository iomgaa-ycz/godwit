package chat_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/plugins/translate/chatanthropic"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/anthropic"
)

const anthropicTools = `,"tools":[{"type":"function","function":{"name":"get_weather","parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}}]`

func anthropicSample(t *testing.T) string {
	t.Helper()
	return string(readSample(t, "anthropic_stream.sse"))
}

func anthropicServer(t *testing.T, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	calls := new(atomic.Int32)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error("read Messages request failed")
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			t.Error("incorrect Messages method or path")
		}
		if r.Header.Get("X-Api-Key") != upKey || r.Header.Get("Authorization") != "Bearer "+upKey || r.Header.Get("Anthropic-Version") != "2023-06-01" {
			t.Error("Messages authentication or version header missing")
		}
		if !gjson.GetBytes(b, "stream").Bool() || gjson.GetBytes(b, "model").String() != "claude-sonnet-4-5" {
			t.Error("Messages request must stream with the target model")
		}
		sse(w, body)
	}))
	t.Cleanup(s.Close)
	return s, calls
}

func anthropicAccount(id string, s *httptest.Server) account.Account {
	a := account1(id, s.URL, upKey)
	a.Adapter = anthropic.Name
	a.UpstreamNames = map[string]string{model: "claude-sonnet-4-5"}
	return a
}

func anthropicOptions(accounts ...account.Account) options {
	return options{accounts: accounts, enabled: []string{chatanthropic.ID, anthropic.ID}}
}

func wantAnthropicChatJSON(t *testing.T, got []byte, want string, earliest, latest int64) {
	t.Helper()
	var actual, expected map[string]any
	if err := json.Unmarshal(got, &actual); err != nil {
		t.Fatal("Chat response is not valid JSON")
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal("hand-written expectation is not valid JSON")
	}
	created, ok := actual["created"].(float64)
	if !ok || created != float64(int64(created)) || int64(created) < earliest || int64(created) > latest {
		t.Fatal("Chat created timestamp is outside the call interval")
	}
	actual["created"] = float64(0)
	if !reflect.DeepEqual(actual, expected) {
		t.Fatal("Chat JSON differs from the hand-written expectation")
	}
}

func TestAnthropicStreamChatFrames(t *testing.T) {
	s, calls := anthropicServer(t, anthropicSample(t))
	w := newWorld(t, anthropicOptions(anthropicAccount("a1", s)))
	before := time.Now().Unix()
	got := w.call(request(true, anthropicTools+`,"stream_options":{"include_usage":true}`))
	after := time.Now().Unix()
	if got.status != http.StatusOK || !strings.HasPrefix(got.header.Get("Content-Type"), "text/event-stream") || calls.Load() != 1 {
		t.Fatal("streaming Messages call did not succeed once")
	}
	want := []string{
		`{"id":"chatcmpl-msg_e2e","object":"chat.completion.chunk","created":0,"model":"claude-sonnet-4-5","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}],"usage":null}`,
		`{"id":"chatcmpl-msg_e2e","object":"chat.completion.chunk","created":0,"model":"claude-sonnet-4-5","choices":[{"index":0,"delta":{"content":"Hello"},"finish_reason":null}],"usage":null}`,
		`{"id":"chatcmpl-msg_e2e","object":"chat.completion.chunk","created":0,"model":"claude-sonnet-4-5","choices":[{"index":0,"delta":{"content":"!"},"finish_reason":null}],"usage":null}`,
		`{"id":"chatcmpl-msg_e2e","object":"chat.completion.chunk","created":0,"model":"claude-sonnet-4-5","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"toolu_e2e","type":"function","function":{"name":"get_weather","arguments":""}}]},"finish_reason":null}],"usage":null}`,
		`{"id":"chatcmpl-msg_e2e","object":"chat.completion.chunk","created":0,"model":"claude-sonnet-4-5","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":"}}]},"finish_reason":null}],"usage":null}`,
		`{"id":"chatcmpl-msg_e2e","object":"chat.completion.chunk","created":0,"model":"claude-sonnet-4-5","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Paris\"}"}}]},"finish_reason":null}],"usage":null}`,
		`{"id":"chatcmpl-msg_e2e","object":"chat.completion.chunk","created":0,"model":"claude-sonnet-4-5","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":null}`,
		`{"id":"chatcmpl-msg_e2e","object":"chat.completion.chunk","created":0,"model":"claude-sonnet-4-5","choices":[],"usage":{"prompt_tokens":23,"completion_tokens":9,"total_tokens":32,"prompt_tokens_details":{"cached_tokens":7,"cache_write_tokens":5}}}`,
	}
	fs := frames(got.body)
	if len(fs) != len(want)+1 || fs[len(fs)-1] != "data: [DONE]\n\n" {
		t.Fatal("Chat frame count or final marker changed")
	}
	var created int64
	for i, expected := range want {
		if !strings.HasPrefix(fs[i], "data: ") || !strings.HasSuffix(fs[i], "\n\n") {
			t.Fatalf("frame %d is not a Chat data frame", i)
		}
		body := []byte(strings.TrimSuffix(strings.TrimPrefix(fs[i], "data: "), "\n\n"))
		wantAnthropicChatJSON(t, body, expected, before, after)
		stamp := gjson.GetBytes(body, "created").Int()
		if i == 0 {
			created = stamp
		} else if stamp != created {
			t.Fatal("Chat timestamps differ within one stream")
		}
	}
	wantTokens(t, w.settledOnce(), tokens{in: 11, out: 9, cacheRead: 7, cacheWrite: 5})
	w.wantFailures()
}

func TestAnthropicNonStreamChatResult(t *testing.T) {
	s, calls := anthropicServer(t, anthropicSample(t))
	w := newWorld(t, anthropicOptions(anthropicAccount("a1", s)))
	before := time.Now().Unix()
	got := w.call(request(false, anthropicTools))
	after := time.Now().Unix()
	if got.status != http.StatusOK || !strings.HasPrefix(got.header.Get("Content-Type"), "application/json") || calls.Load() != 1 {
		t.Fatal("whole Messages call did not succeed once")
	}
	const want = `{"id":"chatcmpl-msg_e2e","object":"chat.completion","created":0,"model":"claude-sonnet-4-5","choices":[{"index":0,"message":{"role":"assistant","content":"Hello!","tool_calls":[{"id":"toolu_e2e","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Paris\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":23,"completion_tokens":9,"total_tokens":32,"prompt_tokens_details":{"cached_tokens":7,"cache_write_tokens":5}}}`
	wantAnthropicChatJSON(t, got.body, want, before, after)
	wantTokens(t, w.settledOnce(), tokens{in: 11, out: 9, cacheRead: 7, cacheWrite: 5})
	w.wantFailures()
}

func TestAnthropicRefusalChangesCandidate(t *testing.T) {
	const refused = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"refused\",\"model\":\"claude-sonnet-4-5\",\"usage\":{\"input_tokens\":3}}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"refusal\"},\"usage\":{\"output_tokens\":0}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	for _, stream := range []bool{true, false} {
		name := "whole"
		if stream {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			first, firstCalls := anthropicServer(t, refused)
			second, secondCalls := anthropicServer(t, anthropicSample(t))
			w := newWorld(t, anthropicOptions(anthropicAccount("a1", first), anthropicAccount("a2", second)))
			got := w.call(request(stream, anthropicTools))
			if got.status != http.StatusOK || firstCalls.Load() != 1 || secondCalls.Load() != 1 {
				t.Fatal("refusal did not switch once to the next Messages candidate")
			}
			if strings.Contains(string(got.body), "refused") || strings.Contains(string(got.body), "content_filter") {
				t.Fatal("refused candidate reached the caller")
			}
			if stream {
				if !strings.HasSuffix(string(got.body), "data: [DONE]\n\n") || !strings.Contains(string(got.body), `"content":"Hello"`) {
					t.Fatal("the winning Chat stream is missing")
				}
			} else if gjson.GetBytes(got.body, "choices.0.message.content").String() != "Hello!" {
				t.Fatal("the winning whole Chat response is missing")
			}
			if w.count(engine.SlotEngine, "", engine.EventSafetyRefusal) != 1 {
				t.Fatal("expected one safety refusal")
			}
			w.wantFailures()
		})
	}
}

func TestAnthropicN2MixedPoolDoesNotCool(t *testing.T) {
	first, firstCalls := anthropicServer(t, anthropicSample(t))
	const winner = `{"id":"two-answers","object":"chat.completion","model":"glm-5.3-flash","choices":[{"index":0,"message":{"role":"assistant","content":"first"},"finish_reason":"stop"},{"index":1,"message":{"role":"assistant","content":"second"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`
	second := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, body []byte) {
		if gjson.GetBytes(body, "n").Int() != 2 {
			t.Error("Chat upstream did not receive n=2")
		}
		jsonReply(w, http.StatusOK, winner)
	})
	w := newWorld(t, anthropicOptions(anthropicAccount("a1", first), account1("a2", second.base(), upKey)))
	got := w.call(request(false, `,"n":2`))
	if got.status != http.StatusOK || string(got.body) != winner || firstCalls.Load() != 0 || second.count() != 1 {
		t.Fatal("n=2 did not skip Messages and return both Chat choices")
	}
	if w.count(engine.SlotEngine, "", engine.EventTranslatorUnsupported) != 1 {
		t.Fatal("expected one unsupported-feature skip")
	}
	state := w.acct.Snapshot(time.Now())
	candidates, back := w.acct.Candidates(model, time.Now(), nil, nil)
	if len(state.Cooldowns) != 0 || len(candidates) != 2 || !back.IsZero() {
		t.Fatal("unsupported feature cooled an account or model")
	}
	got = w.call(request(false, anthropicTools+`,"n":1`))
	if got.status != http.StatusOK || firstCalls.Load() != 1 || second.count() != 1 || gjson.GetBytes(got.body, "choices.0.message.content").String() != "Hello!" {
		t.Fatal("Messages account was not reusable immediately after the skip")
	}
	w.wantFailures()
}

func TestAnthropicEmptyToolArguments(t *testing.T) {
	const prefix = "data: {\"type\":\"message_start\",\"message\":{\"id\":\"empty-tool\",\"model\":\"claude-sonnet-4-5\",\"usage\":{\"input_tokens\":3}}}\n\n" +
		"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tool_empty\",\"name\":\"get_weather\",\"input\":{}}}\n\n"
	const suffix = "data: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":2}}\n\n"
	const emptyDelta = "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"\"}}\n\n"
	for _, tc := range []struct{ name, deltas string }{
		{"no delta", ""},
		{"one empty delta", emptyDelta},
		{"multiple empty deltas", emptyDelta + emptyDelta + emptyDelta},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, stream := range []bool{false, true} {
				name := "whole"
				if stream {
					name = "stream"
				}
				t.Run(name, func(t *testing.T) {
					s, calls := anthropicServer(t, prefix+tc.deltas+suffix)
					w := newWorld(t, anthropicOptions(anthropicAccount("a1", s)))
					got := w.call(request(stream, anthropicTools))
					if got.status != http.StatusOK || calls.Load() != 1 {
						t.Fatal("empty tool call did not succeed once")
					}
					var args strings.Builder
					if stream {
						if !strings.HasSuffix(string(got.body), "data: [DONE]\n\n") {
							t.Fatal("stream did not finish successfully")
						}
						for _, frame := range frames(got.body) {
							data := strings.TrimSpace(strings.TrimPrefix(frame, "data: "))
							if data == "[DONE]" {
								continue
							}
							if gjson.Get(data, "error").Exists() {
								t.Fatal("tool call failed completion")
							}
							for _, tool := range gjson.Get(data, "choices.0.delta.tool_calls").Array() {
								args.WriteString(tool.Get("function.arguments").String())
							}
						}
					} else {
						args.WriteString(gjson.GetBytes(got.body, "choices.0.message.tool_calls.0.function.arguments").String())
						if gjson.GetBytes(got.body, "choices.0.finish_reason").String() != "tool_calls" {
							t.Error("tool finish reason lost")
						}
					}
					var parsed map[string]any
					if err := json.Unmarshal([]byte(args.String()), &parsed); err != nil || parsed == nil || len(parsed) != 0 || args.String() != "{}" {
						t.Error("empty arguments are not one JSON object")
					}
					wantTokens(t, w.settledOnce(), tokens{in: 3, out: 2})
					w.wantFailures()
				})
			}
		})
	}
}

func TestAnthropicClientToolDefaultStop(t *testing.T) {
	const prefix = "data: {\"type\":\"message_start\",\"message\":{\"id\":\"tool-stop\",\"model\":\"claude-sonnet-4-5\",\"usage\":{\"input_tokens\":3}}}\n\n" +
		"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tool_stop\",\"name\":\"get_weather\",\"input\":{\"city\":\"Paris\"}}}\n\n" +
		"data: {\"type\":\"content_block_stop\",\"index\":0}\n\n"
	for _, ending := range []struct{ name, body string }{
		{"end turn", "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n"},
		{"message stop", "data: {\"type\":\"message_stop\"}\n\n"},
	} {
		t.Run(ending.name, func(t *testing.T) {
			for _, streaming := range []bool{false, true} {
				name := "whole"
				if streaming {
					name = "stream"
				}
				t.Run(name, func(t *testing.T) {
					s, calls := anthropicServer(t, prefix+ending.body)
					w := newWorld(t, anthropicOptions(anthropicAccount("a1", s)))
					got := w.call(request(streaming, anthropicTools))
					if got.status != http.StatusOK || calls.Load() != 1 {
						t.Fatal("tool call did not succeed once")
					}
					var args, reason string
					if streaming {
						if !strings.HasSuffix(string(got.body), "data: [DONE]\n\n") {
							t.Fatal("tool stream did not finish")
						}
						for _, frame := range frames(got.body) {
							data := strings.TrimSpace(strings.TrimPrefix(frame, "data: "))
							if data == "[DONE]" {
								continue
							}
							if gjson.Get(data, "error").Exists() {
								t.Fatal("tool stream failed")
							}
							for _, tool := range gjson.Get(data, "choices.0.delta.tool_calls").Array() {
								args += tool.Get("function.arguments").String()
							}
							if raw := gjson.Get(data, "choices.0.finish_reason"); raw.Type == gjson.String {
								reason = raw.String()
							}
						}
					} else {
						args = gjson.GetBytes(got.body, "choices.0.message.tool_calls.0.function.arguments").String()
						reason = gjson.GetBytes(got.body, "choices.0.finish_reason").String()
					}
					if args != `{"city":"Paris"}` || reason != "tool_calls" {
						t.Error("complete client tool lost arguments or tool finish reason")
					}
					wantTokens(t, w.settledOnce(), tokens{in: 3})
					w.wantFailures()
				})
			}
		})
	}
}
