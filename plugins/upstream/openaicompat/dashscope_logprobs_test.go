package openaicompat

import (
	"testing"

	"github.com/tidwall/gjson"
)

func TestDashScopeLogprobsAbsentNullAndEmpty(t *testing.T) {
	for _, tc := range []struct{ name, field, want string }{
		{"absent", "", ""},
		{"null", `,"logprobs":null`, "null"},
		{"empty object", `,"logprobs":{}`, "{}"},
		{"empty arrays", `,"logprobs":{"content":[],"refusal":[]}`, `{"content":[],"refusal":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var col dashReply
			if err := col.add([]byte(`{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"` + tc.field + `}]}`)); err != nil {
				t.Fatal(err)
			}

			if err := col.add([]byte(`{"choices":[{"index":0,"delta":{}}]}`)); err != nil {
				t.Fatal(err)
			}
			b, err := col.finish()
			if err != nil {
				t.Fatal(err)
			}
			if got := gjson.GetBytes(b, "choices.0.logprobs").Raw; got != tc.want {
				t.Fatalf("logprobs %s, want %s: %s", got, tc.want, b)
			}
		})
	}
}
