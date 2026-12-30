package ledger

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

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

	CostCurrency string `json:"cost_currency"`
	Attempts     []struct {
		Seq            int    `json:"seq"`
		Account        string `json:"account"`
		Category       string `json:"category"`
		Metered        bool   `json:"metered"`
		Recorded       bool   `json:"recorded"`
		CostMicros     *int64 `json:"cost_micros"`
		ListCostMicros *int64 `json:"list_cost_micros"`
	} `json:"attempts"`
	Omitted []costLineOmitted `json:"omitted"`
}

type filterTableRow struct {
	Name    string           `json:"name"`
	Filter  ledgerapi.Filter `json:"filter"`
	Call    filterTableCall  `json:"call"`
	Ledger  bool             `json:"ledger"`
	Running bool             `json:"running"`

	Currency string `json:"currency"`
}

func readFilterTable(t *testing.T) []filterTableRow {
	t.Helper()
	b, err := os.ReadFile("../../../internal/ledgerapi/testdata/call_filter_table.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []filterTableRow
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func (c filterTableCall) summary() ledgerapi.Summary {
	rec := contract.Record{
		Kind: contract.RecordCallEnd, CallID: c.ID, Outcome: contract.OutcomeKind(c.Outcome), Status: c.Status, DirectKey: c.DirectKey,
		Call: &contract.CallRecord{
			Project: c.Project, DeclaredProject: c.DeclaredProject, KeyID: c.KeyID, Session: c.Session, CallKind: c.CallKind, Protocol: c.Protocol, Ingress: c.Ingress,
			Policy: c.Policy, PolicySource: contract.PolicySource(c.PolicySource), DeadlineSource: contract.DeadlineSource(c.DeadlineSource), Model: c.Model,
			Reason: contract.ExhaustedReason(c.Reason), Stop: contract.CallStop(c.Stop), Code: c.Code, Stream: c.Stream, CacheHit: c.CacheHit,
		},
	}
	cost := &pricingapi.CallCost{Currency: c.CostCurrency}
	for _, o := range c.Omitted {
		cost.Omitted = append(cost.Omitted, pricingapi.OmittedCost(o))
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
	return ledgerapi.Summary{Record: rec, Cost: cost, Exact: true, FailedAttempts: c.Failed, Switches: c.Switches, Switched: c.Switches > 0, QueuedNS: c.QueuedNS, WaitedNS: c.WaitedNS}
}

func TestLedgerMatchesAgreesWithTheSharedFilterTable(t *testing.T) {
	rows, priced := readFilterTable(t), 0
	for _, row := range rows {
		s := row.Call.summary()
		sealed, err := pack([]ledgerapi.Summary{s})
		if err != nil {
			t.Fatal(err)
		}
		for where, v := range map[string]callView{"tail": viewOf(t, s), "sealed": sealed.calls.view(0, 0)} {
			if got := matches(v, row.Filter, newCostReader(row.Currency)); got != row.Ledger {
				t.Errorf("%s: ledger source %v (%s) want %v", row.Name, got, where, row.Ledger)
			}
		}
		if row.Currency != "" {
			priced++
		}
	}
	if len(rows) != 130 || priced != 45 {
		t.Errorf("the shared table has %d rows, %d of them about costs", len(rows), priced)
	}
}
