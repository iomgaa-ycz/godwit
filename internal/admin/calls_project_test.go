package admin

import (
	"context"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func sourcesLedger(summaries []ledgerapi.Summary) LedgerQuery {
	return func(ctx context.Context, q ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		var kept []ledgerapi.Summary
		for _, s := range summaries {
			call := s.Record.Call
			if req.Filter.PolicySource != "" && string(call.PolicySource) != req.Filter.PolicySource {
				continue
			}
			if req.Filter.DeadlineSource != "" && string(call.DeadlineSource) != req.Filter.DeadlineSource {
				continue
			}
			kept = append(kept, s)
		}
		return callsLedger(kept)(ctx, q, req)
	}
}

func projectSummaries() []ledgerapi.Summary {
	eval := firstTrySummary()
	evalCall := *eval.Record.Call
	evalCall.Policy, evalCall.PolicySource = "patient", contract.PolicyFromProject
	evalCall.Deadline, evalCall.DeadlineSource = 6*time.Hour, contract.DeadlineFromProject
	evalCall.Project = "eval"
	eval.Record.CallID, eval.Record.Call = "31", &evalCall
	night := firstTrySummary()
	nightCall := *night.Record.Call
	nightCall.Policy, nightCall.PolicySource = "standard", contract.PolicyFromModel
	nightCall.Deadline, nightCall.DeadlineSource = 0, contract.DeadlineFromProject
	nightCall.Project = "night"
	night.Record.CallID, night.Record.Call = "32", &nightCall
	return []ledgerapi.Summary{eval, night}
}
