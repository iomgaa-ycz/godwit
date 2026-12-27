package typesafe

import (
	"context"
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
	f := failureOf(t, err)
	if len(f.Raw) == 0 {
		t.Fatal("the failure carries no upstream body to check")
	}
}

func TestListModelsAddressesHeadersAndPaginates(t *testing.T) {
	var paths, queries, auths, accepts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		queries = append(queries, r.URL.RawQuery)
		auths = append(auths, r.Header.Get("Authorization"))
		accepts = append(accepts, r.Header.Get("Accept"))
		if r.URL.Query().Get("after_id") == "" {
			_, _ = io.WriteString(w, `{"models":[{"name":"jev-1.14.0","description":"d","release_date":"2026-01-01"},{"name":"jev-tts-1"}],"has_more":true,"last_id":"jev-tts-1"}`)
			return
		}
		_, _ = io.WriteString(w, `{"models":[{"name":"jev-preview"}],"has_more":false}`)
	}))
	defer srv.Close()

	got, err := newAdapter().ListModels(t.Context(), account(t, srv.URL+"/v1/"))
	if err != nil {
		t.Fatal(err)
	}
	if listedNames(got) != "jev-1.14.0|jev-preview" {
		t.Fatalf("names %q, want the chat models of both pages in upstream order", listedNames(got))
	}
	if len(paths) != 2 || paths[0] != "/v1/models" || paths[1] != "/v1/models" {
		t.Fatalf("paths %q, want GET <base>/models for both pages", paths)
	}
	if queries[0] != "" || !strings.Contains(queries[1], "after_id=jev-tts-1") || !strings.Contains(queries[1], "limit=1000") {
		t.Fatalf("queries %q, want the first page as written and the second with after_id and limit=1000", queries)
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

func TestListModelsFailuresCarryTheStatus(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		loc    string
	}{
		{"redirect is not followed", http.StatusFound, "https://elsewhere.example.com/models"},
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
			_, err := newAdapter().ListModels(t.Context(), account(t, srv.URL))
			f := failureOf(t, err)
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
	f := failureOf(t, err)
	if f.Status != 0 {
		t.Fatalf("status %d, want 0 for a connection failure", f.Status)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatalf("the error prints the credential: %v", err)
	}
}

func TestListModelsRefusesAnAccountWithoutAKey(t *testing.T) {
	acct := account(t, "https://api.typesafe.invalid/v1")
	acct.Credential = contract.Credential{}
	if _, err := newAdapter().ListModels(t.Context(), acct); err == nil {
		t.Fatal("an account without a key listed models")
	}
}

func TestListModelsHonoursContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"models":[{"name":"a"}]}`)
	}))
	defer srv.Close()
	if _, err := newAdapter().ListModels(ctx, account(t, srv.URL)); !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v, want context.Canceled", err)
	}
}

func TestListModelsRefusesOversizePagesAndTooManyNames(t *testing.T) {
	var many strings.Builder
	many.WriteString(`{"models":[`)
	for i := 0; i <= modellist.MaxNames; i++ {
		if i > 0 {
			many.WriteByte(',')
		}
		many.WriteString(`{"name":"m`)
		many.WriteString(strings.Repeat("x", i%5))
		many.WriteByte(byte('a' + i%26))
		many.WriteString(`"}`)
	}
	many.WriteString(`]}`)

	for _, c := range []struct {
		name, body, want string
	}{
		{"page over 8 MiB", `{"models":[{"name":"a"}],"pad":"` + strings.Repeat("x", modellist.PageBytes) + `"}`, "over 8388608 bytes"},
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
		_, _ = io.WriteString(w, `{"models":[]}`)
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
