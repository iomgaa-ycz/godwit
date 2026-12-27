package admin

import (
	"context"
	"errors"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func whileFullLedger() LedgerQuery {
	return func(_ context.Context, _ ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		if req.Kind != "stats" || req.Filter.WhileFull != "eval" {
			return ledgerapi.Result{}, errors.New("fixture ledger: while_full did not reach the statistics")
		}
		out := statsFromSummaries(nil, req)
		out.Overall.WaitsPartial = true
		return out, nil
	}
}

func projectStageSummaries() []ledgerapi.Summary {
	s := withCall("41", 43*time.Minute, func(c *contract.CallRecord) {
		c.Project = "eval"
		c.Waits = []contract.WaitRecord{{Stage: contract.WaitProject, Start: c.Start, Duration: 300 * time.Millisecond}}
		c.Stats = &contract.CallStats{Version: 1, QueuedNS: int64(300 * time.Millisecond)}
	})
	s.QueuedNS = int64(300 * time.Millisecond)
	return []ledgerapi.Summary{s}
}

func projectStageDetails() []ledgerapi.AdminCallDetail {
	queued := ledgerapi.AdminCall{
		ID: "25", ProcessStart: callsProcessStart, Start: stateFixtureNow.Add(-time.Second), CallKind: "chat", Protocol: "openai", Ingress: "chat", Model: "m", Project: "eval",
		Phase: ledgerapi.PhaseQueued, Stage: contract.WaitProject, PhaseStart: stateFixtureNow.Add(-100 * time.Millisecond), Stats: &contract.CallStats{Version: 1},
	}
	return []ledgerapi.AdminCallDetail{{Call: queued, Detail: true}}
}
