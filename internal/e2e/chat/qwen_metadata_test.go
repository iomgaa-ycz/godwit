package chat_test

import (
	"io"
	"net/http"
	"testing"

	"github.com/tidwall/gjson"
)

func TestQwenCollectedTopLevelMetadata(t *testing.T) {
	w := qwenWorld(t, "dashscope.aliyuncs.com", func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/event-stream")
		_, err := io.WriteString(rw, `data: {"id":"synthetic","model":"qwen3.6-plus","created":123,"object":"chat.completion.chunk","system_fingerprint":"fp_synthetic","service_tier":"auto","vendor_metadata":{"revision":9007199254740993,"flags":[true,null]},"choices":[{"index":0,"delta":{"role":"assistant","content":"hello"},"finish_reason":null}]}

data: {"object":"chat.completion.chunk","service_tier":"default","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: {"id":"","model":"","object":"chat.completion.chunk","system_fingerprint":null,"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9},"final_metadata":{"region":"synthetic"},"nullable_metadata":null}

data: [DONE]

`)
		if err != nil {
			t.Error(err)
		}
	})
	rep := w.call(`{"model":"qwen3.6-plus","messages":[{"role":"user","content":"hello"}]}`)
	if rep.status != http.StatusOK {
		t.Fatalf("status %d: %s", rep.status, rep.body)
	}
	for field, want := range map[string]string{
		"id": `"synthetic"`, "model": `"qwen3.6-plus"`, "created": "123", "object": `"chat.completion"`,
		"system_fingerprint": `"fp_synthetic"`, "service_tier": `"default"`,
		"vendor_metadata": `{"revision":9007199254740993,"flags":[true,null]}`,
		"final_metadata":  `{"region":"synthetic"}`, "nullable_metadata": "null",
		"choices.0.message.content": `"hello"`, "choices.0.finish_reason": `"stop"`,
		"usage.prompt_tokens": "7", "usage.completion_tokens": "2", "usage.total_tokens": "9",
	} {
		if got := gjson.GetBytes(rep.body, field).Raw; got != want {
			t.Errorf("field %s = %s, want %s", field, got, want)
		}
	}
	wantTokens(t, w.settledOnce(), tokens{in: 7, out: 2})
}
