package chat_test

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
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
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/openairesponses"
	"github.com/iomgaa-ycz/godwit/plugins/observer/ledger"
	"github.com/iomgaa-ycz/godwit/plugins/policy/experiment"
	"github.com/iomgaa-ycz/godwit/plugins/policy/online"
	"github.com/iomgaa-ycz/godwit/plugins/translate/chatresponses"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/codex"
)

const respItem = `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Hello","annotations":[]}]}`

const respWhole = `{"id":"resp_1","object":"response","status":"completed","model":"gpt-test","output":[` + respItem + `],"usage":{"input_tokens":23,"input_tokens_details":{"cached_tokens":7},"output_tokens":9,"output_tokens_details":{"reasoning_tokens":4},"total_tokens":32}}`

var respFrames = []string{
	`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","status":"in_progress","model":"gpt-test","output":[]}}`,
	`{"type":"response.in_progress","sequence_number":1,"response":{"id":"resp_1","object":"response","status":"in_progress","model":"gpt-test","output":[]}}`,
	`{"type":"response.output_item.added","sequence_number":2,"output_index":0,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}}`,
	`{"type":"response.content_part.added","sequence_number":3,"item_id":"msg_1","output_index":0,"content_index":0,"part":{"type":"output_text","text":"","annotations":[]}}`,
	`{"type":"response.output_text.delta","sequence_number":4,"item_id":"msg_1","output_index":0,"content_index":0,"delta":"Hello"}`,
	`{"type":"response.output_text.done","sequence_number":5,"item_id":"msg_1","output_index":0,"content_index":0,"text":"Hello"}`,
	`{"type":"response.output_item.done","sequence_number":6,"output_index":0,"item":` + respItem + `}`,
	`{"type":"response.completed","sequence_number":7,"response":` + respWhole + `}`,
}

var codexHeaders = map[string]string{"Authorization": "Bearer " + callerKey}

func responsesAccount(t *testing.T, dir, id, base string) account.Account {
	t.Helper()
	cred := func(s string) contract.Credential {
		return contract.NewCredential([]byte(s + "-" + id + "-" + t.Name()))
	}
	rec := codexauth.Record{AccessToken: cred("access-e2e"), RefreshToken: cred("refresh-e2e"), IDToken: cred("id-e2e"), LastRefresh: time.Now().UTC(), AccountID: "chatgpt-" + id}
	seed, err := rec.AuthJSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, codexauth.Fingerprint(seed)+".token"), seed, 0o600); err != nil {
		t.Fatal(err)
	}
	return account.Account{
		ID: id, Adapter: codex.ID, Models: []string{model}, UpstreamNames: map[string]string{model: "gpt-test"},
		Credential: contract.NewCredential(seed), Settings: json.RawMessage(`{"base_url":` + strconv.Quote(base) + `}`), Proxy: "direct",
	}
}

func responsesUp(t *testing.T, h func(http.ResponseWriter, *http.Request)) *upstreamLog {
	t.Helper()
	return recordingUpstream(t, "/responses", h)
}

func replay(frames ...string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) { sse(w, sseJoin(frames...)) }
}

func responsesWorld(t *testing.T, o options, ups ...*upstreamLog) *world {
	t.Helper()
	return responsesWorldIn(t, t.TempDir(), o, ups...)
}

func responsesWorldIn(t *testing.T, dir string, o options, ups ...*upstreamLog) *world {
	t.Helper()
	for i, up := range ups {
		o.accounts = append(o.accounts, responsesAccount(t, dir, "r"+strconv.Itoa(i+1), up.srv.URL))
	}
	o.enabled = append(o.enabled, openairesponses.ID, codex.ID)
	o.pluginConfig = maps.Clone(o.pluginConfig)
	if o.pluginConfig == nil {
		o.pluginConfig = map[string]json.RawMessage{}
	}
	o.pluginConfig[codex.ID] = json.RawMessage(`{"dir":` + strconv.Quote(dir) + `}`)
	return newWorld(t, o)
}

func responsesBody(stream bool, extra string) string {
	return `{"model":"` + model + `","instructions":"You are a coding agent.","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],"include":["reasoning.encrypted_content"],"stream":` + strconv.FormatBool(stream) + extra + `}`
}

func (w *world) responses(stream bool, hdr map[string]string) reply {
	w.t.Helper()
	return w.send(openairesponses.Path, responsesBody(stream, ""), hdr)
}

func respPost(w *world, body string, hdr map[string]string) reply {
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, w.srv.URL+openairesponses.Path, strings.NewReader(body))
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

func lastCall(w *world) *contract.CallRecord {
	var call *contract.CallRecord
	for _, r := range w.records() {
		if r.Call != nil {
			call = r.Call
		}
	}
	return call
}

func respTail(b []byte, prefix string) string {
	if s, ok := strings.CutPrefix(string(b), prefix); ok {
		return s
	}
	return "<prefix differs>" + string(b)
}

func failedFrame(t *testing.T, b []byte, prefix, want string) {
	t.Helper()
	data, ok := strings.CutPrefix(respTail(b, prefix), "event: response.failed\ndata: ")
	if !ok || !strings.HasSuffix(data, "\n\n") || strings.Count(data, "\n") != 2 {
		t.Fatalf("the stream must end with one response.failed frame, tail %q", respTail(b, prefix))
	}
	jsonEqual(t, []byte(strings.TrimSuffix(data, "\n\n")), want)
}

func TestResponsesPassthrough(t *testing.T) {
	for _, auth := range []string{"Authorization", contract.HeaderKey} {
		for _, stream := range []bool{true, false} {
			t.Run(auth+map[bool]string{true: "/stream", false: "/whole"}[stream], func(t *testing.T) {
				up := responsesUp(t, replay(respFrames...))
				w := responsesWorld(t, options{}, up)
				hdr := map[string]string{auth: callerKey, "Session_id": "sess-1", "X-Probe": "probe-1", "Openai-Beta": "responses=v1"}
				if auth == "Authorization" {
					hdr[auth] = "Bearer " + callerKey
				}
				got := w.responses(stream, hdr)
				switch {
				case got.status != 200:
					t.Fatalf("status %d body %s logs %s", got.status, got.body, w.logs.String())
				case stream && (string(got.body) != sseJoin(respFrames...) || got.header.Get("Content-Type") != "text/event-stream; charset=utf-8"):
					t.Fatalf("stream not passed through byte for byte\n got %q", got.body)
				case !stream && (string(got.body) != respWhole || got.header.Get("Content-Type") != "application/json"):
					t.Fatalf("whole reply %q %s", got.header.Get("Content-Type"), got.body)
				}
				heads, bodies := up.seen()
				h, b := heads[0], bodies[0]
				lines := strings.Join(headerLines(h), "|")
				if !strings.HasPrefix(h.Get("Authorization"), "Bearer access-e2e-r1-") || h.Get("Openai-Beta") != "responses=experimental" ||
					strings.Contains(lines, callerKey) || strings.Contains(lines, "probe-1") || strings.Contains(lines, "sess-1") {
					t.Fatalf("the upstream must see the account's login and none of the caller's headers: %v", headerLines(h))
				}
				if key := gjson.GetBytes(b, "prompt_cache_key").Str; key == "" || h.Get("Session-Id") != key || h.Get("Thread-Id") != key {
					t.Fatalf("session-id %q thread-id %q, prompt_cache_key %q", h.Get("Session-Id"), h.Get("Thread-Id"), key)
				}
				if gjson.GetBytes(b, "model").Str != "gpt-test" || gjson.GetBytes(b, "stream").Raw != "true" || gjson.GetBytes(b, "store").Raw != "false" ||
					gjson.GetBytes(b, "instructions").Str != "You are a coding agent." || gjson.GetBytes(b, "input").Raw != gjson.Get(responsesBody(true, ""), "input").Raw {
					t.Fatalf("upstream body %s", b)
				}
				wantTokens(t, w.settledOnce(), tokens{in: 16, out: 9, cacheRead: 7})
				w.wantFailures()
				if c := lastCall(w); c == nil || c.Protocol != openairesponses.Protocol || c.Ingress != openairesponses.ID || c.CallKind != "chat" || c.Stream != stream || c.Session != "sess-1" {
					t.Fatalf("call record %+v", c)
				}
			})
		}
	}
}

func TestResponsesForwardedFields(t *testing.T) {
	up := responsesUp(t, replay(respFrames...))
	w := responsesWorld(t, options{}, up)
	for _, tc := range []struct{ name, body, want string }{
		{
			"top level",
			`{"model":"` + model + `","instructions":null,"input":"hi","stream":false,"store":true,"max_output_tokens":100,"max_completion_tokens":100,"temperature":0.2,"top_p":0.9,"user":"u-1","safety_identifier":"s-1",` +
				`"previous_response_id":"","prompt_cache_options":{"ttl":"24h"},"prompt_cache_retention":"24h","truncation":"auto","context_management":[{"type":"compaction"}],` +
				`"stream_options":{"include_obfuscation":false,"reasoning_summary_delivery":"inline"},"service_tier":"flex","conversation":null,"background":false,` +
				`"include":["reasoning.encrypted_content"],"reasoning":{"effort":"high"},"prompt_cache_key":"pk-1","tools":[{"type":"web_search_preview"}],"parallel_tool_calls":true}`,
			`{"model":"gpt-test","instructions":"","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],"stream":true,"store":false,` +
				`"stream_options":{"reasoning_summary_delivery":"inline"},"include":["reasoning.encrypted_content"],"reasoning":{"effort":"high"},"prompt_cache_key":"pk-1","tools":[{"type":"web_search"}],"parallel_tool_calls":true}`,
		},
		{
			"input items",
			`{"model":"` + model + `","input":[{"type":"item_reference","id":"msg_0"},{"type":"message","id":"msg_1","role":"system","content":[{"type":"input_text","text":"rules","prompt_cache_breakpoint":{"type":"ephemeral"}}]},` +
				`{"type":"function_call","id":"fc_1","call_id":"c1","name":"now","arguments":" "},{"type":"function_call_output","id":"fo_1","call_id":"c1","output":"12:00"},{"type":"function_call_output","id":"fo_2","output":"late"}],"prompt_cache_key":"pk-2","stream":true}`,
			`{"model":"gpt-test","input":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"rules"}]},{"type":"function_call","call_id":"c1","name":"now","arguments":"{}"},` +
				`{"type":"function_call_output","call_id":"c1","output":"12:00"},{"type":"function_call_output","id":"fo_2","output":"late"}],"prompt_cache_key":"pk-2","stream":true,"store":false,"instructions":""}`,
		},
	} {
		got := w.send(openairesponses.Path, tc.body, codexHeaders)
		heads, bodies := up.seen()
		if got.status != 200 || string(bodies[len(bodies)-1]) != tc.want || heads[len(heads)-1].Get("Session-Id") != gjson.Get(tc.want, "prompt_cache_key").Str {
			t.Fatalf("%s: status %d, upstream body\n got %s\nwant %s", tc.name, got.status, bodies[len(bodies)-1], tc.want)
		}
	}
	for _, tc := range []struct {
		tier string
		kept bool
	}{{`"priority"`, true}, {`"ultrafast"`, true}, {`"auto"`, false}, {`"default"`, false}, {`"PRIORITY"`, false}, {`null`, false}, {`1`, false}} {
		got := w.send(openairesponses.Path, responsesBody(true, `,"service_tier":`+tc.tier), codexHeaders)
		_, bodies := up.seen()
		if v := gjson.GetBytes(bodies[len(bodies)-1], "service_tier"); got.status != 200 || v.Exists() != tc.kept || tc.kept && v.Raw != tc.tier {
			t.Errorf("service_tier %s reached the upstream as %q (status %d)", tc.tier, v.Raw, got.status)
		}
	}
}

func TestResponsesRefusesServerState(t *testing.T) {
	w := responsesWorld(t, options{}, responsesUp(t, func(http.ResponseWriter, *http.Request) { t.Error("a refused request reached the upstream") }))
	for _, tc := range []struct{ extra, field string }{
		{`,"previous_response_id":"resp_0"`, "previous_response_id"},
		{`,"conversation":{"id":"conv_1"}`, "conversation"},
		{`,"background":true`, "background"},
		{`,"background":true,"conversation":"conv_1","previous_response_id":"resp_0"`, "previous_response_id"},
	} {
		for _, stream := range []bool{true, false} {
			got := w.send(openairesponses.Path, responsesBody(stream, tc.extra), codexHeaders)
			if got.status != 400 {
				t.Fatalf("%s: status %d %s", tc.extra, got.status, got.body)
			}
			jsonEqual(t, got.body, `{"error":{"message":"`+tc.field+` is not supported: Godwit keeps no response state, so send the whole conversation in input","type":"invalid_request_error","code":"unsupported_parameter"}}`)
		}
	}
	var calls []*contract.CallRecord
	for _, r := range w.records() {
		if r.Call != nil {
			calls = append(calls, r.Call)
		}
	}
	if len(calls) != 8 || slices.ContainsFunc(calls, func(c *contract.CallRecord) bool {
		return len(c.Attempts) != 0 || c.Protocol != openairesponses.Protocol
	}) {
		t.Fatalf("%d call records: %+v", len(calls), calls)
	}
}

func TestResponsesSwitchBeforeFirstToken(t *testing.T) {
	var n atomic.Int32
	handler := func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			replay(respFrames[0], respFrames[1], `{"type":"response.failed","sequence_number":2,"response":{"id":"resp_0","status":"failed","error":{"code":"server_error","message":"boom"},"usage":{"input_tokens":50,"input_tokens_details":{"cached_tokens":0},"output_tokens":40,"total_tokens":90}}}`)(w, r)
			return
		}
		replay(respFrames...)(w, r)
	}
	w := responsesWorld(t, options{}, responsesUp(t, handler), responsesUp(t, handler))
	if got := w.responses(true, codexHeaders); got.status != 200 || string(got.body) != sseJoin(respFrames...) || n.Load() != 2 {
		t.Fatalf("status %d after %d upstream calls: the client must see only the second account's frames\n%s", got.status, n.Load(), got.body)
	}
	w.wantFailures()
	wantTokens(t, w.settledOnce(), tokens{in: 16, out: 9, cacheRead: 7})
}

func TestResponsesErrorInStream(t *testing.T) {
	head := respFrames[:5]
	use := `"usage":{"input_tokens":23,"input_tokens_details":{"cached_tokens":7},"output_tokens":9}`
	rejected := `{"type":"response.failed","sequence_number":5,"response":{"id":"resp_1","status":"failed","error":{"status":400,"code":"invalid_prompt","message":"bad prompt"},` + use + `}}`
	exhausted := `{"type":"response.failed","sequence_number":5,"response":{"status":"failed","error":{"code":"no_sources","message":"no account can serve this model now"}}}`
	for _, tc := range []struct {
		name, last, want string
		verbatim, used   bool
	}{
		{"upstream response.failed", rejected, rejected, true, true},
		{"retryable response.failed", `{"type":"response.failed","sequence_number":5,"response":{"id":"resp_1","status":"failed","error":{"code":"server_error","message":"boom"},` + use + `}}`, exhausted, false, true},
		{"error frame", `{"type":"error","sequence_number":5,"code":"invalid_prompt","message":"bad prompt","param":null}`, `{"type":"response.failed","sequence_number":5,"response":{"status":"failed","error":{"code":"invalid_prompt","message":"bad prompt"}}}`, false, false},
		{"cut", "", exhausted, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames := slices.Clone(head)
			if tc.last != "" {
				frames = append(frames, tc.last)
			}
			up := responsesUp(t, replay(frames...))
			w := responsesWorld(t, options{}, up)
			got := w.responses(true, codexHeaders)
			if got.status != 200 || up.calls() != 1 || strings.Contains(w.logs.String(), "ingress write failed") {
				t.Fatalf("status %d after %d upstream calls, logs %s", got.status, up.calls(), w.logs.String())
			}
			if tc.verbatim && string(got.body) != sseJoin(append(slices.Clone(head), tc.want)...) {
				t.Fatalf("the upstream's response.failed frame must reach the caller as it came, tail %q", respTail(got.body, sseJoin(head...)))
			}
			failedFrame(t, got.body, sseJoin(head...), tc.want)
			if tc.used {
				wantTokens(t, w.settledOnce(), tokens{in: 16, out: 9, cacheRead: 7})
			}
		})
	}
}

func TestResponsesTerminals(t *testing.T) {
	incomplete := `{"type":"response.incomplete","sequence_number":5,"response":{"id":"resp_1","object":"response","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"model":"gpt-test","output":[{"id":"msg_1","type":"message","status":"incomplete","role":"assistant","content":[{"type":"output_text","text":"Hel","annotations":[]}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}}`
	empty := `{"type":"response.completed","sequence_number":7,"response":` + strings.Replace(respWhole, respItem, "", 1) + `}`
	for _, tc := range []struct {
		name   string
		frames []string
		whole  string
	}{
		{"incomplete", append(slices.Clone(respFrames[:5]), incomplete), gjson.Get(incomplete, "response").Raw},
		{"completed with an empty output", append(slices.Clone(respFrames[:7]), empty), respWhole},
	} {
		for _, stream := range []bool{true, false} {
			t.Run(tc.name+map[bool]string{true: "/stream", false: "/whole"}[stream], func(t *testing.T) {
				got := responsesWorld(t, options{}, responsesUp(t, replay(tc.frames...))).responses(stream, codexHeaders)
				want := map[bool]string{true: sseJoin(tc.frames...), false: tc.whole}[stream]
				if got.status != 200 || string(got.body) != want {
					t.Fatalf("status %d\n got %s\nwant %s", got.status, got.body, want)
				}
			})
		}
	}
	t.Run("no terminal frame/whole", func(t *testing.T) {
		up := responsesUp(t, replay(respFrames[:7]...))
		got := responsesWorld(t, options{}, up).responses(false, codexHeaders)
		if got.status != 503 {
			t.Fatalf("status %d body %s: a stream cut before its terminal frame must not look like a success", got.status, got.body)
		}
		jsonEqual(t, got.body, `{"error":{"message":"retry budget exhausted","type":"server_error","code":"retry_exhausted"}}`)
	})
}

func TestResponsesOnlyOtherProtocolIsNotFound(t *testing.T) {
	w := responsesWorld(t, options{accounts: []account.Account{account1("c1", neverCalled(t, "openai-compat").base(), upKey)}})
	got := w.responses(true, codexHeaders)
	if got.status != 404 {
		t.Fatalf("status %d: %s", got.status, got.body)
	}
	jsonEqual(t, got.body, `{"error":{"message":"model \"`+model+`\" is not served by this gateway","type":"invalid_request_error","code":"model_not_found"}}`)
	if c := lastCall(w); c == nil || len(c.Skips) != 0 || len(c.Attempts) != 0 || w.count(engine.SlotEngine, "", engine.EventTranslatorMissing) != 0 {
		t.Fatalf("call record %+v", c)
	}
}

func TestNoTranslatorFromResponses(t *testing.T) {
	var translators []string
	for _, m := range contract.Registered() {
		if slices.Contains(m.Slots, "translator") {
			translators = append(translators, m.ID)
		}
	}
	w := responsesWorld(t, options{enabled: translators})
	set, done := w.rt.Acquire()
	defer done()
	if _, ok := set.Translator(openaichat.Protocol, openairesponses.Protocol); !ok {
		t.Fatalf("the translator lookup finds nothing among %v", translators)
	}
	targets := []string{"", "openai-chat", "anthropic-messages", "openai-responses", "typesafe-systemone"}
	for _, to := range set.UpstreamProtocols() {
		targets = append(targets, to)
	}
	for _, to := range targets {
		if _, ok := set.Translator(openairesponses.Protocol, to); ok {
			t.Errorf("a translator from %s to %q is in the plugin set", openairesponses.Protocol, to)
		}
	}
}

func TestResponsesRoutesAndSession(t *testing.T) {
	up := responsesUp(t, replay(respFrames...))
	w := responsesWorld(t, options{}, up)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodPost, "/v1/responses/compact", 404},
		{http.MethodGet, "/v1/responses/resp_1", 404},
		{http.MethodPost, "/v1/responses/resp_1/cancel", 404},
		{http.MethodGet, openairesponses.Path, 404},
		{http.MethodGet, openaichat.Path, 404},
	} {
		if got := w.exchange(tc.method, tc.path, strings.NewReader(responsesBody(false, "")), codexHeaders); got.status != tc.status || up.calls() != 0 {
			t.Errorf("%s %s: %d after %d upstream calls, want %d", tc.method, tc.path, got.status, up.calls(), tc.status)
		}
	}
	if got := w.responses(true, map[string]string{"Authorization": "Bearer " + callerKey, "Session-Id": "codex-sess-1"}); got.status != 200 {
		t.Fatalf("status %d %s", got.status, got.body)
	}
	if c := lastCall(w); c == nil || c.Session != "codex-sess-1" {
		t.Fatalf("call record %+v", c)
	}
}

func TestResponsesAfterKeepalive(t *testing.T) {
	const rejected = `{"error":{"message":"Unsupported parameter: truncation","type":"invalid_request_error","param":"truncation","code":"unsupported_parameter"}}`
	root := t.TempDir()
	late := func(t *testing.T, h func(http.ResponseWriter, *http.Request)) *world {
		t.Parallel()
		dir := filepath.Join(root, strings.ReplaceAll(t.Name(), "/", "_"))
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		return responsesWorldIn(t, dir, options{}, responsesUp(t, func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(16 * time.Second)
			h(w, r)
		}))
	}
	refuse := func(w http.ResponseWriter, _ *http.Request) { jsonReply(w, http.StatusBadRequest, rejected) }
	t.Run("frames", func(t *testing.T) {
		if got := late(t, replay(respFrames...)).responses(true, codexHeaders); got.status != 200 || string(got.body) != ": keepalive\n"+sseJoin(respFrames...) {
			t.Fatalf("keepalive\n got %q", got.body)
		}
	})
	t.Run("400/stream", func(t *testing.T) {
		got := late(t, refuse).responses(true, codexHeaders)
		if got.status != 200 {
			t.Fatalf("status %d %s", got.status, got.body)
		}
		failedFrame(t, got.body, ": keepalive\n", `{"type":"response.failed","sequence_number":0,"response":{"status":"failed","error":{"code":"unsupported_parameter","message":"Unsupported parameter: truncation"}}}`)
	})
	t.Run("400/whole", func(t *testing.T) {
		if got := late(t, refuse).responses(false, codexHeaders); got.status != 400 || string(got.body) != rejected {
			t.Fatalf("status %d body %q: a non-streaming caller gets no keepalive and the upstream 400 as it came", got.status, got.body)
		}
	})
}

func TestResponsesUpstreamErrors(t *testing.T) {
	for _, body := range []string{
		`{"detail":"Unsupported parameter: top_p"}`,
		`{"code":null,"message":"Codex: Unsupported parameter: prompt_cache_retention","param":null,"type":"invalid_request_error"}`,
		`{"error":{"message":"Unsupported parameter: truncation","type":"invalid_request_error","param":"truncation","code":"unsupported_parameter"}}`,
	} {
		for _, stream := range []bool{true, false} {
			up := responsesUp(t, func(w http.ResponseWriter, _ *http.Request) { jsonReply(w, http.StatusBadRequest, body) })
			if got := responsesWorld(t, options{}, up).responses(stream, codexHeaders); got.status != 400 || string(got.body) != body || got.header.Get("Content-Type") != "application/json" {
				t.Fatalf("stream=%v: the upstream 400 must reach the caller unchanged: %d %s", stream, got.status, got.body)
			}
		}
	}
	up := responsesUp(t, func(w http.ResponseWriter, _ *http.Request) {
		jsonReply(w, http.StatusInternalServerError, `{"error":{"message":"boom","type":"server_error"}}`)
	})
	got := responsesWorld(t, options{}, up).responses(false, codexHeaders)
	if got.status != 503 || up.calls() < 2 {
		t.Fatalf("a retryable upstream error: %d after %d upstream calls %s", got.status, up.calls(), got.body)
	}
	jsonEqual(t, got.body, `{"error":{"message":"retry budget exhausted","type":"server_error","code":"retry_exhausted"}}`)
}

func TestResponsesNoContinuation(t *testing.T) {
	half := "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"sequence_number\":5,\"item_id\":\"msg_1\",\"del"
	up := responsesUp(t, func(w http.ResponseWriter, _ *http.Request) { sse(w, sseJoin(respFrames[:5]...)+half) })
	w := responsesWorld(t, options{}, up)
	got := w.responses(true, codexHeaders)
	if got.status != 200 || up.calls() != 1 {
		t.Fatalf("a stream cut after release: %d after %d upstream calls", got.status, up.calls())
	}
	failedFrame(t, got.body, sseJoin(respFrames[:5]...), `{"type":"response.failed","sequence_number":5,"response":{"status":"failed","error":{"code":"no_sources","message":"no account can serve this model now"}}}`)
	var n atomic.Int32
	handler := func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			replay(respFrames[0], `{"type":"response.completed","sequence_number":1,"response":{"id":"resp_0","object":"response","status":"completed","output":[],"usage":{"input_tokens":5,"output_tokens":0}}}`)(w, r)
			return
		}
		replay(respFrames...)(w, r)
	}
	a, b := responsesUp(t, handler), responsesUp(t, handler)
	if got := responsesWorld(t, options{}, a, b).responses(true, codexHeaders); got.status != 200 || string(got.body) != sseJoin(respFrames...) || a.calls() != 1 || b.calls() != 1 {
		t.Fatalf("an empty reply: %d after %d+%d upstream calls\n%s", got.status, a.calls(), b.calls(), got.body)
	}
}

func TestResponsesFrameShapes(t *testing.T) {
	t.Run("multi-line data", func(t *testing.T) {
		multi := "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"sequence_number\":4,\ndata: \"item_id\":\"msg_1\",\"output_index\":0,\"content_index\":0,\"delta\":\"Hello\"}\n\n"
		up := responsesUp(t, func(w http.ResponseWriter, _ *http.Request) {
			sse(w, sseJoin(respFrames[:4]...)+multi+sseJoin(respFrames[5:]...))
		})
		got := responsesWorld(t, options{}, up).responses(true, codexHeaders)
		evs := sseParse(t, got.body)
		if got.status != 200 || len(evs) != len(respFrames) || slices.ContainsFunc(evs, func(e sseEvent) bool { return !gjson.Valid(e.data) }) || !strings.Contains(string(got.body), "\ndata: \"item_id\":\"msg_1\"") {
			t.Fatalf("status %d, events %q", got.status, evs)
		}
	})
	frames := make([]string, len(respFrames))
	for i, f := range respFrames {
		frames[i] = strings.ReplaceAll(f, "Hello", "你好🙂")
	}
	crlf := strings.ReplaceAll(sseJoin(frames...), "\n", "\r\n")
	for _, stream := range []bool{true, false} {
		t.Run(map[bool]string{true: "crlf bytes/stream", false: "crlf bytes/whole"}[stream], func(t *testing.T) {
			up := responsesUp(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				for i := range len(crlf) {
					_, _ = w.Write([]byte{crlf[i]})
					w.(http.Flusher).Flush()
				}
			})
			got := responsesWorld(t, options{}, up).responses(stream, codexHeaders)
			want := map[bool]string{true: sseJoin(frames...), false: strings.ReplaceAll(respWhole, "Hello", "你好🙂")}[stream]
			if got.status != 200 || string(got.body) != want {
				t.Fatalf("status %d\n got %q\nwant %q", got.status, got.body, want)
			}
		})
	}
}

func TestResponsesFramesArriveAsWritten(t *testing.T) {
	read := make(chan struct{})
	up := responsesUp(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w, sseJoin(respFrames[:5]...))
		select {
		case <-read:
		case <-r.Context().Done():
			return
		case <-time.After(10 * time.Second):
			t.Error("the first delta stayed in the gateway while the upstream held the rest")
			return
		}
		writeFrames(w, sseJoin(respFrames[5:]...))
	})
	w := responsesWorld(t, options{}, up)
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, w.srv.URL+openairesponses.Path, strings.NewReader(responsesBody(true, "")))
	req.Header.Set("Authorization", "Bearer "+callerKey)
	res, err := w.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			t.Error(err)
		}
	}()
	r := bufio.NewReader(res.Body)
	head := readUntil(t, r, `"type":"response.output_text.delta"`)
	close(read)
	rest, err := io.ReadAll(r)
	if err != nil || head+string(rest) != sseJoin(respFrames...) {
		t.Fatalf("read %v\n%s%s", err, head, rest)
	}
}

func TestResponsesSharedCooldown(t *testing.T) {
	limited := func(n *atomic.Int32, gate <-chan struct{}) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) {
			n.Add(1)
			if gate != nil {
				<-gate
			}
			w.Header().Set("Retry-After", "30")
			jsonReply(w, http.StatusTooManyRequests, `{"error":{"type":"rate_limit_exceeded","message":"slow down"}}`)
		}
	}
	t.Run("chat then responses", func(t *testing.T) {
		var n atomic.Int32
		w := responsesWorld(t, options{enabled: []string{chatresponses.ID}}, responsesUp(t, limited(&n, nil)))
		if got := w.call(request(false, "")); n.Load() != 1 || got.status < 400 {
			t.Fatalf("chat call: status %d, %d upstream requests", got.status, n.Load())
		}
		if got := w.responses(true, codexHeaders); n.Load() != 1 || got.status != 503 || got.header.Get("Retry-After") == "" || gjson.GetBytes(got.body, "error.code").Str != "no_sources" {
			t.Fatalf("the Responses call must see the account cooling down: status %d, %d upstream requests, %s", got.status, n.Load(), got.body)
		}
	})
	t.Run("one batch of 429", func(t *testing.T) {
		var n atomic.Int32
		gate := make(chan struct{})
		w := responsesWorld(t, options{}, responsesUp(t, limited(&n, gate)))
		got := make([]reply, 2)
		var wg sync.WaitGroup
		for i := range got {
			wg.Go(func() { got[i] = respPost(w, responsesBody(true, ""), codexHeaders) })
		}
		for end := time.Now().Add(10 * time.Second); n.Load() < 2 && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		close(gate)
		wg.Wait()
		cooling := w.acct.Snapshot(time.Now()).Cooldowns
		if got[0].status != 503 || got[1].status != 503 || n.Load() != 2 || len(cooling) != 1 || cooling[0].AccountID != "r1" || !cooling[0].RateLimit || cooling[0].RateCount != 1 {
			t.Fatalf("statuses %d %d after %d upstream requests, cooldowns %+v", got[0].status, got[1].status, n.Load(), cooling)
		}
	})
}

func TestResponsesMixedPoolWaitsLikePurePool(t *testing.T) {
	run := func(mixed bool) (int, int, string) {
		var n atomic.Int32
		up := responsesUp(t, func(w http.ResponseWriter, r *http.Request) {
			if n.Add(1) == 1 {
				w.Header().Set("Retry-After", "2")
				jsonReply(w, http.StatusTooManyRequests, `{"error":{"type":"rate_limit_exceeded","message":"slow down"}}`)
				return
			}
			replay(respFrames...)(w, r)
		})
		var o options
		if mixed {
			o.accounts = []account.Account{account1("c1", neverCalled(t, "openai-compat").base(), upKey)}
		}
		got := responsesWorld(t, o, up).responses(true, codexHeaders)
		return got.status, int(n.Load()), got.header.Get("Retry-After")
	}
	ps, pn, pr := run(false)
	ms, mn, mr := run(true)
	if ps != ms || pn != mn || pr != mr || ps != 503 || pn != 1 || pr == "" {
		t.Fatalf("pure %d/%d/%q, mixed %d/%d/%q", ps, pn, pr, ms, mn, mr)
	}
}

func TestResponsesDuplicateTopLevelKeysRefusedOnce(t *testing.T) {
	for _, tc := range []struct {
		mode     string
		rejected int
	}{{"", 1}, {online.ID, 1}, {experiment.ID, 15}} {
		t.Run(cmp.Or(tc.mode, "standard"), func(t *testing.T) {
			up := responsesUp(t, func(w http.ResponseWriter, _ *http.Request) {
				jsonReply(w, http.StatusBadRequest, `{"detail":"Unsupported parameter: top_p"}`)
			})
			w := responsesWorld(t, options{enabled: []string{online.ID, experiment.ID}}, up)
			hdr := maps.Clone(codexHeaders)
			if tc.mode != "" {
				hdr[contract.HeaderPolicy] = tc.mode
			}
			if got := w.responses(false, hdr); got.status != 400 || up.calls() != tc.rejected {
				t.Fatalf("control: an upstream 400 ends with %d after %d upstream requests, want %d", got.status, up.calls(), tc.rejected)
			}
			for key, body := range map[string]string{
				"temperature": `{"model":"` + model + `","input":"hi","temperature":1,"stream":false,"temperature":0}`,
				"store":       `{"model":"` + model + `","input":"hi","store":false,"st\u006fre":true}`,
			} {
				got := w.send(openairesponses.Path, body, hdr)
				if got.status != 400 || up.calls() != tc.rejected {
					t.Fatalf("%s twice: status %d, %d upstream requests", key, got.status, up.calls())
				}
				jsonEqual(t, got.body, `{"error":{"message":"not a Responses request: the top-level key \"`+key+`\" appears more than once","type":"invalid_request_error"}}`)
			}
			if c := lastCall(w); c == nil || len(c.Attempts) != 0 || c.Model != "" {
				t.Fatalf("call record %+v", c)
			}
		})
	}
}

func TestResponsesProjectSettings(t *testing.T) {
	a, b := responsesUp(t, replay(respFrames...)), responsesUp(t, replay(respFrames...))
	deadline := 90 * time.Second
	w := responsesWorld(t, options{
		accounts: []account.Account{account1("c1", neverCalled(t, "openai-compat").base(), upKey)},
		enabled:  []string{online.ID},
		authCfg:  `{"no_project":"reject","keys":[{"id":"test-identity","key":"fake-test-caller","projects":["eval","lab","slow","listed","other"]}]}`,
		eng: engine.Options{Projects: map[string]engine.Project{
			"lab": {Models: []string{"else"}}, "slow": {Policy: online.ID, Deadline: &deadline},
			"listed": {Accounts: []string{"r2"}}, "other": {Accounts: []string{"c1"}},
		}},
	}, a, b)
	as := func(project string) map[string]string {
		h := map[string]string{"Authorization": "Bearer fake-test-caller"}
		if project != "" {
			h[contract.HeaderProject] = project
		}
		return h
	}
	r := w.responses(true, as(""))
	if r.status != 400 {
		t.Fatalf("project_required: %d %s", r.status, r.body)
	}
	jsonEqual(t, r.body, `{"error":{"message":"this key must name a project in X-Godwit-Project","type":"invalid_request_error","code":"project_required"}}`)
	if r = w.responses(true, as("lab")); r.status != 403 || gjson.GetBytes(r.body, "error.code").Str != "model_not_allowed" || gjson.GetBytes(r.body, "error.type").Str != "permission_error" {
		t.Fatalf("model_not_allowed: %d %s", r.status, r.body)
	}
	if r = w.responses(true, as("eval")); r.status != 200 || r.header.Get("X-Godwit-Project") != "eval" || string(r.body) != sseJoin(respFrames...) {
		t.Fatalf("named project: %d %v", r.status, r.header)
	}
	before, listed := a.calls(), b.calls()
	for range 3 {
		if r = w.responses(false, as("listed")); r.status != 200 {
			t.Fatalf("listed: %d %s", r.status, r.body)
		}
	}
	if a.calls() != before || b.calls() != listed+3 {
		t.Fatalf("an account outside the project list was used: r1 %d→%d, r2 %d→%d", before, a.calls(), listed, b.calls())
	}
	list := w.get("/v1/models", map[string]string{"Authorization": "Bearer fake-test-caller", contract.HeaderProject: "other"})
	if list.status != 200 || gjson.GetBytes(list.body, `data.#(id=="`+model+`").id`).Str != model {
		t.Fatalf("model list of a project listing only the OpenAI-compatible account: %d %s", list.status, list.body)
	}
	if r = w.responses(true, as("other")); r.status != 404 || gjson.GetBytes(r.body, "error.code").Str != "model_not_found" {
		t.Fatalf("other: %d %s", r.status, r.body)
	}
	if r = w.responses(false, as("slow")); r.status != 200 {
		t.Fatalf("slow: %d %s", r.status, r.body)
	}
	if c := lastCall(w); c == nil || c.Project != "slow" || c.Policy != online.ID || c.PolicySource != contract.PolicyFromProject || c.Deadline != deadline || c.DeadlineSource != contract.DeadlineFromProject {
		t.Fatalf("project defaults: %+v", c)
	}
}

func TestResponsesProjectFull(t *testing.T) {
	entered, release := make(chan struct{}, 3), make(chan struct{})
	let := sync.OnceFunc(func() { close(release) })
	defer let()
	up := responsesUp(t, func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
		replay(respFrames...)(w, r)
	})
	w := responsesWorld(t, options{
		authCfg: `{"keys":[{"id":"test-identity","key":"fake-test-caller","projects":["eval"]}]}`,
		eng:     engine.Options{Projects: map[string]engine.Project{"eval": {Limits: admission.Limits{MaxConcurrency: 1, QueueLimit: 1}, Written: engine.LimitFields{MaxConcurrency: true, QueueLimit: true}}}},
	}, up)
	hdr := map[string]string{"Authorization": "Bearer fake-test-caller", contract.HeaderProject: "eval"}
	done := make(chan reply, 3)
	go func() { done <- respPost(w, responsesBody(true, ""), hdr) }()
	within(t, entered, "the first call reaching the upstream")
	for range 2 {
		go func() { done <- respPost(w, responsesBody(true, ""), hdr) }()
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
	jsonEqual(t, refused.body, `{"error":{"message":"project \"eval\" is at its concurrency limit and its queue is full","type":"rate_limit_error","code":"project_full"}}`)
}

func TestResponsesLedgerClassifies(t *testing.T) {
	up := responsesUp(t, replay(respFrames...))
	w := responsesWorld(t, options{
		enabled:      []string{chatresponses.ID, ledger.ID},
		pluginConfig: map[string]json.RawMessage{ledger.ID: json.RawMessage(`{"dir":` + strconv.Quote(t.TempDir()) + `}`)},
		authCfg:      `{"keys":[{"id":"test-identity","key":"fake-test-caller","projects":["lab"]}]}`,
		eng:          engine.Options{Projects: map[string]engine.Project{"lab": {Models: []string{"else"}}}},
	}, up)
	key := map[string]string{"Authorization": "Bearer fake-test-caller"}
	lab := map[string]string{"Authorization": "Bearer fake-test-caller", contract.HeaderProject: "lab"}
	for i, tc := range []struct {
		path, body string
		hdr        map[string]string
		status     int
	}{
		{openairesponses.Path, responsesBody(false, ""), key, 200},
		{openaichat.Path, request(false, ""), key, 200},
		{openairesponses.Path, `{"model":"` + model + `","input":"hi","model":"` + model + `"}`, key, 400},
		{openairesponses.Path, responsesBody(false, `,"background":true`), key, 400},
		{openairesponses.Path, responsesBody(false, ""), lab, 403},
		{openaichat.Path, request(false, ""), lab, 403},
	} {
		if got := w.send(tc.path, tc.body, tc.hdr); got.status != tc.status {
			t.Fatalf("call %d: %d %s, want %d", i, got.status, got.body, tc.status)
		}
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
	for end := time.Now().Add(10 * time.Second); len(calls) < 6 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		calls = ask(ledgerapi.Request{Kind: "calls", Limit: 10}).Calls
	}
	mine := ask(ledgerapi.Request{Kind: "calls", Limit: 10, Filter: ledgerapi.Filter{Ingress: openairesponses.ID, Outcome: string(contract.OutcomeSuccess)}}).Calls
	if len(calls) != 6 || len(mine) != 1 {
		t.Fatalf("%d calls in the ledger, %d successful ones from %s", len(calls), len(mine), openairesponses.ID)
	}
	if c := mine[0].Record.Call; c == nil || c.Protocol != openairesponses.Protocol || c.CallKind != "chat" || mine[0].Record.Usage["input_tokens"].Value != 16 {
		t.Fatalf("ledger record %+v", mine[0].Record)
	}
	refused := ask(ledgerapi.Request{Kind: "calls", Limit: 10, Filter: ledgerapi.Filter{Ingress: openairesponses.ID, Stop: string(contract.CallStopRefused)}}).Calls
	if len(refused) != 3 || slices.ContainsFunc(refused, func(s ledgerapi.Summary) bool {
		return s.Record.Call == nil || s.Record.Call.Protocol != openairesponses.Protocol
	}) {
		t.Fatalf("%d refused calls from %s: %+v", len(refused), openairesponses.ID, refused)
	}
	stats := ask(ledgerapi.Request{Kind: "stats", Dimension: "model", Filter: ledgerapi.Filter{Ingress: openairesponses.ID}}).Overall
	if stats.Calls != 4 || !maps.Equal(stats.Outcomes, map[string]int{string(contract.OutcomeSuccess): 1, string(contract.OutcomeRefused): 3}) ||
		!maps.Equal(stats.Codes, map[string]int{"unsupported_parameter": 1, "model_not_allowed": 1}) ||
		!maps.Equal(stats.Segments, map[string]int{ledgerapi.SegmentFirstTry: 1, ledgerapi.SegmentOther: 3, ledgerapi.SegmentRecovered: 0, ledgerapi.SegmentNotRecovered: 0, ledgerapi.SegmentUndetermined: 0}) {
		t.Fatalf("stats of %s: calls %d outcomes %v codes %v segments %v", openairesponses.ID, stats.Calls, stats.Outcomes, stats.Codes, stats.Segments)
	}
	if all := ask(ledgerapi.Request{Kind: "stats", Dimension: "model"}).Overall; all.Calls != 6 || !slices.Equal(all.UsageKinds["input_tokens"], []string{"chat"}) {
		t.Fatalf("stats %+v", all)
	}
}

func TestResponsesDirectKeyIsNeverServed(t *testing.T) {
	up := responsesUp(t, func(http.ResponseWriter, *http.Request) { t.Error("a caller-supplied key reached the upstream") })
	tpl := responsesAccount(t, t.TempDir(), templateID, up.srv.URL)
	tpl.Template, tpl.Credential = true, contract.Credential{}
	for _, tc := range []struct {
		name, want string
		tpl        account.Account
		status     int
	}{
		{"openai-compatible template", `{"error":{"message":"no account can serve this model now","type":"server_error","code":"no_sources"}}`, templateAccount(templateID, neverCalled(t, "template").base()), 503},
		{"codex template", `{"error":{"message":"codex does not accept caller-supplied keys","type":"invalid_request_error"}}`, tpl, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := responsesWorld(t, options{accounts: []account.Account{tc.tpl}, authCfg: byokAuthConfig, eng: engine.Options{AllowDirectKeys: true}})
			got := w.send(openairesponses.Path, responsesBody(false, ""), byokHeaders())
			if got.status != tc.status {
				t.Fatalf("status %d %s", got.status, got.body)
			}
			jsonEqual(t, got.body, tc.want)
		})
	}
}
