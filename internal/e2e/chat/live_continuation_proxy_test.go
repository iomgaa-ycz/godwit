//go:build live

package chat_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

func localContinuationProxy(t *testing.T, upstream *httptest.Server, auth string) (*liveContinuationProxy, *world) {
	t.Helper()
	endpoint, err := url.Parse(upstream.URL + "/relay/v1/messages")
	if err != nil {
		t.Fatal(err)
	}
	transport, ok := upstream.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatal("local TLS test needs the standard transport")
	}
	inner := transport.Clone()
	p := &liveContinuationProxy{transport: inner, endpoint: endpoint, key: upKey, authMode: auth}
	t.Cleanup(inner.CloseIdleConnections)
	proxy := httptest.NewServer(p)
	t.Cleanup(proxy.Close)
	a := anthropicAccount("a1", proxy)
	a.Settings, err = json.Marshal(map[string]string{"base_url": proxy.URL, "auth_header": auth})
	if err != nil {
		t.Fatal(err)
	}
	opts := anthropicOptions(a)
	one, zero := contract.Limit(1), contract.Limit(0)
	stop := &contract.FailureRule{MaxFailures: 1}
	opts.eng = engine.Options{
		Models: map[string]engine.ModelPolicy{model: {Policy: "local-proxy"}},
		Policies: map[string]engine.PolicyDefinition{"local-proxy": {Base: contract.StandardPolicy, Table: contract.PolicyTable{
			MaxRounds: &one, RetryBudget: &zero, Transient: stop, SourceDead: stop, RequestRejected: stop,
		}}},
	}
	return p, newWorld(t, opts)
}

func TestContinuationProxyRejectsRedirect(t *testing.T) {
	var escaped atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		escaped.Add(1)
		sse(w, continueNext+continueLo+continueEnd)
	}))
	defer other.Close()
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", other.URL+"/bypass")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer upstream.Close()
	p, world := localContinuationProxy(t, upstream, "both")
	got := world.call(request(true, ""))
	world.finish()
	p.active.Wait()
	if n := escaped.Load(); n != 0 {
		t.Errorf("redirect destination received %d requests, want 0", n)
	}
	if len(p.attempts) != 1 || p.attempts[0].Status != http.StatusTemporaryRedirect || !p.attempts[0].RedirectRejected {
		t.Error("proxy did not retain the original redirect status")
	}
	if got.status != http.StatusServiceUnavailable {
		t.Errorf("caller status = %d, want 503 after blocked redirect", got.status)
	}
}

func TestContinuationProxyPreservesRequestBoundary(t *testing.T) {
	const prefix = "The lighthouse stood above the stormy sea."
	for _, auth := range []string{"", "both", "x-api-key", "bearer"} {
		t.Run("mode="+auth, func(t *testing.T) {
			var bodiesMu sync.Mutex
			var bodies [][]byte
			var upstream *httptest.Server
			upstream = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error("read local request failed")
					return
				}
				if r.Method != http.MethodPost || r.URL.Path != "/relay/v1/messages" || r.Host != strings.TrimPrefix(upstream.URL, "https://") || r.ContentLength != int64(len(b)) {
					t.Error("method, path prefix, Host or ContentLength changed")
				}
				wantKey, wantBearer := auth != "bearer", auth != "x-api-key"
				x, bearer := r.Header.Values("X-Api-Key"), r.Header.Values("Authorization")
				if (wantKey && (len(x) != 1 || x[0] != upKey)) || (!wantKey && len(x) != 0) || (wantBearer && (len(bearer) != 1 || bearer[0] != "Bearer "+upKey)) || (!wantBearer && len(bearer) != 0) {
					t.Error("local TLS upstream received incorrect authentication")
				}
				bodiesMu.Lock()
				defer bodiesMu.Unlock()
				bodies = append(bodies, b)
				chunk := "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"" + prefix + "\"}}\n\n"
				if len(bodies) == 1 {
					sse(w, continueStart+chunk+continueEnd)
				} else {
					sse(w, continueNext+chunk+continueLo+continueEnd)
				}
			}))
			defer upstream.Close()
			p, world := localContinuationProxy(t, upstream, auth)
			got := world.call(request(true, `,"stream_options":{"include_usage":true}`))
			world.finish()
			p.active.Wait()
			bodiesMu.Lock()
			defer bodiesMu.Unlock()
			if got.status != http.StatusOK || !bytes.HasSuffix(got.body, []byte("data: [DONE]\n\n")) || len(p.attempts) != 2 || len(bodies) != 2 {
				t.Fatal("local continuation did not complete exactly two requests")
			}
			for i, b := range bodies {
				if !bytes.Equal(b, p.attempts[i].Request) || !p.attempts[i].AuthMatches {
					t.Error("proxy changed request bytes")
				}
			}
			if len(bodies[0]) == len(bodies[1]) || !p.attempts[0].Cut || p.attempts[1].Cut || p.blocked != 0 || p.changed {
				t.Error("incorrect cut, continuation length or boundary observation")
			}
			msgs := gjson.GetBytes(bodies[1], "messages").Array()
			if msgs[len(msgs)-1].Get("content.0.text").String() != prefix {
				t.Error("continuation prefill changed")
			}
		})
	}
}

func TestContinuationProxyRedactsErrorDiagnostics(t *testing.T) {
	var upstream *httptest.Server
	upstream = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		host, err := url.Parse(upstream.URL)
		if err != nil {
			t.Error("parse local TLS address failed")
			return
		}
		raw, err := json.Marshal(map[string]any{"error": map[string]string{
			"type": "authentication_error", "code": "invalid_key",
			"message": upKey + " " + host.Hostname() + " " + strings.Repeat("界", 300),
		}})
		if err != nil {
			t.Error("encode local error failed")
			return
		}
		jsonReply(w, http.StatusUnauthorized, string(raw))
	}))
	defer upstream.Close()
	p, world := localContinuationProxy(t, upstream, "bearer")
	world.call(request(true, ""))
	world.finish()
	p.active.Wait()
	if len(p.attempts) != 1 {
		t.Fatal("unauthorized local request was retried")
	}
	seen := p.attempts[0]
	if seen.Status != 401 || !seen.AuthMatches || seen.ErrorType != "authentication_error" || seen.ErrorCode != "invalid_key" {
		t.Error("error status or safe authentication diagnostics changed")
	}
	if strings.Contains(seen.ErrorMessage, upKey) || strings.Contains(seen.ErrorMessage, p.endpoint.Hostname()) || utf8.RuneCountInString(seen.ErrorMessage) != 256 || !strings.HasPrefix(seen.ErrorMessage, "[redacted] [redacted] ") {
		t.Error("error diagnostics were not redacted before truncation")
	}
}

func TestContinuationProxyStopsAtTerminalFrame(t *testing.T) {
	for _, tc := range []struct{ name, terminal string }{
		{"message_stop", continueEmpty},
		{"message_delta", "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":4}}\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sse(w, continueNext+continueLo+tc.terminal)
				<-r.Context().Done()
			}))
			defer upstream.Close()
			p, world := localContinuationProxy(t, upstream, "bearer")
			got := world.call(request(true, `,"stream_options":{"include_usage":true}`))
			world.finish()
			p.active.Wait()
			if got.status != 200 || !bytes.HasSuffix(got.body, []byte("data: [DONE]\n\n")) || len(p.attempts) != 1 {
				t.Fatal("terminal frame did not complete the caller response")
			}
			seen := p.attempts[0]
			if seen.ReadError || seen.CloseError {
				t.Error("proxy continued reading after a complete terminal frame")
			}
			if !seen.EndSeen || seen.EndType != tc.name || seen.ClosePhase != "after_terminal" {
				t.Error("proxy did not record the terminal frame and close phase")
			}
		})
	}
}

func TestContinuationProxyRetainsReadErrorBeforeTerminal(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		body := continueNext + continueLo
		w.Header().Set("Content-Length", strconv.Itoa(len(body)+100))
		sse(w, body)
	}))
	defer upstream.Close()
	p, world := localContinuationProxy(t, upstream, "bearer")
	got := world.call(request(true, ""))
	world.finish()
	p.active.Wait()
	if len(p.attempts) != 1 {
		t.Fatal("broken first stream caused another upstream request")
	}
	seen := p.attempts[0]
	if !seen.ReadError || seen.EndSeen || seen.EndType != "" || seen.ClosePhase != "before_terminal" {
		t.Error("proxy lost a read failure before the terminal frame")
	}
	if bytes.HasSuffix(got.body, []byte("data: [DONE]\n\n")) {
		t.Error("broken stream unexpectedly completed")
	}
}

func TestLiveContinuationValidation(t *testing.T) {
	const (
		role    = "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"\"},\"finish_reason\":null}]}\n\n"
		content = "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":null}]}\n\n"
		finish  = "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"
		usage   = "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":26,\"completion_tokens\":4,\"total_tokens\":30,\"prompt_tokens_details\":{\"cached_tokens\":5,\"cache_write_tokens\":3}}}\n\n"
		done    = "data: [DONE]\n\n"
	)
	body := role + content + finish + usage + done
	attempts := []liveContinuationAttempt{
		{Text: "hel", Usage: map[string]int64{"input_tokens": 7, "output_tokens": 0, "cache_read_input_tokens": 2, "cache_creation_input_tokens": 1}},
		{Text: "hello", Usage: map[string]int64{"input_tokens": 11, "output_tokens": 4, "cache_read_input_tokens": 3, "cache_creation_input_tokens": 2}},
	}
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"complete", body, true},
		{"lost continuation tail", strings.Replace(body, `"content":"hello"`, `"content":"hel"`, 1), false},
		{"duplicate role", role + body, false},
		{"missing role", strings.TrimPrefix(body, role), false},
		{"wrong role", strings.Replace(body, `"role":"assistant"`, `"role":"user"`, 1), false},
		{"duplicate finish", role + content + finish + finish + usage + done, false},
		{"missing finish", role + content + usage + done, false},
		{"duplicate DONE", body + done, false},
		{"missing DONE", strings.TrimSuffix(body, done), false},
		{"error frame", role + "data: {\"error\":{\"type\":\"api_error\"}}\n\n" + content + finish + usage + done, false},
		{"wrong prompt", strings.Replace(body, `"prompt_tokens":26`, `"prompt_tokens":25`, 1), false},
		{"wrong completion", strings.Replace(body, `"completion_tokens":4`, `"completion_tokens":3`, 1), false},
		{"wrong cache read", strings.Replace(body, `"cached_tokens":5`, `"cached_tokens":4`, 1), false},
		{"wrong cache write", strings.Replace(body, `"cache_write_tokens":3`, `"cache_write_tokens":2`, 1), false},
		{"wrong total", strings.Replace(body, `"total_tokens":30`, `"total_tokens":29`, 1), false},
		{"missing usage", role + content + finish + done, false},
		{"duplicate usage", role + content + finish + usage + usage + done, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateLiveContinuation([]byte(tc.body), attempts)
			if (err == nil) != tc.valid {
				t.Fatalf("validator accepted = %t, want %t", err == nil, tc.valid)
			}
		})
	}
	t.Run("no full upstream prefix", func(t *testing.T) {
		other := append([]liveContinuationAttempt(nil), attempts...)
		other[1].Text = "new story"
		if err := validateLiveContinuation([]byte(body), other); err == nil {
			t.Fatal("validator accepted a response without the full upstream prefix")
		}
	})
}
