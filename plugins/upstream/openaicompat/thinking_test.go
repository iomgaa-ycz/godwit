package openaicompat

import (
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestReleaseThinking(t *testing.T) {
	for _, tc := range []struct {
		model string
		want  bool
	}{
		{"claude-x", false},
		{"vendor/claude-x", false},
		{"gpt-5", false},
		{"gpt-5-codex", false},
		{"o3", false},
		{"gemini-2.5", false},
		{"glm-4.6", true},
		{"deepseek-r1", true},
		{"kimi-k2", true},
		{"o", true},
		{"ox", true},
		{"open-model", true},
		{"vendor/CLAUDE-X", false},
		{"vendor/nested/GEMINI-2.5", false},
		{"local-codex-model", false},
		{"o10", false},
		{"o0", true},
		{"", true},
	} {
		t.Run(tc.model, func(t *testing.T) {
			got, err := newAdapter().ReleaseThinking(contract.UpstreamAccount{}, tc.model)
			if err != nil || got != tc.want {
				t.Fatalf("ReleaseThinking=%v, %v, want %v", got, err, tc.want)
			}
		})
	}
}
