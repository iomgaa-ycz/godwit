package ledgerapi

import (
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func summaryOf(outcome contract.OutcomeKind, mutate func(*Summary)) Summary {
	s := Summary{Record: contract.Record{Outcome: outcome, Call: &contract.CallRecord{}}}
	if mutate != nil {
		mutate(&s)
	}
	return s
}

func TestSegmentOf(t *testing.T) {
	for _, tc := range []struct {
		name string
		s    Summary
		want string
	}{
		{"new record, one blocked failure among 65 attempts", summaryOf(contract.OutcomeSuccess, func(s *Summary) {
			s.Exact, s.Attempts, s.FailedAttempts, s.BlockedFailures = true, 65, 1, 1
			s.Record.Call.OmittedAttempts = 61
		}), SegmentRecovered},
		{"historical record of the same shape cannot tell", summaryOf(contract.OutcomeSuccess, func(s *Summary) {
			s.Attempts = 65
			s.Record.Call.OmittedAttempts = 61
		}), SegmentUndetermined},
		{"historical record with the failure retained", summaryOf(contract.OutcomeSuccess, func(s *Summary) {
			s.Attempts, s.FailedAttempts = 65, 1
			s.Record.Call.OmittedAttempts = 61
		}), SegmentRecovered},
		{"unknown stats version is historical", summaryOf(contract.OutcomeSuccess, func(s *Summary) {
			s.UnknownVersion, s.Attempts = true, 70
			s.Record.Call.OmittedAttempts = 66
		}), SegmentUndetermined},
		{"new record without failures", summaryOf(contract.OutcomeSuccess, func(s *Summary) { s.Exact, s.Attempts = true, 1 }), SegmentFirstTry},
		{"historical record without omissions", summaryOf(contract.OutcomeSuccess, func(s *Summary) { s.Attempts = 1 }), SegmentFirstTry},
		{"success without a call body", Summary{Record: contract.Record{Outcome: contract.OutcomeSuccess}}, SegmentOther},
		{"exhausted", summaryOf(contract.OutcomeExhausted, nil), SegmentNotRecovered},
		{"stalled", summaryOf(contract.OutcomeStalled, nil), SegmentNotRecovered},
		{"deadline", summaryOf(contract.OutcomeDeadline, nil), SegmentNotRecovered},
		{"refused with a free code equal to a reserved word", summaryOf(contract.OutcomeRefused, func(s *Summary) { s.Record.Call.Code = "no_sources" }), SegmentOther},
		{"request rejected", summaryOf(contract.OutcomeRequestRejected, nil), SegmentOther},
		{"result invalid", summaryOf(contract.OutcomeResultInvalid, nil), SegmentOther},
		{"internal error", summaryOf(contract.OutcomeInternal, nil), SegmentOther},
		{"canceled", summaryOf(contract.OutcomeCanceled, nil), SegmentOther},
	} {
		if got := SegmentOf(tc.s); got != tc.want {
			t.Errorf("%s: %s want %s", tc.name, got, tc.want)
		}
	}
}

func TestSegmentsAreExclusiveAndCoverEveryCall(t *testing.T) {
	outcomes := []contract.OutcomeKind{contract.OutcomeSuccess, contract.OutcomeRequestRejected, contract.OutcomeRefused, contract.OutcomeResultInvalid, contract.OutcomeExhausted, contract.OutcomeDeadline, contract.OutcomeStalled, contract.OutcomeInternal, contract.OutcomeCanceled}
	valid := map[string]bool{SegmentFirstTry: true, SegmentRecovered: true, SegmentNotRecovered: true, SegmentOther: true, SegmentUndetermined: true}
	counts := map[string]int{}
	total := 0
	for _, outcome := range outcomes {
		for _, exact := range []bool{true, false} {
			for _, omitted := range []int{0, 3} {
				for _, failed := range []int{0, 1} {
					s := summaryOf(outcome, func(s *Summary) {
						s.Exact, s.FailedAttempts, s.BlockedFailures = exact, failed, failed
						s.Record.Call.OmittedAttempts = omitted
					})
					segment := SegmentOf(s)
					if !valid[segment] {
						t.Fatalf("unknown segment %q", segment)
					}
					counts[segment]++
					total++
				}
			}
		}
	}
	sum := 0
	for _, n := range counts {
		sum += n
	}
	if sum != total {
		t.Fatalf("segments sum to %d of %d", sum, total)
	}
}
