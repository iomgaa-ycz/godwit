package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

func TestParseAccountStrictBaseURL(t *testing.T) {
	a := newAdapter()
	for _, raw := range []string{"", "null", "{}", `{"base_url":""}`, `{"base_url":"https://example.com","extra":1}`, `{"base_url":"https://example.com"} {}`, `{"base_url":"/relative"}`, `{"base_url":"https://example.com?q=x"}`} {
		if _, err := a.ParseAccount(json.RawMessage(raw)); err == nil {
			t.Error("invalid settings accepted")
		}
	}
	for _, suffix := range []string{"", "/", "/v1", "/v1/", "/v1/messages", "/v1/messages/"} {
		raw := json.RawMessage(`{"base_url":"https://example.com/api/anthropic` + suffix + `"}`)
		got, err := a.ParseAccount(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got.(accountSettings).BaseURL != "https://example.com/api/anthropic" {
			t.Error("Messages suffix was not stripped")
		}
	}
}

func TestSendHeadersAndMessagesPath(t *testing.T) {
	for _, tc := range []struct {
		host   string
		bearer bool
	}{
		{"api.anthropic.com", false},
		{"anthropic.com", false},
		{"API.ANTHROPIC.COM", false},
		{"relay.example", true},
		{"notanthropic.com", true},
		{"anthropic.com.relay.example", true},
	} {
		t.Run(tc.host, func(t *testing.T) {
			a := newAdapter()
			called := false
			a.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				called = true
				if r.URL.Path != "/api/v1/messages" {
					t.Error("wrong Messages path")
				}
				if r.Header.Get("x-api-key") != testKey || (r.Header.Get("Authorization") == "Bearer "+testKey) != tc.bearer {
					t.Error("wrong auth headers")
				}
				if r.Header.Get("anthropic-version") != "2023-06-01" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "text/event-stream" {
					t.Error("missing protocol headers")
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, fmt.Errorf("read fake upstream request: %w", err)
				}
				if gjson.GetBytes(body, "model").String() != "glm-5.3" || !gjson.GetBytes(body, "stream").Bool() {
					t.Error("not using routed model and stream")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(textStream())), Header: http.Header{}}, nil
			})
			rep, err := a.Send(context.Background(), testCall(true), attempt(`{"model":"caller","stream":false}`, "glm-5.3"), account(t, "https://"+tc.host+"/api/v1/messages"))
			if err != nil {
				t.Fatal(err)
			}
			drain(t, rep.Stream)
			if !called {
				t.Error("no request sent")
			}
		})
	}
}

func TestSendThinkingAndSamplingAsTaken(t *testing.T) {
	for _, tc := range []struct {
		model, thinking, effort, wantThinking, wantEffort string
		max, wantMax                                      int
		strip                                             bool
	}{
		{"claude-sonnet-5-5", "disabled", "xhigh", "between_tools", "high", 64, 64, true},
		{"claude-opus-5-5", "disabled", "", "", "low", 64, 2112, true},
		{"claude-opus-5-5", "disabled", "high", "", "high", 8000, 8000, true},
		{"claude-fable-5-1", "disabled", "", "", "low", 64, 2112, true},
		{"claude-mythos-5", "disabled", "", "", "low", 64, 2112, true},
		{"claude-opus-5", "disabled", "max", "disabled", "high", 64, 64, true},
		{"claude-haiku-5-5", "disabled", "xhigh", "disabled", "high", 64, 64, true},
		{"claude-sonnet-5", "between_tools", "", "disabled", "", 64, 64, true},
		{"claude-opus-4-7", "disabled", "", "disabled", "", 64, 64, true},
		{"claude-opus-4-6", "disabled", "", "disabled", "", 64, 64, false},
		{"glm-5.3", "disabled", "max", "disabled", "max", 64, 64, false},
		{"claude-sonnet-6", "disabled", "", "disabled", "", 64, 64, false},
	} {
		t.Run(tc.model+"/"+tc.effort, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{"model": "alias", "max_tokens": tc.max, "thinking": map[string]any{"type": tc.thinking}, "output_config": map[string]any{"effort": tc.effort}, "temperature": 0, "top_p": 0.8, "top_k": 4, "messages": []any{}})
			if err != nil {
				t.Fatal(err)
			}
			a := newAdapter()
			a.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				got, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, fmt.Errorf("read fake upstream request: %w", err)
				}
				if gjson.GetBytes(got, "thinking.type").String() != tc.wantThinking || gjson.GetBytes(got, "output_config.effort").String() != tc.wantEffort || int(gjson.GetBytes(got, "max_tokens").Int()) != tc.wantMax {
					t.Error("thinking rewrite differs from source expectation")
				}
				for _, field := range []string{"temperature", "top_p", "top_k"} {
					if gjson.GetBytes(got, field).Exists() == tc.strip {
						t.Error("wrong sampling rewrite")
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(textStream())), Header: http.Header{}}, nil
			})
			rep, err := a.Send(context.Background(), testCall(true), attempt(string(body), tc.model), account(t, "https://relay.example"))
			if err != nil {
				t.Fatal(err)
			}
			drain(t, rep.Stream)
			if gjson.GetBytes(body, "model").String() != "alias" {
				t.Error("input mutated")
			}
		})
	}
}

func TestThinkingRulesPreserveUnchangedBody(t *testing.T) {
	for _, model := range []string{"glm-5.3", "claude-sonnet-6", "claude-opus-4-6"} {
		body := []byte(`{"model":"` + model + `", "thinking":{"type":"disabled"}, "temperature":0}`)
		got, err := thinkingOffAsTaken(body, "")
		if err != nil || string(got) != string(body) {
			t.Error("unchanged thinking body rewritten")
		}
		got, err = samplingAsTaken(body, "")
		if err != nil || string(got) != string(body) {
			t.Error("unchanged sampling body rewritten")
		}
	}
	body := []byte(`{"thinking":{"type":"between_tools","display":"omitted"},"output_config":{"effort":"max"}}`)
	got, err := thinkingOffAsTaken(body, "claude-sonnet-5-5")
	if err != nil {
		t.Fatal(err)
	}
	if len(gjson.GetBytes(got, "thinking").Map()) != 1 || gjson.GetBytes(got, "output_config.effort").String() != "high" {
		t.Error("between_tools must stand alone at high or below")
	}
}

func TestReleaseThinkingAndPrefill(t *testing.T) {
	a := newAdapter()
	if a.Protocol() != "anthropic-messages" || !a.Prefill(contract.UpstreamAccount{}, "claude-opus-5-5") {
		t.Error("wrong adapter capabilities")
	}
	for _, tc := range []struct {
		model   string
		release bool
	}{
		{"claude-sonnet-4-5", false},
		{"relay/CLAUDE-opus-4-6", false},
		{"glm-5.3", true},
		{"gpt-5", false},
		{"o3", false},
		{"codex-mini", false},
		{"gemini-pro", false},
		{"other", true},
	} {
		got, err := a.ReleaseThinking(contract.UpstreamAccount{}, tc.model)
		if err != nil || got != tc.release {
			t.Error("wrong thinking family rule")
		}
	}
}

type fakeCtx struct {
	contract.Ctx
	raw     json.RawMessage
	reg     *fakeRegistry
	dispose []func()
}

func (c *fakeCtx) Config() json.RawMessage     { return c.raw }
func (c *fakeCtx) Registry() contract.Registry { return c.reg }
func (c *fakeCtx) OnDispose(f func())          { c.dispose = append(c.dispose, f) }

type fakeRegistry struct {
	contract.Registry
	upstream contract.Upstream
	fail     error
	removed  bool
}

func (r *fakeRegistry) Upstream(name string, a contract.Upstream) (contract.Undo, error) {
	if r.fail != nil {
		return nil, r.fail
	}
	if name != "anthropic" {
		return nil, errors.New("wrong adapter name")
	}
	r.upstream = a
	return func() { r.removed = true }, nil
}

func TestApplyRegistersAndDisposes(t *testing.T) {
	for _, raw := range []string{"", "null", "{}"} {
		c := &fakeCtx{raw: json.RawMessage(raw), reg: &fakeRegistry{}}
		if err := apply(c); err != nil {
			t.Fatal(err)
		}
		if c.reg.upstream == nil || len(c.dispose) != 2 {
			t.Fatal("adapter not registered")
		}
		for _, f := range c.dispose {
			f()
		}
		if !c.reg.removed {
			t.Error("registration not disposed")
		}
	}
	for _, raw := range []string{`{"extra":true}`, `[]`, `{} {}`, `{`} {
		c := &fakeCtx{raw: json.RawMessage(raw), reg: &fakeRegistry{}}
		if err := apply(c); err == nil || c.reg.upstream != nil {
			t.Error("plugin settings accepted")
		}
	}
	sentinel := errors.New("registry unavailable")
	c := &fakeCtx{reg: &fakeRegistry{fail: sentinel}}
	if err := apply(c); !errors.Is(err, sentinel) || len(c.dispose) != 0 {
		t.Error("registration failure lost")
	}
	found := false
	for _, m := range contract.Registered() {
		if m.ID == ID {
			found = true
		}
	}
	if !found {
		t.Error("missing manifest")
	}
}

func TestSendRejectsInvalidAttempt(t *testing.T) {
	for _, tc := range []struct{ body, model string }{{`{`, "m"}, {`[]`, "m"}, {`{}`, ""}} {
		_, err := newAdapter().Send(context.Background(), testCall(true), attempt(tc.body, tc.model), account(t, "https://example.com"))
		var internal *contract.InternalError
		if !errors.As(err, &internal) {
			t.Error("bad request is not an internal error")
		}
	}
	for _, acc := range []contract.UpstreamAccount{{ID: "a"}, {ID: "a", Settings: account(t, "https://example.com").Settings}} {
		_, err := newAdapter().Send(context.Background(), testCall(true), attempt(`{}`, "m"), acc)
		var internal *contract.InternalError
		if !errors.As(err, &internal) {
			t.Error("bad account is not an internal error")
		}
	}
}
