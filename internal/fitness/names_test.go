package fitness

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var forbiddenNames = []string{
	"openai",
	"anthropic",
	"claude",
	"codex",
	"chatgpt",
	"glm",
	"zhipu",
	"bigmodel",
	"jev",
	"typesafe",
	"systemone",
	"gemini",
	"minimax",
	"deepseek",
	"qwen",
	"dashscope",
	"bailian",
	"aliyun",
	"kimi",
	"moonshot",
	"zai",
	"qianwen",
	"qianwenaiapi",
	"aliyuncs",
}

type nameHit struct {
	Line int
	Word string
}

func findWords(text string, words []string) []nameHit {
	var hits []nameHit
	for i, line := range strings.Split(text, "\n") {
		for _, run := range identifierRuns(line) {
			parts := identifierParts(run)
			for a := range parts {
				for b := a + 1; b <= len(parts); b++ {
					joined := strings.ToLower(strings.Join(parts[a:b], ""))
					if base, ok := strings.CutSuffix(joined, "s"); ok && slices.Contains(words, base) {
						joined = base
					}
					if slices.Contains(words, joined) {
						hits = append(hits, nameHit{Line: i + 1, Word: joined})
					}
				}
			}
		}
	}
	return hits
}

func isLower(c byte) bool { return 'a' <= c && c <= 'z' }
func isUpper(c byte) bool { return 'A' <= c && c <= 'Z' }
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func identifierRuns(line string) []string {
	return strings.FieldsFunc(line, func(r rune) bool {
		inRun := 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || r == '_'
		return !inRun
	})
}

func identifierParts(run string) []string {
	var parts []string
	i := 0
	for i < len(run) {
		start := i
		switch c := run[i]; {
		case isDigit(c):
			for i < len(run) && isDigit(run[i]) {
				i++
			}
		case isLower(c):
			for i < len(run) && isLower(run[i]) {
				i++
			}
		case isUpper(c):
			for i < len(run) && isUpper(run[i]) {
				i++
			}
			if i < len(run) && isLower(run[i]) {
				if i-start > 1 {
					i--
				} else {
					for i < len(run) && isLower(run[i]) {
						i++
					}
				}
			}
		default:
			i++
			continue
		}
		parts = append(parts, run[start:i])
	}
	return parts
}

func kernelNameHits(root string) ([]string, error) {
	dir := filepath.Join(root, "internal", "kernel")
	var hits []string
	files := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		files++
		src, err := os.ReadFile(path) //nolint:gosec
		if err != nil {
			return fmt.Errorf("read kernel file: %w", err)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return fmt.Errorf("relative path of %s: %w", path, err)
		}
		for _, h := range findWords(string(src), forbiddenNames) {
			hits = append(hits, fmt.Sprintf("%s:%d: %s", filepath.ToSlash(rel), h.Line, h.Word))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan %s: %w", dir, err)
	}
	if files == 0 {
		return nil, fmt.Errorf("no .go files under %s", dir)
	}
	return hits, nil
}

func TestKernelNamesNoConcreteUpstream(t *testing.T) {
	t.Parallel()
	hits, err := kernelNameHits(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		t.Errorf("%s: concrete name in the kernel (move the knowledge into a plugin)", h)
	}
}

func TestKernelNameCheckCatchesViolation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for name, source := range map[string]string{
		"internal/kernel/kernel.go": `// Package kernel names concrete upstreams. Each hit's line is asserted in
// names_test.go; keep the line numbers in step when editing.
package kernel

// Forward the call to OpenAI.
var claudeCodeTimeout = 3

// The public api and an OpenAPI spec are not upstream names.
var apiTimeout = claudeCodeTimeout

const endpoint = "https://open.bigmodel.cn/" // zhipu
`,
		"internal/kernel/kernel_test.go": `package kernel

// Test files are scanned too: TypeSafe.
`,
		"plugins/upstream/fake/fake.go": `// Package fake is a plugin; it may name Claude, the scan covers only the
// kernel.
package fake
`,
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hits, err := kernelNameHits(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"internal/kernel/kernel.go:5: openai",
		"internal/kernel/kernel.go:6: claude",
		"internal/kernel/kernel.go:9: claude",
		"internal/kernel/kernel.go:11: bigmodel",
		"internal/kernel/kernel.go:11: zhipu",
		"internal/kernel/kernel_test.go:3: typesafe",
	}
	if !slices.Equal(hits, want) {
		t.Errorf("hits = %q, want %q", hits, want)
	}
}

func TestFindWordsCatches(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"forward to OpenAI",
		"OPENAI_API_KEY",
		"open_ai",
		"type AnthropicAdapter struct{}",
		"claude-code",
		"ClaudeCode",
		"codexCLI",
		"two Geminis",
		"ChatGPT",
		"glm-4.6",
		"GLMCoding",
		"glm4",
		"zhipu",
		"open.bigmodel.cn",
		"JevRequest",
		"TypeSafe",
		"type_safe",
		"typesafe-systemone",
		"SystemOne",
		"GeminiPro",
		"MiniMax-M3",
		"api.minimax.io",
		"DeepSeekV4",
		"deepseek-v4-pro",
		"qwen3-coder-plus",
		"DashScope",
		"dashscope-intl",
		"bailian-token-plan",
		"errors.aliyun.com",
		"kimi-k3.1-pro",
		"KimiCode",
		"api.moonshot.cn",
		"ZAI_API_KEY",
		"QianwenPlan",
		"token-plan.maas.qianwenaiapi.com",
		"token-plan.cn-beijing.maas.aliyuncs.com",
	} {
		if len(findWords(text, forbiddenNames)) == 0 {
			t.Errorf("findWords(%q) found nothing", text)
		}
	}
}

func TestFindWordsDoesNotMisfire(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"the public api",
		"OpenAPI",
		"APIKey",
		"open a file",
		"codec",
		"a clause",
		"anthropomorphic",
		"typeset",
		"safe type",
		"system one",
		"glimmer",
		"jeval",
		"kernel",
		"mini max",
		"maximin",
		"deep seek",
		"dash scope",
		"kimono",
		"zaire",
		"ZAIndex",
	} {
		if hits := findWords(text, forbiddenNames); len(hits) != 0 {
			t.Errorf("findWords(%q) = %v, want none", text, hits)
		}
	}
}
