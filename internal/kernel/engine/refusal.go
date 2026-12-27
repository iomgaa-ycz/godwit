package engine

import (
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

func (c *run) excludedCandidate(cand account.Candidate) bool {
	_, rejected := c.excluded[account.ExcludedKey(cand.Account.ID, cand.Model)]
	return rejected
}

func matesFirst(left []account.Candidate, refused account.Candidate) {
	wanted := modelkey.Key(refused.Model)
	var mates, others []account.Candidate
	for _, cand := range left {
		if modelkey.Key(cand.Model) == wanted && cand.Account.ID != refused.Account.ID {
			mates = append(mates, cand)
		} else {
			others = append(others, cand)
		}
	}
	copy(left, append(mates, others...))
}

func matesLast(left []account.Candidate, empty account.Candidate) {
	wanted := modelkey.Key(empty.Model)
	var mates, others []account.Candidate
	for _, cand := range left {
		if modelkey.Key(cand.Model) == wanted && cand.Account.ID != empty.Account.ID {
			mates = append(mates, cand)
		} else {
			others = append(others, cand)
		}
	}
	copy(left, append(others, mates...))
}

func (c *run) nextCandidate(left []account.Candidate, skipped map[string]struct{}) string {
	for _, cand := range left {
		if _, no := skipped[cand.Account.Adapter]; !no && !c.excludedCandidate(cand) {
			return cand.Account.ID
		}
	}
	return ""
}

func (c *run) rejectSafety(cand account.Candidate, f *contract.Failure, left []account.Candidate, skipped map[string]struct{}) {
	c.excluded[account.ExcludedKey(cand.Account.ID, cand.Model)] = struct{}{}
	matesFirst(left, cand)
	next := c.nextCandidate(left, skipped)
	if next == "" {
		next = "end"
	}
	c.reportSafetyRefusal(cand.Account.ID, cand.Model, f, next)
}

func (c *run) reportSafetyRefusal(acct, model string, f *contract.Failure, next string) {
	c.e.count(EventSafetyRefusal)
	c.e.log.Info("an upstream safety filter refused the candidate", "call", c.id, "account", acct,
		"model", model, "message", f.Message, "next_account", next)
}

func (c *run) safetyOutcome(f *contract.Failure) contract.Outcome {
	c.safetyRefusalEnded = true
	c.noteSafetyMessage(f == c.led.last)
	c.e.log.Info("the call ends on a safety refusal", "call", c.id, "message", f.Message)
	o := contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Message: f.Message}
	copyUpstreamError(&o, f)
	return o
}
