package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/modellist"
)

func listedNames(got []contract.ListedModel) string {
	out := make([]string, 0, len(got))
	for _, m := range got {
		out = append(out, m.Name)
	}
	return strings.Join(out, "|")
}

func TestListModelsRedactsReturnedCredentials(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"error":{"message":"`+testKey+`"}}`)
	}))
	defer srv.Close()
	_, err := newAdapter().ListModels(t.Context(), account(t, srv.URL))
	var f *contract.Failure
	if !errors.As(err, &f) {
		t.Fatalf("error %v, want a *contract.Failure", err)
	}
	if len(f.Raw) == 0 || strings.Contains(string(f.Raw)+f.Message+err.Error(), testKey) {
		t.Fatal("upstream echoed key escaped redaction")
	}
}

func TestListModelsAddressesHeadersAndPaginates(t *testing.T) {
	var paths, queries, versions, accepts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		queries = append(queries, r.URL.RawQuery)
		versions = append(versions, r.Header.Get("anthropic-version"))
		accepts = append(accepts, r.Header.Get("Accept"))
		if r.URL.Query().Get("after_id") == "" {
			_, _ = io.WriteString(w, `{"data":[{"id":"claude-sonnet-4"},{"id":"claude-embedding-1"}],"has_more":true,"last_id":"claude-embedding-1"}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"claude-opus-4"}],"has_more":false}`)
	}))
	defer srv.Close()

	got, err := newAdapter().ListModels(t.Context(), account(t, srv.URL+"/v1/messages"))
	if err != nil {
		t.Fatal(err)
	}
	if listedNames(got) != "claude-sonnet-4|claude-opus-4" {
		t.Fatalf("names %q, want the chat models of both pages in upstream order", listedNames(got))
	}
	if len(paths) != 2 || paths[0] != "/v1/models" || paths[1] != "/v1/models" {
		t.Fatalf("paths %q, want GET <base>/v1/models for both pages", paths)
	}
	if !strings.Contains(queries[0], "limit=1000") || strings.Contains(queries[0], "after_id") {
		t.Fatalf("first query %q, want limit=1000 on the first page", queries[0])
	}
	if !strings.Contains(queries[1], "after_id=claude-embedding-1") || !strings.Contains(queries[1], "limit=1000") {
		t.Fatalf("second query %q, want after_id and limit=1000", queries[1])
	}
	for i := range versions {
		if versions[i] != "2023-06-01" {
			t.Fatalf("anthropic-version %q, want 2023-06-01", versions[i])
		}
		if accepts[i] != "application/json" {
			t.Fatalf("Accept %q, want application/json", accepts[i])
		}
	}
}

func TestListModelsAuthHeadersMatchSend(t *testing.T) {
	for _, tc := range []struct {
		name, host, option string
		key, bearer        bool
	}{
		{"omitted", "relay.example", "", true, true},
		{"key", "relay.example", `,"auth_header":"x-api-key"`, true, false},
		{"bearer", "relay.example", `,"auth_header":"bearer"`, false, true},
		{"official-bearer", "api.anthropic.com", `,"auth_header":"bearer"`, true, false},
		{"official-key", "api.anthropic.com", `,"auth_header":"x-api-key"`, true, false},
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
				if r.URL.Path != "/v1/models" || r.URL.Query().Get("limit") != "1000" {
					t.Errorf("listed %s?%s, want /v1/models?limit=1000", r.URL.Path, r.URL.RawQuery)
				}
				x, b := r.Header.Values("X-Api-Key"), r.Header.Values("Authorization")
				if tc.key && (len(x) != 1 || x[0] != testKey) || !tc.key && len(x) != 0 || tc.bearer && (len(b) != 1 || b[0] != "Bearer "+testKey) || !tc.bearer && len(b) != 0 {
					t.Error("auth header set differs from the selected mode")
				}
				return &http.Response{
					StatusCode: http.StatusOK, Header: http.Header{},
					Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"claude-sonnet-4"}]}`)),
				}, nil
			})
			got, err := a.ListModels(context.Background(), contract.UpstreamAccount{
				ID: "a", Settings: settings, Credential: contract.NewCredential([]byte(testKey)),
			})
			if err != nil {
				t.Fatal(err)
			}
			if calls != 1 || listedNames(got) != "claude-sonnet-4" {
				t.Fatalf("calls %d names %q, want one request and the listed model", calls, listedNames(got))
			}
		})
	}
}

func TestListModelsFailuresCarryTheStatus(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		loc    string
	}{
		{"redirect is not followed", http.StatusFound, "https://elsewhere.example.com/v1/models"},
		{"unauthorized", http.StatusUnauthorized, ""},
		{"server error", http.StatusInternalServerError, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if c.loc != "" {
					w.Header().Set("Location", c.loc)
				}
				w.WriteHeader(c.status)
			}))
			defer srv.Close()
			_, err := newAdapter().ListModels(t.Context(), account(t, srv.URL+"/v1"))
			f := failure(t, err)
			if f.Status != c.status {
				t.Fatalf("status %d, want %d", f.Status, c.status)
			}
		})
	}
}

func TestListModelsConnectionFailureHasStatusZero(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	_, err := newAdapter().ListModels(t.Context(), account(t, url))
	f := failure(t, err)
	if f.Status != 0 {
		t.Fatalf("status %d, want 0 for a connection failure", f.Status)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatalf("the error prints the credential: %v", err)
	}
}

func TestListModelsRefusesAnAccountWithoutAKey(t *testing.T) {
	acct := account(t, "https://relay.example")
	acct.Credential = contract.Credential{}
	if _, err := newAdapter().ListModels(t.Context(), acct); err == nil {
		t.Fatal("an account without a key listed models")
	}
}

func TestListModelsHonoursContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"a"}]}`)
	}))
	defer srv.Close()
	if _, err := newAdapter().ListModels(ctx, account(t, srv.URL)); !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v, want context.Canceled", err)
	}
}

func TestListModelsRefusesOversizePagesAndTooManyNames(t *testing.T) {
	var many strings.Builder
	many.WriteString(`{"data":[`)
	for i := 0; i <= modellist.MaxNames; i++ {
		if i > 0 {
			many.WriteByte(',')
		}
		many.WriteString(`{"id":"m`)
		many.WriteString(strings.Repeat("x", i%5))
		many.WriteByte(byte('a' + i%26))
		many.WriteString(`"}`)
	}
	many.WriteString(`]}`)

	for _, c := range []struct {
		name, body, want string
	}{
		{"page over 8 MiB", `{"data":[{"id":"a"}],"pad":"` + strings.Repeat("x", modellist.PageBytes) + `"}`, "over 8388608 bytes"},
		{"more than 4096 names", many.String(), "more than 4096 models"},
		{"not a model list", `{"error":{"message":"no"}}`, "neither data nor models"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, c.body)
			}))
			defer srv.Close()
			_, err := newAdapter().ListModels(t.Context(), account(t, srv.URL))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want one containing %q", err, c.want)
			}
		})
	}
}

func TestListModelsKeepsAnEmptyListAsAnEmptyList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer srv.Close()
	got, err := newAdapter().ListModels(t.Context(), account(t, srv.URL))
	if err != nil {
		t.Fatalf("an empty but well-formed list must not be an error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("names %q, want none", listedNames(got))
	}
}
