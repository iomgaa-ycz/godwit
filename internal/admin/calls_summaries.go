package admin

import (
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type attemptBucketJSON struct {
	Account    *string  `json:"account"`
	Adapter    *string  `json:"adapter"`
	Model      *string  `json:"model"`
	Category   *string  `json:"category"`
	Admission  *string  `json:"admission"`
	End        *string  `json:"end"`
	StopReason *string  `json:"stop_reason"`
	Marks      []string `json:"marks"`
	Status     *int     `json:"status"`
	Count      int      `json:"count"`
	FirstSeq   int      `json:"first_seq"`
	LastSeq    int      `json:"last_seq"`
	FirstAt    *string  `json:"first_at"`
	LastAt     *string  `json:"last_at"`
	Truncated  bool     `json:"truncated"`
}

type attemptOverflowJSON struct {
	Count   int     `json:"count"`
	Failed  int     `json:"failed"`
	FirstAt *string `json:"first_at"`
	LastAt  *string `json:"last_at"`
}

type triggerJSON struct {
	Seq       int     `json:"seq"`
	Account   *string `json:"account"`
	Model     *string `json:"model"`
	Start     *string `json:"start"`
	Truncated bool    `json:"truncated"`
}

type slowJSON struct {
	Seq          int     `json:"seq"`
	Account      *string `json:"account"`
	Model        *string `json:"model"`
	Start        *string `json:"start"`
	FirstEventNS int64   `json:"first_event_ns"`
	End          *string `json:"end"`
	StopReason   *string `json:"stop_reason"`
	Truncated    bool    `json:"truncated"`
}

type attemptsSummaryJSON struct {
	Buckets             []attemptBucketJSON `json:"buckets"`
	Overflow            attemptOverflowJSON `json:"overflow"`
	Triggers            []triggerJSON       `json:"triggers"`
	TriggerOverflow     int                 `json:"trigger_overflow"`
	Slowest             []slowJSON          `json:"slowest"`
	SlowestOverflow     int                 `json:"slowest_overflow"`
	SlowestDroppedMaxNS int64               `json:"slowest_dropped_max_ns"`
	Watchdog            []slowJSON          `json:"watchdog"`
	WatchdogOverflow    int                 `json:"watchdog_overflow"`
}

type skipBucketJSON struct {
	Round     int     `json:"round"`
	Account   *string `json:"account"`
	Reason    *string `json:"reason"`
	Cause     *string `json:"cause"`
	Count     int     `json:"count"`
	UntilMin  *string `json:"until_min"`
	UntilMax  *string `json:"until_max"`
	Truncated bool    `json:"truncated"`
}

type skipOverflowJSON struct {
	Count    int     `json:"count"`
	UntilMin *string `json:"until_min"`
	UntilMax *string `json:"until_max"`
}

type skipsSummaryJSON struct {
	Buckets  []skipBucketJSON `json:"buckets"`
	Overflow skipOverflowJSON `json:"overflow"`
}

type waitBucketJSON struct {
	Stage     string  `json:"stage"`
	Account   *string `json:"account"`
	Count     int     `json:"count"`
	TotalNS   int64   `json:"total_ns"`
	MaxNS     int64   `json:"max_ns"`
	FirstAt   *string `json:"first_at"`
	LastAt    *string `json:"last_at"`
	Truncated bool    `json:"truncated"`
}

type waitStageJSON struct {
	Stage   string `json:"stage"`
	Count   int    `json:"count"`
	TotalNS int64  `json:"total_ns"`
	MaxNS   int64  `json:"max_ns"`
}

type waitOverflowJSON struct {
	Stages []waitStageJSON `json:"stages"`
}

type waitsSummaryJSON struct {
	Buckets  []waitBucketJSON `json:"buckets"`
	Overflow waitOverflowJSON `json:"overflow"`
}

type summariesJSON struct {
	Attempts attemptsSummaryJSON `json:"attempts"`
	Skips    skipsSummaryJSON    `json:"skips"`
	Waits    waitsSummaryJSON    `json:"waits"`
}

var markBits = []struct {
	bit  uint8
	mark contract.FailureMark
}{
	{contract.MarkBitPushback, contract.MarkPushback},
	{contract.MarkBitUnreached, contract.MarkUnreached},
	{contract.MarkBitSkipAdapter, contract.MarkSkipAdapter},
	{contract.MarkBitEmptyReply, contract.MarkEmptyReply},
	{contract.MarkBitRefused, contract.MarkRefused},
}

func maskMarks(mask uint8) []string {
	out := []string{}
	for _, m := range markBits {
		if mask&m.bit != 0 {
			out = append(out, string(m.mark))
		}
	}
	return out
}

func slowOf(list []contract.SlowCandidate) []slowJSON {
	out := make([]slowJSON, len(list))
	for i, s := range list {
		out[i] = slowJSON{Seq: s.Seq, Account: textOrNull(s.Account), Model: textOrNull(s.Model), Start: recordTime(s.Start), FirstEventNS: s.FirstEventNS, End: textOrNull(string(s.End)), StopReason: textOrNull(string(s.StopReason)), Truncated: s.Truncated}
	}
	return out
}

func summariesOf(s *contract.CallSummaries) *summariesJSON {
	if s == nil || s.Version != 1 {
		return nil
	}
	a := s.Attempts
	out := &summariesJSON{}
	out.Attempts = attemptsSummaryJSON{
		Buckets: make([]attemptBucketJSON, len(a.Buckets)), Overflow: attemptOverflowJSON{Count: a.Overflow.Count, Failed: a.Overflow.Failed, FirstAt: recordTime(a.Overflow.FirstAt), LastAt: recordTime(a.Overflow.LastAt)},
		Triggers: make([]triggerJSON, len(a.Triggers)), TriggerOverflow: a.TriggerOverflow, Slowest: slowOf(a.Slowest), SlowestOverflow: a.SlowestOverflow,
		SlowestDroppedMaxNS: a.SlowestDroppedMaxNS, Watchdog: slowOf(a.Watchdog), WatchdogOverflow: a.WatchdogOverflow,
	}
	for i, b := range a.Buckets {
		out.Attempts.Buckets[i] = attemptBucketJSON{
			Account: textOrNull(b.Account), Adapter: textOrNull(b.Adapter), Model: textOrNull(b.Model), Category: textOrNull(string(b.Category)), Admission: textOrNull(string(b.Admission)),
			End: textOrNull(string(b.End)), StopReason: textOrNull(string(b.StopReason)), Marks: maskMarks(b.Marks), Status: intOrNull(b.Status), Count: b.Count,
			FirstSeq: b.FirstSeq, LastSeq: b.LastSeq, FirstAt: recordTime(b.FirstAt), LastAt: recordTime(b.LastAt), Truncated: b.Truncated,
		}
	}
	for i, t := range a.Triggers {
		out.Attempts.Triggers[i] = triggerJSON{Seq: t.Seq, Account: textOrNull(t.Account), Model: textOrNull(t.Model), Start: recordTime(t.Start), Truncated: t.Truncated}
	}
	out.Skips = skipsSummaryJSON{Buckets: make([]skipBucketJSON, len(s.Skips.Buckets)), Overflow: skipOverflowJSON{Count: s.Skips.Overflow.Count, UntilMin: recordTime(s.Skips.Overflow.UntilMin), UntilMax: recordTime(s.Skips.Overflow.UntilMax)}}
	for i, b := range s.Skips.Buckets {
		out.Skips.Buckets[i] = skipBucketJSON{Round: b.Round, Account: textOrNull(b.Account), Reason: textOrNull(string(b.Reason)), Cause: textOrNull(b.Cause), Count: b.Count, UntilMin: recordTime(b.UntilMin), UntilMax: recordTime(b.UntilMax), Truncated: b.Truncated}
	}
	out.Waits = waitsSummaryJSON{Buckets: make([]waitBucketJSON, len(s.Waits.Buckets)), Overflow: waitOverflowJSON{Stages: make([]waitStageJSON, len(s.Waits.Overflow.Stages))}}
	for i, b := range s.Waits.Buckets {
		out.Waits.Buckets[i] = waitBucketJSON{Stage: string(b.Stage), Account: textOrNull(b.Account), Count: b.Count, TotalNS: b.TotalNS, MaxNS: b.MaxNS, FirstAt: recordTime(b.FirstAt), LastAt: recordTime(b.LastAt), Truncated: b.Truncated}
	}
	for i, st := range s.Waits.Overflow.Stages {
		out.Waits.Overflow.Stages[i] = waitStageJSON{Stage: string(st.Stage), Count: st.Count, TotalNS: st.TotalNS, MaxNS: st.MaxNS}
	}
	return out
}
