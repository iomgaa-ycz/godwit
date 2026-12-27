//go:build live

package chat_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
	chatkind "github.com/iomgaa-ycz/godwit/plugins/kind/chat"
	"github.com/iomgaa-ycz/godwit/plugins/upstream/anthropic"
)

type liveContinuationAttempt struct {
	Request                                                 json.RawMessage
	Status                                                  int
	Elapsed                                                 time.Duration
	Usage                                                   map[string]int64
	Text                                                    string
	Cut, TransportError, ReadError, WriteError, StreamError bool
	EndSeen, CloseError                                     bool
	EndType, ClosePhase                                     string
	AuthMatches, RedirectRejected                           bool
	ErrorType, ErrorCode, ErrorMessage                      string
	PrefillRefusalHint                                      bool
}

type liveContinuationProxy struct {
	transport     http.RoundTripper
	endpoint      *url.URL
	mu            sync.Mutex
	active        sync.WaitGroup
	attempts      []liveContinuationAttempt
	headers       http.Header
	blocked       int
	changed       bool
	key, authMode string
}

func (p *liveContinuationProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.active.Add(1)
	defer p.active.Done()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "live proxy request read failed", http.StatusBadRequest)
		return
	}
	header := r.Header.Clone()
	header.Del("Content-Length")
	p.mu.Lock()
	n := len(p.attempts)
	if n == 0 {
		p.headers = header
	}
	changed := !reflect.DeepEqual(header, p.headers) || r.Method != http.MethodPost || r.URL.Path != "/v1/messages" || r.URL.RawQuery != ""
	p.changed = p.changed || changed
	previousFailed := n > 0 && (!p.attempts[0].Cut || p.attempts[0].StreamError || p.attempts[0].ReadError || p.attempts[0].CloseError || p.attempts[0].TransportError || p.attempts[0].WriteError)
	if n >= 2 || changed || previousFailed {
		p.blocked++
		p.mu.Unlock()
		http.Error(w, "live proxy extra or changed request blocked", http.StatusBadRequest)
		return
	}
	p.attempts = append(p.attempts, liveContinuationAttempt{})
	p.mu.Unlock()
	started := time.Now()
	wantKey, wantBearer := p.authMode != "bearer", p.authMode != "x-api-key"
	x, bearer := r.Header.Values("X-Api-Key"), r.Header.Values("Authorization")
	authMatches := ((wantKey && len(x) == 1 && x[0] == p.key) || (!wantKey && len(x) == 0)) &&
		((wantBearer && len(bearer) == 1 && bearer[0] == "Bearer "+p.key) || (!wantBearer && len(bearer) == 0))
	seen := liveContinuationAttempt{Request: body, Usage: make(map[string]int64), AuthMatches: authMatches}
	defer func() {
		seen.Elapsed = time.Since(started)
		p.mu.Lock()
		p.attempts[n] = seen
		p.mu.Unlock()
	}()
	req := r.Clone(r.Context())
	req.URL = p.endpoint
	req.Host, req.RequestURI = p.endpoint.Host, ""
	req.Body = io.NopCloser(bytes.NewReader(body))

	req.Header.Del("Accept-Encoding")
	res, err := p.transport.RoundTrip(req)
	if err != nil {
		seen.TransportError = true
		http.Error(w, "live proxy upstream transport failed", http.StatusBadGateway)
		return
	}
	defer func() {
		seen.ClosePhase = "before_terminal"
		if seen.EndSeen {
			seen.ClosePhase = "after_terminal"
		} else if seen.Cut {
			seen.ClosePhase = "after_cut"
		}
		seen.CloseError = res.Body.Close() != nil
	}()
	seen.Status = res.StatusCode

	if res.StatusCode >= 300 && res.StatusCode < 400 {
		seen.RedirectRejected = true
		http.Error(w, "live proxy upstream redirect rejected", http.StatusBadGateway)
		return
	}
	for name, values := range res.Header {
		w.Header()[name] = values
	}
	if n == 0 && res.StatusCode == http.StatusOK {
		w.Header().Del("Content-Length")
	}
	w.WriteHeader(res.StatusCode)
	if res.StatusCode != http.StatusOK {
		b, readErr := io.ReadAll(io.LimitReader(res.Body, httpsend.ErrorBodyMost))
		seen.ReadError = readErr != nil
		seen.ErrorType = p.safeError(gjson.GetBytes(b, "error.type").String())
		seen.ErrorCode = p.safeError(gjson.GetBytes(b, "error.code").String())
		seen.ErrorMessage = p.safeError(gjson.GetBytes(b, "error.message").String())
		seen.PrefillRefusalHint = (res.StatusCode == 400 || res.StatusCode == 422) && strings.Contains(strings.ToLower(string(b)), "prefill")
		_, writeErr := w.Write(b)
		seen.WriteError = writeErr != nil
		return
	}
	reader := bufio.NewReader(res.Body)
	var frame strings.Builder
	for {
		line, readErr := reader.ReadString('\n')
		if len(line) != 0 {
			if _, err := io.WriteString(w, line); err != nil {
				seen.WriteError = true
				return
			}
			frame.WriteString(line)
			if strings.TrimSpace(line) == "" {
				text := observeLiveContinuationFrame(&seen, frame.String())
				frame.Reset()
				if err := http.NewResponseController(w).Flush(); err != nil {
					seen.WriteError = true
					return
				}

				if seen.EndSeen {
					return
				}
				if n == 0 && text != "" && utf8.RuneCountInString(seen.Text) >= 40 {
					seen.Cut = true

					panic(http.ErrAbortHandler)
				}
			}
		}
		if readErr != nil {
			seen.ReadError = !errors.Is(readErr, io.EOF)
			return
		}
	}
}

func (p *liveContinuationProxy) safeError(value string) string {
	for _, secret := range []string{p.key, p.endpoint.Hostname()} {
		if secret != "" {
			value = strings.ReplaceAll(value, secret, "[redacted]")
		}
	}
	runes := []rune(value)
	if len(runes) > 256 {
		value = string(runes[:256])
	}
	return value
}

func observeLiveContinuationFrame(seen *liveContinuationAttempt, frame string) string {
	var data []string
	for line := range strings.SplitSeq(frame, "\n") {
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	raw := strings.Join(data, "\n")
	u := gjson.Get(raw, "usage")
	if gjson.Get(raw, "type").String() == "message_start" {
		u = gjson.Get(raw, "message.usage")
	}
	for _, name := range []string{"input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"} {
		if v := u.Get(name); v.Exists() && (v.Int() > 0 || seen.Usage[name] == 0) {
			seen.Usage[name] = v.Int()
		}
	}
	typ := gjson.Get(raw, "type").String()
	if typ == "message_stop" || typ == "message_delta" && gjson.Get(raw, "delta.stop_reason").String() != "" {
		seen.EndSeen, seen.EndType = true, typ
	}
	seen.StreamError = seen.StreamError || typ == "error"
	if gjson.Get(raw, "delta.type").String() == "text_delta" {
		text := gjson.Get(raw, "delta.text").String()
		seen.Text += text
		return text
	}
	return ""
}

func TestLiveGLMAnthropicContinuation(t *testing.T) {
	env := dotenv(t, envAnthropicBaseURL, envAnthropicAuthHeader, envKey, envModel)
	key, liveModel := env[envKey], env[envModel]
	base := strings.TrimRight(env[envAnthropicBaseURL], "/")
	for _, suffix := range []string{"/v1/messages", "/v1"} {
		if root, ok := strings.CutSuffix(base, suffix); ok {
			base = root
			break
		}
	}
	endpoint, err := url.Parse(base + "/v1/messages")
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || strings.ContainsAny(base, "?#") {
		t.Fatal("live continuation requires an HTTPS Messages base without credentials, query or fragment")
	}
	destination := os.Getenv("GODWIT_LIVE_CONTINUATION_EVIDENCE")
	if destination == "" {
		t.Fatal("GODWIT_LIVE_CONTINUATION_EVIDENCE must name a new evidence file")
	}

	f, err := os.OpenFile(filepath.Clean(destination), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal("create exclusive live evidence file failed")
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Error("close live evidence file failed")
		}
	}()
	client := httpsend.NewClient()
	defer client.CloseIdleConnections()
	p := &liveContinuationProxy{transport: client.Transport, endpoint: endpoint}
	proxy := httptest.NewServer(p)
	defer proxy.Close()
	auth := env[envAnthropicAuthHeader]
	host := strings.ToLower(endpoint.Hostname())
	if host == "anthropic.com" || strings.HasSuffix(host, ".anthropic.com") {
		auth = "x-api-key"
	}
	p.key, p.authMode = key, auth
	settings, err := json.Marshal(map[string]string{"base_url": proxy.URL, "auth_header": auth})
	if err != nil {
		t.Fatal("encode live proxy settings failed")
	}
	opts := anthropicOptions(account.Account{ID: "glm-continuation-live", Adapter: anthropic.Name, Models: []string{liveModel}, Credential: contract.NewCredential([]byte(key)), Settings: settings})
	one, zero := contract.Limit(1), contract.Limit(0)
	stop := &contract.FailureRule{MaxFailures: 1}
	opts.eng = engine.Options{
		Models: map[string]engine.ModelPolicy{liveModel: {Policy: "live-continuation"}},
		Policies: map[string]engine.PolicyDefinition{"live-continuation": {Base: contract.StandardPolicy, Table: contract.PolicyTable{
			MaxRounds: &one, RetryBudget: &zero, Pushback: stop, Unreached: stop, Transient: stop, SourceDead: stop, RequestRejected: stop,
		}}},
	}
	w := newWorld(t, opts)
	request, err := json.Marshal(map[string]any{
		"model": liveModel, "stream": true, "max_tokens": 4096,
		"stream_options": map[string]bool{"include_usage": true},
		"messages":       []map[string]string{{"role": "user", "content": "Write a three-sentence story about a lighthouse. Output only the story."}},
	})
	if err != nil {
		t.Fatal("encode live continuation request failed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	started := time.Now()
	res, callErr := w.do(ctx, string(request))
	var out []byte
	var readErr, closeErr error
	status := 0
	if callErr == nil {
		status = res.StatusCode
		out, readErr = io.ReadAll(res.Body)
		closeErr = res.Body.Close()
	}
	cancel()
	w.finish()
	p.active.Wait()
	var text strings.Builder
	streamError, done := false, false
	fs := frames(out)
	for _, frame := range fs {
		data := strings.TrimSpace(strings.TrimPrefix(frame, "data:"))
		text.WriteString(gjson.Get(data, "choices.0.delta.content").String())
		streamError = streamError || gjson.Get(data, "error").Exists()
	}
	done = len(fs) > 0 && fs[len(fs)-1] == "data: [DONE]\n\n"
	count := strings.Count(w.logs.String(), key)
	t.Logf("upstream key occurrences in logs: %d", count)
	if count != 0 || w.logsHold(key) {
		t.Fatal("upstream key detected in captured output; evidence withheld")
	}

	m := w.m.snapshot()
	records := w.records()
	var attemptRecords []contract.Record
	counted := 0
	for _, rec := range records {
		if rec.Kind == contract.RecordAttempt {
			attemptRecords = append(attemptRecords, rec)
			if contract.Counted(rec.Usage) {
				counted++
			}
		}
	}
	prefix, secondText, observation := "", "", "unavailable"
	prefixOccurrences, prefixEcho := 0, false
	if len(p.attempts) == 2 {
		prefix, secondText = p.attempts[0].Text, p.attempts[1].Text
		prefixEcho = strings.HasPrefix(secondText, prefix)
		prefixOccurrences = strings.Count(text.String(), prefix)
		observation = "restarted"
		if prefixEcho {
			observation = "full_echo_then_continuation"
		}
	}
	evidence := struct {
		Elapsed                                                         time.Duration
		CallerStatus, Requests, Blocked, KeyOccurrencesInLogs           int
		HeadersChanged, CallerError, CallerReadError, Done, StreamError bool
		CallerSSE, CallerText, EngineLogs                               string
		Attempts                                                        []liveContinuationAttempt
		MeterUsage                                                      []contract.Usage
		Reserves, Settlements, Refunds                                  int
		MeterJournal                                                    []string
		AuthMode                                                        string
		ObserverRecords                                                 []contract.Record
		ForwardedPrefix, SecondRawText, ContinuationObservation         string
		SecondHasFullPrefix                                             bool
		CallerPrefixOccurrences                                         int
	}{
		Elapsed: time.Since(started), CallerStatus: status, Requests: len(p.attempts), Blocked: p.blocked, KeyOccurrencesInLogs: count,
		HeadersChanged: p.changed, CallerError: callErr != nil, CallerReadError: readErr != nil || closeErr != nil, Done: done, StreamError: streamError,
		CallerSSE: string(out), CallerText: text.String(), EngineLogs: w.logs.String(), Attempts: p.attempts, MeterUsage: m.recorded,
		Reserves: m.reserves, Settlements: len(m.settled), Refunds: m.refunds, MeterJournal: m.journal, ObserverRecords: records, AuthMode: p.authMode,
		ForwardedPrefix: prefix, SecondRawText: secondText, ContinuationObservation: observation, SecondHasFullPrefix: prefixEcho, CallerPrefixOccurrences: prefixOccurrences,
	}
	encoded, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		t.Fatal("encode live continuation evidence failed")
	}
	for _, secret := range []string{key, endpoint.Hostname()} {
		if bytes.Contains(encoded, []byte(secret)) {
			t.Fatal("private data detected in evidence; evidence withheld")
		}
	}
	if _, err := f.Write(encoded); err != nil {
		t.Fatal("write live continuation evidence failed")
	}
	t.Logf("elapsed %v; caller status %d; upstream requests %d; blocked %d; done %t; stream error %t", evidence.Elapsed.Round(time.Millisecond), status, len(p.attempts), p.blocked, done, streamError)
	for i, at := range p.attempts {
		t.Logf("attempt %d: status %d; elapsed %v; usage %v; cut %t; transport error %t; read error %t; prefill refusal hint %t; auth matches %t; redirect rejected %t; end seen %t; end type %s; close error %t; close phase %s", i+1, at.Status, at.Elapsed.Round(time.Millisecond), at.Usage, at.Cut, at.TransportError, at.ReadError, at.PrefillRefusalHint, at.AuthMatches, at.RedirectRejected, at.EndSeen, at.EndType, at.CloseError, at.ClosePhase)
	}
	if callErr != nil || readErr != nil || closeErr != nil || status != http.StatusOK || !done || streamError || len(p.attempts) != 2 || p.blocked != 0 || p.changed {
		t.Fatal("live continuation failed; inspect saved evidence before any further paid test")
	}
	for i, at := range p.attempts {
		if at.Status != http.StatusOK || !at.AuthMatches || at.RedirectRejected || at.TransportError || at.ReadError || at.CloseError || at.WriteError || at.StreamError || at.Cut != (i == 0) || at.EndSeen != (i == 1) {
			t.Fatal("live upstream did not complete the required cut and continuation")
		}
	}
	msgs := gjson.GetBytes(p.attempts[1].Request, "messages").Array()
	if len(msgs) == 0 || msgs[len(msgs)-1].Get("role").String() != "assistant" {
		t.Fatal("second upstream request does not end with assistant prefill")
	}
	if len(attemptRecords) != 2 {
		t.Errorf("observer attempt records = %d, want 2", len(attemptRecords))
	}
	if len(m.recorded) != counted {
		t.Errorf("meter records = %d, want %d counted attempts", len(m.recorded), counted)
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
	if len(attemptRecords) == 2 && val(attemptRecords[1].Usage, chatkind.OutputTokens) <= 0 {
		t.Error("second attempt did not report positive output usage")
	}
	if utf8.RuneCountInString(prefix) < 40 {
		t.Error("cut prefix is shorter than 40 Unicode characters")
	}
	if prefixOccurrences != 1 {
		t.Errorf("caller prefix occurrences = %d, want 1", prefixOccurrences)
	}
	t.Logf("continuation observation: %s; full prefix echo %t; caller prefix occurrences %d; attempt records %d; meter records %d; settlements %d; refunds %d", observation, prefixEcho, prefixOccurrences, len(attemptRecords), len(m.recorded), len(m.settled), m.refunds)
	if !prefixEcho {
		t.Fatal("HUMAN_BLOCKER: second response did not begin with the full forwarded prefix; stop before any further request")
	}
	if err := validateLiveContinuation(out, p.attempts); err != nil {
		t.Fatalf("live continuation validation failed: %v; inspect saved evidence before any further paid test", err)
	}
}

func validateLiveContinuation(body []byte, attempts []liveContinuationAttempt) error {
	if len(attempts) != 2 || attempts[0].Text == "" || !strings.HasPrefix(attempts[1].Text, attempts[0].Text) {
		return errors.New("second response lacks the full forwarded prefix")
	}
	var text strings.Builder
	roles, finishes, dones, usages := 0, 0, 0, 0
	var usage gjson.Result
	for _, frame := range frames(body) {
		var lines []string
		for line := range strings.SplitSeq(frame, "\n") {
			if strings.HasPrefix(line, "data:") {
				lines = append(lines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		if len(lines) == 0 {
			continue
		}
		data := strings.Join(lines, "\n")
		if dones != 0 {
			return errors.New("caller received a frame after DONE")
		}
		if data == "[DONE]" {
			dones++
			continue
		}
		if !gjson.Valid(data) {
			return errors.New("caller received invalid JSON")
		}
		if gjson.Get(data, "error").Exists() {
			return errors.New("caller received an error frame")
		}
		for _, choice := range gjson.Get(data, "choices").Array() {
			if role := choice.Get("delta.role"); role.Exists() {
				roles++
				if role.String() != "assistant" {
					return errors.New("caller received a non-assistant role")
				}
			}
			if finish := choice.Get("finish_reason"); finish.Exists() && finish.Type != gjson.Null {
				finishes++
				if finish.String() != "stop" {
					return errors.New("caller received an incomplete finish reason")
				}
			}
			text.WriteString(choice.Get("delta.content").String())
		}
		if u := gjson.Get(data, "usage"); u.Exists() && u.Type != gjson.Null {
			usages++
			usage = u
		}
	}
	if roles != 1 || finishes != 1 || dones != 1 || usages != 1 {
		return errors.New("caller must receive one role, finish, DONE and usage frame")
	}
	prefix, second := attempts[0].Text, attempts[1].Text
	if text.String() != prefix+strings.TrimPrefix(second, prefix) || strings.Count(text.String(), prefix) != 1 {
		return errors.New("caller text differs from the complete continuation without its echo")
	}

	sum := make(map[string]int64)
	for _, attempt := range attempts {
		for _, name := range []string{"input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"} {
			sum[name] += attempt.Usage[name]
		}
	}
	prompt := sum["input_tokens"] + sum["cache_read_input_tokens"] + sum["cache_creation_input_tokens"]
	for path, want := range map[string]int64{
		"prompt_tokens": prompt, "completion_tokens": sum["output_tokens"], "total_tokens": prompt + sum["output_tokens"],
		"prompt_tokens_details.cached_tokens": sum["cache_read_input_tokens"], "prompt_tokens_details.cache_write_tokens": sum["cache_creation_input_tokens"],
	} {
		if got := usage.Get(path); !got.Exists() || got.Type != gjson.Number || got.Int() != want {
			return errors.New("caller usage differs from the two received upstream usage totals")
		}
	}
	return nil
}
