package typesafesystemone

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestDecodeTrimsTheModelAndRefusesABlankOne(t *testing.T) {
	for _, c := range []struct {
		name, body, want string
		ok               bool
	}{
		{"plain", `{"model":"jev-latest"}`, "jev-latest", true},
		{"surrounding space", `{"model":"  jev-latest  "}`, "jev-latest", true},
		{"tabs and newlines", `{"model":"\tjev-latest\n"}`, "jev-latest", true},
		{"inner space is kept", `{"model":"jev latest"}`, "jev latest", true},
		{"blank", `{"model":"   "}`, "", false},
		{"empty", `{"model":""}`, "", false},
		{"missing", `{"state":{}}`, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, err := ingress{}.Decode(context.Background(), nil, []byte(c.body))
			if !c.ok {
				if rej := asReject(t, err); rej.Status != http.StatusBadRequest {
					t.Fatalf("refused %d %q, want 400", rej.Status, rej.Message)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if d.Model != c.want {
				t.Fatalf("model %q, want %q", d.Model, c.want)
			}
			ir, ok := d.IR.([]byte)
			if !ok || string(ir) != c.body {
				t.Fatalf("IR %v, want the original request bytes", d.IR)
			}
		})
	}
}

func TestModelNotFoundOutcomeCarriesItsCodeAndType(t *testing.T) {
	o := contract.Outcome{Kind: contract.OutcomeRefused, Status: http.StatusNotFound, Code: "model_not_found", Message: `model "x" is not served by this gateway`}
	w := httptest.NewRecorder()
	if err := (ingress{}).WriteOutcome(context.Background(), w, o); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", w.Code)
	}
	value := decodeStrict(t, w.Body.Bytes())
	if value.Detail.Code != "model_not_found" || value.Detail.ErrorType != "invalid_request_error" || value.Detail.Message != o.Message {
		t.Fatalf("body %s", w.Body.String())
	}
	if got := w.Header().Get("Retry-After"); got != "" {
		t.Fatalf("Retry-After %q, want none", got)
	}
	for _, c := range []struct {
		name     string
		o        contract.Outcome
		wantType string
		wantCode string
	}{
		{"another 404 refusal", contract.Outcome{Kind: contract.OutcomeRefused, Status: http.StatusNotFound, Message: "other"}, "api_error", ""},
		{"a 400 refusal", contract.Outcome{Kind: contract.OutcomeRefused, Status: http.StatusBadRequest, Message: "other"}, "invalid_request_error", ""},
		{"a refusal of another code", contract.Outcome{Kind: contract.OutcomeRefused, Status: http.StatusNotFound, Code: "other_code", Message: "other"}, "api_error", ""},
		{"model_not_found with its own type", contract.Outcome{Kind: contract.OutcomeRefused, Status: http.StatusNotFound, Code: "model_not_found", Type: "custom_type", Message: "m"}, "custom_type", "model_not_found"},
		{"an upstream model_not_found that is not refused", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: http.StatusNotFound, Code: "model_not_found", Message: "m"}, "api_error", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			if err := (ingress{}).WriteOutcome(context.Background(), w, c.o); err != nil {
				t.Fatal(err)
			}
			value := decodeStrict(t, w.Body.Bytes())
			if value.Detail.ErrorType != c.wantType || value.Detail.Code != c.wantCode {
				t.Fatalf("body %s, want type %q and code %q", w.Body.String(), c.wantType, c.wantCode)
			}
		})
	}
}
