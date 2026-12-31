package reason_test

import (
	"net/http"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/ingresskit/reason"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestRefusalCodesAndRetryAdvice(t *testing.T) {
	for _, tc := range []struct {
		kind           contract.OutcomeKind
		code, of, stop string
	}{
		{contract.OutcomeRefused, budgetsapi.ReasonBudgetExceeded, "budget_exceeded", "false"},
		{contract.OutcomeRefused, budgetsapi.ReasonModelUnpriced, "model_unpriced", ""},
		{contract.OutcomeRefused, budgetsapi.ReasonBudgetLogUnwritable, "budget_log_unwritable", ""},
		{contract.OutcomeRefused, "project_full", "project_full", ""},
		{contract.OutcomeRefused, "plugin_code", "", ""},
		{contract.OutcomeRequestRejected, budgetsapi.ReasonBudgetExceeded, "", ""},
		{contract.OutcomeStalled, budgetsapi.ReasonBudgetExceeded, "stalled", ""},
	} {
		o, h := contract.Outcome{Kind: tc.kind, Code: tc.code}, http.Header{}
		reason.SetRetryAdvice(h, o)
		if code, _ := reason.Of(o); code != tc.of || h.Get("X-Should-Retry") != tc.stop || (tc.stop == "" && len(h) != 0) {
			t.Errorf("%s %s: code %q, headers %v", tc.kind, tc.code, code, h)
		}
	}
}
