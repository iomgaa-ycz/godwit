package openaicompat

import (
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestStreamFirstFrameStartsCollector(t *testing.T) {
	for _, tc := range []struct{ name, delta string }{
		{"content", `"content":"hello"`},
		{"role and content", `"role":"assistant","content":"hello"`},
		{"thinking", `"reasoning_content":"thinking"`},
		{"tool", `"tool_calls":[{"index":0,"id":"tool","type":"function","function":{"name":"read","arguments":"{}"}}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := `{"id":"reply-1","model":"upstream-model","choices":[{"index":0,"delta":{` + tc.delta + `}}]}`
			evs := drain(t, must(openStream(t, streamServer(t, sse(first, doneMarker)))))
			var c ir.Collector
			for _, ev := range evs {
				c.Add(payload(t, ev))
			}
			res := c.Finish()
			if res.ID != "reply-1" || res.Model != "upstream-model" {
				t.Fatalf("collector ID=%q model=%q, want reply-1/upstream-model", res.ID, res.Model)
			}
			if len(evs) != 3 || evs[0].Class != contract.EventMetadata || payload(t, evs[0]).Kind != ir.KStart || evs[0].Raw != nil || evs[0].Usage != nil {
				t.Fatalf("first chunk did not start with one empty metadata event: %s", classes(evs))
			}
			if string(evs[1].Raw) != first {
				t.Fatalf("first content event lost its raw frame")
			}
		})
	}
}

func TestStreamFirstRoleAndUsageFrames(t *testing.T) {
	for _, tc := range []struct {
		name, first string
		count       int
	}{
		{"role", `{"id":"reply-1","model":"upstream-model","choices":[{"delta":{"role":"assistant"}}]}`, 1},
		{"usage", `{"id":"reply-1","model":"upstream-model","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":1}}`, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d decoder
			evs, err := d.frame([]byte(tc.first))
			if err != nil {
				t.Fatal(err)
			}
			if len(evs) != tc.count || payload(t, evs[0]).Kind != ir.KStart {
				t.Fatalf("classes %s", classes(evs))
			}
			var c ir.Collector
			rawCount, usageCount := 0, 0
			for _, ev := range evs {
				c.Add(payload(t, ev))
				if len(ev.Raw) > 0 {
					rawCount++
					if string(ev.Raw) != tc.first {
						t.Fatal("raw changed")
					}
				}
				if ev.Usage != nil {
					usageCount++
				}
			}
			if res := c.Finish(); res.ID != "reply-1" || res.Model != "upstream-model" {
				t.Fatalf("collector ID=%q model=%q", res.ID, res.Model)
			}
			if rawCount != 1 {
				t.Fatalf("raw copies %d", rawCount)
			}
			if tc.name == "usage" {
				if evs[0].Raw != nil || evs[0].Usage != nil || payload(t, evs[0]).Usage != (ir.Usage{}) || evs[1].Class != contract.EventUsage || usageCount != 1 {
					t.Fatal("usage duplicated on start")
				}
				if res := c.Finish(); res.Usage != (ir.Usage{Input: 3, Output: 1}) {
					t.Fatalf("usage %+v", res.Usage)
				}
				next, err := d.frame([]byte(tc.first))
				if err != nil {
					t.Fatal(err)
				}
				if len(next) != 1 || next[0].Class != contract.EventUsage {
					t.Fatalf("later usage classes %s", classes(next))
				}
			}
		})
	}
}
