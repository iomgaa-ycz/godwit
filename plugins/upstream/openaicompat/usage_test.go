package openaicompat

import (
	"encoding/json"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestUsageConversion(t *testing.T) {
	cases := []struct {
		name string
		json string
		want ir.Usage
	}{
		{
			"cached", `{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":30},"completion_tokens_details":{"reasoning_tokens":5}}`,
			ir.Usage{Input: 70, Output: 20, CacheRead: 30},
		},
		{
			"cached and written", `{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":30,"cache_write_tokens":10}}`,
			ir.Usage{Input: 60, Output: 20, CacheRead: 30, CacheWrite: 10},
		},
		{
			"prompt_cache_hit_tokens", `{"prompt_tokens":100,"completion_tokens":20,"prompt_cache_hit_tokens":40}`,
			ir.Usage{Input: 60, Output: 20, CacheRead: 40},
		},
		{
			"top-level cached_tokens", `{"prompt_tokens":100,"completion_tokens":20,"cached_tokens":25}`,
			ir.Usage{Input: 75, Output: 20, CacheRead: 25},
		},
		{
			"hit tokens before cached_tokens", `{"prompt_tokens":100,"completion_tokens":20,"prompt_cache_hit_tokens":40,"cached_tokens":25}`,
			ir.Usage{Input: 60, Output: 20, CacheRead: 40},
		},
		{
			"anthropic names, OpenAI's count", `{"prompt_tokens":70,"completion_tokens":5,"cache_read_input_tokens":30,"cache_creation_input_tokens":0}`,
			ir.Usage{Input: 40, Output: 5, CacheRead: 30},
		},
		{
			"anthropic names, Anthropic's count", `{"prompt_tokens":20,"completion_tokens":5,"cache_read_input_tokens":30}`,
			ir.Usage{Input: 20, Output: 5, CacheRead: 30},
		},
		{
			"cache over prompt", `{"prompt_tokens":10,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":30}}`,
			ir.Usage{Input: 0, Output: 5, CacheRead: 30},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var u cUsage
			if err := json.Unmarshal([]byte(tc.json), &u); err != nil {
				t.Fatal(err)
			}
			got := u.usage()
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
			m := measured(got)
			if err := contract.ValidateUsage(chatMeasures, m); err != nil {
				t.Errorf("usage does not validate: %v", err)
			}
			for name, q := range m {
				if q.Source != contract.SourceMeasured {
					t.Errorf("%s source %s", name, q.Source)
				}
			}
		})
	}
}

func TestUsageCounted(t *testing.T) {
	var none *cUsage
	if none.counted() || (&cUsage{}).counted() {
		t.Error("an absent or zero usage counted")
	}
	if !(&cUsage{CompletionTokens: 1}).counted() {
		t.Error("completion tokens not counted")
	}
}
