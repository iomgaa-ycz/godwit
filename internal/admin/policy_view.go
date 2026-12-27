package admin

import (
	"strconv"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type failureRuleView struct {
	Retry       bool   `json:"retry"`
	Count       bool   `json:"count"`
	MaxFailures string `json:"max_failures"`
}

type policyTableView struct {
	RetryBudget     *string          `json:"retry_budget"`
	MaxRounds       *string          `json:"max_rounds"`
	BackoffBase     *string          `json:"backoff_base"`
	BackoffMax      *string          `json:"backoff_max"`
	RoundWaitMax    *string          `json:"round_wait_max"`
	Stall           *string          `json:"stall"`
	Deadline        *string          `json:"deadline"`
	Fallback        *bool            `json:"fallback"`
	OnFull          *string          `json:"on_full"`
	Pushback        *failureRuleView `json:"pushback"`
	Unreached       *failureRuleView `json:"unreached"`
	Transient       *failureRuleView `json:"transient"`
	SourceDead      *failureRuleView `json:"source_dead"`
	RequestRejected *failureRuleView `json:"request_rejected"`
}

func limitText(l contract.Limit) string {
	if l == contract.Unlimited {
		return "unlimited"
	}
	return strconv.Itoa(int(l))
}

func mapPointer[T, R any](p *T, convert func(T) R) *R {
	if p == nil {
		return nil
	}
	v := convert(*p)
	return &v
}

func durationText(d time.Duration) string { return d.String() }

func waitText(w contract.WaitLimit) string {
	if w == contract.WaitForStall {
		return "stall"
	}
	return time.Duration(w).String()
}

func deadlineText(d time.Duration) string {
	if d == 0 {
		return "none"
	}
	return d.String()
}

func ruleView(r *contract.FailureRule) *failureRuleView {
	if r == nil {
		return nil
	}
	return &failureRuleView{Retry: r.Retry, Count: r.Count, MaxFailures: limitText(r.MaxFailures)}
}

func policyTableJSON(t contract.PolicyTable) policyTableView {
	return policyTableView{
		RetryBudget:     mapPointer(t.RetryBudget, limitText),
		MaxRounds:       mapPointer(t.MaxRounds, limitText),
		BackoffBase:     mapPointer(t.BackoffBase, durationText),
		BackoffMax:      mapPointer(t.BackoffMax, durationText),
		RoundWaitMax:    mapPointer(t.RoundWaitMax, waitText),
		Stall:           mapPointer(t.StallWindow, durationText),
		Deadline:        mapPointer(t.Deadline, deadlineText),
		Fallback:        t.Fallback,
		OnFull:          mapPointer(t.OnFull, func(a contract.FullAction) string { return string(a) }),
		Pushback:        ruleView(t.Pushback),
		Unreached:       ruleView(t.Unreached),
		Transient:       ruleView(t.Transient),
		SourceDead:      ruleView(t.SourceDead),
		RequestRejected: ruleView(t.RequestRejected),
	}
}
