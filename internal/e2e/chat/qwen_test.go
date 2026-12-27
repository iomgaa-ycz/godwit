package chat_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"
)

func TestQwenReferenceAlignment(t *testing.T) {
	for _, name := range []string{"S1", "S2", "S3", "S4", "S5"} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile("../../../tools/refcapture/testdata/" + name + ".json") //nolint:gosec
			if err != nil {
				t.Fatal(err)
			}
			var fixture struct {
				Source          struct{ Project, Commit, Command string }
				ClientRequest   json.RawMessage `json:"client_request"`
				UpstreamSSE     string          `json:"upstream_sse"`
				UpstreamRequest struct {
					Method, Host, Path string
					BearerMatches      bool   `json:"bearer_matches_synthetic_key"`
					ContentType        string `json:"content_type"`
					Accept             string
					Body               json.RawMessage
				} `json:"upstream_request"`
				ClientStatus   int             `json:"client_status"`
				ClientResponse json.RawMessage `json:"client_response"`
				ClientSSE      string          `json:"client_sse"`
			}
			if err := json.Unmarshal(b, &fixture); err != nil {
				t.Fatal(err)
			}
			if fixture.Source.Commit != "ba319a7587923fc7a4ea3859658244d591261a59" || fixture.Source.Project != "magpie" || fixture.Source.Command == "" {
				t.Fatal("missing reference provenance")
			}
			var count atomic.Int32
			w := qwenWorld(t, fixture.UpstreamRequest.Host, func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				got, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				want := fixture.UpstreamRequest
				if r.Method != want.Method || r.Host != want.Host || r.URL.Path != want.Path || (r.Header.Get("Authorization") == "Bearer test-ref-key") != want.BearerMatches || r.Header.Get("Content-Type") != want.ContentType {
					t.Errorf("wire request identity mismatch: %s %s %s", r.Method, r.Host, r.URL.Path)
				}

				if !strings.Contains(want.Accept, "text/event-stream") || r.Header.Get("Accept") != "text/event-stream" {
					t.Error("missing SSE Accept")
				}
				for _, path := range []string{"model", "messages", "stream"} {
					compareQwenJSON(t, gjson.GetBytes(got, path).Raw, gjson.GetBytes(want.Body, path).Raw)
				}
				if name == "S2" {

					if gjson.GetBytes(want.Body, "stream_options").Exists() {
						t.Error("reference stream_options changed")
					}
					compareQwenJSON(t, gjson.GetBytes(got, "stream_options").Raw, `{"include_usage":true}`)
				} else {
					compareQwenJSON(t, gjson.GetBytes(got, "stream_options").Raw, gjson.GetBytes(want.Body, "stream_options").Raw)
				}
				if name == "S5" {
					for _, path := range []string{"tools.0.type", "tools.0.function.name", "tools.0.function.parameters"} {
						compareQwenJSON(t, gjson.GetBytes(got, path).Raw, gjson.GetBytes(want.Body, path).Raw)
					}
				}
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, fixture.UpstreamSSE) //nolint:errcheck,gosec
			})
			rep := w.call(string(fixture.ClientRequest))
			if rep.status != fixture.ClientStatus {
				t.Fatalf("status %d: %s", rep.status, rep.body)
			}
			if fixture.ClientSSE != "" {
				if got, want := qwenStreamSummary(t, string(rep.body)), qwenStreamSummary(t, fixture.ClientSSE); !reflect.DeepEqual(got, want) {
					t.Fatalf("stream differs: %+v want %+v", got, want)
				}
			} else {
				for _, path := range []string{"choices.0.message", "choices.0.finish_reason", "usage.prompt_tokens", "usage.completion_tokens", "usage.total_tokens"} {
					compareQwenJSON(t, gjson.GetBytes(rep.body, path).Raw, gjson.GetBytes(fixture.ClientResponse, path).Raw)
				}
			}
			if count.Load() != 1 {
				t.Fatalf("upstream calls %d", count.Load())
			}
			wantTokens(t, w.settledOnce(), tokens{in: 40, out: 5})
		})
	}
}

func compareQwenJSON(t *testing.T, got, want string) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal([]byte(got), &a); err != nil {
		t.Fatalf("invalid actual JSON %q: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatalf("invalid reference JSON %q: %v", want, err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("got %s, reference %s", got, want)
	}
}

type qwenSummary struct {
	Content, Reasoning, Finish string
	Prompt, Completion, Total  int
	Done                       bool
}

func qwenStreamSummary(t *testing.T, body string) qwenSummary {
	t.Helper()
	out, err := parseQwenStreamSummary(body)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestQwenStreamSummaryRejectsInvalidTermination(t *testing.T) {
	for _, body := range []string{
		"data: [DONE]\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"late\"}}]}\n\n",
		"data: [DONE]\n\ndata: [DONE]\n\n",
		"data: {}\n\n",
	} {
		if _, err := parseQwenStreamSummary(body); err == nil {
			t.Errorf("accepted invalid terminal sequence: %q", body)
		}
	}
}

func parseQwenStreamSummary(body string) (qwenSummary, error) {
	var out qwenSummary
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if out.Done {
			return out, errors.New("SSE data after terminal marker")
		}
		if data == "[DONE]" {
			out.Done = true
			continue
		}
		if !gjson.Valid(data) {
			return out, fmt.Errorf("invalid SSE data: %s", data)
		}
		out.Content += gjson.Get(data, "choices.0.delta.content").String()
		out.Reasoning += gjson.Get(data, "choices.0.delta.reasoning_content").String()
		if f := gjson.Get(data, "choices.0.finish_reason").String(); f != "" {
			out.Finish = f
		}
		if gjson.Get(data, "usage").IsObject() {
			out.Prompt = int(gjson.Get(data, "usage.prompt_tokens").Int())
			out.Completion = int(gjson.Get(data, "usage.completion_tokens").Int())
			out.Total = int(gjson.Get(data, "usage.total_tokens").Int())
		}
	}
	if !out.Done {
		return out, errors.New("no terminal SSE marker")
	}
	return out, nil
}
