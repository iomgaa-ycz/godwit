package openaicompat

import (
	"fmt"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestStreamUsageMerge(t *testing.T) {
	const (
		plain      = `{"prompt_tokens":1000,"completion_tokens":50}`
		cached     = `{"prompt_tokens":1000,"completion_tokens":1,"prompt_tokens_details":{"cached_tokens":800}}`
		lastCached = `{"prompt_tokens":1000,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":800}}`
		content    = `{"choices":[{"index":0,"delta":{"content":"middle"}}]}`
		zero       = `{"prompt_tokens":0,"completion_tokens":0}`
	)
	cases := []struct {
		name         string
		usage        []string
		want         ir.Usage
		count        int
		firstContent bool
	}{
		{"A details omitted", []string{cached, plain}, ir.Usage{Input: 200, Output: 50, CacheRead: 800}, 2, false},
		{"B details arrive later", []string{`{"prompt_tokens":1000,"completion_tokens":1}`, lastCached}, ir.Usage{Input: 200, Output: 50, CacheRead: 800}, 2, false},
		{"last frame only", []string{"", lastCached}, ir.Usage{Input: 200, Output: 50, CacheRead: 800}, 1, false},
		{"hit tokens omitted", []string{`{"prompt_tokens":1000,"completion_tokens":1,"prompt_cache_hit_tokens":600}`, `{"prompt_tokens":1000,"completion_tokens":30}`}, ir.Usage{Input: 400, Output: 30, CacheRead: 600}, 2, false},
		{"prompt maximum", []string{`{"prompt_tokens":1000,"completion_tokens":1}`, `{"prompt_tokens":900,"completion_tokens":50}`}, ir.Usage{Input: 1000, Output: 50}, 2, false},
		{"details zero", []string{cached, `{"prompt_tokens":1000,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":0}}`}, ir.Usage{Input: 200, Output: 50, CacheRead: 800}, 2, false},
		{"uncounted frames", []string{cached, "", zero, plain}, ir.Usage{Input: 200, Output: 50, CacheRead: 800}, 2, false},
		{"top level cached zero", []string{`{"prompt_tokens":1000,"completion_tokens":1,"cached_tokens":600}`, `{"prompt_tokens":1000,"completion_tokens":50,"cached_tokens":0}`}, ir.Usage{Input: 400, Output: 50, CacheRead: 600}, 2, false},
		{"relay read and write omitted", []string{`{"prompt_tokens":1000,"completion_tokens":1,"cache_read_input_tokens":600,"cache_creation_input_tokens":100}`, plain}, ir.Usage{Input: 300, Output: 50, CacheRead: 600, CacheWrite: 100}, 2, false},
		{"detail fields retained separately", []string{`{"prompt_tokens":1000,"completion_tokens":1,"prompt_tokens_details":{"cached_tokens":600,"cache_write_tokens":100}}`, `{"prompt_tokens":1000,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":0,"cache_write_tokens":150}}`}, ir.Usage{Input: 250, Output: 50, CacheRead: 600, CacheWrite: 150}, 2, false},
		{"positive cache replaces", []string{cached, `{"prompt_tokens":1000,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":600}}`}, ir.Usage{Input: 400, Output: 50, CacheRead: 600}, 2, false},
		{"completion maximum", []string{lastCached, `{"prompt_tokens":1000,"completion_tokens":1}`}, ir.Usage{Input: 200, Output: 50, CacheRead: 800}, 2, false},
		{"zero prompt with completion", []string{cached, `{"prompt_tokens":0,"completion_tokens":50}`}, ir.Usage{Input: 200, Output: 50, CacheRead: 800}, 2, false},
		{"content with first usage", []string{cached, plain}, ir.Usage{Input: 200, Output: 50, CacheRead: 800}, 2, true},
		{"only opening usage", []string{cached, ""}, ir.Usage{Input: 200, Output: 1, CacheRead: 800}, 1, true},
		{"uncounted cache cannot replace", []string{cached, `{"prompt_tokens":0,"completion_tokens":0,"prompt_tokens_details":{"cached_tokens":900}}`, plain}, ir.Usage{Input: 200, Output: 50, CacheRead: 800}, 2, false},
		{"details before all aliases", []string{`{"prompt_tokens":1000,"completion_tokens":1,"prompt_tokens_details":{"cached_tokens":600,"cache_write_tokens":100},"prompt_cache_hit_tokens":500,"cached_tokens":400,"cache_read_input_tokens":300,"cache_creation_input_tokens":200}`, plain}, ir.Usage{Input: 300, Output: 50, CacheRead: 600, CacheWrite: 100}, 2, false},
		{"hit before cached and relay", []string{`{"prompt_tokens":1000,"completion_tokens":1,"prompt_cache_hit_tokens":600,"cached_tokens":400,"cache_read_input_tokens":300,"cache_creation_input_tokens":200}`, plain}, ir.Usage{Input: 400, Output: 50, CacheRead: 600}, 2, false},
		{"cached before relay", []string{`{"prompt_tokens":1000,"completion_tokens":1,"cached_tokens":400,"cache_read_input_tokens":300,"cache_creation_input_tokens":200}`, plain}, ir.Usage{Input: 600, Output: 50, CacheRead: 400}, 2, false},
		{"write detail suppresses relay", []string{`{"prompt_tokens":1000,"completion_tokens":1,"prompt_tokens_details":{"cache_write_tokens":100},"cache_read_input_tokens":300,"cache_creation_input_tokens":200}`, plain}, ir.Usage{Input: 900, Output: 50, CacheWrite: 100}, 2, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var fs []string
			for i, u := range tc.usage {
				if u == "" {
					fs = append(fs, content)
					continue
				}
				choices := `[]`
				if i == 0 && tc.firstContent {
					choices = `[{"index":0,"delta":{"role":"assistant","content":"opening"}}]`
				}
				fs = append(fs, fmt.Sprintf(`{"choices":%s,"usage":%s}`, choices, u))
			}
			fs = append(fs, doneMarker)
			evs := drain(t, must(openStream(t, streamServer(t, sse(fs...)))))
			var merged contract.Usage
			var total, last ir.Usage
			count := 0
			for _, ev := range evs {
				if ev.Err != nil {
					t.Fatalf("stream error: %v", ev.Err)
				}
				p := payload(t, ev)
				if p.Kind == ir.KText && ev.Usage != nil {
					t.Errorf("content-only event carries usage: %v", ev.Usage)
				}
				if ev.Usage == nil {
					if p.Usage != (ir.Usage{}) {
						t.Errorf("uncounted event carries IR usage: %+v", p)
					}
					continue
				}
				count++
				merged = contract.MergeUsage(merged, ev.Usage)
				total.Add(p.Usage)
				last = p.Usage
			}
			want := [4]int{tc.want.Input, tc.want.Output, tc.want.CacheRead, tc.want.CacheWrite}
			if got := usageOf(merged); got != want {
				t.Errorf("MergeUsage = %v, want %v", got, want)
			}
			if total != tc.want {
				t.Errorf("Usage.Add = %+v, want %+v", total, tc.want)
			}
			if last != tc.want || count != tc.count {
				t.Errorf("last usage %+v, events %d; want %+v, %d", last, count, tc.want, tc.count)
			}
		})
	}
}

func TestCacheWrite1h(t *testing.T) {
	const (
		plain   = `{"prompt_tokens":1000,"completion_tokens":50}`
		relayed = `{"prompt_tokens":1000,"completion_tokens":50,"cache_read_input_tokens":100,"cache_creation_input_tokens":300,"cache_creation":{"ephemeral_5m_input_tokens":100,"ephemeral_1h_input_tokens":200}}`
	)
	for _, tc := range []struct {
		name  string
		usage []string
		want  [4]int
		hour  int
	}{
		{"positive", []string{relayed}, [4]int{600, 50, 100, 300}, 200},
		{"beside OpenAI details", []string{`{"prompt_tokens":1000,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":100,"cache_write_tokens":300},"cache_creation":{"ephemeral_1h_input_tokens":200}}`}, [4]int{600, 50, 100, 300}, 200},
		{"Anthropic's prompt count", []string{`{"prompt_tokens":10,"completion_tokens":50,"cache_creation_input_tokens":300,"cache_creation":{"ephemeral_1h_input_tokens":200}}`}, [4]int{10, 50, 0, 300}, 200},
		{"zero", []string{`{"prompt_tokens":1000,"completion_tokens":50,"cache_creation_input_tokens":300,"cache_creation":{"ephemeral_1h_input_tokens":0}}`}, [4]int{700, 50, 0, 300}, 0},
		{"absent", []string{`{"prompt_tokens":1000,"completion_tokens":50,"cache_creation_input_tokens":300}`}, [4]int{700, 50, 0, 300}, 0},
		{"null", []string{`{"prompt_tokens":1000,"completion_tokens":50,"cache_creation_input_tokens":300,"cache_creation":null}`}, [4]int{700, 50, 0, 300}, 0},
		{"negative", []string{`{"prompt_tokens":1000,"completion_tokens":50,"cache_creation_input_tokens":300,"cache_creation":{"ephemeral_1h_input_tokens":-1}}`}, [4]int{700, 50, 0, 300}, 0},
		{"above the total", []string{`{"prompt_tokens":1000,"completion_tokens":50,"cache_creation_input_tokens":300,"cache_creation":{"ephemeral_1h_input_tokens":400}}`}, [4]int{700, 50, 0, 300}, 300},
		{"no write total", []string{`{"prompt_tokens":1000,"completion_tokens":50,"cache_creation":{"ephemeral_1h_input_tokens":200}}`}, [4]int{1000, 50, 0, 0}, 0},
		{"later frame omits it", []string{relayed, plain}, [4]int{600, 50, 100, 300}, 200},
		{"later zero keeps it", []string{relayed, `{"prompt_tokens":1000,"completion_tokens":50,"cache_creation":{"ephemeral_1h_input_tokens":0}}`}, [4]int{600, 50, 100, 300}, 200},
		{"later positive replaces", []string{relayed, `{"prompt_tokens":1000,"completion_tokens":50,"cache_creation":{"ephemeral_1h_input_tokens":120}}`}, [4]int{600, 50, 100, 300}, 120},
		{"smaller total later", []string{relayed, `{"prompt_tokens":1000,"completion_tokens":50,"cache_creation_input_tokens":150}`}, [4]int{750, 50, 100, 150}, 150},
		{"total arrives later", []string{`{"prompt_tokens":1000,"completion_tokens":1,"cache_creation":{"ephemeral_1h_input_tokens":200}}`, `{"prompt_tokens":1000,"completion_tokens":50,"cache_creation_input_tokens":300}`}, [4]int{700, 50, 0, 300}, 200},
	} {
		check := func(t *testing.T, u contract.Usage, p ir.Usage) {
			t.Helper()
			q, given := u[measureCacheWrite1h]
			if usageOf(u) != tc.want || given != (tc.hour > 0) || q.Value != float64(tc.hour) || p.CacheWrite1h != tc.hour {
				t.Errorf("usage %v, payload %+v; want %v and 1h %d", u, p, tc.want, tc.hour)
			}
			if err := contract.ValidateUsage(chatMeasures, u); err != nil {
				t.Error(err)
			}
		}
		t.Run(tc.name, func(t *testing.T) {
			fs := []string{`{"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}]}`}
			for _, u := range tc.usage {
				fs = append(fs, fmt.Sprintf(`{"choices":[],"usage":%s}`, u))
			}
			var merged contract.Usage
			var total ir.Usage
			for _, ev := range drain(t, must(openStream(t, streamServer(t, sse(append(fs, doneMarker)...))))) {
				merged = contract.MergeUsage(merged, ev.Usage)
				total.Add(payload(t, ev).Usage)
			}
			check(t, merged, total)
			if len(tc.usage) > 1 {
				return
			}
			res, use, _, err := parseWhole(fmt.Appendf(nil, `{"choices":[{"index":0,"message":{"content":"hi"},"finish_reason":"stop"}],"usage":%s}`, tc.usage[0]))
			if err != nil {
				t.Fatal(err)
			}
			check(t, use, res.Usage)
		})
	}
}
