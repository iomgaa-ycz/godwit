package budgetsapi

import (
	"fmt"
	"time"
)

const (
	ReasonBudgetExceeded      = "budget_exceeded"
	ReasonModelUnpriced       = "model_unpriced"
	ReasonBudgetLogUnwritable = "budget_log_unwritable"
)

type Refusal struct {
	RuleID string
	Reason string
	Wait   time.Duration
}

func (r *Refusal) Error() string { return fmt.Sprintf("budget %q: %s", r.RuleID, r.Reason) }

func (r *Refusal) RetryAfter() time.Duration { return r.Wait }
