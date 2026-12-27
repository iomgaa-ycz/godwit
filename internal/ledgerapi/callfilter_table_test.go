package ledgerapi

import (
	"encoding/json"
	"os"
	"testing"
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
}

type filterTableRow struct {
	Name    string          `json:"name"`
	Filter  Filter          `json:"filter"`
	Call    filterTableCall `json:"call"`
	Ledger  bool            `json:"ledger"`
	Running bool            `json:"running"`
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
