package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/buildinfo"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestSendUserAgent(t *testing.T) {
	original := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = original })
	buildinfo.Version = "0.0.0-test"
	for name, tc := range map[string]struct{ option, want string }{
		"default":          {``, "godwit/0.0.0-test"},
		"override":         {`,"user_agent":"local-agent/1"`, "local-agent/1"},
		"empty":            {`,"user_agent":""`, "godwit/0.0.0-test"},
		"with auth_header": {`,"auth_header":"bearer","user_agent":"local-agent/1"`, "local-agent/1"},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAdapter()
			t.Cleanup(a.client.CloseIdleConnections)
			settings, err := a.ParseAccount(json.RawMessage(`{"base_url":"https://relay.example"` + tc.option + `}`))
			if err != nil {
				t.Fatal(err)
			}
			ua := ""
			a.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				ua = r.Header.Get("User-Agent")
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(textStream()))}, nil
			})
			rep, err := a.Send(context.Background(), testCall(true), attempt(`{}`, "glm-5.3"), contract.UpstreamAccount{ID: "a", Settings: settings, Credential: contract.NewCredential([]byte(testKey))})
			if err != nil {
				t.Fatal(err)
			}
			drain(t, rep.Stream)
			if ua != tc.want {
				t.Errorf("User-Agent %q, want %q", ua, tc.want)
			}
		})
	}
}

func TestParseAccountUserAgent(t *testing.T) {
	for name, raw := range map[string]string{
		"null":     `{"base_url":"https://relay.example","user_agent":null}`,
		"number":   `{"base_url":"https://relay.example","user_agent":7}`,
		"boolean":  `{"base_url":"https://relay.example","user_agent":true}`,
		"object":   `{"base_url":"https://relay.example","user_agent":{}}`,
		"array":    `{"base_url":"https://relay.example","user_agent":[]}`,
		"unknown":  `{"base_url":"https://relay.example","user_agent":"a","region":"eu"}`,
		"trailing": `{"base_url":"https://relay.example","user_agent":"a"} {}`,
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := (&adapter{}).ParseAccount(json.RawMessage(raw)); err == nil {
				t.Errorf("ParseAccount(%s) = %v, want an error", raw, got)
			}
		})
	}
	got, err := (&adapter{}).ParseAccount(json.RawMessage(`{"base_url":"https://relay.example","auth_header":"bearer","user_agent":"a"}`))
	if err != nil {
		t.Fatalf("auth_header with user_agent: %v", err)
	}
	s, ok := got.(accountSettings)
	if !ok || s.AuthHeader != "bearer" || s.Agent() != "a" {
		t.Errorf("settings %+v", got)
	}
}
