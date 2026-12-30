package reason

import (
	"net/http"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const budgetExceeded = "budget_exceeded"

func Of(o contract.Outcome) (code, message string) {
	if o.Kind == contract.OutcomeRefused {
		switch o.Code {
		case "model_not_found", "project_required", "model_not_allowed", "project_full",
			budgetExceeded, "model_unpriced", "budget_log_unwritable":
			return o.Code, ""
		}
	}
	switch o.Kind {
	case contract.OutcomeExhausted:
		switch o.Reason {
		case contract.ReasonNoSources:
			return "no_sources", "no account can serve this model now"
		case contract.ReasonRetryExhausted:
			return "retry_exhausted", "retry budget exhausted"
		}
	case contract.OutcomeStalled:
		return "stalled", "call stalled without progress"
	case contract.OutcomeDeadline:
		return "deadline_exceeded", "call deadline exceeded"
	case contract.OutcomeResultInvalid:
		return "result_invalid", "upstream result is invalid"
	case contract.OutcomeInternal:
		return "internal_error", "internal error"
	}
	return "", ""
}

func SetRetryAdvice(h http.Header, o contract.Outcome) {
	if code, _ := Of(o); code == budgetExceeded {
		h.Set("X-Should-Retry", "false")
	}
}
