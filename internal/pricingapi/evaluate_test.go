package pricingapi_test

import (
	"math/big"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

type try struct {
	account, category string
	unmetered, lost   bool
	cost, list        *int64
}

func ended(outcome contract.OutcomeKind, tries ...try) (contract.Record, *pricingapi.CallCost) {
	rec := contract.Record{Outcome: outcome, Usage: contract.Usage{}, Call: &contract.CallRecord{}}
	cost := &pricingapi.CallCost{Currency: "USD", PriceVersion: "v1"}
	for i, x := range tries {
		a := contract.AttemptRecord{Seq: i + 1, Account: x.account, Adapter: "chat", Category: contract.Category(x.category)}
		if !x.unmetered {
			a.Usage = contract.Usage{"input_tokens": {Value: 1, Source: contract.SourceMeasured}}
			rec.Usage = a.Usage
			if !x.lost {
				cost.Attempts = append(cost.Attempts, attemptCost(i+1, x.account, x.cost, x.list))
			}
		}
		rec.Call.Attempts = append(rec.Call.Attempts, a)
	}
	if len(cost.Attempts) == 0 {
		cost = nil
	}
	return rec, cost
}

func show(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

type wanted struct {
	status                      string
	missing                     bool
	cost, list, failed, blocked any
	listUnpriced                any
}

func check(t *testing.T, name string, e pricingapi.Evaluation, want wanted) {
	t.Helper()
	got := wanted{status: e.Status, missing: e.Missing, cost: show(e.Cost.Pointer()), list: show(e.ListCost.Pointer()), failed: show(e.FailedCost.Pointer()), blocked: show(e.BlockedCost.Pointer())}
	if f := e.ListUnpricedFlag(); f != nil {
		got.listUnpriced = *f
	}
	if got != want {
		t.Errorf("%s: %+v, want %+v", name, got, want)
	}
	if priced := e.Status == "priced" || e.Status == "unpriced"; priced != (e.PriceVersion == "v1") {
		t.Errorf("%s: price version %q", name, e.PriceVersion)
	}
}

func TestEvaluateFollowsTheTableOfStatesAndAmounts(t *testing.T) {
	n := func(v int64) any { return v }
	good, bad := try{account: "a", cost: micros(70), list: micros(100)}, try{account: "b", category: "transient", cost: micros(5), list: micros(8)}
	goodless, badless := try{account: "a"}, try{account: "b", category: "transient"}
	idle := try{account: "b", category: "transient", unmetered: true}
	for _, tc := range []struct {
		name    string
		outcome contract.OutcomeKind
		tries   []try
		want    wanted
	}{
		{"nothing metered", contract.OutcomeExhausted, []try{idle}, wanted{"no_usage", false, n(0), n(0), n(0), n(0), false}},
		{"first try", contract.OutcomeSuccess, []try{good}, wanted{"priced", false, n(70), n(100), n(0), n(0), false}},
		{"recovered", contract.OutcomeSuccess, []try{bad, good}, wanted{"priced", false, n(75), n(108), n(5), n(5), false}},
		{"recovered after a failure without usage", contract.OutcomeSuccess, []try{idle, good}, wanted{"priced", false, n(70), n(100), n(0), n(0), false}},
		{"not recovered", contract.OutcomeExhausted, []try{bad, bad}, wanted{"priced", false, n(10), n(16), n(10), n(0), false}},
		{"stopped without a failure", contract.OutcomeCanceled, []try{good}, wanted{"priced", false, n(70), n(100), n(0), n(0), false}},
		{"nothing priced", contract.OutcomeSuccess, []try{badless, goodless}, wanted{"unpriced", false, nil, nil, nil, nil, true}},
		{"nothing priced, not recovered", contract.OutcomeExhausted, []try{badless}, wanted{"unpriced", false, nil, nil, nil, n(0), true}},
		{"only the failure priced", contract.OutcomeSuccess, []try{bad, goodless}, wanted{"unpriced", false, n(5), n(8), n(5), n(5), true}},
		{"only the answer priced", contract.OutcomeSuccess, []try{badless, good}, wanted{"unpriced", false, n(70), n(100), nil, nil, true}},
		{"priced by hand without a list price", contract.OutcomeSuccess, []try{{account: "a", cost: micros(9)}}, wanted{"priced", false, n(9), nil, n(0), n(0), true}},
		{"free", contract.OutcomeSuccess, []try{{account: "a", cost: micros(0), list: micros(0)}}, wanted{"priced", false, n(0), n(0), n(0), n(0), false}},
		{"no record", contract.OutcomeSuccess, []try{{account: "a", lost: true}}, wanted{missing: true}},
		{"one record lost", contract.OutcomeSuccess, []try{bad, {account: "a", lost: true}}, wanted{missing: true}},
	} {
		rec, cost := ended(tc.outcome, tc.tries...)
		check(t, tc.name, pricingapi.Evaluate("USD", pricingapi.FactsOf(rec, cost), pricingapi.Subset{}), tc.want)
		check(t, tc.name+", disabled", pricingapi.Evaluate("", pricingapi.FactsOf(rec, cost), pricingapi.Subset{}), wanted{})
	}

	rec, cost := ended(contract.OutcomeSuccess, bad, good)
	facts := pricingapi.FactsOf(rec, cost)
	check(t, "another currency", pricingapi.Evaluate("EUR", facts, pricingapi.Subset{}), wanted{missing: true})
	running, hit, direct := facts, facts, facts
	running.Running, hit.CacheHit, direct.DirectKey = true, true, true
	check(t, "running", pricingapi.Evaluate("USD", running, pricingapi.Subset{}), wanted{})
	check(t, "cache hit", pricingapi.Evaluate("USD", hit, pricingapi.Subset{}), wanted{status: "exempt"})
	check(t, "direct key", pricingapi.Evaluate("USD", direct, pricingapi.Subset{}), wanted{status: "exempt"})
	summaryOnly := contract.Record{Outcome: contract.OutcomeSuccess, Usage: contract.Usage{"input_tokens": {Value: 1, Source: contract.SourceMeasured}}}
	check(t, "call usage without attempt details", pricingapi.Evaluate("USD", pricingapi.FactsOf(summaryOnly, nil), pricingapi.Subset{}), wanted{missing: true})
}

func TestEvaluateCountsOmittedAttemptsAsFailures(t *testing.T) {
	rec, cost := ended(contract.OutcomeSuccess, try{account: "a", category: "transient", cost: micros(1), list: micros(1)}, try{account: "b", cost: micros(100), list: micros(100)})
	rec.Call.Attempts[0].Seq = 9
	cost.Omitted = []pricingapi.OmittedCost{{Account: "b", Adapter: "chat", Attempts: 2, CostMicros: 30, ListCostMicros: 40, Unpriced: 1}}
	facts := pricingapi.FactsOf(rec, cost)
	check(t, "whole call", pricingapi.Evaluate("USD", facts, pricingapi.Subset{}), wanted{missing: true})
	rec.Call.Attempts[0].Usage = nil
	facts = pricingapi.FactsOf(rec, cost)
	n := func(v int64) any { return v }
	check(t, "whole call without the lost attempt", pricingapi.Evaluate("USD", facts, pricingapi.Subset{}), wanted{"unpriced", false, n(131), n(141), n(31), n(31), false})
	check(t, "account a", pricingapi.Evaluate("USD", facts, pricingapi.Subset{By: pricingapi.ByAccount, Key: "a"}), wanted{"priced", false, n(1), n(1), n(1), n(1), false})
	check(t, "account b", pricingapi.Evaluate("USD", facts, pricingapi.Subset{By: pricingapi.ByAccount, Key: "b"}), wanted{"unpriced", false, n(130), n(140), n(30), n(30), false})
	check(t, "adapter", pricingapi.Evaluate("USD", facts, pricingapi.Subset{By: pricingapi.ByAdapter, Key: "chat"}), wanted{"unpriced", false, n(131), n(141), n(31), n(31), false})
	check(t, "category", pricingapi.Evaluate("USD", facts, pricingapi.Subset{By: pricingapi.ByCategory, Key: "transient"}), wanted{"no_usage", false, n(0), n(0), n(0), n(0), false})
	check(t, "only an unpriced omitted attempt", pricingapi.Evaluate("USD", pricingapi.CallFacts{Success: true, Currency: "USD", PriceVersion: "v1", Omitted: []pricingapi.OmittedCost{{Attempts: 1, Unpriced: 1, ListUnpriced: 1}}}, pricingapi.Subset{}), wanted{"unpriced", false, nil, nil, nil, nil, true})
	sat := pricingapi.NewRelay(2, 4)
	for _, a := range []pricingapi.AttemptCost{attemptCost(1, "b", micros(1), micros(1)), attemptCost(2, "a", micros(pricingapi.MaxMicros), micros(pricingapi.MaxMicros)), attemptCost(3, "a", micros(pricingapi.MaxMicros), micros(pricingapi.MaxMicros)), attemptCost(4, "b", micros(1), micros(1))} {
		sat.Put("s", "USD", "v1", a)
	}
	sat.Seal("s")
	sc, _ := sat.Lookup("s")
	se := pricingapi.Evaluate("USD", pricingapi.CallFacts{Success: true, Currency: "USD", PriceVersion: "v1", Omitted: sc.Omitted}, pricingapi.Subset{By: pricingapi.ByAccount, Key: "a"})
	if len(sc.Omitted) != 1 || sc.Omitted[0].CostMicros != pricingapi.MaxMicros || sc.Omitted[0].ListCostMicros != pricingapi.MaxMicros || se.Cost != pricingapi.Known(pricingapi.MaxMicros) || !se.Capped {
		t.Fatalf("saturated = %+v / %+v", sc.Omitted, se)
	}
}

func TestAttemptViewsAndFilters(t *testing.T) {
	yes, no := true, false
	rec, cost := ended(contract.OutcomeSuccess, try{account: "a", category: "transient", unmetered: true}, try{account: "a", list: micros(4)}, try{account: "b", cost: micros(7)})
	facts := pricingapi.FactsOf(rec, cost)
	e := pricingapi.Evaluate("USD", facts, pricingapi.Subset{})
	off := pricingapi.Evaluate("", facts, pricingapi.Subset{})
	for i, want := range [][3]any{{int64(0), int64(0), ""}, {nil, int64(4), ""}, {int64(7), nil, "catalog"}} {
		c, l, source := e.Attempt(facts.Attempts[i])
		if got := [3]any{show(c.Pointer()), show(l.Pointer()), source}; got != want {
			t.Errorf("attempt %d = %v, want %v", i, got, want)
		}
		if c, l, source := off.Attempt(facts.Attempts[i]); c.Known || l.Known || source != "" {
			t.Errorf("attempt %d has a cost while pricing is off", i)
		}
	}
	missing, running, exempt := pricingapi.Evaluation{Missing: true}, pricingapi.Evaluation{Running: true}, pricingapi.Evaluation{Status: "exempt"}
	for i, tc := range []struct {
		e             pricingapi.Evaluation
		status        string
		missing, list *bool
		want          bool
	}{
		{e, "", nil, nil, true},
		{e, "unpriced", &no, &yes, true},
		{e, "priced", nil, nil, false},
		{e, "", &yes, nil, false},
		{e, "", nil, &no, false},
		{missing, "", &yes, nil, true},
		{missing, "", nil, &no, false},
		{exempt, "exempt", &no, nil, true},
		{exempt, "", nil, &yes, false},
		{exempt, "", nil, &no, false},
		{running, "", nil, nil, true},
		{running, "", &no, nil, false},
		{running, "", &yes, nil, false},
		{running, "", nil, &no, false},
	} {
		if got := tc.e.Matches(tc.status, tc.missing, tc.list); got != tc.want {
			t.Errorf("match %d = %v", i, got)
		}
	}
}

func TestTotalsAddOnlyKnownAmounts(t *testing.T) {
	at := func(status string, cost pricingapi.Amount) pricingapi.Evaluation {
		return pricingapi.Evaluation{Status: status, Cost: cost, ListUnpriced: status == "unpriced"}
	}
	var none, free, mixed, large pricingapi.Totals
	none.Add(at("exempt", pricingapi.Amount{}))
	none.Add(pricingapi.Evaluation{Missing: true})
	none.Add(at("unpriced", pricingapi.Amount{}))
	if none.Cost.Known || none.Unpriced != 1 || none.ListUnpriced != 1 || none.Missing != 1 {
		t.Errorf("nothing known = %+v", none)
	}
	free.Add(at("no_usage", pricingapi.Known(0)))
	if free.Cost != pricingapi.Known(0) {
		t.Errorf("no usage = %+v", free)
	}
	mixed.Add(at("unpriced", pricingapi.Known(4)))
	mixed.Add(at("exempt", pricingapi.Amount{}))
	mixed.Add(at("priced", pricingapi.Known(5)))
	if mixed.Cost != pricingapi.Known(9) || mixed.Unpriced != 1 || mixed.Capped {
		t.Errorf("mixed = %+v", mixed)
	}
	large.Add(at("priced", pricingapi.Known(1<<53-2)))
	large.Add(at("priced", pricingapi.Known(1)))
	if large.Cost != pricingapi.Known(1<<53-1) || large.Capped {
		t.Errorf("at the limit = %+v", large)
	}
	large.Add(at("priced", pricingapi.Known(1)))
	if large.Cost != pricingapi.Known(1<<53-1) || !large.Capped {
		t.Errorf("over the limit = %+v", large)
	}
}

func TestRoundingIsHalfAwayFromZero(t *testing.T) {
	for v, want := range map[float64]int64{-2: 0, 0: 0, 0.4: 0, 0.5: 1, 1.5: 2, 2.5: 3, 1e300: 1<<53 - 1} {
		if got := pricingapi.RoundQuantity(v); got != want {
			t.Errorf("quantity %v = %d, want %d", v, got, want)
		}
	}
	for _, tc := range []struct {
		hi, lo, by uint64
		want       int64
		capped     bool
	}{
		{0, 1_499_999, 1_000_000, 1, false},
		{0, 1_500_000, 1_000_000, 2, false},
		{0, 2_500_000, 1_000_000, 3, false},
		{0, 1<<53 - 1, 1, 1<<53 - 1, false},
		{0, 1 << 53, 1, 1<<53 - 1, true},
		{1, 0, 1 << 32, 1 << 32, false},
		{5, 0, 5, 1<<53 - 1, true},
	} {
		if got, capped := pricingapi.RoundDiv(tc.hi, tc.lo, tc.by); got != tc.want || capped != tc.capped {
			t.Errorf("%d:%d / %d = %d, %v", tc.hi, tc.lo, tc.by, got, capped)
		}
	}
	for _, tc := range [][3]string{
		{"6.68", "1", "6.68"},
		{"1", "1", "1"},
		{"250", "2", "125"},
		{"1", "6.68", "0.149700598802"},
		{"1", "3000", "0.000333333333333"},
		{"9.9999999999995", "1", "10"},
		{"1.000000000005", "1", "1.00000000001"},
		{"1000000", "0.000001", "1000000000000"},
	} {
		of, _ := new(big.Rat).SetString(tc[0])
		by, _ := new(big.Rat).SetString(tc[1])
		if got := pricingapi.FormatRate(of.Quo(of, by)); got != tc[2] {
			t.Errorf("rate %s / %s = %s, want %s", tc[0], tc[1], got, tc[2])
		}
	}
}
