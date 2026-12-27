package openaicompat

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

func TestDeepSeekBody(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"unchanged", ` {"z":"<&好", "messages":[{"role":"assistant","content":"ok"}],"tools":[{"function":{"parameters":{"pattern":"abc"}}}]} `, ` {"z":"<&好", "messages":[{"role":"assistant","content":"ok"}],"tools":[{"function":{"parameters":{"pattern":"abc"}}}]} `},
		{"token rename", `{"max_completion_tokens" : 1e2, "z":2}`, `{"max_tokens" : 1e2, "z":2}`},
		{"both tokens", `{"max_tokens":12,"max_completion_tokens":10,"z":2}`, `{"max_tokens":12,"z":2}`},
		{"remove first token", ` { "max_completion_tokens" : 10 , "max_tokens":12 } `, ` {  "max_tokens":12 } `},
		{"remove last token", `{"max_tokens":12 , "max_completion_tokens" : 10 }`, `{"max_tokens":12  }`},
		{"combined offsets", ` { "max_completion_tokens":10,"max_tokens":12,"messages":[{"role":"tool"},{ "role":"assistant" },{"role":"assistant","tool_calls":[{}],"reasoning_content":false}],"tools":[{"function":{"parameters":{"pattern":"\\0"}}}]} `, ` { "max_tokens":12,"messages":[{"role":"tool"},{ "role":"assistant" ,"reasoning_content":" "},{"role":"assistant","tool_calls":[{}],"reasoning_content":" "}],"tools":[{"function":{"parameters":{"pattern":"\\u0000"}}}]} `},
		{"escaped token key", `{"max_\u0063ompletion_tokens":12,"z":2}`, `{"max_tokens":12,"z":2}`},
		{"tool reasoning", `{"messages":[{"role":"assistant","tool_calls":[{}],"reasoning_content":""}]}`, `{"messages":[{"role":"assistant","tool_calls":[{}],"reasoning_content":" "}]}`},
		{"own reasoning", `{"messages":[{"role":"assistant","tool_calls":[{}],"reasoning_content":"own"}]}`, `{"messages":[{"role":"assistant","tool_calls":[{}],"reasoning_content":"own"}]}`},
		{"null reasoning", `{"messages":[{"role":"assistant","tool_calls":[{}],"reasoning_content":null}]}`, `{"messages":[{"role":"assistant","tool_calls":[{}],"reasoning_content":" "}]}`},
		{"after tool", `{"messages":[{"role":"tool"},{"role":"assistant"},{"role":"assistant"},{"role":"user"},{"role":"assistant"}]}`, `{"messages":[{"role":"tool"},{"role":"assistant","reasoning_content":" "},{"role":"assistant"},{"role":"user"},{"role":"assistant"}]}`},
		{"empty calls", `{"messages":[{"role":"assistant","tool_calls":[]}]}`, `{"messages":[{"role":"assistant","tool_calls":[]}]}`},
		{"nested patterns", `{"z":"<&好", "tools":[{"function":{"parameters":{"properties":{"x":{"pattern":"^\\0<&$"}},"allOf":[{"items":{"pattern":"\\0"}}],"default":{"pattern":"\\0"}}}}],"pattern":"\\0"}`, `{"z":"<&好", "tools":[{"function":{"parameters":{"properties":{"x":{"pattern":"^\\u0000<&$"}},"allOf":[{"items":{"pattern":"\\u0000"}}],"default":{"pattern":"\\0"}}}}],"pattern":"\\0"}`},
		{"legacy schemas", `{"tools":[{"function":{"parameters":{"dependencies":{"x":{"properties":{"x":{"pattern":"\\0"}}},"names":["x","pattern"]},"items":[],"additionalItems":{"pattern":"\\0"},"default":{"pattern":"\\0"},"examples":[{"pattern":"\\0"}]}}}]}`, `{"tools":[{"function":{"parameters":{"dependencies":{"x":{"properties":{"x":{"pattern":"\\u0000"}}},"names":["x","pattern"]},"items":[],"additionalItems":{"pattern":"\\u0000"},"default":{"pattern":"\\0"},"examples":[{"pattern":"\\0"}]}}}]}`},
		{"literal and octal", `{"tools":[{"function":{"parameters":{"pattern":"\\\\0|\\01"}}}]}`, `{"tools":[{"function":{"parameters":{"pattern":"\\\\0|\\01"}}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := []byte(tc.input)
			out, err := deepSeekBody(original)
			if err != nil || string(out) != tc.want {
				t.Fatalf("got %s err %v; want %s", out, err, tc.want)
			}
			if string(original) != tc.input {
				t.Fatal("mutated input")
			}
		})
	}
	for _, bad := range []string{`{`, `[]`, `null`} {
		if _, err := deepSeekBody([]byte(bad)); err == nil {
			t.Fatal("accepted nonobject request")
		}
	}
}

func TestDeepSeekBodyAllocationGrowth(t *testing.T) {
	for _, kind := range []string{"patterns", "history", "combined"} {
		for _, count := range []uint64{128, 1024} {
			t.Run(fmt.Sprintf("%s/%d", kind, count), func(t *testing.T) {
				var input strings.Builder
				input.WriteString(`{"description":"`)
				input.WriteString(strings.Repeat("x", 256<<10))
				input.WriteString(`","max_completion_tokens":20,"messages":[`)
				if kind != "patterns" {
					for i := range count {
						if i > 0 {
							input.WriteByte(',')
						}
						input.WriteString(`{"role":"assistant","tool_calls":[{}]}`)
					}
				}
				input.WriteString(`],"tools":[{"function":{"parameters":{"properties":{`)
				if kind != "history" {
					for i := range count {
						if i > 0 {
							input.WriteByte(',')
						}
						fmt.Fprintf(&input, `"p%d":{"pattern":"\\0"}`, i)
					}
				}
				input.WriteString(`}}}}]}`)
				body := []byte(input.String())
				want := strings.ReplaceAll(input.String(), `"max_completion_tokens"`, `"max_tokens"`)
				want = strings.ReplaceAll(want, `"pattern":"\\0"`, `"pattern":"\\u0000"`)
				want = strings.ReplaceAll(want, `"tool_calls":[{}]}`, `"tool_calls":[{}],"reasoning_content":" "}`)
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				out, err := deepSeekBody(body)
				runtime.ReadMemStats(&after)
				allocated := after.TotalAlloc - before.TotalAlloc

				budget := 32*uint64(len(body)) + 8192*count
				t.Logf("input=%d targets=%d allocated=%d budget=%d", len(body), count, allocated, budget)
				if allocated > budget {
					t.Fatalf("repair allocations grow with whole-body copies: %d > %d", allocated, budget)
				}
				if err != nil || string(out) != want || !bytes.Equal(body, []byte(input.String())) {
					t.Fatal("repair lost bytes, failed or modified input", err)
				}
			})
		}
	}
}

type deepSeekTransport func(*http.Request) (*http.Response, error)

func (f deepSeekTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDeepSeekSendIsolation(t *testing.T) {
	const body = `{"model":"m","messages":[{"role":"assistant","tool_calls":[{}]}],"max_completion_tokens":10,"tools":[{"function":{"parameters":{"pattern":"\\0"}}}]}`
	for _, base := range []string{"https://api.deepseek.com/v1", "https://api.deepseek.com/other", "https://api.deepseek.com.evil/v1", "https://api.deepseek.com:443/v1", "http://api.deepseek.com/v1", "https://api.deepseek.com./v1"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%t", base, stream), func(t *testing.T) {
				var sent []byte
				a := &adapter{client: &http.Client{Transport: deepSeekTransport(func(r *http.Request) (*http.Response, error) {
					var err error
					sent, err = io.ReadAll(r.Body)
					if err != nil {
						t.Fatal(err)
					}
					reply := `{"choices":[{"message":{"content":"local answer"},"finish_reason":"stop"}]}`
					if stream {
						reply = "data: [DONE]\n\n"
					}
					return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
				})}}
				rep, err := a.Send(t.Context(), call(stream), attempt(body, "m"), account(base))
				if err != nil {
					t.Fatal(err)
				}
				if rep.Stream != nil {
					drain(t, rep.Stream)
				}
				if strings.HasPrefix(base, "https://api.deepseek.com/") {
					if gjson.GetBytes(sent, "messages.0.reasoning_content").Str != " " || gjson.GetBytes(sent, "max_completion_tokens").Exists() || gjson.GetBytes(sent, "max_tokens").Int() != 10 || gjson.GetBytes(sent, "tools.0.function.parameters.pattern").Str != `\u0000` {
						t.Fatalf("request not patched: %s", sent)
					}
				} else {
					want, err := upstreamBody([]byte(body), "m", stream)
					if err != nil || !bytes.Equal(sent, want) {
						t.Fatalf("non-DeepSeek request changed: %s", sent)
					}
				}
			})
		}
	}
	a := &adapter{client: &http.Client{Transport: deepSeekTransport(func(*http.Request) (*http.Response, error) {
		t.Error("invalid body was sent")
		return nil, errors.New("unexpected send")
	})}}
	if _, err := a.Send(t.Context(), call(false), attempt(`[]`, "m"), account("https://api.deepseek.com/v1")); err == nil {
		t.Fatal("invalid body accepted")
	} else {
		var internal *contract.InternalError
		if !errors.As(err, &internal) {
			t.Fatal("wrong request body error", err)
		}
	}
}
