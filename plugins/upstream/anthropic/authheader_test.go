package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestAuthHeaderChoice(t *testing.T) {
	for _, tc := range []struct {
		name, host, option string
		key, bearer        bool
	}{
		{"omitted", "relay.example", "", true, true},
		{"empty", "relay.example", `,"auth_header":""`, true, true},
		{"both", "relay.example", `,"auth_header":"both"`, true, true},
		{"key", "relay.example", `,"auth_header":"x-api-key"`, true, false},
		{"bearer", "relay.example", `,"auth_header":"bearer"`, false, true},
		{"official-bearer", "anthropic.com", `,"auth_header":"bearer"`, true, false},
		{"official-key", "api.anthropic.com", `,"auth_header":"x-api-key"`, true, false},
		{"official-both", "API.ANTHROPIC.COM", `,"auth_header":"both"`, true, false},
		{"official-empty", "api.anthropic.com", `,"auth_header":""`, true, false},
		{"suffix-bearer", "notanthropic.com", `,"auth_header":"bearer"`, false, true},
		{"prefix-both", "anthropic.com.relay.example", `,"auth_header":"both"`, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newAdapter()
			t.Cleanup(a.client.CloseIdleConnections)
			settings, err := a.ParseAccount(json.RawMessage(`{"base_url":"https://` + tc.host + `"` + tc.option + `}`))
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			a.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				x, b := r.Header.Values("X-Api-Key"), r.Header.Values("Authorization")
				if tc.key && (len(x) != 1 || x[0] != testKey) || !tc.key && len(x) != 0 || tc.bearer && (len(b) != 1 || b[0] != "Bearer "+testKey) || !tc.bearer && len(b) != 0 {
					t.Error("auth header set differs from the selected mode")
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(textStream()))}, nil
			})
			rep, err := a.Send(context.Background(), testCall(true), attempt(`{}`, "glm-5.3"), contract.UpstreamAccount{ID: "a", Settings: settings, Credential: contract.NewCredential([]byte(testKey))})
			if err != nil {
				t.Fatal(err)
			}
			drain(t, rep.Stream)
			if calls != 1 {
				t.Error("expected exactly one upstream request")
			}
		})
	}
}

func TestAuthHeaderRejectsInvalidSettings(t *testing.T) {
	a := newAdapter()
	t.Cleanup(a.client.CloseIdleConnections)
	a.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("invalid settings reached the upstream")
		return nil, io.ErrUnexpectedEOF
	})
	for _, option := range []string{`"unknown"`, `"Bearer"`, `"bearer "`, `" x-api-key"`, `null`, `true`, `1`, `[]`, `{}`} {
		for _, host := range []string{"relay.example", "api.anthropic.com"} {
			if _, err := a.ParseAccount(json.RawMessage(`{"base_url":"https://` + host + `","auth_header":` + option + `}`)); err == nil {
				t.Error("invalid auth_header accepted")
			}
		}
	}
	for _, raw := range []string{
		`{"base_url":"https://relay.example","auth_header":"bearer","extra":1}`,
		`{"base_url":"https://relay.example","auth_header":"bearer"} {}`,
		`{"base_url":"https://relay.example?x=y","auth_header":"bearer"}`,
		`{"base_url":"https://relay.example#part","auth_header":"bearer"}`,
		`{"base_url":"https://user:pass@relay.example","auth_header":"bearer"}`,
		`{"base_url":"/relative","auth_header":"bearer"}`,
		`{"auth_header":"bearer"}`,
	} {
		if _, err := a.ParseAccount(json.RawMessage(raw)); err == nil {
			t.Error("invalid account settings accepted with auth_header")
		}
	}
}
