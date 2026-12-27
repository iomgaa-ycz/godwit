package codex

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/codexauth"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/modellist"
)

func listedNames(got []contract.ListedModel) string {
	out := make([]string, 0, len(got))
	for _, m := range got {
		out = append(out, m.Name)
	}
	return strings.Join(out, "|")
}

func TestListModelsRedactsTokensAfterRenewal(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"error":{"message":"access-marker new-access-marker refresh-marker id-marker"}}`)
	}))
	defer srv.Close()
	a, acct := newTestAdapter(t, srv, &fakeTokens{})
	_, err := a.ListModels(t.Context(), acct)
	var f *contract.Failure
	if !errors.As(err, &f) || f.Status != 502 || len(f.Raw) == 0 {
		t.Fatal(err)
	}
	if verr := f.Validate(); verr != nil || f.Protocol != modellist.FailureProtocol {
		t.Fatalf("the list failure does not validate: %v protocol=%q", verr, f.Protocol)
	}
	for _, secret := range []string{"access-marker", "new-access-marker", "refresh-marker", "id-marker"} {
		if strings.Contains(string(f.Raw)+f.Message+err.Error(), secret) {
			t.Fatalf("token %s escaped redaction", secret)
		}
	}
}

func TestListModelsSignsSortsAndFilters(t *testing.T) {
	var paths, queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		queries = append(queries, r.URL.RawQuery)
		if r.Header.Get("Authorization") != "Bearer access-marker" ||
			r.Header.Get("chatgpt-account-id") != "account-test" ||
			r.Header.Get("originator") != codexauth.Originator ||
			r.Header.Get("Accept") != "application/json" ||
			r.Header.Get("version") != "" || r.Header.Get("OpenAI-Beta") != "" || r.UserAgent() == "" {
			t.Error("the list request is not signed like a quota query")
		}
		_, _ = io.WriteString(w, `{"models":[
			{"slug":"gpt-5-codex","priority":2},
			{"slug":"","priority":0},
			{"slug":"gpt-5","priority":1,"visibility":"hide"},
			{"slug":"gpt-5","priority":1},
			{"slug":"gpt-5-image","priority":1},
			{"slug":"gpt-5-mini","priority":2}
		]}`)
	}))
	defer srv.Close()

	tokens := &fakeTokens{}
	a, acct := newTestAdapter(t, srv, tokens)
	got, err := a.ListModels(context.Background(), acct)
	if err != nil {
		t.Fatal(err)
	}
	if listedNames(got) != "gpt-5|gpt-5-codex|gpt-5-mini" {
		t.Fatalf("names %q, want the visible chat models by ascending priority", listedNames(got))
	}
	if len(paths) != 1 || paths[0] != "/models" {
		t.Fatalf("paths %q, want one GET <base>/models", paths)
	}
	if queries[0] != "client_version="+codexauth.Version {
		t.Fatalf("query %q, want client_version=%s", queries[0], codexauth.Version)
	}
	if tokens.gets != 1 || tokens.recovers != 0 {
		t.Fatalf("token gets %d recovers %d, want one get and no renewal", tokens.gets, tokens.recovers)
	}
}

func TestListModelsRenewsOnceOnUnauthorized(t *testing.T) {
	for _, again := range []bool{false, true} {
		t.Run(map[bool]string{false: "renewed", true: "still refused"}[again], func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 1 || again {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if r.Header.Get("Authorization") != "Bearer new-access-marker" {
					t.Error("the renewed token was not used")
				}
				_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-5","priority":1}]}`)
			}))
			defer srv.Close()
			tokens := &fakeTokens{}
			a, acct := newTestAdapter(t, srv, tokens)
			got, err := a.ListModels(context.Background(), acct)
			if again {
				var f *contract.Failure
				if !errors.As(err, &f) || f.Status != http.StatusUnauthorized {
					t.Fatalf("error %v, want a *contract.Failure with status 401", err)
				}
			} else if err != nil || listedNames(got) != "gpt-5" {
				t.Fatalf("names %q error %v, want the model after one renewal", listedNames(got), err)
			}
			if calls != 2 || tokens.recovers != 1 {
				t.Fatalf("calls %d recovers %d, want exactly one renewal and one re-list", calls, tokens.recovers)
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
		{"redirect is not followed", http.StatusFound, "https://elsewhere.example.com/models"},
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
			a, acct := newTestAdapter(t, srv, &fakeTokens{})
			_, err := a.ListModels(context.Background(), acct)
			var f *contract.Failure
			if !errors.As(err, &f) || f.Status != c.status {
				t.Fatalf("error %v, want a *contract.Failure with status %d", err, c.status)
			}
		})
	}
}

func TestListModelsConnectionFailureHasStatusZero(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	a, acct := newTestAdapter(t, srv, &fakeTokens{})
	acct.Settings = settings{BaseURL: srv.URL}
	srv.Close()
	_, err := a.ListModels(context.Background(), acct)
	var f *contract.Failure
	if !errors.As(err, &f) || f.Status != 0 {
		t.Fatalf("error %v, want a *contract.Failure with status 0", err)
	}
	for _, marker := range []string{"access-marker", "refresh-marker", "id-marker", "seed-marker"} {
		if strings.Contains(err.Error(), marker) {
			t.Fatalf("the error prints the token %q: %v", marker, err)
		}
	}
}

func TestListModelsHonoursContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"models":[{"slug":"a"}]}`)
	}))
	defer srv.Close()
	a, acct := newTestAdapter(t, srv, &fakeTokens{})
	if _, err := a.ListModels(ctx, acct); !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v, want context.Canceled", err)
	}
}

func TestListModelsRefusesOversizeAnswersAndTooManyNames(t *testing.T) {
	var many strings.Builder
	many.WriteString(`{"models":[`)
	for i := 0; i <= modellist.MaxNames; i++ {
		if i > 0 {
			many.WriteByte(',')
		}
		many.WriteString(`{"slug":"m`)
		many.WriteString(strings.Repeat("x", i%5))
		many.WriteByte(byte('a' + i%26))
		many.WriteString(`","priority":1}`)
	}
	many.WriteString(`]}`)

	for _, c := range []struct {
		name, body, want string
	}{
		{"answer over 4 MiB", `{"models":[{"slug":"a"}],"pad":"` + strings.Repeat("x", modellist.CodexBytes) + `"}`, "over 4194304 bytes"},
		{"more than 4096 names", many.String(), "more than 4096 models"},
		{"not a model list", `{"error":{"message":"no"}}`, "has no models"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, c.body)
			}))
			defer srv.Close()
			a, acct := newTestAdapter(t, srv, &fakeTokens{})
			_, err := a.ListModels(context.Background(), acct)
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
	a, acct := newTestAdapter(t, srv, &fakeTokens{})
	got, err := a.ListModels(context.Background(), acct)
	if err != nil {
		t.Fatalf("an empty but well-formed list must not be an error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("names %q, want none", listedNames(got))
	}
}
