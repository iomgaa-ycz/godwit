package chat_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"
)

const oddError = "{ \"error\" :\n  { \"param\":\"messages.0.content\",\n    \"message\" : \"Invalid type for 'messages[0].content': expected a string, but got an array instead.\",\n" +
	"    \"code\":\"invalid_type\" ,\"type\":\"invalid_request_error\" }\n}\n"

func TestErrorBodyPassedThrough(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				jsonReply(w, http.StatusBadRequest, oddError)
			})
			w := worldOn(t, u, options{})
			r := w.call(request(stream, ""))
			if r.status != http.StatusBadRequest || string(r.body) != oddError {
				t.Fatalf("status %d, body %q; want 400 and the upstream's body %q", r.status, r.body, oddError)
			}
			if ct := r.header.Get("Content-Type"); ct != "application/json" {
				t.Fatalf("Content-Type %q, want application/json", ct)
			}
			outs := w.outs.all()
			if len(outs) != 1 {
				t.Fatalf("%d outcomes written, want 1", len(outs))
			}
			if o := outs[0]; o.Kind != contract.OutcomeRequestRejected || o.Protocol != openaichat.Protocol ||
				o.Type != "invalid_request_error" || o.Code != "invalid_type" || o.Param != "messages.0.content" {
				t.Fatalf("outcome %+v, want request_rejected in %s with the error's type, code and param", o, openaichat.Protocol)
			}
			w.wantFailures(contract.OutcomeRequestRejected)
		})
	}
}

func TestStreamErrorBodyPassedThrough(t *testing.T) {
	const errBody = `{"error":{"message":"Invalid value: 'tool_choice'.","type":"invalid_request_error","param":"tool_choice","code":"invalid_value"}}`
	fs := glmFrames(t)
	head := []string{fs[0], fs[len(fs)-3]}
	sent := append(slices.Clone(head), "data: "+errBody+"\n\n")
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, sent...) })
	w := worldOn(t, u, options{})
	r := w.call(request(true, ""))
	if want := strings.Join(sent, ""); r.status != http.StatusOK || string(r.body) != want {
		t.Fatalf("status %d, body\n%s\nwant\n%s", r.status, r.body, want)
	}
	if strings.Contains(string(r.body), "[DONE]") {
		t.Fatalf("the caller got [DONE] after the error:\n%s", r.body)
	}
	outs := w.outs.all()
	if len(outs) != 1 || outs[0].Kind != contract.OutcomeRequestRejected || string(outs[0].Raw) != errBody || outs[0].Code != "invalid_value" {
		t.Fatalf("outcomes %+v, want one request_rejected with the error body as Raw", outs)
	}
	w.wantFailures(contract.OutcomeRequestRejected)
}

func TestErrorBodyDoesNotCarryTheKey(t *testing.T) {
	for _, tc := range []struct {
		name  string
		key   string
		sent  string
		want  string
		forms []string
	}{
		{
			name: "plain, URL and JSON forms",
			key:  `tok-1+/=<&>x`,
			sent: `{"error":{"message":"Invalid value, the key sent was tok-1+/=<&>x","type":"invalid_request_error","code":"bad_key_echo",` +
				`"param":"key=tok-1%2B%2F%3D%3C%26%3Ex","detail":"tok-1+/=\u003c\u0026\u003ex"}}`,
			want: `{"error":{"message":"Invalid value, the key sent was [key redacted]","type":"invalid_request_error","code":"bad_key_echo",` +
				`"param":"key=[key redacted]","detail":"[key redacted]"}}`,
			forms: []string{`tok-1+/=<&>x`, `tok-1%2B%2F%3D%3C%26%3Ex`, `tok-1+/=\u003c\u0026\u003ex`},
		},
		{
			name:  "quote and backslash",
			key:   `tok-2"\x`,
			sent:  `{"error":{"message":"Invalid value, the key sent was tok-2\"\\x","type":"invalid_request_error","param":"key=tok-2%22%5Cx"}}`,
			want:  `{"error":{"message":"Invalid value, the key sent was [key redacted]","type":"invalid_request_error","param":"key=[key redacted]"}}`,
			forms: []string{`tok-2"\x`, `tok-2\"\\x`, `tok-2%22%5Cx`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				jsonReply(w, http.StatusBadRequest, tc.sent)
			})
			w := worldOn(t, u, options{accounts: []account.Account{account1("a1", u.base(), tc.key)}})
			r := w.call(request(false, ""))
			if u.key(0) != tc.key {
				t.Fatalf("the upstream did not get the account's key as its bearer token: %q", u.key(0))
			}
			if r.status != http.StatusBadRequest || string(r.body) != tc.want {
				t.Fatalf("status %d, body\n%s\nwant 400 and\n%s", r.status, r.body, tc.want)
			}
			w.finish()
			for _, f := range tc.forms {
				if n := strings.Count(string(r.body), f); n != 0 {
					t.Errorf("the key as %q is in the caller's body %d times", f, n)
				}
				if strings.Contains(w.logs.String(), f) || strings.Contains(w.wrote.String(), f) {
					t.Errorf("the key as %q is in the logs or the bytes written", f)
				}
			}
			w.wantFailures(contract.OutcomeRequestRejected)
		})
	}
}
