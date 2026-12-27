package openaichat

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const rawError = `{ "error" : { "type" : "invalid_request_error", "message": "temperature must be at most 2", "param": "temperature", "code": "invalid_value" } }
`

func jsonBody(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("body %q: %v", b, err)
	}
	return m
}

func TestWriteOutcomeUpstreamErrorVerbatim(t *testing.T) {
	cases := []struct {
		name   string
		o      contract.Outcome
		status int
	}{
		{"request rejected, status of the upstream", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Message: "m"}, 400},
		{"request rejected, 429", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 429, Message: "m"}, 429},
		{"request rejected, no status given", contract.Outcome{Kind: contract.OutcomeRequestRejected}, 400},
		{"result invalid", contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: "m"}, 422},

		{"type, code and param beside the body", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Type: "t", Code: "c", Param: "p"}, 400},
	}
	in := newIngress(bodyLimit)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := c.o
			o.Raw, o.Protocol = []byte(rawError), Protocol
			w := httptest.NewRecorder()
			if err := in.WriteOutcome(context.Background(), w, o); err != nil {
				t.Fatal(err)
			}
			if w.Code != c.status || w.Body.String() != rawError {
				t.Errorf("wrote %d %q, want %d and the upstream's body", w.Code, w.Body.String(), c.status)
			}
			if got := w.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("content type %q", got)
			}
		})
	}
}

func TestWriteOutcomeRewritten(t *testing.T) {
	other := "typesafe-systemone"
	cases := []struct {
		name string
		o    contract.Outcome
		want map[string]any
	}{
		{
			"another protocol's body is not forwarded",
			contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Message: "bad temperature", Raw: []byte(`{"detail":{"error_type":"x"}}`), Protocol: other, Type: "invalid_request_error", Code: "invalid_value", Param: "temperature"},
			map[string]any{"error": map[string]any{"message": "bad temperature", "type": "invalid_request_error", "code": "invalid_value", "param": "temperature"}},
		},
		{
			"this protocol but no body",
			contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: "empty answer", Protocol: Protocol, Type: "length_error", Code: "too_short"},
			map[string]any{"error": map[string]any{"message": "empty answer", "type": "length_error", "code": "result_invalid"}},
		},
		{
			"a body with no protocol is not trusted",
			contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 404, Message: "no such model", Raw: []byte(rawError)},
			map[string]any{"error": map[string]any{"message": "no such model", "type": "invalid_request_error", "code": "model_not_found"}},
		},
		{
			"only the type given: the code follows the status",
			contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 429, Message: "slow down", Type: "my_limit"},
			map[string]any{"error": map[string]any{"message": "slow down", "type": "my_limit", "code": "rate_limit_exceeded"}},
		},
		{
			"only the code given: the type follows the status",
			contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 429, Message: "slow down", Code: "my_code"},
			map[string]any{"error": map[string]any{"message": "slow down", "type": "rate_limit_error", "code": "my_code"}},
		},
		{
			"only the param given",
			contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Message: "m", Param: "tools"},
			map[string]any{"error": map[string]any{"message": "m", "type": "invalid_request_error", "param": "tools"}},
		},
		{
			"nothing given: all from the status",
			contract.Outcome{Kind: contract.OutcomeExhausted},
			map[string]any{"error": map[string]any{"message": "Service Unavailable", "type": "server_error", "code": "internal_server_error"}},
		},
	}
	in := newIngress(bodyLimit)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			if err := in.WriteOutcome(context.Background(), w, c.o); err != nil {
				t.Fatal(err)
			}
			if got := jsonBody(t, w.Body.Bytes()); !reflect.DeepEqual(got, c.want) {
				t.Errorf("wrote %s, want %v", w.Body.String(), c.want)
			}
			if w.Code != c.o.StatusCode() {
				t.Errorf("status %d, want %d", w.Code, c.o.StatusCode())
			}
		})
	}
}

func TestWriteOutcomeRefusalWithTypeAndCode(t *testing.T) {
	rej := &contract.Reject{Status: 402, Message: "balance is used up", Type: "budget_exceeded", Code: "balance_low"}
	w := httptest.NewRecorder()
	if err := newIngress(bodyLimit).WriteOutcome(context.Background(), w, rej.Outcome()); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"error": map[string]any{"message": "balance is used up", "type": "budget_exceeded", "code": "balance_low"}}
	if w.Code != 402 || !reflect.DeepEqual(jsonBody(t, w.Body.Bytes()), want) {
		t.Errorf("wrote %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	if err := newIngress(bodyLimit).WriteOutcome(context.Background(), w, (&contract.Reject{Status: 402, Message: "pay"}).Outcome()); err != nil {
		t.Fatal(err)
	}
	want = map[string]any{"error": map[string]any{"message": "pay", "type": "invalid_request_error"}}
	if w.Code != 402 || !reflect.DeepEqual(jsonBody(t, w.Body.Bytes()), want) {
		t.Errorf("wrote %d %s", w.Code, w.Body.String())
	}
}

func TestStreamFailUpstreamErrorVerbatim(t *testing.T) {
	in := newIngress(bodyLimit)
	for _, raw := range []string{rawError, `{"error":{"message":"one line"}}`} {
		w := httptest.NewRecorder()
		sw := openStream(t, in, w, callFor(false))
		o := contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 429, Raw: []byte(raw), Protocol: Protocol}
		if err := sw.Fail(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		sw.Close()

		want := "data: " + strings.ReplaceAll(raw, "\n", "\ndata: ") + "\n\n"
		if got := w.Body.String(); got != want {
			t.Errorf("wrote %q, want %q", got, want)
		}
		if ds := datas(t, w.Body.String()); len(ds) != 1 || ds[0] != raw {
			t.Errorf("a reader got %q, want the upstream's body %q", ds, raw)
		}
	}
}

func TestStreamFailRewritten(t *testing.T) {
	in := newIngress(bodyLimit)
	w := httptest.NewRecorder()
	sw := openStream(t, in, w, callFor(false))
	if err := sw.Event(context.Background(), contract.Event{Class: contract.EventContent, Payload: chat.Event{Kind: chat.KText, Text: "x"}}); err != nil {
		t.Fatal(err)
	}
	o := contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: "cut off", Raw: []byte(`{"detail":1}`), Protocol: "typesafe-systemone", Type: "cut_error", Param: "stream"}
	if err := sw.Fail(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	sw.Close()
	ds := datas(t, w.Body.String())
	want := map[string]any{"error": map[string]any{"message": "cut off", "type": "cut_error", "code": "result_invalid", "param": "stream"}}
	if got := jsonBody(t, []byte(ds[len(ds)-1])); !reflect.DeepEqual(got, want) {
		t.Errorf("error frame %v, want %v", got, want)
	}
	if strings.Contains(w.Body.String(), `{"detail"`) {
		t.Error("the other protocol's body was written")
	}
}
