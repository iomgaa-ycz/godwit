package chat_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestStreamErrorFrame(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload string
		kind    contract.OutcomeKind

		raw bool

		chunk bool

		frame string
	}{
		{
			name:    "an error object at the top level, as it came",
			payload: `{"error":{"message":"x","type":"invalid_request_error","code":"E9"}}`,
			kind:    contract.OutcomeRequestRejected, raw: true,
		},
		{
			name:    "an error object at the top level, laid out as no encoder would",
			payload: `{ "error" : {"code":"E9", "type":"invalid_request_error","message":"x" } , "id":"c-1" }`,
			kind:    contract.OutcomeRequestRejected, raw: true,
		},
		{
			name:    "an error object of a server_error",
			payload: `{"error":{"message":"x","type":"server_error","code":"E9"}}`,
			kind:    contract.OutcomeExhausted,
			frame:   `{"error":{"code":"no_sources","message":"no account can serve this model now","type":"server_error"}}`,
		},
		{
			name:    "a code and a message at the top level",
			payload: `{"message":"x","code":"E9"}`,
			kind:    contract.OutcomeExhausted,
			frame:   `{"error":{"code":"no_sources","message":"no account can serve this model now","type":"server_error"}}`,
		},
		{
			name:    "a bare message",
			payload: `{"message":"x"}`,
			kind:    contract.OutcomeExhausted, chunk: true,
			frame: `{"error":{"code":"no_sources","message":"no account can serve this model now","type":"server_error"}}`,
		},
		{
			name:    "an error with no error object, and a status",
			payload: `{"type":"error","status":400,"code":"E9","message":"x"}`,
			kind:    contract.OutcomeRequestRejected,
			frame:   `{"error":{"code":"E9","message":"x","type":"invalid_request_error"}}`,
		},
		{
			name:    "a response.failed event",
			payload: `{"type":"response.failed","response":{"error":{"status":400,"code":"E9","message":"x"}}}`,
			kind:    contract.OutcomeRequestRejected,
			frame:   `{"error":{"code":"E9","message":"Bad Request","type":"invalid_request_error"}}`,
		},
		{
			name:    "an empty error object, and a status",
			payload: `{"error":{},"status":400}`,
			kind:    contract.OutcomeRequestRejected,
			frame:   `{"error":{"message":"Bad Request","type":"invalid_request_error"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := glmFrames(t)
			head := []string{fs[0], fs[len(fs)-3]}
			sent := append(head[:2:2], "data: "+tc.payload+"\n\n")
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, sent...) })
			w := worldOn(t, u, options{})
			r := w.call(request(true, ""))
			if r.header.Get("X-Godwit-Outcome") != "" {
				t.Fatal("stream error changed committed outcome header", r.header)
			}
			if r.status != http.StatusOK || !strings.HasPrefix(string(r.body), strings.Join(head, "")) {
				t.Fatalf("status %d, body\n%s\nwant 200 and the frames that went before the error", r.status, r.body)
			}
			if strings.Contains(string(r.body), "[DONE]") {
				t.Fatalf("the caller got [DONE] after the error:\n%s", r.body)
			}
			out := frames(r.body)
			last := out[len(out)-1]
			want := "data: " + tc.payload + "\n\n"
			if !tc.raw {
				want = "data: " + tc.frame + "\n\n"
			}
			if last != want {
				t.Fatalf("the last frame is %q, want %q", last, want)
			}

			if e := gjson.Get(strings.TrimSuffix(strings.TrimPrefix(last, "data: "), "\n\n"), "error"); !e.IsObject() || len(e.Map()) == 0 {
				t.Fatalf("the last frame has no error object at its top level: %q", last)
			}
			if strings.Contains(string(r.body), tc.payload) && !tc.raw && !tc.chunk {
				t.Fatalf("the upstream's frame %s went to the caller as it came, as a frame the SDK would read as a chunk", tc.payload)
			}
			outs := w.outs.all()
			if len(outs) != 1 || outs[0].Kind != tc.kind {
				t.Fatalf("outcomes %+v, want one %s", outs, tc.kind)
			}
			if o := outs[0]; tc.raw != (len(o.Raw) > 0) || (tc.raw && string(o.Raw) != tc.payload) {
				t.Fatalf("outcome %+v: Raw is %q, want %t and the payload", o, o.Raw, tc.raw)
			}
			w.wantFailures(tc.kind)
		})
	}
}
