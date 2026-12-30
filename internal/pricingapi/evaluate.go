package pricingapi

import "github.com/iomgaa-ycz/godwit/internal/kernel/contract"

const (
	StatusPriced   = "priced"
	StatusUnpriced = "unpriced"
	StatusNoUsage  = "no_usage"
	StatusExempt   = "exempt"
)

const (
	ByAccount  = "account"
	ByAdapter  = "adapter"
	ByCategory = "category"
)

type Amount struct {
	Micros int64
	Known  bool
}

func Known(micros int64) Amount { return Amount{Micros: micros, Known: true} }

func AmountOf(micros *int64) Amount {
	if micros == nil {
		return Amount{}
	}
	return Known(*micros)
}

func (a Amount) Pointer() *int64 {
	if !a.Known {
		return nil
	}
	return &a.Micros
}

func (a Amount) Plus(b Amount) (sum Amount, capped bool) {
	switch {
	case !b.Known:
		return a, false
	case !a.Known:
		return b, false
	}
	micros, capped := AddMicros(a.Micros, b.Micros)
	return Known(micros), capped
}

type AttemptFacts struct {
	Account, Adapter, Category string
	Metered, Recorded          bool
	Cost, ListCost             Amount
	PriceSource                string
}

type CallFacts struct {
	Running, CacheHit, DirectKey bool
	Success, Metered             bool
	Currency, PriceVersion       string
	Attempts                     []AttemptFacts
	Omitted                      []OmittedCost
}

type Subset struct{ By, Key string }

type Evaluation struct {
	Running, Missing, ListUnpriced          bool
	Status, PriceVersion                    string
	Cost, ListCost, FailedCost, BlockedCost Amount
	Capped                                  bool
}

type Totals struct {
	Cost, ListCost, FailedCost, BlockedCost Amount
	Unpriced, ListUnpriced, Missing         int
	Capped                                  bool
}

func FactsOf(rec contract.Record, cost *CallCost) CallFacts {
	out := CallFacts{DirectKey: rec.DirectKey, Success: rec.Outcome == contract.OutcomeSuccess, Metered: contract.Counted(rec.Usage)}
	var attempts []contract.AttemptRecord
	if rec.Call != nil {
		out.CacheHit, attempts = rec.Call.CacheHit, rec.Call.Attempts
	}
	at := make(map[int]int, len(attempts))
	for i, a := range attempts {
		at[a.Seq] = i
		out.Attempts = append(out.Attempts, AttemptFacts{Account: a.Account, Adapter: a.Adapter, Category: string(a.Category), Metered: contract.Counted(a.Usage)})
	}
	if cost == nil {
		return out
	}
	folded := cost.Fold(func(seq int) bool { _, ok := at[seq]; return ok })
	out.Currency, out.PriceVersion, out.Omitted = folded.Currency, folded.PriceVersion, folded.Omitted
	for _, c := range folded.Attempts {
		a := &out.Attempts[at[c.Seq]]
		a.Metered, a.Recorded = true, true
		a.Cost, a.ListCost, a.PriceSource = AmountOf(c.CostMicros), AmountOf(c.ListCostMicros), c.PriceSource
	}
	return out
}

func Evaluate(currency string, c CallFacts, in Subset) Evaluation {
	out := Evaluation{Running: c.Running}
	switch {
	case c.Running || currency == "":
		return out
	case c.CacheHit || c.DirectKey:
		out.Status = StatusExempt
		return out
	}
	metered := c.Metered && in.By == ""
	var all, failed, list tally
	for i := range c.Attempts {
		a := &c.Attempts[i]
		if !a.Metered || !in.attempt(a) {
			continue
		}
		metered = true
		all.add(a.Cost)
		list.add(a.ListCost)
		if a.Category != "" {
			failed.add(a.Cost)
		}
	}
	for i := range c.Omitted {
		o := &c.Omitted[i]
		if !in.omitted(o) {
			continue
		}
		metered = true
		all.addMany(o.CostMicros, o.Attempts, o.Unpriced)
		failed.addMany(o.CostMicros, o.Attempts, o.Unpriced)
		list.addMany(o.ListCostMicros, o.Attempts, o.ListUnpriced)
	}
	if metered && !c.usable(currency) {
		out.Missing = true
		return out
	}
	out.Cost, out.ListCost, out.FailedCost, out.BlockedCost = all.amount(), list.amount(), failed.amount(), Known(0)
	if c.Success {
		out.BlockedCost = out.FailedCost
	}
	out.ListUnpriced = list.unknown > 0
	out.Capped = all.capped || list.capped
	switch {
	case !metered:
		out.Status = StatusNoUsage
		return out
	case all.unknown > 0:
		out.Status = StatusUnpriced
	default:
		out.Status = StatusPriced
	}
	out.PriceVersion = c.PriceVersion
	return out
}

func (c *CallFacts) usable(currency string) bool {
	if c.Currency != currency {
		return false
	}
	recorded := len(c.Omitted) > 0
	for i := range c.Attempts {
		if a := &c.Attempts[i]; a.Metered {
			if !a.Recorded {
				return false
			}
			recorded = true
		}
	}
	return recorded
}

func (s Subset) attempt(a *AttemptFacts) bool {
	switch s.By {
	case ByAccount:
		return a.Account == s.Key
	case ByAdapter:
		return a.Adapter == s.Key
	case ByCategory:
		return a.Category == s.Key
	}
	return true
}

func (s Subset) omitted(o *OmittedCost) bool {
	switch s.By {
	case ByAccount:
		return o.Account == s.Key
	case ByAdapter:
		return o.Adapter == s.Key
	case ByCategory:
		return false
	}
	return true
}

type tally struct {
	micros         int64
	known, unknown int
	capped         bool
}

func (t *tally) add(a Amount) {
	if a.Known {
		t.addMany(a.Micros, 1, 0)
	} else {
		t.addMany(0, 1, 1)
	}
}

func (t *tally) addMany(micros int64, attempts, unpriced int) {
	sum, capped := AddMicros(t.micros, micros)
	t.micros, t.capped = sum, t.capped || capped || micros >= MaxMicros
	t.known += attempts - unpriced
	t.unknown += unpriced
}

func (t *tally) amount() Amount {
	if t.known == 0 && t.unknown > 0 {
		return Amount{}
	}
	return Known(t.micros)
}

func (e Evaluation) Settled() bool {
	return e.Status == StatusPriced || e.Status == StatusUnpriced || e.Status == StatusNoUsage
}

func (e Evaluation) ListUnpricedFlag() *bool {
	if !e.Settled() {
		return nil
	}
	return &e.ListUnpriced
}

func (e Evaluation) Attempt(a AttemptFacts) (cost, list Amount, source string) {
	switch {
	case !e.Settled():
		return Amount{}, Amount{}, ""
	case !a.Metered:
		return Known(0), Known(0), ""
	case !a.Cost.Known:
		return a.Cost, a.ListCost, ""
	}
	return a.Cost, a.ListCost, a.PriceSource
}

func (e Evaluation) Matches(status string, missing, listUnpriced *bool) bool {
	if status != "" && e.Status != status {
		return false
	}
	if missing != nil && (e.Running || e.Missing != *missing) {
		return false
	}
	return listUnpriced == nil || e.Settled() && e.ListUnpriced == *listUnpriced
}

func (t *Totals) Add(e Evaluation) {
	for _, p := range []struct {
		to   *Amount
		from Amount
	}{{&t.Cost, e.Cost}, {&t.ListCost, e.ListCost}, {&t.FailedCost, e.FailedCost}, {&t.BlockedCost, e.BlockedCost}} {
		sum, capped := p.to.Plus(p.from)
		*p.to, t.Capped = sum, t.Capped || capped
	}
	if e.Status == StatusUnpriced {
		t.Unpriced++
	}
	if e.ListUnpriced {
		t.ListUnpriced++
	}
	if e.Missing {
		t.Missing++
	}
}
