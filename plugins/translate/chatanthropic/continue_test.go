package chatanthropic

import (
	"reflect"
	"testing"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
)

func TestRequestResumePrefill(t *testing.T) {
	for _, tc := range []struct {
		name  string
		parts []ir.Part
		want  string
	}{
		{"text", []ir.Part{{Kind: ir.Text, Text: "hel"}}, `[{"role":"user","content":[{"type":"text","text":"question"}]},{"role":"assistant","content":[{"type":"text","text":"hel","cache_control":{"type":"ephemeral"}}]}]`},
		{"thinking and text", []ir.Part{{Kind: ir.Thinking, Text: "think-1"}, {Kind: ir.Text, Text: "hel"}}, `[{"role":"user","content":[{"type":"text","text":"question"}]},{"role":"assistant","content":[{"type":"text","text":"hel","cache_control":{"type":"ephemeral"}}]}]`},
		{"thinking only", []ir.Part{{Kind: ir.Thinking, Text: "think-1"}}, `[{"role":"user","content":[{"type":"text","text":"question","cache_control":{"type":"ephemeral"}}]}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &ir.Request{Stream: true, Resume: true, Messages: []ir.Message{
				{Role: "user", Parts: []ir.Part{{Kind: ir.Text, Text: "question"}}},
				{Role: "assistant", Parts: tc.parts},
			}}
			before := *r
			before.Messages = []ir.Message{
				{Role: "user", Parts: []ir.Part{{Kind: ir.Text, Text: "question"}}},
				{Role: "assistant", Parts: append([]ir.Part(nil), tc.parts...)},
			}
			body := translated(t, r, "m")
			equalJSON(t, body.Get("messages"), tc.want)
			absent(t, body, "resume", "partial", "prefix")
			if !reflect.DeepEqual(r, &before) {
				t.Fatal("translation changed the continuation IR")
			}
		})
	}
}
