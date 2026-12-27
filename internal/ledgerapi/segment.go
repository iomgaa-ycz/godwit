package ledgerapi

import "github.com/iomgaa-ycz/godwit/internal/kernel/contract"

const (
	SegmentFirstTry     = "first_try"
	SegmentRecovered    = "recovered"
	SegmentNotRecovered = "not_recovered"
	SegmentOther        = "other"
	SegmentUndetermined = "undetermined"
)

func SegmentNames() []string {
	return []string{SegmentFirstTry, SegmentRecovered, SegmentNotRecovered, SegmentOther, SegmentUndetermined}
}

func SegmentOf(s Summary) string {
	omitted := 0
	if s.Record.Call != nil {
		omitted = s.Record.Call.OmittedAttempts
	}
	return SegmentFor(s.Record.Outcome, s.Record.Call != nil, s.Exact, s.BlockedFailures, s.FailedAttempts, omitted)
}

func SegmentFor(outcome contract.OutcomeKind, call, exact bool, blocked, failed, omitted int) string {
	switch outcome {
	case contract.OutcomeSuccess:
		if !call {
			return SegmentOther
		}
		if exact {
			if blocked > 0 {
				return SegmentRecovered
			}
			return SegmentFirstTry
		}
		if failed > 0 {
			return SegmentRecovered
		}
		if omitted > 0 {
			return SegmentUndetermined
		}
		return SegmentFirstTry
	case contract.OutcomeExhausted, contract.OutcomeStalled, contract.OutcomeDeadline:
		return SegmentNotRecovered
	}
	return SegmentOther
}
