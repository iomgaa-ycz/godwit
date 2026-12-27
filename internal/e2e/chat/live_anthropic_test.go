//go:build live

package chat_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	chatkind "github.com/iomgaa-ycz/godwit/plugins/kind/chat"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/anthropic"
)

const (
	envAnthropicBaseURL    = "GODWIT_LIVE_GLM_ANTHROPIC_BASE_URL"
	envAnthropicAuthHeader = "GODWIT_LIVE_GLM_ANTHROPIC_AUTH_HEADER"
)

func TestLiveGLMAnthropicStream(t *testing.T) {
	runLiveAnthropic(t, true, "", false)
}

func TestLiveGLMAnthropicNonStream(t *testing.T) {
	runLiveAnthropic(t, false, "", false)
}

func TestLiveGLMAnthropicTool(t *testing.T) {
	runLiveAnthropic(t, true, "", true)
}

func TestLiveGLMAnthropicHigh(t *testing.T) {
	runLiveAnthropic(t, true, "high", false)
}

func TestLiveGLMAnthropicCache(t *testing.T) {
	runLiveAnthropic(t, true, "", false)
}

func TestLiveGLMAnthropicNone(t *testing.T) {
	runLiveAnthropic(t, true, "none", false)
}

func runLiveAnthropic(t *testing.T, stream bool, effort string, tool bool) {
	t.Helper()
	env := dotenv(t, envAnthropicBaseURL, envKey, envModel)
	key, liveModel := env[envKey], env[envModel]
	base := strings.TrimRight(env[envAnthropicBaseURL], "/")
	for _, suffix := range []string{"/v1/messages", "/v1"} {
		if root, ok := strings.CutSuffix(base, suffix); ok {
			base = root
			break
		}
	}
	endpoint, err := url.Parse(base + "/v1/messages")
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		t.Fatalf("%s must be an HTTPS Messages base without user info, query or fragment", envAnthropicBaseURL)
	}
	client := httpsend.NewClient()
	t.Cleanup(client.CloseIdleConnections)
	auth := env[envAnthropicAuthHeader]
	wantKey, wantBearer := true, true
	switch auth {
	case "", "both":
	case "x-api-key":
		wantBearer = false
	case "bearer":
		wantKey = false
	default:
		t.Fatalf("%s must be empty, both, x-api-key or bearer", envAnthropicAuthHeader)
	}
	host := strings.ToLower(endpoint.Hostname())
	if host == "anthropic.com" || strings.HasSuffix(host, ".anthropic.com") {
		wantKey, wantBearer = true, false
		auth = "x-api-key"
	}
	o := &liveMessagesTransport{inner: client.Transport, endpoint: endpoint, key: key, wantKey: wantKey, wantBearer: wantBearer}
	proxy := httptest.NewServer(o)
	defer proxy.Close()
	settings, err := json.Marshal(map[string]string{"base_url": proxy.URL, "auth_header": auth})
	if err != nil {
		t.Fatal("encode live Messages settings failed")
	}
	opts := anthropicOptions(account.Account{
		ID: "glm-messages-live", Adapter: anthropic.Name, Models: []string{liveModel},
		Credential: contract.NewCredential([]byte(key)), Settings: settings,
	})

	one, zero := contract.Limit(1), contract.Limit(0)
	stop := &contract.FailureRule{MaxFailures: 1}
	opts.eng = engine.Options{
		Models: map[string]engine.ModelPolicy{liveModel: {Policy: "live-single"}},
		Policies: map[string]engine.PolicyDefinition{"live-single": {Base: contract.StandardPolicy, Table: contract.PolicyTable{
			MaxRounds: &one, RetryBudget: &zero, Pushback: stop, Unreached: stop,
			Transient: stop, SourceDead: stop, RequestRejected: stop,
		}}},
	}
	w := newWorld(t, opts)
	defer func() {
		w.finish()
		count := strings.Count(w.logs.String(), key)
		t.Logf("upstream key occurrences in logs: %d", count)
		if count != 0 || w.logsHold(key) {
			t.Error("upstream key detected in captured output")
		}
	}()
	prompt := "Reply with exactly one word: OK."
	body := map[string]any{
		"model": liveModel, "stream": stream, "max_tokens": 4096,
		"messages": []map[string]string{{"role": "system", "content": "Be concise."}, {"role": "user", "content": prompt}},
	}
	if stream {
		body["stream_options"] = map[string]bool{"include_usage": true}
	}
	if effort != "" {
		body["reasoning_effort"] = effort
	}
	if tool {
		body["messages"] = []map[string]string{{"role": "user", "content": "Call get_weather for Paris; do not answer in text."}}
		body["tools"] = []any{map[string]any{"type": "function", "function": map[string]any{
			"name": "get_weather", "parameters": map[string]any{"type": "object", "properties": map[string]any{"city": map[string]string{"type": "string"}}, "required": []string{"city"}},
		}}}
		body["tool_choice"] = map[string]any{"type": "function", "function": map[string]string{"name": "get_weather"}}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal("encode live Chat request failed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	start := time.Now()
	res, err := w.do(ctx, string(raw))
	if err != nil {
		t.Logf("elapsed %v; observation %+v", time.Since(start).Round(time.Millisecond), o.snapshot())
		t.Fatal("live Chat request failed; details withheld")
	}
	out, readErr := io.ReadAll(res.Body)
	closeErr := res.Body.Close()
	w.finish()
	seen := o.snapshot()
	t.Logf("elapsed %v; caller status %d; upstream observation %+v", time.Since(start).Round(time.Millisecond), res.StatusCode, seen)
	m := w.m.snapshot()
	var usage contract.Usage
	for _, u := range m.recorded {
		usage = contract.MergeUsage(usage, u)
	}
	t.Logf("usage: input %v; output %v; cache read %v; cache write %v; settlements %d; refunds %d",
		val(usage, chatkind.InputTokens), val(usage, chatkind.OutputTokens), val(usage, chatkind.CacheReadTokens), val(usage, chatkind.CacheWriteTokens), len(m.settled), m.refunds)
	if readErr != nil || closeErr != nil {
		t.Fatal("reading or closing the caller response failed; details withheld")
	}
	if seen.requests != 1 || seen.blocked != 0 || !seen.authMatches || !seen.stream || !seen.cache {
		t.Fatal("expected one streaming upstream request with the configured auth headers and automatic cache marks")
	}
	if effort == "high" && !seen.high || effort == "none" && !seen.disabled {
		t.Fatal("requested thinking mode did not reach the upstream")
	}
	if seen.status != http.StatusOK || seen.streamErrors != 0 || seen.transportError || seen.readError || res.StatusCode != http.StatusOK {
		if effort == "none" && seen.status == http.StatusBadRequest && seen.streamErrors == 0 {
			t.Log("none observation: upstream rejected thinking:disabled with HTTP 400; no retry")
			return
		}
		t.Fatal("live Messages call failed; stop before any further paid test")
	}
	var text, arguments strings.Builder
	var toolStart, done, streamError bool
	if stream {
		fs := frames(out)
		done = len(fs) > 0 && fs[len(fs)-1] == "data: [DONE]\n\n"
		for _, frame := range fs {
			data := strings.TrimSpace(strings.TrimPrefix(frame, "data: "))
			streamError = streamError || gjson.Get(data, "error").Exists()
			text.WriteString(gjson.Get(data, "choices.0.delta.content").String())
			for _, call := range gjson.Get(data, "choices.0.delta.tool_calls").Array() {
				toolStart = toolStart || call.Get("function.name").String() == "get_weather"
				arguments.WriteString(call.Get("function.arguments").String())
			}
		}
	} else {
		done = gjson.ValidBytes(out)
		text.WriteString(gjson.GetBytes(out, "choices.0.message.content").String())
	}
	if !done || streamError || (!tool && strings.TrimSpace(text.String()) == "") || (tool && (!toolStart || !gjson.Valid(arguments.String()) || gjson.Get(arguments.String(), "city").String() == "")) {
		t.Fatal("caller response is incomplete, empty or missing the requested tool call; content withheld")
	}
	promptTokens := val(usage, chatkind.InputTokens) + val(usage, chatkind.CacheReadTokens) + val(usage, chatkind.CacheWriteTokens)
	if len(m.settled) != 1 || m.refunds != 0 || promptTokens <= 0 || val(usage, chatkind.OutputTokens) <= 0 {
		t.Fatal("successful live call must settle measured input and output usage once")
	}
}
