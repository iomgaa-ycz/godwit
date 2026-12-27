package typesafesystemone

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const projectRequiredMessage = "this key must name a project in X-Godwit-Project"

func TestProjectRequiredOutcomeCarriesItsCode(t *testing.T) {
	for _, tc := range []struct {
		name     string
		o        contract.Outcome
		wantCode string
	}{
		{"a refusal", contract.Outcome{Kind: contract.OutcomeRefused, Status: http.StatusBadRequest, Code: "project_required", Message: projectRequiredMessage}, "project_required"},
		{"a refusal with another code", contract.Outcome{Kind: contract.OutcomeRefused, Status: http.StatusBadRequest, Code: "policy_not_allowed", Message: projectRequiredMessage}, ""},
		{"an upstream rejection with the same code", contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: http.StatusBadRequest, Code: "project_required", Message: projectRequiredMessage}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			if err := (ingress{}).WriteOutcome(context.Background(), w, tc.o); err != nil {
				t.Fatal(err)
			}
			value := decodeStrict(t, w.Body.Bytes())
			if w.Code != http.StatusBadRequest || value.Detail.ErrorType != "invalid_request_error" || value.Detail.Code != tc.wantCode || value.Detail.Message != tc.o.Message {
				t.Fatalf("status %d body %s, want code %q", w.Code, w.Body.String(), tc.wantCode)
			}
		})
	}
}
