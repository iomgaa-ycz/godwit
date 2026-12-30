package admin

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

func wantText(want, got string) bool { return want == "" || want == got }

func wantFlag(want *bool, got bool) bool { return want == nil || *want == got }

func wantProject(none bool, want, got string) bool {
	if none {
		return got == "" || got == "none"
	}
	return wantText(want, got)
}

func wantModel(want, got string) bool {
	return want == "" || modelkey.Key(want) == modelkey.Key(got)
}

func wantKeySet(ids *[]string, got string) bool {
	if ids == nil {
		return true
	}
	_, found := slices.BinarySearch(*ids, got)
	return found
}

func markBit(name string) uint8 {
	switch contract.FailureMark(name) {
	case contract.MarkPushback:
		return contract.MarkBitPushback
	case contract.MarkUnreached:
		return contract.MarkBitUnreached
	case contract.MarkSkipAdapter:
		return contract.MarkBitSkipAdapter
	case contract.MarkEmptyReply:
		return contract.MarkBitEmptyReply
	case contract.MarkRefused:
		return contract.MarkBitRefused
	}
	return 0
}

func attemptFiltered(f ledgerapi.Filter) bool {
	return f.Account != "" || f.Adapter != "" || f.CandidateModel != "" || f.Category != "" || f.Mark != "" || f.Admission != "" || f.UpstreamStatus != 0
}

func liveAttemptMatches(f ledgerapi.Filter, a ledgerapi.AdminAttempt) bool {
	return wantText(f.Account, a.Account) && wantText(f.Adapter, a.Adapter) && wantModel(f.CandidateModel, a.Model) && wantText(f.Category, string(a.Category)) &&
		wantText(f.Admission, string(a.Admission)) && (f.UpstreamStatus == 0 || f.UpstreamStatus == a.Status) && (f.Mark == "" || slices.Contains(a.Marks, contract.FailureMark(f.Mark)))
}

func liveBucketMatches(f ledgerapi.Filter, b contract.AttemptBucket) bool {
	return wantText(f.Account, b.Account) && wantText(f.Adapter, b.Adapter) && wantModel(f.CandidateModel, b.Model) && wantText(f.Category, string(b.Category)) &&
		wantText(f.Admission, string(b.Admission)) && (f.UpstreamStatus == 0 || f.UpstreamStatus == b.Status) && (f.Mark == "" || b.Marks&markBit(f.Mark) != 0)
}

func onlyAccount(f ledgerapi.Filter) bool {
	return f.Account != "" && f.Adapter == "" && f.CandidateModel == "" && f.Category == "" && f.Mark == "" && f.Admission == "" && f.UpstreamStatus == 0
}

func runningAttemptsMatch(d ledgerapi.AdminCallDetail, f ledgerapi.Filter) bool {
	if d.Detail {
		if slices.ContainsFunc(d.Attempts, func(a ledgerapi.AdminAttempt) bool { return liveAttemptMatches(f, a) }) {
			return true
		}
		if d.Summaries != nil && slices.ContainsFunc(d.Summaries.Attempts.Buckets, func(b contract.AttemptBucket) bool { return liveBucketMatches(f, b) }) {
			return true
		}
	}
	if !onlyAccount(f) {
		return false
	}
	return d.Call.Account == f.Account || d.Call.LastFailure != nil && d.Call.LastFailure.Account == f.Account
}

func runningSkipMatches(d ledgerapi.AdminCallDetail, reason string) bool {
	if !d.Detail {
		return false
	}
	if slices.ContainsFunc(d.Skips, func(s ledgerapi.AdminSkip) bool { return string(s.Reason) == reason }) {
		return true
	}
	return d.Summaries != nil && slices.ContainsFunc(d.Summaries.Skips.Buckets, func(b contract.SkipBucket) bool { return string(b.Reason) == reason })
}

func phaseMatches(want string, phase ledgerapi.Phase) bool {
	if want == "in_flight" {
		return phase == ledgerapi.PhaseWaiting || phase == ledgerapi.PhaseAttempting
	}
	return want == "" || want == string(phase)
}

func runningMatches(d ledgerapi.AdminCallDetail, f ledgerapi.Filter, phase string, now time.Time) bool {
	c := d.Call
	switch {
	case f.Outcome != "", f.Reason != "", f.Stop != "", f.Status != 0, f.Code != "", f.Segment != "", f.CodeMissing != nil, f.PricingStatus != "", f.CostMissing != nil, f.ListUnpriced != nil:
		return false
	case f.DeclaredProject != "", f.CacheHit != nil && *f.CacheHit:
		return false
	}
	if !wantProject(f.ProjectNone, f.Project, c.Project) || !wantText(f.KeyID, c.KeyID) || !wantKeySet(f.KeyIDs, c.KeyID) || !wantText(f.Session, c.Session) || !wantModel(f.Model, c.Model) ||
		!wantText(f.Policy, c.Policy) || !wantText(f.PolicySource, string(c.PolicySource)) || !wantText(f.DeadlineSource, string(c.DeadlineSource)) ||
		!wantText(f.CallKind, c.CallKind) || !wantText(f.Protocol, c.Protocol) || !wantText(f.Ingress, c.Ingress) || !wantText(f.CallID, c.ID) ||
		!wantFlag(f.Stream, c.Stream) || !wantFlag(f.DirectKey, c.DirectKey) || !phaseMatches(phase, c.Phase) {
		return false
	}
	failed, switched := 0, 0
	if c.Stats != nil {
		failed, switched = c.Stats.FailedAttempts, c.Stats.Switches
	}
	if !wantFlag(f.FailedAttempts, failed > 0) || !wantFlag(f.Switched, switched > 0) || !wantFlag(f.Queued, c.QueuedMS(now) > 0) || !wantFlag(f.Waited, c.WaitedMS(now) > 0) {
		return false
	}
	if attemptFiltered(f) && !runningAttemptsMatch(d, f) {
		return false
	}
	return f.SkipReason == "" || runningSkipMatches(d, f.SkipReason)
}

func sortRunning(list []ledgerapi.AdminCallDetail, field string, desc bool, now time.Time) {
	slices.SortStableFunc(list, func(a, b ledgerapi.AdminCallDetail) int {
		x, y := a.Call, b.Call
		var c int
		switch field {
		case "duration":
			c = cmp.Compare(now.Sub(x.Start), now.Sub(y.Start))
		case "attempts":
			c = cmp.Compare(x.Attempts, y.Attempts)
		case "project":
			c = strings.Compare(x.Project, y.Project)
		case "model":
			c = strings.Compare(x.Model, y.Model)
		default:
			c = x.Start.Compare(y.Start)
		}
		if c == 0 {
			c = x.ProcessStart.Compare(y.ProcessStart)
		}
		if c == 0 {
			c = strings.Compare(x.ID, y.ID)
		}
		if desc {
			return -c
		}
		return c
	})
}
