package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/tidwall/gjson"
)

const textReply = "data: {\"type\":\"response.created\",\"response\":{\"id\":\"r1\",\"model\":\"gpt-test\"}}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":23,\"output_tokens\":9,\"input_tokens_details\":{\"cached_tokens\":7,\"cache_write_tokens\":5}}}}\n\n"

func secret(s string) contract.Credential { return contract.NewCredential([]byte(s)) }
func record(s string) codexauth.Record {
	return codexauth.Record{AccessToken: secret(s), RefreshToken: secret("refresh-marker"), IDToken: secret("id-marker"), AccountID: "account-test"}
}

type fakeTokens struct {
	mu                 sync.Mutex
	gets, recovers     int
	getErr, recoverErr error
}

func (s *fakeTokens) Get(context.Context, []byte, string, string) (codexauth.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	return record("access-marker"), s.getErr
}

func (s *fakeTokens) Recover(context.Context, []byte, string, string, contract.Credential) (codexauth.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recovers++
	return record("new-access-marker"), s.recoverErr
}

func newTestAdapter(t *testing.T, server *httptest.Server, tokens tokenStore) (*adapter, contract.UpstreamAccount) {
	t.Helper()
	a := &adapter{client: newHTTPClient(), resetClient: newResetHTTPClient(), tokens: tokens}
	t.Cleanup(a.client.CloseIdleConnections)
	t.Cleanup(a.resetClient.CloseIdleConnections)
	s, err := a.ParseAccount(json.RawMessage(`{"base_url":"` + server.URL + `","instructions":"empty"}`))
	if err != nil {
		t.Fatal(err)
	}
	return a, contract.UpstreamAccount{ID: "a", Credential: secret("seed-marker"), Settings: s, Proxy: "direct"}
}

func attempt() *contract.Attempt {
	return &contract.Attempt{Target: contract.Target{Model: "gpt-test"}, Request: contract.AttemptRequest{Body: []byte(`{"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}]}`)}}
}

func TestAccountSettings(t *testing.T) {
	a := &adapter{}
	for _, s := range []string{"", `{}`, `{"instructions":"codex"}`, `{"instructions":"empty"}`, `{"base_url":"http://localhost:123/codex/"}`} {
		if _, err := a.ParseAccount([]byte(s)); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, s := range []string{`{"instructions":null}`, `{"instructions":""}`, `{"instructions":"Codex"}`, `{"instructions":" codex"}`, `{"instructions":1}`, `{"instructions":false}`, `{"instructions":{}}`, `{"unknown":1}`, `{} {}`, `{"base_url":null}`, `{"base_url":""}`, `{"base_url":"relative"}`, `{"base_url":"ftp://host"}`, `{"base_url":"https://host?"}`, `{"base_url":"https://host#"}`, `{"base_url":"https://user:pass@host"}`} {
		if _, err := a.ParseAccount([]byte(s)); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
	s, err := a.ParseAccount(nil)
	if err != nil || s.(settings).BaseURL != defaultBase {
		t.Fatal(s, err)
	}
	if a.Prefill(contract.UpstreamAccount{}, "gpt-test") {
		t.Fatal("prefill")
	}
}

func TestRequestAdjustments(t *testing.T) {
	for _, mode := range []string{"codex", "empty"} {
		b, key, err := upstreamBody([]byte(`{"instructions":"caller system","input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}],"tools":[{"type":"function","name":"f"}],"text":{"format":{"type":"json_object"}}}`), "provider/GPT-5.2-CODEX-snapshot", mode)
		if err != nil {
			t.Fatal(err)
		}
		o := gjson.ParseBytes(b)
		for p, want := range map[string]string{"model": "provider/GPT-5.2-CODEX-snapshot", "input.0.role": "developer", "input.0.content.0.type": "input_text", "input.0.content.0.text": "caller system", "reasoning.summary": "auto", "text.verbosity": "medium", "text.format.type": "json_object", "include.0": "reasoning.encrypted_content", "prompt_cache_key": key} {
			if o.Get(p).String() != want {
				t.Errorf("%s = %s", p, o.Get(p))
			}
		}
		if !o.Get("stream").Bool() || o.Get("store").Bool() || !o.Get("parallel_tool_calls").Bool() || key == "" {
			t.Fatal(o.Raw)
		}
		if mode == "empty" && o.Get("instructions").String() != "" || mode == "codex" && len(o.Get("instructions").String()) < 1000 {
			t.Fatal("instructions")
		}
	}
	b, key, err := upstreamBody([]byte(`{"input":[],"reasoning":{"effort":"none"},"parallel_tool_calls":false,"text":{"verbosity":"low"}}`), "unknown", "empty")
	o := gjson.ParseBytes(b)
	if err != nil || key != "" || o.Get("include").Exists() || o.Get("input.#").Int() != 0 || o.Get("text.verbosity").String() != "low" || o.Get("parallel_tool_calls").Bool() {
		t.Fatal(o.Raw, err)
	}
	b, key, err = upstreamBody([]byte(`{"input":[{"role":"user","content":"hi"}],"prompt_cache_key":"client-key"}`), "m", "empty")
	if err != nil || key != "client-key" || gjson.GetBytes(b, "input.0.role").String() != "user" {
		t.Fatal(err)
	}
	if _, _, err := upstreamBody([]byte(`[]`), "m", "empty"); err == nil {
		t.Fatal("array accepted")
	}
}

func TestPromptMatchingAndCacheKey(t *testing.T) {
	all, err := prompts()
	if err != nil {
		t.Fatal(err)
	}
	for slug, prompt := range all {
		for _, model := range []string{slug, "namespace/" + strings.ToUpper(slug) + "-dated"} {
			got, err := instructions(model)
			if err != nil || got != prompt {
				t.Fatalf("prompt mismatch for %s", model)
			}
		}
	}
	got, err := instructions("unknown-model")
	if err != nil || got != fallbackPrompt {
		t.Fatal("fallback")
	}

	input := []any{map[string]any{"role": "user", "content": "hi"}, map[string]any{"role": "assistant", "content": "later"}}
	k, err := cacheKey("s", input)
	if err != nil || k != "71e6ee73-e96a-1b26-0346-53c237c6bc78" {
		t.Fatalf("key %s %v", k, err)
	}
}

func TestSendIdentityAndCollection(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprint(streaming), func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/responses" || r.ProtoMajor != 1 {
					t.Error("request method/path/protocol")
				}
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				key := gjson.GetBytes(b, "prompt_cache_key").String()
				for k, v := range map[string]string{"Authorization": "Bearer access-marker", "chatgpt-account-id": "account-test", "originator": "codex_cli_rs", "version": codexauth.Version, "User-Agent": codexauth.UserAgent(), "OpenAI-Beta": "responses=experimental", "Accept": "text/event-stream", "Content-Type": "application/json", "session-id": key, "thread-id": key} {
					if r.Header.Get(k) != v {
						t.Errorf("header %s", k)
					}
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, textReply)
			}))
			defer s.Close()
			a, acct := newTestAdapter(t, s, &fakeTokens{})
			rep, err := a.Send(context.Background(), &contract.Call{Stream: streaming}, attempt(), acct)
			if err != nil {
				t.Fatal(err)
			}
			var result ir.Result
			if streaming {
				defer func() {
					if err := rep.Stream.Close(); err != nil {
						t.Error(err)
					}
				}()
				var c ir.Collector
				for {
					ev, err := rep.Stream.Next()
					if err != nil {
						t.Fatal(err)
					}
					if ev.Class == contract.EventError {
						t.Fatal(ev.Err)
					}
					c.Add(ev.Payload.(ir.Event))
					if ev.Class == contract.EventEnd {
						break
					}
				}
				result = c.Finish()
			} else {
				result = rep.Result.Payload.(ir.Result)
			}
			if len(result.Parts) != 1 || result.Parts[0].Text != "hello" || result.Usage != (ir.Usage{Input: 11, Output: 9, CacheRead: 7, CacheWrite: 5}) || result.FinishRaw != "completed" {
				t.Fatal(result)
			}
		})
	}
}

func TestHTTP1WhenServerSupportsHTTP2(t *testing.T) {
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 1 {
			t.Errorf("HTTP/%d", r.ProtoMajor)
		}
		_, _ = io.WriteString(w, textReply)
	}))
	s.EnableHTTP2 = true
	s.StartTLS()
	defer s.Close()
	old := http.DefaultTransport
	http.DefaultTransport = s.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = old })
	a, acct := newTestAdapter(t, s, &fakeTokens{})
	if _, err := a.Send(context.Background(), &contract.Call{}, attempt(), acct); err != nil {
		t.Fatal(err)
	}
}

func TestDirectKeyDoesNotTouchUpstreamOrTokens(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("BYOK reached upstream") }))
	defer s.Close()
	tokens := &fakeTokens{}
	a, acct := newTestAdapter(t, s, tokens)
	_, err := a.Send(context.Background(), &contract.Call{DirectKey: true}, attempt(), acct)
	var f *contract.Failure
	if !errors.As(err, &f) || f.Category != contract.RequestRejected || f.Status != 400 || tokens.gets != 0 || tokens.recovers != 0 {
		t.Fatal(err)
	}
}

func Test401Recovery(t *testing.T) {
	for _, tc := range []struct {
		name              string
		refreshErr        error
		second401, locked bool
		truncated         bool
		wantCalls         int
	}{
		{"success", nil, false, false, false, 2},
		{"still unauthorized", nil, true, true, false, 2},
		{"temporary", &codexauth.RefreshError{Reason: codexauth.UnauthorizedRecovery}, false, false, false, 1},
		{"permanent", &codexauth.RefreshError{Permanent: true}, false, true, false, 1},
		{"truncated success", nil, false, false, true, 2},
		{"truncated second 401", nil, true, true, true, 2},
		{"truncated temporary", &codexauth.RefreshError{Reason: codexauth.UnauthorizedRecovery}, false, false, true, 1},
		{"truncated permanent", &codexauth.RefreshError{Permanent: true}, false, true, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("x-codex-primary-used-percent", "95")
				w.Header().Set("x-codex-primary-window-minutes", "300")
				if calls == 1 || tc.second401 {
					if tc.truncated {
						w.Header().Set("Content-Length", "999")
					}
					w.WriteHeader(401)
					_, _ = io.WriteString(w, `{"error":{"message":"unauthorized"}}`)
					return
				}
				if r.Header.Get("Authorization") != "Bearer new-access-marker" {
					t.Error("old token reused")
				}
				_, _ = io.WriteString(w, textReply)
			}))
			defer s.Close()
			tokens := &fakeTokens{recoverErr: tc.refreshErr}
			a, acct := newTestAdapter(t, s, tokens)
			rep, err := a.Send(context.Background(), &contract.Call{}, attempt(), acct)
			if tc.refreshErr == nil && !tc.second401 {
				if err != nil || rep.Result == nil {
					t.Fatal(err)
				}
			} else {
				var f *contract.Failure
				if !errors.As(err, &f) || f.Category != contract.SourceDead || f.Unreached || f.Quota == nil {
					t.Fatal(err)
				}
				if tc.locked != (f.Cooldown != nil && f.Cooldown.Scope == contract.CooldownUntilCredentialChange) {
					t.Fatal(f)
				}
				if err := f.Validate(); err != nil {
					t.Fatal(err)
				}
			}
			if calls != tc.wantCalls || tokens.recovers != 1 {
				t.Fatal(calls, tokens.recovers)
			}
		})
	}
}

func TestBeforeSendRefreshFailure(t *testing.T) {
	for _, e := range []error{&codexauth.RefreshError{}, &codexauth.RefreshError{Permanent: true}, codexauth.ErrSeedInvalid} {
		s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("request despite missing token") }))
		a, acct := newTestAdapter(t, s, &fakeTokens{getErr: e})
		_, err := a.Send(context.Background(), &contract.Call{}, attempt(), acct)
		var f *contract.Failure
		if !errors.As(err, &f) {
			t.Fatal(err)
		}
		if err := f.Validate(); err != nil {
			t.Fatal(err)
		}
		temporary := false
		var re *codexauth.RefreshError
		if errors.As(e, &re) {
			temporary = !re.Permanent
		}
		if temporary != (f.Category == contract.Transient && f.Unreached) {
			t.Fatal(f)
		}
		s.Close()
	}
}

func TestFailureAndTokenRedaction(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("x-note", "access-marker refresh-marker id-marker")
		w.WriteHeader(400)
		_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"access-marker refresh-marker id-marker"}}`)
	}))
	defer s.Close()
	a, acct := newTestAdapter(t, s, &fakeTokens{})
	_, err := a.Send(context.Background(), &contract.Call{}, attempt(), acct)
	var f *contract.Failure
	if !errors.As(err, &f) {
		t.Fatal(err)
	}
	text := fmt.Sprintf("%v %s %s %v", err, f.Raw, f.Message, f.Header)
	for _, mark := range []string{"access-marker", "refresh-marker", "id-marker"} {
		if strings.Contains(text, mark) {
			t.Fatal("token leaked")
		}
	}
	if f.Protocol != Protocol || f.Category != contract.RequestRejected {
		t.Fatal(f)
	}
}
