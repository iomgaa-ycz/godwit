package openaicompat

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/buildinfo"
	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/glmcoding"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/modellist"
)

const kimiReply = `{"id":"c","object":"chat.completion","created":1,"model":"k3.1-pro","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

const kimiProbeModels = `{"data":[{"id":"kimi-for-coding","created":1761264000,"created_at":"2025-10-24T00:00:00Z","object":"model","display_name":"K2.8 Preview","type":"model","context_length":1048576,"supports_reasoning":true,"supports_image_in":true,"supports_video_in":true,"supports_dynamic_tools":true,"supports_thinking_type":"only","think_efforts":{"support":true,"valid_efforts":["low","high","max"],"default_effort":"max"},"modalities":{"input":["text","image","video"],"output":["text"]},"reasoning":{"type":"only","effort":{"valid":["low","high","max"],"default":"max"}},"tools":{"dynamic_load":true},"limit":{"context":1048576}},{"id":"kimi-for-coding-highspeed","created":1761264000,"created_at":"2025-10-24T00:00:00Z","object":"model","display_name":"K2.7 Code Highspeed","type":"model","context_length":262144,"supports_reasoning":true,"supports_image_in":true,"supports_video_in":true,"supports_dynamic_tools":false,"supports_thinking_type":"only","modalities":{"input":["text","image","video"],"output":["text"]},"reasoning":{"type":"only"},"tools":{"dynamic_load":false},"limit":{"context":262144}},{"id":"k3","created":1761264000,"created_at":"2025-10-24T00:00:00Z","object":"model","display_name":"K3 (Retiring Dec 18)","type":"model","context_length":1048576,"supports_reasoning":true,"supports_image_in":true,"supports_video_in":true,"supports_dynamic_tools":true,"supports_thinking_type":"only","think_efforts":{"support":true,"valid_efforts":["low","high","max"],"default_effort":"high"},"modalities":{"input":["text","image","video"],"output":["text"]},"reasoning":{"type":"only","effort":{"valid":["low","high","max"],"default":"high"}},"tools":{"dynamic_load":true},"limit":{"context":1048576}},{"id":"k3-256k","created":1761264000,"created_at":"2025-10-24T00:00:00Z","object":"model","display_name":"K3-256k (Retiring Dec 18)","type":"model","context_length":262144,"supports_reasoning":true,"supports_image_in":true,"supports_video_in":false,"supports_dynamic_tools":true,"supports_thinking_type":"only","think_efforts":{"support":true,"valid_efforts":["low","high","max"],"default_effort":"high"},"modalities":{"input":["text","image"],"output":["text"]},"reasoning":{"type":"only","effort":{"valid":["low","high","max"],"default":"high"}},"tools":{"dynamic_load":true},"limit":{"context":262144}},{"id":"k3.1-pro","created":1761264000,"created_at":"2025-10-24T00:00:00Z","object":"model","display_name":"K3.1 Pro","type":"model","context_length":1048576,"supports_reasoning":true,"supports_image_in":true,"supports_video_in":true,"supports_dynamic_tools":true,"supports_thinking_type":"only","think_efforts":{"support":true,"valid_efforts":["low","high","max"],"default_effort":"high"},"modalities":{"input":["text","image","video"],"output":["text"]},"reasoning":{"type":"only","effort":{"valid":["low","high","max"],"default":"high"}},"tools":{"dynamic_load":true},"limit":{"context":1048576}},{"id":"k3.1-pro-highspeed","created":1761264000,"created_at":"2025-10-24T00:00:00Z","object":"model","display_name":"K3.1 Pro Highspeed 2x Usage Cost","type":"model","context_length":1048576,"supports_reasoning":true,"supports_image_in":true,"supports_video_in":true,"supports_dynamic_tools":true,"supports_thinking_type":"only","think_efforts":{"support":true,"valid_efforts":["low","high","max"],"default_effort":"high"},"modalities":{"input":["text","image","video"],"output":["text"]},"reasoning":{"type":"only","effort":{"valid":["low","high","max"],"default":"high"}},"tools":{"dynamic_load":true},"limit":{"context":1048576}}],"object":"list","first_id":"kimi-for-coding","last_id":"k3.1-pro-highspeed","has_more":false}`

var kimiProbeFrames = []string{
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"reasoning_content":"K"},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"reasoning_content":"imi should"},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"reasoning_content":" use get"},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"reasoning_content":"_weather for Paris."},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"reasoning_content":" I'll call."},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"reasoning_content":" User no unit"},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"reasoning_content":" specified."},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"reasoning_content":" Default?"},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"reasoning_content":" Tool requires city, optional unit. Could just Paris"},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"reasoning_content":". Then report result. Should have tool call."},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"reasoning_content":""},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"tool_T7hMwvYRUJxneGXPjoYZdrd0","type":"function","function":{"name":"get_weather","arguments":""}}]},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":\""}}]},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"Paris\"}"}}]},"finish_reason":null}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls","usage":{"prompt_tokens":200,"completion_tokens":90,"total_tokens":290,"cached_tokens":200,"completion_tokens_details":{"reasoning_tokens":40},"prompt_tokens_details":{"cached_tokens":200}}}]}`,
	`{"id":"chatcmpl-xJ9W7EPpvQ3TW7J8EwTVo8ob","object":"chat.completion.chunk","created":1796971300,"model":"k3.1-pro","choices":[],"usage":{"prompt_tokens":200,"completion_tokens":90,"total_tokens":290,"cached_tokens":200,"completion_tokens_details":{"reasoning_tokens":40},"prompt_tokens_details":{"cached_tokens":200}}}`,
	`[DONE]`,
}

func kimiOut(t *testing.T, in string) string {
	t.Helper()
	out, err := kimiBody([]byte(in))
	if err != nil {
		t.Fatalf("kimiBody(%s): %v", in, err)
	}
	if !json.Valid(out) {
		t.Fatalf("kimiBody(%s) gave invalid JSON: %s", in, out)
	}
	return string(out)
}

func TestKimiHost(t *testing.T) {
	for base, want := range map[string]bool{
		"https://api.kimi.com/coding/v1":                    true,
		"https://api.kimi.ai/coding/v1":                     true,
		"https://api.moonshot.cn/v1":                        true,
		"https://api.moonshot.ai/v1":                        true,
		"https://api.kimi.com":                              true,
		"http://api.kimi.com/coding/v1":                     false,
		"https://api.kimi.com:443/coding/v1":                false,
		"https://local-user:local-secret@api.kimi.com/v1":   false,
		"https://api.kimi.com/coding/v1?k=1":                false,
		"https://api.kimi.com/coding/v1#frag":               false,
		"https://api.kimi.com.evil.example/coding/v1":       false,
		"https://api.kimi.com./coding/v1":                   false,
		"https://api.deepseek.com/v1":                       false,
		"https://dashscope.aliyuncs.com/compatible-mode/v1": false,
		"https://relay.example/v1":                          false,
		"://api.kimi.com/v1":                                false,
		"https://api.kimi.com:port/v1":                      false,
		"not a url":                                         false,
		"":                                                  false,
	} {
		if got := kimiHost(base); got != want {
			t.Errorf("kimiHost(%q) = %v, want %v", base, got, want)
		}
	}
}

func TestKimiBodyToolEnumTypes(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"string enum": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","properties":{"k":{"enum":["text","icon"]}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","properties":{"k":{"type":"string","enum":["text","icon"]}}}}}]}`,
		},
		"integer enum": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"enum":[1,2]}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"type":"integer","enum":[1,2]}}}}}]}`,
		},
		"number enum": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"enum":[1.5,2]}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"type":"number","enum":[1.5,2]}}}}}]}`,
		},
		"whole and fraction": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"enum":[1,2.5]}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"type":"number","enum":[1,2.5]}}}}}]}`,
		},
		"boolean enum": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"enum":[true,false]}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"type":"boolean","enum":[true,false]}}}}}]}`,
		},
		"null among values": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"enum":["a",null]}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"type":["string","null"],"enum":["a",null]}}}}}]}`,
		},
		"mixed types stay": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"enum":["a",1]}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"enum":["a",1]}}}}}]}`,
		},
		"const is an enum": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"const":"x"}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"type":"string","const":"x"}}}}}]}`,
		},
		"already typed stays": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"type":"string","enum":["a"]}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"type":"string","enum":["a"]}}}}}]}`,
		},
		"inside items": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"type":"array","items":{"enum":["a"]}}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"type":"array","items":{"type":"string","enum":["a"]}}}}}}]}`,
		},
		"inside definitions": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"definitions":{"k":{"enum":["a"]}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"definitions":{"k":{"type":"string","enum":["a"]}}}}}]}`,
		},
		"tool parameters root": {
			`{"tools":[{"type":"function","name":"f","parameters":{"properties":{"k":{"enum":["a"]}}}}]}`,
			`{"tools":[{"type":"function","name":"f","parameters":{"properties":{"k":{"type":"string","enum":["a"]}}}}]}`,
		},
		"tool input_schema root": {
			`{"tools":[{"name":"f","input_schema":{"properties":{"k":{"enum":["a"]}}}}]}`,
			`{"tools":[{"name":"f","input_schema":{"properties":{"k":{"type":"string","enum":["a"]}}}}]}`,
		},
		"tools is not an array": {
			`{"tools":{"function":{"parameters":{"properties":{"k":{"enum":["a"]}}}}}}`,
			`{"tools":{"function":{"parameters":{"properties":{"k":{"enum":["a"]}}}}}}`,
		},
		"no enum or const": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"type":"string"}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"type":"string"}}}}}]}`,
		},
		"no tools": {
			`{"messages":[{"role":"user","content":"hi"}]}`,
			`{"messages":[{"role":"user","content":"hi"}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := kimiOut(t, tc.in); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestKimiBodyToolRefTypes(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"object target": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"properties":{"x":{"type":"string"}}}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"type":"object","properties":{"x":{"type":"string"}}}}}}}]}`,
		},
		"array target": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"items":{"type":"string"}}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"type":"array","items":{"type":"string"}}}}}}]}`,
		},
		"string target": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"minLength":1}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"type":"string","minLength":1}}}}}]}`,
		},
		"number target": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"minimum":1}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"type":"number","minimum":1}}}}}]}`,
		},
		"branches differ": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"oneOf":[{"type":"string"},{"type":"integer"}]}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"type":["string","integer"],"oneOf":[{"type":"string"},{"type":"integer"}]}}}}}]}`,
		},
		"nothing says": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"description":"any"}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"type":["string","number","integer","boolean","object","array","null"],"description":"any"}}}}}]}`,
		},
		"root ref": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"x":{"$ref":"#"}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","properties":{"x":{"$ref":"#"}}}}}]}`,
		},
		"empty target stays": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{}}}}}]}`,
		},
		"anyOf target stays": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"anyOf":[{"type":"string"},{"type":"integer"}]}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"anyOf":[{"type":"string"},{"type":"integer"}]}}}}}]}`,
		},
		"ref chain stays": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"$ref":"#/$defs/leaf"},"leaf":{"type":"string"}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"$ref":"#/$defs/leaf"},"leaf":{"type":"string"}}}}}]}`,
		},
		"mixed enum target stays": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"enum":["a",1]}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"enum":["a",1]}}}}}]}`,
		},
		"remote ref stays": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"https://example.com/schema.json"}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"https://example.com/schema.json"}}}}}]}`,
		},
		"typed target stays": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"type":"object","properties":{"x":{"type":"string"}}}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"type":"object","properties":{"x":{"type":"string"}}}}}}}]}`,
		},
		"no ref": {
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"type":"string"}}}}}]}`,
			`{"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"b":{"type":"string"}}}}}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := kimiOut(t, tc.in); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestKimiBodyLockedSampling(t *testing.T) {
	for model, locked := range map[string]bool{
		"kimi-for-coding":           true,
		"kimi-for-coding-highspeed": true,
		"k3":                        true,
		"k3-256k":                   true,
		"k3.1-pro":                  true,
		"kimi-k2.5":                 true,
		"kimi-k2.6":                 true,
		"kimi-k3":                   true,
		"vendor/kimi-for-coding":    true,
		"Kimi-K2.5":                 true,
		"k2.5":                      true,
		"kimi-k25":                  true,
		"kimi-k2-thinking":          false,
		"kimi-k2-0905-preview":      false,
		"kimi-latest":               false,
		"moonshot-v1-8k":            false,
		"gpt-4o":                    false,
		"kimi-k2":                   false,
	} {
		t.Run(model, func(t *testing.T) {
			in := `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}],"temperature":0.1,"top_p":1}`
			want := in
			if locked {
				want = `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`
			}
			if got := kimiOut(t, in); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
	for name, tc := range map[string]struct{ in, want string }{
		"only temperature": {
			`{"model":"k3","temperature":0.1,"messages":[]}`,
			`{"model":"k3","messages":[]}`,
		},
		"only top_p": {
			`{"model":"k3","top_p":1,"messages":[]}`,
			`{"model":"k3","messages":[]}`,
		},
		"neither": {
			`{"model":"k3","messages":[]}`,
			`{"model":"k3","messages":[]}`,
		},
		"nested fields stay": {
			`{"model":"k3","messages":[{"role":"user","content":"hi","temperature":1}],"temperature":0.5}`,
			`{"model":"k3","messages":[{"role":"user","content":"hi","temperature":1}]}`,
		},
		"first and adjacent": {
			`{"temperature":0.1,"top_p":1,"model":"k3","messages":[]}`,
			`{"model":"k3","messages":[]}`,
		},
		"first and adjacent reversed": {
			`{"top_p":1,"temperature":0.1,"model":"k3","messages":[]}`,
			`{"model":"k3","messages":[]}`,
		},
		"first and adjacent with space": {
			`{"temperature":0.1 , "top_p":1,"model":"k3"}`,
			`{"model":"k3"}`,
		},
		"first and adjacent multiline": {
			"{\n  \"temperature\": 0.1,\n  \"top_p\": 1,\n  \"model\": \"k3\"\n}",
			"{\n  \n  \"model\": \"k3\"\n}",
		},
		"first and adjacent with tabs": {
			"{\t\"top_p\":1,\t\"temperature\":0.1,\t\"model\":\"k3\"}",
			"{\t\t\"model\":\"k3\"}",
		},
		"adjacent after another key": {
			`{"model":"k3","temperature":0.1,"top_p":1}`,
			`{"model":"k3"}`,
		},
		"adjacent after another key with space": {
			`{"model":"k3","temperature":0.1 , "top_p":1}`,
			`{"model":"k3"}`,
		},
		"first then a key between": {
			`{"temperature":0.1,"model":"k3","top_p":1}`,
			`{"model":"k3"}`,
		},
		"blank before the trailing comma": {
			`{"temperature":0.1,"top_p":1 ,"model":"k3"}`,
			`{"model":"k3"}`,
		},
		"blank before the trailing comma reversed": {
			`{"top_p":1,"temperature":0.1 ,"model":"k3"}`,
			`{"model":"k3"}`,
		},
		"blank after the leading comma": {
			`{"model":"k3", "temperature":0.1,"top_p":1}`,
			`{"model":"k3"}`,
		},
		"blank after the leading comma reversed": {
			`{"model":"k3", "top_p":1,"temperature":0.1}`,
			`{"model":"k3"}`,
		},
		"blank after the leading comma crlf": {
			"{\r\n  \"model\": \"k3\",\r\n  \"temperature\": 0.1,\r\n  \"top_p\": 1\r\n}",
			"{\r\n  \"model\": \"k3\"\r\n}",
		},
		"first and adjacent crlf": {
			"{\r\n  \"top_p\": 1,\r\n  \"temperature\": 0.1,\r\n  \"model\": \"k3\"\r\n}",
			"{\r\n  \r\n  \"model\": \"k3\"\r\n}",
		},
		"blank before the trailing comma tab": {
			"{\n\t\"top_p\": 1\t,\n\t\"model\": \"k3\"\n}",
			"{\n\t\n\t\"model\": \"k3\"\n}",
		},
		"blank before the trailing comma crlf": {
			"{\r\n  \"top_p\": 1\r\n  ,\r\n  \"model\": \"k3\"\r\n}",
			"{\r\n  \r\n  \"model\": \"k3\"\r\n}",
		},
		"tab indented pretty body": {
			"{\n\t\"model\": \"k3\",\n\t\"temperature\": 0.1,\n\t\"top_p\": 1\n}",
			"{\n\t\"model\": \"k3\"\n}",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := kimiOut(t, tc.in); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestKimiBodyReasoningDetails(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"reasoning wins over details": {
			`{"messages":[{"role":"assistant","content":"a","reasoning":"R","reasoning_details":[{"type":"reasoning.text","text":"D","index":0}]}]}`,
			`{"messages":[{"role":"assistant","content":"a","reasoning":"R","reasoning_content":"R"}]}`,
		},
		"own reasoning_content stays": {
			`{"messages":[{"role":"assistant","content":"a","reasoning_content":"OWN","reasoning_details":[{"type":"reasoning.text","text":"D"}]}]}`,
			`{"messages":[{"role":"assistant","content":"a","reasoning_content":"OWN"}]}`,
		},
		"details only": {
			`{"messages":[{"role":"assistant","content":"a","reasoning_details":[{"type":"reasoning.text","text":"D1"},{"type":"reasoning.text","summary":"S2"}]}]}`,
			`{"messages":[{"role":"assistant","content":"a","reasoning_content":"D1S2"}]}`,
		},
		"empty own content falls back": {
			`{"messages":[{"role":"assistant","content":"a","reasoning_content":"","reasoning_details":[{"type":"reasoning.text","text":"D"}]}]}`,
			`{"messages":[{"role":"assistant","content":"a","reasoning_content":"D"}]}`,
		},
		"details without text stay silent": {
			`{"messages":[{"role":"assistant","content":"a","reasoning_details":[{"type":"reasoning.text"}]}]}`,
			`{"messages":[{"role":"assistant","content":"a"}]}`,
		},
		"other messages unchanged": {
			`{"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"a","reasoning_details":[{"text":"D"}]}]}`,
			`{"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"a","reasoning_content":"D"}]}`,
		},
		"no reasoning_details": {
			`{"messages":[{"role":"assistant","content":"a","reasoning_content":"R"}]}`,
			`{"messages":[{"role":"assistant","content":"a","reasoning_content":"R"}]}`,
		},
		"html and non ascii kept": {
			`{"messages":[{"role":"assistant","content":"<b>&好","reasoning_details":[{"text":"<i>&思</i>"}]}]}`,
			`{"messages":[{"role":"assistant","content":"<b>&好","reasoning_content":"<i>&思</i>"}]}`,
		},
		"only reasoning_details": {
			`{"messages":[{"reasoning_details":[{"text":"D"}]}]}`,
			`{"messages":[{"reasoning_content":"D"}]}`,
		},
		"only reasoning_details without text": {
			`{"messages":[{"reasoning_details":[{"type":"x"}]}]}`,
			`{"messages":[{}]}`,
		},
		"only reasoning_details among other messages": {
			`{"messages":[{"role":"user","content":"a"},{"reasoning_details":[{"text":"D"}]},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a"},{"reasoning_content":"D"},{"role":"user","content":"b"}]}`,
		},
		"duplicate reasoning_details": {
			`{"messages":[{"role":"assistant","reasoning_details":[{"text":"D"}],"reasoning_details":[{"text":"E"}]}]}`,
			`{"messages":[]}`,
		},
		"only duplicate reasoning_details": {
			`{"messages":[{"reasoning_details":[{"text":"D"}],"reasoning_details":[{"text":"E"}]}]}`,
			`{"messages":[{"reasoning_content":"D"}]}`,
		},
		"blank before the trailing comma": {
			`{"messages":[{"role":"user","content":"a" , "reasoning_details":[{"text":"D"}]}]}`,
			`{"messages":[{"role":"user","content":"a" ,"reasoning_content":"D"}]}`,
		},
		"blank before the trailing comma as the first key": {
			`{"messages":[{"reasoning_details":[{"text":"D"}] ,"role":"user","content":"a"}]}`,
			`{"messages":[{"role":"user","content":"a","reasoning_content":"D"}]}`,
		},
		"blank after the leading comma": {
			`{"messages":[{"role":"user","content":"a", "reasoning_details":[{"text":"D"}]}]}`,
			`{"messages":[{"role":"user","content":"a","reasoning_content":"D"}]}`,
		},
		"newline after the leading comma": {
			"{\"messages\":[{\"role\":\"user\",\"content\":\"a\",\n  \"reasoning_details\":[{\"text\":\"D\"}]}]}",
			"{\"messages\":[{\"role\":\"user\",\"content\":\"a\",\"reasoning_content\":\"D\"}]}",
		},
		"tab after the leading comma": {
			"{\"messages\":[{\"role\":\"user\",\"content\":\"a\",\t\"reasoning_details\":[{\"text\":\"D\"}]}]}",
			"{\"messages\":[{\"role\":\"user\",\"content\":\"a\",\"reasoning_content\":\"D\"}]}",
		},
		"pretty printed": {
			"{\"messages\":[{\"role\":\"user\",\"content\":\"a\",\n  \"reasoning_details\":[{\"text\":\"D\"}]\n}]}",
			"{\"messages\":[{\"role\":\"user\",\"content\":\"a\"\n,\"reasoning_content\":\"D\"}]}",
		},
		"text wins over summary": {
			`{"messages":[{"role":"user","content":"a","reasoning_details":[{"text":"T","summary":"S"}]}]}`,
			`{"messages":[{"role":"user","content":"a","reasoning_content":"T"}]}`,
		},
		"two separate reasoning_details runs": {
			`{"messages":[{"reasoning_details":[{"text":"D"}],"role":"user","content":"a","reasoning_details":[{"text":"E"}]}]}`,
			`{"messages":[{"role":"user","content":"a","reasoning_content":"D"}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := kimiOut(t, tc.in); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestKimiBodySilentAssistants(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"blank turn dropped and users joined": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":""},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a\n\nb"}]}`,
		},
		"thinking only is silent": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"","reasoning_content":"T"},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a\n\nb"}]}`,
		},
		"no content key is silent": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","reasoning_content":"T"},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a\n\nb"}]}`,
		},
		"null content is silent": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":null},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a\n\nb"}]}`,
		},
		"blank text parts are silent": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":[{"type":"text","text":"  "}]},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a\n\nb"}]}`,
		},
		"escaped text part type is silent": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":[{"type":"te\u0078t","text":" "}]},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a\n\nb"}]}`,
		},
		"escaped text part type with content keeps the turn": {
			`{"messages":[{"role":"assistant","content":[{"type":"te\u0078t","text":"says"}]}]}`,
			`{"messages":[{"role":"assistant","content":[{"type":"te\u0078t","text":"says"}]}]}`,
		},
		"non text part keeps the turn": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":[{"type":"image_url","image_url":{"url":"x"}}]},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":[{"type":"image_url","image_url":{"url":"x"}}]},{"role":"user","content":"b"}]}`,
		},
		"text with content keeps the turn": {
			`{"messages":[{"role":"assistant","content":"says"}]}`,
			`{"messages":[{"role":"assistant","content":"says"}]}`,
		},
		"prefix true keeps": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"","prefix":true},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"","prefix":true},{"role":"user","content":"b"}]}`,
		},
		"prefix false is silent": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"","prefix":false},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a\n\nb"}]}`,
		},
		"partial true keeps": {
			`{"messages":[{"role":"assistant","content":"","partial":true}]}`,
			`{"messages":[{"role":"assistant","content":"","partial":true}]}`,
		},
		"function_call keeps": {
			`{"messages":[{"role":"assistant","content":"","function_call":{"name":"f","arguments":"{}"}}]}`,
			`{"messages":[{"role":"assistant","content":"","function_call":{"name":"f","arguments":"{}"}}]}`,
		},
		"null function_call is silent": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"","function_call":null},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a\n\nb"}]}`,
		},
		"audio keeps": {
			`{"messages":[{"role":"assistant","content":"","audio":{"id":"a"}}]}`,
			`{"messages":[{"role":"assistant","content":"","audio":{"id":"a"}}]}`,
		},
		"null audio is silent": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"","audio":null},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a\n\nb"}]}`,
		},
		"refusal keeps": {
			`{"messages":[{"role":"assistant","content":"","refusal":"no"}]}`,
			`{"messages":[{"role":"assistant","content":"","refusal":"no"}]}`,
		},
		"empty refusal is silent": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"","refusal":""},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a\n\nb"}]}`,
		},
		"tool calls keep": {
			`{"messages":[{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"one"}]}`,
			`{"messages":[{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"one"}]}`,
		},
		"parts joined": {
			`{"messages":[{"role":"user","content":[{"type":"text","text":"a"}]},{"role":"assistant","content":""},{"role":"user","content":"b"}]}`,
			`{"messages":[{"role":"user","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}]}`,
		},
		"nothing to drop": {
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"}]}`,
			`{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := kimiOut(t, tc.in); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestKimiBodyToolPairing(t *testing.T) {
	const call = `{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}`
	const call2 = `{"id":"c2","type":"function","function":{"name":"g","arguments":"{}"}}`
	const synthetic = "[The result of this tool call is unavailable: the turn was interrupted.]"
	for name, tc := range map[string]struct{ in, want string }{
		"results in call order": {
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `,` + call2 + `]},{"role":"tool","tool_call_id":"c2","content":"two"},{"role":"tool","tool_call_id":"c1","content":"one"}]}`,
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `,` + call2 + `]},{"role":"tool","tool_call_id":"c1","content":"one"},{"role":"tool","tool_call_id":"c2","content":"two"}]}`,
		},
		"second answer dropped": {
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"tool","tool_call_id":"c1","content":"first"},{"role":"tool","tool_call_id":"c1","content":"second"}]}`,
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"tool","tool_call_id":"c1","content":"first"}]}`,
		},
		"orphan tool becomes user": {
			`{"messages":[{"role":"user","content":"a"},{"role":"tool","tool_call_id":"gone","content":"result"}]}`,
			`{"messages":[{"role":"user","content":"a\n\nresult"}]}`,
		},
		"orphan tool with empty content": {
			`{"messages":[{"role":"tool","tool_call_id":"gone","content":"  "}]}`,
			`{"messages":[{"role":"user","content":"Tool result received."}]}`,
		},
		"orphan array result keeps the parts": {
			`{"messages":[{"role":"tool","tool_call_id":"gone","content":[{"type":"text","text":"IMPORTANT_RESULT"}]}]}`,
			`{"messages":[{"role":"user","content":[{"type":"text","text":"IMPORTANT_RESULT"}]}]}`,
		},
		"orphan blank parts fall back to the placeholder": {
			`{"messages":[{"role":"tool","tool_call_id":"gone","content":[{"type":"text","text":" "}]}]}`,
			`{"messages":[{"role":"user","content":"Tool result received."}]}`,
		},
		"orphan tool without content": {
			`{"messages":[{"role":"tool","tool_call_id":"gone"}]}`,
			`{"messages":[{"role":"user","content":"Tool result received."}]}`,
		},
		"orphan tool with null content": {
			`{"messages":[{"role":"tool","tool_call_id":"gone","content":null}]}`,
			`{"messages":[{"role":"user","content":"Tool result received."}]}`,
		},
		"orphan tool with an empty string": {
			`{"messages":[{"role":"tool","tool_call_id":"gone","content":""}]}`,
			`{"messages":[{"role":"user","content":"Tool result received."}]}`,
		},
		"orphan tool with an empty array": {
			`{"messages":[{"role":"tool","tool_call_id":"gone","content":[]}]}`,
			`{"messages":[{"role":"user","content":"Tool result received."}]}`,
		},
		"orphan tool with a number": {
			`{"messages":[{"role":"tool","tool_call_id":"gone","content":7}]}`,
			`{"messages":[{"role":"user","content":"Tool result received."}]}`,
		},
		"orphan tool with an object": {
			`{"messages":[{"role":"tool","tool_call_id":"gone","content":{}}]}`,
			`{"messages":[{"role":"user","content":"Tool result received."}]}`,
		},
		"orphan after an array user merges": {
			`{"messages":[{"role":"user","content":[{"type":"text","text":"question"}]},{"role":"tool","tool_call_id":"gone","content":"result"}]}`,
			`{"messages":[{"role":"user","content":[{"type":"text","text":"question"},{"type":"text","text":"result"}]}]}`,
		},
		"orphan after an array user keeps image parts": {
			`{"messages":[{"role":"user","content":[{"type":"text","text":"q"},{"type":"image_url","image_url":{"url":"x"}}]},{"role":"tool","tool_call_id":"gone","content":"result"}]}`,
			`{"messages":[{"role":"user","content":[{"type":"text","text":"q"},{"type":"image_url","image_url":{"url":"x"}},{"type":"text","text":"result"}]}]}`,
		},
		"orphan array result merges into an array user": {
			`{"messages":[{"role":"user","content":[{"type":"text","text":"question"}]},{"role":"tool","tool_call_id":"gone","content":[{"type":"text","text":"result"}]}]}`,
			`{"messages":[{"role":"user","content":[{"type":"text","text":"question"},{"type":"text","text":"result"}]}]}`,
		},
		"synthetic results follow the answered ones": {
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `,` + call2 + `]},{"role":"tool","tool_call_id":"c2","content":"two"}]}`,
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `,` + call2 + `]},{"role":"tool","tool_call_id":"c2","content":"two"},{"role":"tool","tool_call_id":"c1","content":"` + synthetic + `"}]}`,
		},
		"unanswered call gets a synthetic result": {
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"user","content":"next"}]}`,
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"tool","tool_call_id":"c1","content":"` + synthetic + `"},{"role":"user","content":"next"}]}`,
		},
		"empty assistant inside a pending exchange": {
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"assistant","content":""},{"role":"tool","tool_call_id":"c1","content":"one"}]}`,
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"tool","tool_call_id":"c1","content":"one"}]}`,
		},
		"split calls stay legal": {
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"assistant","content":"","tool_calls":[` + call2 + `]}]}`,
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"tool","tool_call_id":"c1","content":"` + synthetic + `"},{"role":"assistant","content":"","tool_calls":[` + call2 + `]},{"role":"tool","tool_call_id":"c2","content":"` + synthetic + `"}]}`,
		},
		"nothing to mend": {
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"tool","tool_call_id":"c1","content":"one"}]}`,
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"tool","tool_call_id":"c1","content":"one"}]}`,
		},
		"exception turn inside a pending exchange stays": {
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"assistant","content":"","prefix":true},{"role":"tool","tool_call_id":"c1","content":"one"}]}`,
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"tool","tool_call_id":"c1","content":"` + synthetic + `"},{"role":"assistant","content":"","prefix":true},{"role":"user","content":"one"}]}`,
		},
		"refusal turn inside a pending exchange stays": {
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"assistant","content":"","refusal":"no"},{"role":"tool","tool_call_id":"c1","content":"one"}]}`,
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"tool","tool_call_id":"c1","content":"` + synthetic + `"},{"role":"assistant","content":"","refusal":"no"},{"role":"user","content":"one"}]}`,
		},
		"image turn inside a pending exchange stays": {
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"assistant","content":[{"type":"image_url","image_url":{"url":"x"}}]},{"role":"tool","tool_call_id":"c1","content":"one"}]}`,
			`{"messages":[{"role":"assistant","content":"","tool_calls":[` + call + `]},{"role":"tool","tool_call_id":"c1","content":"` + synthetic + `"},{"role":"assistant","content":[{"type":"image_url","image_url":{"url":"x"}}]},{"role":"user","content":"one"}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := kimiOut(t, tc.in); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestKimiBodyKeepsOtherBytes(t *testing.T) {
	const in = "{\"model\":\"k3\", \"messages\" : [ {\"role\":\"user\",\"content\":\"<b>&好\"} ],\n \"tools\":[{\"type\":\"function\",\"function\":{\"name\":\"f\",\"parameters\":{\"properties\":{\"k\":{\"enum\":[\"a\"]}}}}}],\"temperature\":0.1}"
	const want = "{\"model\":\"k3\", \"messages\" : [ {\"role\":\"user\",\"content\":\"<b>&好\"} ],\n \"tools\":[{\"type\":\"function\",\"function\":{\"name\":\"f\",\"parameters\":{\"properties\":{\"k\":{\"type\":\"string\",\"enum\":[\"a\"]}}}}}]}"
	got := kimiOut(t, in)
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	original := []byte(in)
	keep := string(original)
	if _, err := kimiBody(original); err != nil {
		t.Fatal(err)
	}
	if string(original) != keep {
		t.Errorf("kimiBody changed its input in place")
	}
	for name, body := range map[string]string{
		"no tools":       `{"model":"k3","messages":[{"role":"user","content":"hi"}]}`,
		"no messages":    `{"model":"k3","tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}]}`,
		"no sampling":    `{"model":"k3","messages":[]}`,
		"nothing at all": `{}`,
	} {
		if got := kimiOut(t, body); got != body {
			t.Errorf("%s: got %s, want it unchanged", name, got)
		}
	}
}

func TestKimiBodyRejectsNonObject(t *testing.T) {
	for name, body := range map[string]string{
		"not json":  `hi`,
		"array":     `[]`,
		"null":      `null`,
		"truncated": `{"model":"k3",`,
		"a number":  `42`,
	} {
		t.Run(name, func(t *testing.T) {
			if out, err := kimiBody([]byte(body)); err == nil {
				t.Errorf("kimiBody(%s) = %s, want an error", body, out)
			}
		})
	}
}

func TestSendKimiKeepsOrphanToolContent(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"array result": {
			`{"model":"k3.1-pro","messages":[{"role":"tool","tool_call_id":"gone","content":[{"type":"text","text":"IMPORTANT_RESULT"}]}]}`,
			`{"model":"k3.1-pro","messages":[{"role":"user","content":[{"type":"text","text":"IMPORTANT_RESULT"}]}]}`,
		},
		"array predecessor": {
			`{"model":"k3.1-pro","messages":[{"role":"user","content":[{"type":"text","text":"question"}]},{"role":"tool","tool_call_id":"gone","content":"result"}]}`,
			`{"model":"k3.1-pro","messages":[{"role":"user","content":[{"type":"text","text":"question"},{"type":"text","text":"result"}]}]}`,
		},
		"array predecessor with an image": {
			`{"model":"k3.1-pro","messages":[{"role":"user","content":[{"type":"text","text":"q"},{"type":"image_url","image_url":{"url":"x"}}]},{"role":"tool","tool_call_id":"gone","content":"result"}]}`,
			`{"model":"k3.1-pro","messages":[{"role":"user","content":[{"type":"text","text":"q"},{"type":"image_url","image_url":{"url":"x"}},{"type":"text","text":"result"}]}]}`,
		},
		"escaped blank part": {
			`{"model":"k3.1-pro","messages":[{"role":"user","content":"a"},{"role":"assistant","content":[{"type":"te\u0078t","text":" "}]},{"role":"user","content":"b"}]}`,
			`{"model":"k3.1-pro","messages":[{"role":"user","content":"a\n\nb"}]}`,
		},
		"orphan string result still merges": {
			`{"model":"k3.1-pro","messages":[{"role":"user","content":"a"},{"role":"tool","tool_call_id":"gone","content":"result"}]}`,
			`{"model":"k3.1-pro","messages":[{"role":"user","content":"a\n\nresult"}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			sent := make(chan []byte, 4)
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read the request: %v", err)
				}
				sent <- b
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, kimiReply) //nolint:errcheck,gosec
			}))
			defer srv.Close()
			kimiTransport(t, srv)
			a := newAdapter()
			if _, err := a.Send(context.Background(), call(false), attempt(tc.in, "k3.1-pro"), kimiAccount(t, `{"base_url":"https://api.kimi.com/coding/v1"}`)); err != nil {
				t.Fatalf("Send: %v", err)
			}
			if got := string(<-sent); got != tc.want {
				t.Errorf("the upstream got\n %s\nwant\n %s", got, tc.want)
			}
		})
	}
}

func TestSendKimiRejectsNonObject(t *testing.T) {
	for name, body := range map[string]string{
		"an array":  `[]`,
		"truncated": `{"model":"k3",`,
		"not json":  `hi`,
	} {
		t.Run(name, func(t *testing.T) {
			sent := make(chan struct{}, 4)
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				sent <- struct{}{}
				io.WriteString(w, kimiReply) //nolint:errcheck,gosec
			}))
			defer srv.Close()
			kimiTransport(t, srv)
			a := newAdapter()
			_, err := a.Send(context.Background(), call(false), attempt(body, "k3.1-pro"), kimiAccount(t, `{"base_url":"https://api.kimi.com/coding/v1"}`))
			var internal *contract.InternalError
			if !errors.As(err, &internal) {
				t.Fatalf("Send(%s) = %v, want an internal error", body, err)
			}
			if len(sent) != 0 {
				t.Errorf("the upstream got %d requests, want none", len(sent))
			}
		})
	}
}

func kimiTransport(t *testing.T, srv *httptest.Server) {
	t.Helper()
	original := http.DefaultTransport
	base := original.(*http.Transport).Clone()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	base.TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: "example.com", MinVersion: tls.VersionTLS12}
	base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address == "api.kimi.com:443" {
			address = srv.Listener.Addr().String()
		}
		if address != srv.Listener.Addr().String() {
			return nil, errors.New("nonlocal test dial refused")
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	http.DefaultTransport = base
	t.Cleanup(func() {
		http.DefaultTransport = original
		base.CloseIdleConnections()
	})
}

func kimiSettings(t *testing.T, raw string) any {
	t.Helper()
	s, err := (&adapter{}).ParseAccount(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("ParseAccount(%s): %v", raw, err)
	}
	return s
}

func kimiAccount(t *testing.T, raw string) contract.UpstreamAccount {
	t.Helper()
	return contract.UpstreamAccount{
		ID: "a1", Adapter: Name, Credential: contract.NewCredential([]byte(testKey)),
		Settings: kimiSettings(t, raw), Proxy: "direct",
	}
}

func fakeUntypedEnum(node gjson.Result) bool {
	if node.Get("type").Exists() {
		return false
	}
	var vals []gjson.Result
	if e := node.Get("enum"); e.IsArray() {
		vals = e.Array()
	} else if c := node.Get("const"); c.Exists() {
		vals = []gjson.Result{c}
	} else {
		return false
	}
	kind := ""
	for _, v := range vals {
		var k string
		switch v.Type {
		case gjson.String:
			k = "string"
		case gjson.True, gjson.False:
			k = "boolean"
		case gjson.Number:
			k = "number"
		case gjson.Null:
			k = "null"
		default:
			return false
		}
		if kind == "" {
			kind = k
		} else if kind != k {
			return false
		}
	}
	return kind != "" && kind != "null"
}

func fakeWalk(node gjson.Result, f func(gjson.Result)) {
	switch {
	case node.IsArray():
		for _, v := range node.Array() {
			fakeWalk(v, f)
		}
	case node.IsObject():
		f(node)
		node.ForEach(func(_, v gjson.Result) bool {
			fakeWalk(v, f)
			return true
		})
	}
}

func fakeResolve(root gjson.Result, ref string) (gjson.Result, bool) {
	if !strings.HasPrefix(ref, "#/") {
		return gjson.Result{}, false
	}
	cur := root
	for _, tok := range strings.Split(ref[2:], "/") {
		tok = strings.ReplaceAll(strings.ReplaceAll(tok, "~1", "/"), "~0", "~")
		cur = cur.Get(tok)
		if !cur.Exists() {
			return gjson.Result{}, false
		}
	}
	return cur, true
}

func fakeSchemaRefusal(tools gjson.Result) string {
	const enumText = "tools.function.parameters is not a valid moonshot flavored json schema, details: <At path 'properties.k': type is not defined>"
	const refText = "tools.function.parameters is not a valid moonshot flavored json schema, details: <At path 'properties.b': detected infinite recursion without termination condition>"
	refusal := ""
	for _, tool := range tools.Array() {
		for _, at := range []string{"function.parameters", "parameters", "input_schema"} {
			root := tool.Get(at)
			if !root.IsObject() {
				continue
			}
			fakeWalk(root, func(s gjson.Result) {
				if refusal == "" && fakeUntypedEnum(s) {
					refusal = enumText
				}
			})
			fakeWalk(root, func(s gjson.Result) {
				if refusal != "" {
					return
				}
				ref := s.Get(`\$ref`)
				if ref.Type != gjson.String {
					return
				}
				target, ok := fakeResolve(root, ref.String())
				if !ok || !target.IsObject() || target.Get("type").Exists() || target.Get("anyOf").Exists() {
					return
				}
				n, only := 0, true
				target.ForEach(func(k, _ gjson.Result) bool {
					n++
					switch k.String() {
					case "$ref", "description", "title", "default", "examples", "$comment":
					default:
						only = false
					}
					return true
				})
				if n == 0 || only && target.Get(`\$ref`).Exists() {
					return
				}
				refusal = refText
			})
		}
	}
	return refusal
}

func fakeSilent(m gjson.Result) bool {
	if m.Get("prefix").Type == gjson.True || m.Get("partial").Type == gjson.True {
		return false
	}
	for _, key := range []string{"function_call", "audio"} {
		if v := m.Get(key); v.Exists() && v.Type != gjson.Null {
			return false
		}
	}
	if r := m.Get("refusal"); r.Type == gjson.String && r.Str != "" {
		return false
	}
	if tc := m.Get("tool_calls"); tc.Exists() && tc.Type != gjson.Null {
		if !tc.IsArray() || len(tc.Array()) > 0 {
			return false
		}
	}
	c := m.Get("content")
	if !c.Exists() || c.Type == gjson.Null {
		return true
	}
	if c.Type == gjson.String {
		return strings.TrimSpace(c.Str) == ""
	}
	if !c.IsArray() {
		return false
	}
	for _, p := range c.Array() {
		if p.Get("type").String() != "text" || strings.TrimSpace(p.Get("text").String()) != "" {
			return false
		}
	}
	return true
}

func fakePairingRefusal(msgs gjson.Result) string {
	const notFollowed = "an assistant message with 'tool_calls' must be followed by tool messages responding to each 'tool_call_id'"
	const notFound = "tool_call_id is not found"
	var open []string
	for _, m := range msgs.Array() {
		switch m.Get("role").String() {
		case "assistant":
			if len(open) > 0 {
				return notFollowed
			}
			open = nil
			for _, c := range m.Get("tool_calls").Array() {
				open = append(open, c.Get("id").String())
			}
		case "tool":
			id := m.Get("tool_call_id").String()
			i := slices.Index(open, id)
			if i < 0 {
				return notFound
			}
			open = slices.Delete(open, i, i+1)
		default:
			if len(open) > 0 {
				return notFollowed
			}
		}
	}
	if len(open) > 0 {
		return notFollowed
	}
	return ""
}

func fakeKimiRefusal(body []byte) string {
	root := gjson.ParseBytes(body)
	if tools := root.Get("tools"); tools.IsArray() {
		if msg := fakeSchemaRefusal(tools); msg != "" {
			return msg
		}
	}
	if root.Get("model").String() == "k3.1-pro" && (root.Get("temperature").Exists() || root.Get("top_p").Exists()) {
		return "invalid temperature: only 1 is allowed for this model"
	}
	msgs := root.Get("messages")
	if !msgs.IsArray() {
		return ""
	}
	for _, m := range msgs.Array() {
		if m.Get("reasoning_details").Exists() {
			return "the reasoning_details at position 2 entry 0 must not contain streaming index"
		}
		if m.Get("role").String() == "assistant" && fakeSilent(m) {
			return "Invalid assistant message: content or tool_calls must be set"
		}
	}
	return fakePairingRefusal(msgs)
}

func TestSendKimiRequestRewrites(t *testing.T) {
	const toolCall = `{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}`
	for name, body := range map[string]string{
		"enum":                               `{"model":"k3.1-pro","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","properties":{"k":{"enum":["text","icon"]}}}}}]}`,
		"ref":                                `{"model":"k3.1-pro","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","properties":{"b":{"$ref":"#/$defs/thing"}},"$defs":{"thing":{"properties":{"x":{"type":"string"}}}}}}}]}`,
		"locked sampling":                    `{"model":"k3.1-pro","messages":[{"role":"user","content":"hi"}],"temperature":0.1,"top_p":1}`,
		"locked sampling first":              `{"temperature":0.1,"top_p":1,"model":"k3.1-pro","messages":[{"role":"user","content":"hi"}]}`,
		"locked sampling first multiline":    "{\n  \"top_p\": 1,\n  \"temperature\": 0.1,\n  \"model\": \"k3.1-pro\",\n  \"messages\": [{\"role\":\"user\",\"content\":\"hi\"}]\n}",
		"locked sampling blank before comma": `{"temperature":0.1,"top_p":1 ,"model":"k3.1-pro","messages":[{"role":"user","content":"hi"}]}`,
		"reasoning details":                  `{"model":"k3.1-pro","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"a","reasoning_details":[{"type":"reasoning.text","text":"D","index":0}]}]}`,
		"reasoning details only key":         `{"model":"k3.1-pro","messages":[{"role":"user","content":"hi"},{"reasoning_details":[{"text":"D"}]}]}`,
		"silent assistant":                   `{"model":"k3.1-pro","messages":[{"role":"user","content":"a"},{"role":"assistant","content":""},{"role":"user","content":"b"}]}`,
		"tool pairing":                       `{"model":"k3.1-pro","messages":[{"role":"assistant","content":"","tool_calls":[` + toolCall + `]},{"role":"user","content":"next"}]}`,
		"untouched shapes":                   `{"model":"k3.1-pro","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","properties":{"mixed":{"enum":["a",1]},"typed":{"type":"string","enum":["a"]},"empty":{"$ref":"#/$defs/empty"},"anyof":{"$ref":"#/$defs/anyof"},"chain":{"$ref":"#/$defs/chain"}},"$defs":{"empty":{},"anyof":{"anyOf":[{"type":"string"}]},"chain":{"$ref":"#/$defs/leaf"},"leaf":{"type":"string"}}}}}]}`,
		"nothing to rewrite":                 `{"model":"k3.1-pro","messages":[{"role":"user","content":"hi"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			sent := make(chan []byte, 4)
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read the request: %v", err)
				}
				sent <- b
				w.Header().Set("Content-Type", "application/json")
				if msg := fakeKimiRefusal(b); msg != "" {
					w.WriteHeader(http.StatusBadRequest)
					io.WriteString(w, `{"error":{"message":`+strconv.Quote(msg)+`,"type":"invalid_request_error"}}`) //nolint:errcheck,gosec
					return
				}
				io.WriteString(w, kimiReply) //nolint:errcheck,gosec
			}))
			defer srv.Close()
			kimiTransport(t, srv)
			a := newAdapter()
			if _, err := a.Send(context.Background(), call(false), attempt(body, "k3.1-pro"), kimiAccount(t, `{"base_url":"https://api.kimi.com/coding/v1"}`)); err != nil {
				t.Fatalf("Send: %v", err)
			}
			if got := <-sent; !json.Valid(got) {
				t.Errorf("the upstream got invalid JSON: %s", got)
			} else if fakeKimiRefusal(got) != "" {
				t.Errorf("the upstream still refuses %s", got)
			}
		})
	}
}

func TestSendNonKimiUpstreamUnchanged(t *testing.T) {
	const toolCall = `{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}`
	body := `{"model":"m","messages":[{"role":"user","content":"a"},{"role":"assistant","content":"","reasoning_details":[{"text":"D"}]},{"role":"assistant","content":"","tool_calls":[` + toolCall + `]},{"role":"user","content":"b"},{"role":"tool","tool_call_id":"c1","content":"one"}],"temperature":0.1,"tools":[{"type":"function","function":{"name":"f","parameters":{"properties":{"k":{"enum":["a"]}}}}}]}`
	srv, got := captureServer(t, kimiReply)
	a, _ := testAdapter()
	if _, err := a.Send(context.Background(), call(false), attempt(body, "m"), account(srv.URL+"/v1")); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if c := <-got; string(c.body) != body {
		t.Errorf("body\n got %s\nwant %s", c.body, body)
	}
}

func TestSendUserAgent(t *testing.T) {
	original := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = original })
	buildinfo.Version = "0.0.0-test"
	for name, tc := range map[string]struct{ settings, want string }{
		"default":  {`{"base_url":"%BASE%"}`, "godwit/0.0.0-test"},
		"override": {`{"base_url":"%BASE%","user_agent":"local-agent/1"}`, "local-agent/1"},
		"empty":    {`{"base_url":"%BASE%","user_agent":""}`, "godwit/0.0.0-test"},
	} {
		t.Run(name, func(t *testing.T) {
			got := make(chan string, 4)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got <- r.Header.Get("User-Agent")
				io.WriteString(w, kimiReply) //nolint:errcheck,gosec
			}))
			defer srv.Close()
			a, _ := testAdapter()
			raw := strings.ReplaceAll(tc.settings, "%BASE%", srv.URL+"/v1")
			acct := contract.UpstreamAccount{ID: "a1", Adapter: Name, Credential: contract.NewCredential([]byte(testKey)), Settings: kimiSettings(t, raw)}
			if _, err := a.Send(context.Background(), call(false), attempt(`{"model":"m","messages":[]}`, "m"), acct); err != nil {
				t.Fatalf("Send: %v", err)
			}
			if ua := <-got; ua != tc.want {
				t.Errorf("User-Agent %q, want %q", ua, tc.want)
			}
		})
	}
}

func TestParseAccountUserAgent(t *testing.T) {
	for name, raw := range map[string]string{
		"null":     `{"base_url":"https://api.example.com/v1","user_agent":null}`,
		"number":   `{"base_url":"https://api.example.com/v1","user_agent":7}`,
		"boolean":  `{"base_url":"https://api.example.com/v1","user_agent":true}`,
		"object":   `{"base_url":"https://api.example.com/v1","user_agent":{}}`,
		"array":    `{"base_url":"https://api.example.com/v1","user_agent":[]}`,
		"unknown":  `{"base_url":"https://api.example.com/v1","user_agent":"a","region":"eu"}`,
		"trailing": `{"base_url":"https://api.example.com/v1","user_agent":"a"} {}`,
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := (&adapter{}).ParseAccount(json.RawMessage(raw)); err == nil {
				t.Errorf("ParseAccount(%s) = %v, want an error", raw, got)
			}
		})
	}
	if got, err := (&adapter{}).ParseAccount(json.RawMessage(`{"base_url":"https://api.deepseek.com/v1","plan":"deepseek","user_agent":"a"}`)); err != nil {
		t.Fatalf("plan with user_agent: %v", err)
	} else if s, ok := got.(glmcoding.Settings); !ok || s.Plan != "deepseek" || s.Agent() != "a" {
		t.Errorf("settings %+v", got)
	}
}

func TestKimiProbeStreamReplay(t *testing.T) {
	srv := streamServer(t, sse(kimiProbeFrames...))
	s, _ := openStream(t, srv)
	evs := drain(t, s)
	if len(evs) == 0 {
		t.Fatal("no events")
	}
	if last := evs[len(evs)-1]; last.Class != contract.EventEnd {
		t.Errorf("last event %v, want an end", last.Class)
	}
	var id, name, finish string
	var args strings.Builder
	var use contract.Usage
	for _, ev := range evs {
		if p, ok := ev.Payload.(ir.Event); ok {
			switch p.Kind {
			case ir.KToolStart:
				id, name = p.ID, p.Name
			case ir.KToolArgs:
				args.WriteString(p.Text)
			case ir.KStop:
				finish = p.FinishRaw
			}
		}
		if ev.Usage != nil {
			use = ev.Usage
		}
	}
	if id == "" || name != "get_weather" {
		t.Errorf("tool start %q %q", id, name)
	}
	if args.String() != `{"city":"Paris"}` {
		t.Errorf("tool arguments %q", args.String())
	}
	if finish != "tool_calls" {
		t.Errorf("finish reason %q", finish)
	}
	if got := usageOf(use); got[0] == 0 && got[1] == 0 && got[2] == 0 && got[3] == 0 {
		t.Errorf("usage %v, want a non-zero reading", got)
	}
	if got := usageOf(use); got[1] != 90 || got[2] != 200 {
		t.Errorf("usage %v, want the probe's output and cache read", got)
	}
}

func TestKimiProbeModelsReplay(t *testing.T) {
	page, err := modellist.ParsePage([]byte(kimiProbeModels))
	if err != nil {
		t.Fatalf("ParsePage: %v", err)
	}
	if len(page.Names) != 6 || page.HasMore {
		t.Errorf("page %+v", page)
	}
	for _, name := range page.Names {
		if name != strings.ToLower(name) {
			t.Errorf("name %q lost its case", name)
		}
	}
	if got := modellist.Filter(page.Names); !slices.Contains(got, "k3.1-pro") || len(got) != 6 {
		t.Errorf("Filter = %v", got)
	}
}
