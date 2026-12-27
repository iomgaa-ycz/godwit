package modellist

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestParsePageReadsDataThenModels(t *testing.T) {
	for _, c := range []struct {
		name string
		body string
		want []string
	}{
		{"data", `{"data":[{"id":"b"},{"id":"a"}]}`, []string{"b", "a"}},
		{"data empty falls to models", `{"data":[],"models":[{"name":"m"}]}`, []string{"m"}},
		{"data missing", `{"models":[{"id":"x"}]}`, []string{"x"}},
		{"id wins over name", `{"data":[{"id":"i","name":"n"}]}`, []string{"i"}},
		{"name when id empty", `{"data":[{"id":"","name":"n"}]}`, []string{"n"}},
		{"both empty skipped", `{"data":[{"id":"","name":""},{"id":"k"}]}`, []string{"k"}},
		{"order kept, spelling untouched", `{"data":[{"id":" Z "},{"id":"a"}]}`, []string{" Z ", "a"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := ParsePage([]byte(c.body))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(p.Names, "|") != strings.Join(c.want, "|") {
				t.Fatalf("names %q, want %q", p.Names, c.want)
			}
		})
	}
}

func TestParsePageRefusesAnswersThatAreNotModelLists(t *testing.T) {
	for _, body := range []string{`{}`, `null`, `{"data":null}`, `{"error":{"message":"no"}}`, `[]`, `"text"`, `not json`} {
		if _, err := ParsePage([]byte(body)); err == nil {
			t.Errorf("ParsePage(%s) accepted an answer that is not a model list", body)
		}
	}
	for _, body := range []string{`{"data":[]}`, `{"models":[]}`, `{"data":null,"models":[]}`} {
		p, err := ParsePage([]byte(body))
		if err != nil {
			t.Errorf("ParsePage(%s) = %v, want an empty list", body, err)
		}
		if len(p.Names) != 0 {
			t.Errorf("ParsePage(%s) gave %q, want no names", body, p.Names)
		}
	}
}

func TestParseCodexRefusesAnswersThatAreNotModelLists(t *testing.T) {
	for _, body := range []string{`{}`, `null`, `{"models":null}`, `{"error":{"message":"no"}}`, `[]`, `not json`} {
		if _, err := ParseCodex([]byte(body)); err == nil {
			t.Errorf("ParseCodex(%s) accepted an answer that is not a model list", body)
		}
	}
	got, err := ParseCodex([]byte(`{"models":[]}`))
	if err != nil || len(got) != 0 {
		t.Errorf("ParseCodex of an empty list = %q, %v, want no names and no error", got, err)
	}
}

func TestFilterDropsNonChatNames(t *testing.T) {
	keep := []string{"gpt-4o", "MiniMax-M3", "deepseek-chat", "claude-sonnet-4"}
	drop := []string{
		"text-embedding-3-small", "gpt-4o-mini-tts", "gpt-image-1", "gpt-audio", "gemini-live-2",
		"robotics-x", "computer-use-preview", "o3-deep-research", "gpt-4o-transcribe", "whisper-1", "gpt-4o-realtime",
		"omni-moderation", "dall-e-3", "sora-2", "imagen-3", "imagine-v1", "flux-1", "seedream-3",
		"cogview-3", "stable-diffusion-xl", "sdxl-1", "wanx-v2", "kolors-2", "hidream-1", "banana-x",
	}
	for _, n := range keep {
		if !ChatModel(n) {
			t.Errorf("%q was dropped, want kept", n)
		}
	}
	for _, n := range drop {
		if ChatModel(n) {
			t.Errorf("%q was kept, want dropped", n)
		}
	}
	if ChatModel("GPT-IMAGE-1") {
		t.Error("filtering must be case-insensitive")
	}
	if !ChatModel("tts-1-hd") {
		t.Error("the word is -tts with its hyphen, so a name merely starting with tts is kept")
	}
	if got := Filter([]string{"gpt-4o", "dall-e-3", "MiniMax-M3"}); len(got) != 2 || got[0] != "gpt-4o" || got[1] != "MiniMax-M3" {
		t.Fatalf("Filter kept %q, want the two chat models in order", got)
	}
}

func TestParseCodexSortsByPriorityAndDropsHidden(t *testing.T) {
	body := `{"models":[
		{"slug":"c","priority":2},
		{"slug":"","priority":0},
		{"slug":"a","priority":1,"visibility":"hide"},
		{"slug":"b","priority":1},
		{"slug":"d","priority":2}
	]}`
	got, err := ParseCodex([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "b|c|d" {
		t.Fatalf("names %q, want b|c|d (priority ascending, stable, hidden and empty dropped)", got)
	}
}

func serve(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *http.Client) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(h))
	t.Cleanup(srv.Close)
	return srv, NoRedirect(srv.Client())
}

func TestCollectPaginatesWithAfterID(t *testing.T) {
	var seen []string
	srv, client := serve(t, func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.RawQuery)
		if r.URL.Query().Get("after_id") == "" {
			_, _ = w.Write([]byte(`{"data":[{"id":"a"}],"has_more":true,"last_id":"a"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"b"}],"has_more":false}`))
	})
	names, err := Collect(t.Context(), PageBytes, nil, func(_ context.Context, after string) (*http.Response, error) {
		return client.Get(PageURL(srv.URL+"/models", after)) //nolint:noctx
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(names, "|") != "a|b" {
		t.Fatalf("names %q, want a|b", names)
	}
	if len(seen) != 2 || !strings.Contains(seen[1], "after_id=a") || !strings.Contains(seen[1], "limit=1000") {
		t.Fatalf("queries %q, want the second page to carry after_id=a and limit=1000", seen)
	}
}

func TestCollectFailsWholeList(t *testing.T) {
	for _, c := range []struct {
		name string
		body func(n int, after string) string
		want string
	}{
		{"no position", func(int, string) string {
			return `{"data":[{"id":"a"}],"has_more":true,"last_id":""}`
		}, "no new position"},
		{"same position", func(_ int, after string) string {
			return `{"data":[{"id":"a"}],"has_more":true,"last_id":"` + after + `"}`
		}, "no new position"},
		{"never ends", func(n int, _ string) string {
			return `{"data":[{"id":"a"}],"has_more":true,"last_id":"p` + strconv.Itoa(n) + `"}`
		}, "more than 20 pages"},
		{"not a list", func(int, string) string { return `not json` }, "decode the model list"},
		{"an object without a list", func(int, string) string { return `{"error":{"message":"no"}}` }, "neither data nor models"},
		{"null", func(int, string) string { return `null` }, "not a JSON object"},
	} {
		t.Run(c.name, func(t *testing.T) {
			n := 0
			srv, client := serve(t, func(w http.ResponseWriter, r *http.Request) {
				n++
				_, _ = w.Write([]byte(c.body(n, r.URL.Query().Get("after_id"))))
			})
			_, err := Collect(t.Context(), PageBytes, nil, func(_ context.Context, after string) (*http.Response, error) {
				return client.Get(PageURL(srv.URL+"/models", after)) //nolint:noctx
			})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want one containing %q", err, c.want)
			}
		})
	}
}

func TestCollectStopsOverTheNameLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"data":[`)
	for i := 0; i <= MaxNames; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"id":"m`)
		b.WriteString(strings.Repeat("x", i%3))
		b.WriteString(string(rune('a' + i%26)))
		b.WriteString(`"}`)
	}
	b.WriteString(`]}`)
	srv, client := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(b.String()))
	})
	_, err := Collect(t.Context(), PageBytes, nil, func(_ context.Context, _ string) (*http.Response, error) {
		return client.Get(srv.URL + "/models") //nolint:noctx
	})
	if err == nil || !strings.Contains(err.Error(), "more than 4096 models") {
		t.Fatalf("error %v, want the 4096 limit to fail the whole list", err)
	}
}

func TestCollectReportsStatusAndRefusesRedirects(t *testing.T) {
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
			srv, client := serve(t, func(w http.ResponseWriter, _ *http.Request) {
				if c.loc != "" {
					w.Header().Set("Location", c.loc)
				}
				w.WriteHeader(c.status)
			})
			_, err := Collect(t.Context(), PageBytes, nil, func(_ context.Context, _ string) (*http.Response, error) {
				return client.Get(srv.URL + "/models") //nolint:noctx
			})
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

func TestCollectHonoursContextAndPageSize(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	srv, client := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	})
	_, err := Collect(ctx, PageBytes, nil, func(_ context.Context, _ string) (*http.Response, error) {
		return client.Get(srv.URL + "/models") //nolint:noctx
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v, want context.Canceled", err)
	}

	big, small := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"` + strings.Repeat("x", 4096) + `"}]}`))
	})
	_, err = Collect(t.Context(), 64, nil, func(_ context.Context, _ string) (*http.Response, error) {
		return small.Get(big.URL + "/models") //nolint:noctx
	})
	if err == nil || !strings.Contains(err.Error(), "over 64 bytes") {
		t.Fatalf("error %v, want the page size limit to fail the whole list", err)
	}
}
