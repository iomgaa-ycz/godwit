package ledgerapi

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

type filterTableAttempt struct {
	Seq            int    `json:"seq"`
	Account        string `json:"account"`
	Category       string `json:"category"`
	Metered        bool   `json:"metered"`
	Recorded       bool   `json:"recorded"`
	CostMicros     *int64 `json:"cost_micros"`
	ListCostMicros *int64 `json:"list_cost_micros"`
}

type filterTableOmitted struct {
	Account        string `json:"account"`
	Adapter        string `json:"adapter"`
	Attempts       int    `json:"attempts"`
	CostMicros     int64  `json:"cost_micros"`
	ListCostMicros int64  `json:"list_cost_micros"`
	Unpriced       int    `json:"unpriced"`
	ListUnpriced   int    `json:"list_unpriced"`
}

type filterTableCall struct {
	ID              string `json:"id"`
	Project         string `json:"project"`
	DeclaredProject string `json:"declared_project"`
	KeyID           string `json:"key_id"`
	Session         string `json:"session"`
	CallKind        string `json:"call_kind"`
	Protocol        string `json:"protocol"`
	Ingress         string `json:"ingress"`
	Policy          string `json:"policy"`
	PolicySource    string `json:"policy_source"`
	DeadlineSource  string `json:"deadline_source"`
	Model           string `json:"model"`
	Outcome         string `json:"outcome"`
	Reason          string `json:"reason"`
	Stop            string `json:"stop"`
	Code            string `json:"code"`
	Status          int    `json:"status"`
	Stream          bool   `json:"stream"`
	DirectKey       bool   `json:"direct_key"`
	CacheHit        bool   `json:"cache_hit"`
	QueuedNS        int64  `json:"queued_ns"`
	WaitedNS        int64  `json:"waited_ns"`
	Failed          int    `json:"failed"`
	Switches        int    `json:"switches"`

	CostCurrency string               `json:"cost_currency"`
	Attempts     []filterTableAttempt `json:"attempts"`
	Omitted      []filterTableOmitted `json:"omitted"`
}

type filterTableRow struct {
	Name    string          `json:"name"`
	Filter  Filter          `json:"filter"`
	Call    filterTableCall `json:"call"`
	Ledger  bool            `json:"ledger"`
	Running bool            `json:"running"`

	Currency string `json:"currency"`
}

func TestFilterTableIsWellFormed(t *testing.T) {
	rows := readFilterTable(t)
	if len(rows) < 60 {
		t.Fatalf("%d rows", len(rows))
	}
	seen := map[string]bool{}
	differs := 0
	for _, r := range rows {
		if seen[r.Name] {
			t.Fatalf("duplicate row %q", r.Name)
		}
		seen[r.Name] = true
		if r.Ledger != r.Running {
			differs++
		}
	}
	if differs < 8 {
		t.Fatalf("only %d rows state a difference between the sources", differs)
	}
}

func (c filterTableCall) facts() pricingapi.CallFacts {
	rec := contract.Record{DirectKey: c.DirectKey, Call: &contract.CallRecord{CacheHit: c.CacheHit}}
	cost := &pricingapi.CallCost{Currency: c.CostCurrency}
	for _, o := range c.Omitted {
		cost.Omitted = append(cost.Omitted, pricingapi.OmittedCost{Account: o.Account, Adapter: o.Adapter, Attempts: o.Attempts, CostMicros: o.CostMicros, ListCostMicros: o.ListCostMicros, Unpriced: o.Unpriced, ListUnpriced: o.ListUnpriced})
	}
	for _, a := range c.Attempts {
		at := contract.AttemptRecord{Seq: a.Seq, Account: a.Account, Category: contract.Category(a.Category)}
		if a.Metered {
			at.Usage = contract.Usage{"input_tokens": {Value: 1, Source: contract.SourceMeasured}}
		}
		if a.Recorded {
			cost.Attempts = append(cost.Attempts, pricingapi.AttemptCost{Seq: a.Seq, Account: a.Account, CostMicros: a.CostMicros, ListCostMicros: a.ListCostMicros})
		}
		rec.Call.Attempts = append(rec.Call.Attempts, at)
	}
	return pricingapi.FactsOf(rec, cost)
}

func TestFilterTableCostRowsAgreeWithTheEvaluation(t *testing.T) {
	matched := map[string]int{}
	for _, r := range readFilterTable(t) {
		f := r.Filter
		if f.PricingStatus == "" && f.CostMissing == nil && f.ListUnpriced == nil {
			continue
		}
		facts := r.Call.facts()
		ended := pricingapi.Evaluate(r.Currency, facts, pricingapi.Subset{})
		facts.Running = true
		running := pricingapi.Evaluate(r.Currency, facts, pricingapi.Subset{})
		rest := f.Project == "" || f.Project == r.Call.Project
		if got := rest && ended.Matches(f.PricingStatus, f.CostMissing, f.ListUnpriced); got != r.Ledger {
			t.Errorf("%s: ended call %v want %v", r.Name, got, r.Ledger)
		}
		if got := running.Matches(f.PricingStatus, f.CostMissing, f.ListUnpriced); got || r.Running {
			t.Errorf("%s: a running call matches a cost condition: %v, the table says %v", r.Name, got, r.Running)
		}
		if r.Ledger {
			matched[ended.Status]++
		}
	}
	for _, status := range []string{"", "priced", "unpriced", "no_usage", "exempt"} {
		if matched[status] == 0 {
			t.Errorf("no row matches a call of status %q", status)
		}
	}
}

func readFilterTable(t *testing.T) []filterTableRow {
	t.Helper()
	b, err := os.ReadFile("testdata/call_filter_table.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []filterTableRow
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}
