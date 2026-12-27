package openaicompat

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func listedNames(got []contract.ListedModel) string {
	out := make([]string, 0, len(got))
	for _, m := range got {
		out = append(out, m.Name)
	}
	return strings.Join(out, "|")
}

func TestListModelsAddressesHeadersAndFilters(t *testing.T) {
	var paths, auths, accepts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		auths = append(auths, r.Header.Get("Authorization"))
		accepts = append(accepts, r.Header.Get("Accept"))
		if r.URL.Query().Get("after_id") == "" {
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"gpt-4o"},{"id":"dall-e-3"},{"id":"text-embedding-3-small"}],"has_more":true,"last_id":"text-embedding-3-small"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"MiniMax-M3"}],"has_more":false}`))
	}))
	defer srv.Close()

	got, err := newAdapter().ListModels(t.Context(), account(srv.URL+"/v1/"))
	if err != nil {
		t.Fatal(err)
	}
	if listedNames(got) != "gpt-4o|MiniMax-M3" {
		t.Fatalf("names %q, want the chat models of both pages in upstream order", listedNames(got))
	}
	if len(paths) != 2 || paths[0] != "/v1/models" || paths[1] != "/v1/models" {
		t.Fatalf("paths %q, want GET <base>/models for both pages", paths)
	}
	for i := range auths {
		if auths[i] != "Bearer "+testKey {
			t.Fatalf("Authorization %q, want the bearer credential", auths[i])
		}
		if accepts[i] != "application/json" {
			t.Fatalf("Accept %q, want application/json", accepts[i])
		}
	}
}

func TestListModelsKeepsTheUpstreamSpelling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"models":[{"name":" MiniMax-M3 "},{"name":"MiniMax-M3"}]}`))
	}))
	defer srv.Close()
	got, err := newAdapter().ListModels(t.Context(), account(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if listedNames(got) != " MiniMax-M3 |MiniMax-M3" {
		t.Fatalf("names %q, want the upstream spelling untouched", listedNames(got))
	}
}

func TestListModelsFailuresCarryTheStatus(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		loc    string
		want   int
	}{
		{"redirect is not followed", http.StatusFound, "https://elsewhere.example.com/models", http.StatusFound},
		{"unauthorized", http.StatusUnauthorized, "", http.StatusUnauthorized},
		{"server error", http.StatusInternalServerError, "", http.StatusInternalServerError},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if c.loc != "" {
					w.Header().Set("Location", c.loc)
				}
				w.WriteHeader(c.status)
			}))
			defer srv.Close()
			_, err := newAdapter().ListModels(t.Context(), account(srv.URL))
			var f *contract.Failure
			if !errors.As(err, &f) {
				t.Fatalf("error %v, want a *contract.Failure", err)
			}
			if f.Status != c.want {
				t.Fatalf("status %d, want %d", f.Status, c.want)
			}
		})
	}
}

func TestListModelsConnectionFailureHasStatusZero(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	_, err := newAdapter().ListModels(t.Context(), account(url))
	var f *contract.Failure
	if !errors.As(err, &f) {
		t.Fatalf("error %v, want a *contract.Failure", err)
	}
	if f.Status != 0 {
		t.Fatalf("status %d, want 0 for a connection failure", f.Status)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatalf("the error prints the credential: %v", err)
	}
}

func TestListModelsRefusesAnAccountWithoutAKey(t *testing.T) {
	acct := account("https://example.invalid")
	acct.Credential = contract.Credential{}
	if _, err := newAdapter().ListModels(t.Context(), acct); err == nil {
		t.Fatal("an account without a key listed models")
	}
}

func TestListModelsHonoursContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"a"}]}`))
	}))
	defer srv.Close()
	if _, err := newAdapter().ListModels(ctx, account(srv.URL)); !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v, want context.Canceled", err)
	}
}

func TestListModelsRedactsReturnedCredentials(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":{"message":"` + testKey + `"}}`))
	}))
	defer srv.Close()
	_, err := newAdapter().ListModels(t.Context(), account(srv.URL))
	var f *contract.Failure
	if !errors.As(err, &f) {
		t.Fatalf("error %v, want a *contract.Failure", err)
	}
	if len(f.Raw) == 0 || strings.Contains(string(f.Raw)+f.Message+err.Error(), testKey) {
		t.Fatal("upstream echoed key escaped redaction")
	}
}
