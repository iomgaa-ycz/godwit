package budgets

import (
	"cmp"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type cause int

const (
	causeNone cause = iota
	causePricingUnavailable
	causeCurrencyChanged
	causeModelUnpriced
	causeLogUnwritable
	causeExceeded
)

type demand struct {
	input   int64
	ledger  string
	prices  []rates
	missing []string
}

func (w *demand) problem(r *rule) cause {
	switch {
	case r.Metric != budgetsapi.MetricListCost:
		return causeNone
	case w.ledger == "":
		return causePricingUnavailable
	case w.ledger != r.CapCurrency:
		return causeCurrencyChanged
	case len(w.prices) == 0 && len(w.missing) > 0:
		return causeModelUnpriced
	}
	return causeNone
}

func (w *demand) amount(r *rule, weights budgetsapi.TokenWeights) (amount int64, known bool) {
	output := r.counter.averageOutput()
	switch {
	case r.Metric == budgetsapi.MetricRequests:
		return 1, true
	case r.Metric == budgetsapi.MetricTokens:
		amount, _ = weights.StandardTokens(budgetsapi.TokenUsage{Input: w.input, Output: output})
		return amount, true
	case w.problem(r) != causeNone || len(w.prices) == 0:
		return 0, false
	}
	return highestCost(w.prices, w.input, output), true
}

type refusal struct {
	cause cause
	rule  *rule
	end   time.Time
	now   time.Time
}

func (d *domain) admit(set *ruleSet, callID string, hits []*rule, want *demand) (refused *refusal, admitted bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.set.Load() != set {
		return nil, false
	}
	now := d.tick()
	c := set.owner.config
	unwritable := c.onWriteError == writeErrorDeny && !d.failingSince.IsZero()
	var shadowed []*counter
	for _, r := range hits {
		d.refresh(r.counter, set, now)
		found := causeNone
		if c.unpriced == budgetsapi.UnpricedDeny {
			found = want.problem(r)
		}
		switch {
		case found != causeNone:
		case unwritable:
			found = causeLogUnwritable
		case r.counter.full():
			found = causeExceeded
		default:
			continue
		}
		if !r.Enforce {
			shadowed = append(shadowed, r.counter)
			continue
		}
		if next := (&refusal{cause: found, rule: r, end: r.counter.end, now: now}); refused == nil || next.before(refused) {
			refused = next
		}
	}
	if refused != nil {
		return refused, false
	}
	for _, c := range shadowed {
		c.wouldReject++
		d.changes++
	}
	d.reserve(callID, hits, want, c.weights)
	return nil, true
}

func (d *domain) reserve(callID string, hits []*rule, want *demand, weights budgetsapi.TokenWeights) {
	state := &callState{holds: make([]hold, len(hits))}
	for i, r := range hits {
		amount, known := want.amount(r, weights)
		state.holds[i] = hold{rule: r, held: min(amount, budgetsapi.MaxCap-r.counter.reserved), amount: amount, known: known}
	}
	d.release(callID)
	d.calls[callID] = state
	for _, h := range state.holds {
		h.rule.counter.reserved += h.held
	}
}

func (s callState) charges() []charge {
	var out []charge
	for _, h := range s.holds {
		if h.known && h.rule.Metric != budgetsapi.MetricRequests {
			out = append(out, charge{Budget: h.rule.ID, Metric: h.rule.Metric, Currency: h.rule.CapCurrency, Amount: h.amount})
		}
	}
	return out
}

func (c *counter) full() bool { return plus(c.used, c.reserved) >= c.rule.Cap }

func (f *refusal) before(other *refusal) bool {
	if f.cause == causeExceeded && other.cause == causeExceeded && !f.end.Equal(other.end) {
		return f.end.IsZero() || (!other.end.IsZero() && f.end.After(other.end))
	}
	return cmp.Or(cmp.Compare(f.cause, other.cause), strings.Compare(f.rule.ID, other.rule.ID)) < 0
}

func (f *refusal) reject(model string) *contract.Reject {
	why := &budgetsapi.Refusal{RuleID: f.rule.ID}
	out := &contract.Reject{Err: why}
	switch f.cause {
	case causeExceeded:
		out.Status, why.Reason, out.Message = http.StatusTooManyRequests, budgetsapi.ReasonBudgetExceeded, f.exceeded()
		if !f.end.IsZero() {
			why.Wait = f.end.Sub(f.now)
		}
	case causeLogUnwritable:
		out.Status, why.Reason, out.Message = http.StatusServiceUnavailable, budgetsapi.ReasonBudgetLogUnwritable, "the budget log cannot be written"
	case causePricingUnavailable:
		out.Message = fmt.Sprintf("pricing is unavailable for cost budget %q", f.rule.ID)
	case causeCurrencyChanged:
		out.Message = fmt.Sprintf("budget currency does not match active pricing for budget %q", f.rule.ID)
	default:
		out.Message = fmt.Sprintf("model %q has no list price", model)
	}
	if out.Status == 0 {
		out.Status, why.Reason = http.StatusForbidden, budgetsapi.ReasonModelUnpriced
	}
	out.Code = why.Reason
	return out
}

func (f *refusal) exceeded() string {
	metric := map[string]string{
		budgetsapi.MetricTokens: "standard tokens", budgetsapi.MetricListCost: "list cost", budgetsapi.MetricRequests: "requests",
	}[f.rule.Metric]
	switch {
	case f.rule.Cycle == budgetsapi.CycleTotal:
		return fmt.Sprintf("budget %q (%s in total) is used up; it does not reset", f.rule.ID, metric)
	case f.rule.Cycle != budgetsapi.CycleHours:
		metric += " per " + f.rule.Cycle
	case f.rule.CycleHours == 1:
		metric += " per hour"
	default:
		metric += fmt.Sprintf(" per %d hours", f.rule.CycleHours)
	}
	return fmt.Sprintf("budget %q (%s) is used up; it resets at %s", f.rule.ID, metric, f.end.In(f.rule.location).Format(time.RFC3339))
}

func (d *domain) ruleState(set *ruleSet, r *rule, want *demand, now time.Time) budgetsapi.RuleState {
	c := r.counter
	if c == nil {
		c = d.counters[r.ID]
		if c == nil || c.rule.definition != r.definition || !c.rule.reset.Equal(r.reset) {
			c = &counter{tally: r.begin(now), rule: r}
			if d.root != nil {
				c.waiting = &backfill{}
			}
		}
	}
	d.refresh(c, set, now)
	start := c.start
	if start.IsZero() {
		start = d.firstUse(set.owner)
	}
	out := budgetsapi.RuleState{
		Rule: r.Rule, CycleStart: start, CycleEnd: c.end, CountedSince: later(start, r.reset),
		Used: c.used, Reserved: c.reserved, Estimated: c.estimated, UnpricedAttempts: c.unpriced, WouldRejectCalls: c.wouldReject,
		CapReached: plus(c.used, c.reserved) >= r.Cap, Backfilling: c.waiting != nil,
	}
	switch want.problem(r) {
	case causePricingUnavailable:
		out.Problem = budgetsapi.ProblemPricingUnavailable
	case causeCurrencyChanged:
		out.Problem = budgetsapi.ProblemCurrencyChanged
	}
	return out
}
