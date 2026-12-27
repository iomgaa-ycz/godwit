package chat_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

func TestCodexGeneratedToolIDsRemainDistinct(t *testing.T) {
	dir := t.TempDir()
	var seen []gjson.Result
	s, _ := codexServer(t, func(w http.ResponseWriter, r *http.Request, _ int32) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		seen = gjson.GetBytes(body, "input").Array()
		sse(w, codexText)
	})
	w := newWorld(t, codexOptions(t, dir, codexAccount(t, dir, s.URL, true)))
	body := `{"model":` + strconv.Quote(model) + `,"messages":[{"role":"assistant","tool_calls":[{"type":"function","function":{"name":"first"}},{"id":"call_1","type":"function","function":{"name":"second"}}]},{"role":"tool","content":"first output"},{"role":"tool","tool_call_id":"call_1","content":"second output"},{"role":"assistant","tool_calls":[{"type":"function","function":{"name":"third"}}]},{"role":"tool","content":"third output"}]}`
	if got := w.call(body); got.status != 200 {
		t.Fatal(got.status)
	}
	if len(seen) != 6 {
		t.Fatalf("lost tool history: %v", seen)
	}
	first, second, third := seen[0].Get("call_id").String(), seen[1].Get("call_id").String(), seen[4].Get("call_id").String()
	if first == "" || third == "" || first == second || first == third || second == third || second != "call_1" {
		t.Fatal("tool calls lost their distinct identities")
	}
	for _, tc := range []struct {
		at       int
		id, text string
	}{{2, first, "first output"}, {3, second, "second output"}, {5, third, "third output"}} {
		if seen[tc.at].Get("call_id").String() != tc.id || seen[tc.at].Get("output").String() != tc.text {
			t.Fatal("a real tool result was lost or paired with the wrong call")
		}
	}
}

func TestCodexParallelUnnamedResultsRemainDistinct(t *testing.T) {
	dir := t.TempDir()
	var seen []gjson.Result
	s, _ := codexServer(t, func(w http.ResponseWriter, r *http.Request, _ int32) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		seen = gjson.GetBytes(body, "input").Array()
		sse(w, codexText)
	})
	w := newWorld(t, codexOptions(t, dir, codexAccount(t, dir, s.URL, true)))
	body := `{"model":` + strconv.Quote(model) + `,"messages":[{"role":"assistant","tool_calls":[{"type":"function","function":{"name":"first"}},{"type":"function","function":{"name":"second"}}]},{"role":"tool","content":"real-first"},{"role":"tool","content":"real-second"},{"role":"tool","content":"extra-real-result"}]}`
	if got := w.call(body); got.status != 200 {
		t.Fatal(got.status)
	}
	if len(seen) != 5 {
		t.Fatalf("lost tool history: %v", seen)
	}
	for i, text := range []string{"real-first", "real-second"} {
		if seen[i+2].Get("type").String() != "function_call_output" || seen[i].Get("call_id").String() != seen[i+2].Get("call_id").String() || seen[i+2].Get("output").String() != text {
			t.Fatalf("real result lost or mismatched: %v", seen)
		}
	}
	if seen[0].Get("call_id").String() == seen[1].Get("call_id").String() || !strings.Contains(seen[4].Get("content.0.text").String(), "extra-real-result") {
		t.Fatal("unnamed results were merged or an unmatched result was dropped")
	}
}

func TestCodexSchemaNumberPrecision(t *testing.T) {
	for _, kind := range []string{"tool", "format"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()

			const schema = `{"type":"object","properties":{"id":{"enum":[9007199254740993,18446744073709551615,-9007199254740993]},"value":{"const":1.234567890123456789}}}`
			seen := ""
			s, _ := codexServer(t, func(w http.ResponseWriter, r *http.Request, _ int32) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				path := "tools.0.parameters"
				if kind == "format" {
					path = "text.format.schema"
				}
				seen = gjson.GetBytes(body, path).Raw
				sse(w, codexText)
			})
			w := newWorld(t, codexOptions(t, dir, codexAccount(t, dir, s.URL, true)))
			extra := `,"tools":[{"type":"function","function":{"name":"f","parameters":` + schema + `}}]`
			if kind == "format" {
				extra = `,"response_format":{"type":"json_schema","json_schema":{"name":"r","schema":` + schema + `}}`
			}
			if got := w.call(request(false, extra)); got.status != 200 {
				t.Fatal(got.status)
			}
			for _, path := range []string{"properties.id.enum.0", "properties.id.enum.1", "properties.id.enum.2", "properties.value.const"} {
				if got, want := gjson.Get(seen, path).Raw, gjson.Get(schema, path).Raw; got != want {
					t.Errorf("%s changed: got %s want %s", path, got, want)
				}
			}
		})
	}
}

func TestCodexEmptyHistoryArguments(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{"", "{}"},
		{"null", "{}"},
		{`""`, "{}"},
		{" \n null \t", "{}"},
		{`{"input":"null"}`, `{"input":"null"}`},
		{`{"input":"\"\""}`, `{"input":"\"\""}`},
		{`{"id":9007199254740993}`, `{"id":9007199254740993}`},
		{"not json", `{"input":"not json"}`},
	} {
		t.Run(strconv.Quote(tc.args), func(t *testing.T) {
			dir := t.TempDir()
			seen := ""
			s, _ := codexServer(t, func(w http.ResponseWriter, r *http.Request, _ int32) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				seen = gjson.GetBytes(body, "input.1.arguments").String()
				sse(w, codexText)
			})
			w := newWorld(t, codexOptions(t, dir, codexAccount(t, dir, s.URL, true)))
			body := `{"model":` + strconv.Quote(model) + `,"messages":[{"role":"user","content":"hi"},{"role":"assistant","tool_calls":[{"id":"c","type":"function","function":{"name":"f","arguments":` + strconv.Quote(tc.args) + `}}]},{"role":"tool","tool_call_id":"c","content":"result"}]}`
			if got := w.call(body); got.status != 200 {
				t.Fatal(got.status)
			}
			if seen != tc.want {
				t.Errorf("arguments = %s, want %s", seen, tc.want)
			}
		})
	}
}

func TestCodexInterleavedToolAndContent(t *testing.T) {
	const frames = `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","call_id":"c0","name":"f"}}

data: {"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"a\":"}

data: {"type":"response.output_text.delta","output_index":1,"delta":"working"}

data: {"type":"response.reasoning_text.delta","output_index":2,"delta":"thinking"}

data: {"type":"response.refusal.delta","output_index":3,"delta":"refused"}

data: {"type":"response.function_call_arguments.delta","output_index":0,"delta":"1}"}

data: {"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","call_id":"c0","name":"f","arguments":"{\"a\":1}"}}

data: {"type":"response.completed","response":{"usage":{"output_tokens":1}}}

`
	for _, streaming := range []bool{false, true} {
		t.Run(strconv.FormatBool(streaming), func(t *testing.T) {
			dir := t.TempDir()
			s, _ := codexServer(t, func(w http.ResponseWriter, _ *http.Request, _ int32) { sse(w, frames) })
			w := newWorld(t, codexOptions(t, dir, codexAccount(t, dir, s.URL, true)))
			got := w.call(request(streaming, `,"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}]`))
			if got.status != 200 {
				t.Fatal(got.status)
			}
			args, text, think, refusal := "", "", "", ""
			if streaming {
				for _, line := range strings.Split(string(got.body), "\n") {
					if data, ok := strings.CutPrefix(line, "data: "); ok && gjson.Valid(data) {
						d := gjson.Get(data, "choices.0.delta")
						args += d.Get("tool_calls.0.function.arguments").String()
						text += d.Get("content").String()
						think += d.Get("reasoning_content").String()
						refusal += d.Get("refusal").String()
					}
				}
			} else {
				m := gjson.GetBytes(got.body, "choices.0.message")
				args, text, think, refusal = m.Get("tool_calls.0.function.arguments").String(), m.Get("content").String(), m.Get("reasoning_content").String(), m.Get("refusal").String()
			}
			if args != `{"a":1}` || text != "working" || think != "thinking" || refusal != "refused" {
				t.Fatalf("interleaved content changed: args=%q text=%q think=%q refusal=%q", args, text, think, refusal)
			}
		})
	}
}

func TestCodexRecoveredTokenRedaction(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		for _, ending := range []string{"success", "http", "sse"} {
			t.Run(fmt.Sprintf("%t/%s", streaming, ending), func(t *testing.T) {
				fakeCodexAuth(t, func(w http.ResponseWriter, _ *http.Request) {
					_, _ = io.WriteString(w, `{"access_token":"replacement-access-e2e","refresh_token":"replacement-refresh-e2e","id_token":"replacement-id-e2e"}`)
				})
				dir := t.TempDir()
				marks := []string{"access-e2e-" + t.Name(), "refresh-e2e-" + t.Name(), "id-e2e-" + t.Name(), "replacement-access-e2e", "replacement-refresh-e2e", "replacement-id-e2e"}
				s, n := codexServer(t, func(w http.ResponseWriter, _ *http.Request, count int32) {
					if count == 1 {
						w.WriteHeader(401)
						return
					}
					w.Header().Set("X-Request-Id", strings.Join(marks, " "))
					if ending == "success" {
						sse(w, codexText)
						return
					}
					e := map[string]any{"code": "context_length_exceeded", "message": strings.Join(marks, " ")}
					if ending == "http" {
						body, err := json.Marshal(map[string]any{"error": e})
						if err != nil {
							t.Error(err)
							return
						}
						w.WriteHeader(400)
						_, _ = w.Write(body)
						return
					}
					body, err := json.Marshal(map[string]any{"type": "response.failed", "response": map[string]any{"error": e}})
					if err != nil {
						t.Error(err)
						return
					}
					sse(w, "data: "+string(body)+"\n\n")
				})
				w := newWorld(t, codexOptions(t, dir, codexAccount(t, dir, s.URL, true)))
				got := w.call(request(streaming, ""))
				wantStatus := 400
				if ending == "success" {
					wantStatus = 200
				}
				if got.status != wantStatus || n.Load() != 2 {
					t.Fatal("unexpected path", got.status, n.Load())
				}
				snapshot, err := json.Marshal(w.acct.Snapshot(time.Now()))
				if err != nil {
					t.Fatal(err)
				}
				out := string(got.body) + fmt.Sprint(got.header) + w.logs.String() + string(snapshot) + fmt.Sprint(w.records())
				for _, mark := range marks {
					if strings.Contains(out, mark) {
						t.Fatal("credential reached a caller or observability boundary")
					}
				}
			})
		}
	}
}
