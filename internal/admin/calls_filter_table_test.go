package admin

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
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
	Name    string           `json:"name"`
	Filter  ledgerapi.Filter `json:"filter"`
	Call    filterTableCall  `json:"call"`
	Ledger  bool             `json:"ledger"`
	Running bool             `json:"running"`
}

func readFilterTable(t *testing.T) []filterTableRow {
	t.Helper()
	b, err := os.ReadFile("../ledgerapi/testdata/call_filter_table.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []filterTableRow
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func (c filterTableCall) running() ledgerapi.AdminCallDetail {
	call := ledgerapi.AdminCall{
		ID: c.ID, ProcessStart: callsProcessStart, Start: callsNow, Project: c.Project, KeyID: c.KeyID, Session: c.Session, CallKind: c.CallKind, Protocol: c.Protocol,
		Ingress: c.Ingress, Policy: c.Policy, PolicySource: contract.PolicySource(c.PolicySource), DeadlineSource: contract.DeadlineSource(c.DeadlineSource), Model: c.Model,
		Stream: c.Stream, DirectKey: c.DirectKey, Phase: ledgerapi.PhaseAttempting,
		Stats: &contract.CallStats{Version: 1, FailedAttempts: c.Failed, Switches: c.Switches, QueuedNS: c.QueuedNS, WaitedNS: c.WaitedNS},
	}
	return ledgerapi.AdminCallDetail{Call: call, Detail: true}
}

func TestRunningMatchesAgreesWithTheSharedFilterTable(t *testing.T) {
	for _, row := range readFilterTable(t) {
		if got := runningMatches(row.Call.running(), row.Filter, "", callsNow); got != row.Running {
			t.Errorf("%s: running source %v want %v", row.Name, got, row.Running)
		}
	}
}
