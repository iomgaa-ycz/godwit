package openaicompat

import (
	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	measureInput        = "input_tokens"
	measureOutput       = "output_tokens"
	measureCacheRead    = "cache_read_tokens"
	measureCacheWrite   = "cache_write_tokens"
	measureCacheWrite1h = "cache_write_1h_tokens"
)

type cUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	PromptTokensDetails *struct {
		CachedTokens     int `json:"cached_tokens"`
		CacheWriteTokens int `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details,omitempty"`

	PromptCacheHitTokens     int `json:"prompt_cache_hit_tokens"`
	CachedTokens             int `json:"cached_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheCreation            struct {
		Ephemeral1h int `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

func (u *cUsage) merge(later cUsage) {
	u.PromptTokens = max(u.PromptTokens, later.PromptTokens)
	u.CompletionTokens = max(u.CompletionTokens, later.CompletionTokens)
	if d := later.PromptTokensDetails; d != nil {
		if u.PromptTokensDetails == nil {
			u.PromptTokensDetails = &struct {
				CachedTokens     int `json:"cached_tokens"`
				CacheWriteTokens int `json:"cache_write_tokens"`
			}{}
		}
		if d.CachedTokens > 0 {
			u.PromptTokensDetails.CachedTokens = d.CachedTokens
		}
		if d.CacheWriteTokens > 0 {
			u.PromptTokensDetails.CacheWriteTokens = d.CacheWriteTokens
		}
	}
	if later.PromptCacheHitTokens > 0 {
		u.PromptCacheHitTokens = later.PromptCacheHitTokens
	}
	if later.CachedTokens > 0 {
		u.CachedTokens = later.CachedTokens
	}
	if later.CacheReadInputTokens > 0 {
		u.CacheReadInputTokens = later.CacheReadInputTokens
	}
	if later.CacheCreationInputTokens > 0 {
		u.CacheCreationInputTokens = later.CacheCreationInputTokens
	}
	if later.CacheCreation.Ephemeral1h > 0 {
		u.CacheCreation.Ephemeral1h = later.CacheCreation.Ephemeral1h
	}
}

func (u cUsage) usage() ir.Usage {
	out := ir.Usage{Output: u.CompletionTokens}
	if d := u.PromptTokensDetails; d != nil {
		out.CacheRead, out.CacheWrite = d.CachedTokens, d.CacheWriteTokens
	}
	for _, n := range []int{u.PromptCacheHitTokens, u.CachedTokens} {
		if out.CacheRead == 0 {
			out.CacheRead = n
		}
	}
	whole := true
	if out.CacheRead == 0 && out.CacheWrite == 0 {
		out.CacheRead, out.CacheWrite = u.CacheReadInputTokens, u.CacheCreationInputTokens

		whole = u.PromptTokens >= out.CacheRead+out.CacheWrite
	}
	out.Input = u.PromptTokens
	if whole {
		out.Input = max(u.PromptTokens-out.CacheRead-out.CacheWrite, 0)
	}
	out.CacheWrite1h = max(min(u.CacheCreation.Ephemeral1h, out.CacheWrite), 0)
	return out
}

func (u *cUsage) counted() bool {
	return u != nil && (u.PromptTokens > 0 || u.CompletionTokens > 0)
}

func measured(u ir.Usage) contract.Usage {
	q := func(n int) contract.Quantity {
		return contract.Quantity{Value: float64(n), Source: contract.SourceMeasured}
	}
	out := contract.Usage{
		measureInput:      q(u.Input),
		measureOutput:     q(u.Output),
		measureCacheRead:  q(u.CacheRead),
		measureCacheWrite: q(u.CacheWrite),
	}
	if u.CacheWrite1h > 0 {
		out[measureCacheWrite1h] = q(u.CacheWrite1h)
	}
	return out
}
