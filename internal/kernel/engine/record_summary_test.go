package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func summaryRun(limit int, observed bool) *run {
	c := &run{opts: Options{DetailLimit: limit}}
	if observed {
		c.trace = &callTrace{}
	}
	return c
}

func beginAttempt(c *run, seq int, account, adapter, model string) *attempt {
	c.seq = seq
	at := &attempt{c: c, acct: contract.UpstreamAccount{ID: account}, up: hook.Part[contract.Upstream]{PluginID: adapter}}
	at.candidateModel, at.model = model, model
	c.counters.noteAttempt(at.acct.ID)
	at.startRecord(false)
	return at
}

func endAttempt(at *attempt, v hook.Verdict, firstEvent time.Duration) {
	at.finishRecord(v, contract.Record{FirstEvent: firstEvent})
}

func okVerdict() hook.Verdict { return hook.Verdict{Kind: hook.VerdictOK} }

func failedVerdict(category contract.Category) hook.Verdict {
	return hook.Verdict{Kind: hook.VerdictFailure, Failure: &contract.Failure{Category: category, Message: "upstream said no"}}
}

func internalVerdict() hook.Verdict {
	return hook.Verdict{Kind: hook.VerdictInternal, InternalMessage: "the adapter broke"}
}

func attemptStoppedVerdict(reason contract.StopReason, category contract.Category) hook.Verdict {
	v := hook.Verdict{Kind: hook.VerdictAttemptStopped, Reason: reason}
	if category != "" {
		v.Failure = &contract.Failure{Category: category, Message: "stopped"}
	}
	return v
}

func queuedStage(stage contract.WaitStage) bool {
	return stage == contract.WaitAdmission || stage == contract.WaitRPM
}

func retainedSwitches(c *run) int {
	n, previous := 0, ""
	for _, a := range c.trace.attempts {
		if a.rec.Account == "" {
			continue
		}
		if previous != "" && previous != a.rec.Account {
			n++
		}
		previous = a.rec.Account
	}
	return n
}

func TestDetailLimitRetainsFirstAndLastHalf(t *testing.T) {
	for _, limit := range []int{2, 64, 96} {
		for _, n := range []int{limit - 1, limit, limit + 1} {
			c := summaryRun(limit, true)
			for i := 1; i <= n; i++ {
				at := beginAttempt(c, i, fmt.Sprint(i), "up", "m")
				endAttempt(at, okVerdict(), 0)
				c.recordWait(contract.WaitRound, "", 0, time.Now())
				c.recordSkip(fmt.Sprint(i), "m", contract.SkipCooling, "quota")
			}
			want, omitted := min(n, limit), max(0, n-limit)
			r := &c.trace.record
			if len(c.trace.attempts) != want || len(r.Waits) != want || len(r.Skips) != want {
				t.Fatalf("limit %d n %d: retained %d/%d/%d want %d", limit, n, len(c.trace.attempts), len(r.Waits), len(r.Skips), want)
			}
			if r.OmittedAttempts != omitted || r.OmittedWaits != omitted || r.OmittedSkips != omitted {
				t.Fatalf("limit %d n %d: omitted %d/%d/%d want %d", limit, n, r.OmittedAttempts, r.OmittedWaits, r.OmittedSkips, omitted)
			}
			half := limit / 2
			for i, a := range c.trace.attempts {
				seq := i + 1
				if n > limit && i >= half {
					seq = i + 1 + omitted
				}
				if a.rec.Seq != seq || r.Skips[i].Account != fmt.Sprint(seq) || r.Skips[i].Round != c.led.rounds {
					t.Fatalf("limit %d n %d item %d: seq %d skip %+v", limit, n, i, a.rec.Seq, r.Skips[i])
				}
			}
		}
	}
}

func TestDetailLimitFallsBackToSixtyFourAndSixtyFiveAttempts(t *testing.T) {
	for _, tc := range []struct{ limit, retained, omitted int }{{0, 64, 1}, {2, 2, 63}, {64, 64, 1}, {96, 65, 0}} {
		c := summaryRun(tc.limit, true)
		for i := 1; i <= 65; i++ {
			at := beginAttempt(c, i, "a", "up", "m")
			endAttempt(at, okVerdict(), 0)
		}
		if len(c.trace.attempts) != tc.retained || c.trace.record.OmittedAttempts != tc.omitted {
			t.Fatalf("limit %d: retained %d omitted %d", tc.limit, len(c.trace.attempts), c.trace.record.OmittedAttempts)
		}
	}
}

func TestFailedCounterFollowsTheFinalCategory(t *testing.T) {
	for _, observed := range []bool{true, false} {
		c := summaryRun(64, observed)
		at := beginAttempt(c, 1, "a", "up", "m")
		at.cool = &hook.Verdict{Kind: hook.VerdictFailure, Failure: &contract.Failure{Category: contract.SourceDead}}
		endAttempt(at, internalVerdict(), 0)
		if c.counters.failed != 0 {
			t.Fatalf("observed %v: a report of a failure with a final internal verdict counted %d", observed, c.counters.failed)
		}
		endAttempt(at, failedVerdict(contract.Transient), 0)
		if c.counters.failed != 1 {
			t.Fatalf("observed %v: a failure counted %d", observed, c.counters.failed)
		}
		endAttempt(at, failedVerdict(contract.Transient), 0)
		if c.counters.failed != 1 {
			t.Fatalf("observed %v: the same failure counted twice: %d", observed, c.counters.failed)
		}
		endAttempt(at, internalVerdict(), 0)
		if c.counters.failed != 0 {
			t.Fatalf("observed %v: a failure turned into an internal verdict stayed counted: %d", observed, c.counters.failed)
		}
		endAttempt(at, attemptStoppedVerdict(contract.StopWatchdog, contract.Transient), 0)
		if c.counters.failed != 1 {
			t.Fatalf("observed %v: a stopped attempt with a category counted %d", observed, c.counters.failed)
		}
		endAttempt(at, attemptStoppedVerdict(contract.StopDeadline, ""), 0)
		if c.counters.failed != 0 {
			t.Fatalf("observed %v: a stopped attempt without a category counted %d", observed, c.counters.failed)
		}
		endAttempt(at, okVerdict(), 0)
		if c.counters.failed != 0 {
			t.Fatalf("observed %v: an answered attempt counted %d", observed, c.counters.failed)
		}
		other := beginAttempt(c, 2, "b", "up", "m")
		endAttempt(other, failedVerdict(contract.SourceDead), 0)
		if c.counters.failed != 1 {
			t.Fatalf("observed %v: the second attempt counted %d", observed, c.counters.failed)
		}
		endAttempt(other, failedVerdict(contract.RequestRejected), 0)
		if c.counters.failed != 1 {
			t.Fatalf("observed %v: a category change double counted: %d", observed, c.counters.failed)
		}
	}
}

func TestSwitchesIgnoreEmptyAccounts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		accounts []string
		want     int
		retained int
	}{
		{"same first and last, all others differ", []string{"a", "b", "b", "b", "a"}, 2, 0},
		{"first and last differ, middle differs", []string{"a", "c", "c", "b"}, 2, 1},
		{"empty between the same account", []string{"a", "", "a"}, 0, 0},
		{"empty between different accounts", []string{"a", "", "b"}, 1, 1},
	} {
		for _, observed := range []bool{true, false} {
			c := summaryRun(2, observed)
			for i, account := range tc.accounts {
				at := beginAttempt(c, i+1, account, "up", "m")
				endAttempt(at, okVerdict(), 0)
			}
			if c.counters.switches != tc.want {
				t.Fatalf("%s observed %v: switches %d want %d", tc.name, observed, c.counters.switches, tc.want)
			}
			if observed && retainedSwitches(c) != tc.retained {
				t.Fatalf("%s: the retained view gives %d, want %d", tc.name, retainedSwitches(c), tc.retained)
			}
		}
	}
}

func TestWaitCountersSplitStagesAndRunWithoutObservers(t *testing.T) {
	var n callCounters
	n.noteWait(contract.WaitAdmission, 3*time.Second)
	n.noteWait(contract.WaitRPM, 2*time.Second)
	n.noteWait(contract.WaitRound, 5*time.Second)
	n.noteWait(contract.WaitQuotaRestore, 7*time.Second)
	n.noteWait(contract.WaitContinuation, 11*time.Second)
	if n.queuedNS != int64(5*time.Second) || n.waitedNS != int64(23*time.Second) {
		t.Fatalf("queued %d waited %d", n.queuedNS, n.waitedNS)
	}
	synctest.Test(t, func(t *testing.T) {
		c := summaryRun(64, false)
		c.scope = hook.NewCallScope(t.Context(), time.Time{})
		defer c.scope.End()
		if v := c.recordedPause(time.Second, contract.WaitRound, "", 0); v.Kind != hook.VerdictOK {
			t.Fatalf("pause verdict %s", v.Kind)
		}
		if c.trace != nil {
			t.Fatal("a pause without observers built a trace")
		}
		if c.counters.waitedNS != int64(time.Second) {
			t.Fatalf("waited %d", c.counters.waitedNS)
		}
	})
}

func TestWaitsAndSummariesAgreeWithTheCounters(t *testing.T) {
	for _, limit := range []int{2, 64, 96} {
		c := summaryRun(limit, true)
		stages := []contract.WaitStage{contract.WaitAdmission, contract.WaitRPM, contract.WaitRound, contract.WaitQuotaRestore, contract.WaitContinuation}
		for i := 0; i < 130; i++ {
			c.recordWait(stages[i%len(stages)], fmt.Sprint(i%7), i, time.Now())
		}
		var queued, waited int64
		for _, w := range c.trace.record.Waits {
			if queuedStage(w.Stage) {
				queued += int64(w.Duration)
				continue
			}
			waited += int64(w.Duration)
		}
		for _, b := range c.trace.summaries.waits.buckets {
			if queuedStage(b.Stage) {
				queued += b.TotalNS
				continue
			}
			waited += b.TotalNS
		}
		for _, s := range c.trace.summaries.waits.overflow {
			if queuedStage(s.Stage) {
				queued += s.TotalNS
				continue
			}
			waited += s.TotalNS
		}
		if c.counters.queuedNS != queued || c.counters.waitedNS != waited {
			t.Fatalf("limit %d: counters %d/%d, retained and summaries %d/%d", limit, c.counters.queuedNS, c.counters.waitedNS, queued, waited)
		}
		var count int
		count += len(c.trace.record.Waits)
		for _, b := range c.trace.summaries.waits.buckets {
			count += b.Count
		}
		for _, s := range c.trace.summaries.waits.overflow {
			count += s.Count
		}
		if count != 130 || len(c.trace.summaries.waits.buckets) > summaryBucketLimit {
			t.Fatalf("limit %d: %d waits in %d buckets", limit, count, len(c.trace.summaries.waits.buckets))
		}
	}
}

func TestAttemptBucketsMergeAndOverflow(t *testing.T) {
	var s attemptSummarizer
	for i := 1; i <= 40; i++ {
		s.add(contract.AttemptRecord{
			Seq: i, Account: fmt.Sprint("a", i), Adapter: "up", Model: "m",
			Category: contract.Transient, Admission: contract.AdmissionQueued, End: contract.AttemptFailure,
			StopReason: contract.StopWatchdog, Marks: []contract.FailureMark{contract.MarkPushback, contract.MarkRefused},
			Status: 429, Start: time.Unix(int64(i), 0),
		})
	}
	if len(s.buckets) != summaryBucketLimit || s.overflow.Count != 8 || s.overflow.Failed != 8 {
		t.Fatalf("buckets %d overflow %+v", len(s.buckets), s.overflow)
	}
	if s.overflow.FirstAt != time.Unix(33, 0) || s.overflow.LastAt != time.Unix(40, 0) {
		t.Fatalf("overflow span %s %s", s.overflow.FirstAt, s.overflow.LastAt)
	}
	first := s.buckets[0]
	if first.Count != 1 || first.FirstSeq != 1 || first.LastSeq != 1 || first.Marks != contract.MarkBitPushback|contract.MarkBitRefused {
		t.Fatalf("first bucket %+v", first)
	}
	s.add(contract.AttemptRecord{
		Seq: 41, Account: "a1", Adapter: "up", Model: "m", Category: contract.Transient,
		Admission: contract.AdmissionQueued, End: contract.AttemptFailure, StopReason: contract.StopWatchdog,
		Marks: []contract.FailureMark{contract.MarkPushback, contract.MarkRefused}, Status: 429, Start: time.Unix(41, 0),
	})
	if len(s.buckets) != summaryBucketLimit || s.buckets[0].Count != 2 || s.buckets[0].LastSeq != 41 || s.buckets[0].LastAt != time.Unix(41, 0) {
		t.Fatalf("merge into an existing bucket %+v", s.buckets[0])
	}
	if s.overflow.Count != 8 {
		t.Fatalf("an existing key went to the overflow: %+v", s.overflow)
	}
	s.add(contract.AttemptRecord{Seq: 42, Account: "a1", Adapter: "up", Model: "m", End: contract.AttemptSuccess, Start: time.Unix(42, 0)})
	if len(s.buckets) != summaryBucketLimit || s.buckets[0].Count != 2 {
		t.Fatalf("a different key joined the bucket: %+v", s.buckets[0])
	}
}

func TestSummaryTextIsClippedByRunesAndMarked(t *testing.T) {
	var s attemptSummarizer
	s.add(contract.AttemptRecord{Seq: 1, Account: strings.Repeat("界", 256), Adapter: "up", Model: "m", Start: time.Unix(1, 0)})
	if s.buckets[0].Truncated || utf8.RuneCountInString(s.buckets[0].Account) != 256 {
		t.Fatalf("256 runes: %+v", s.buckets[0])
	}
	s.add(contract.AttemptRecord{Seq: 2, Account: strings.Repeat("界", 257), Adapter: "up", Model: "m", Start: time.Unix(2, 0)})
	if len(s.buckets) != 2 || !s.buckets[1].Truncated || utf8.RuneCountInString(s.buckets[1].Account) != 257 || !strings.HasSuffix(s.buckets[1].Account, "…") {
		t.Fatalf("257 runes: %+v", s.buckets)
	}
	s.add(contract.AttemptRecord{Seq: 3, Account: strings.Repeat("界", 256) + "x", Adapter: "up", Model: "m", Start: time.Unix(3, 0)})
	if len(s.buckets) != 2 || s.buckets[1].Count != 2 || !s.buckets[1].Truncated {
		t.Fatalf("two originals that clip to one key: %+v", s.buckets)
	}
	s.add(contract.AttemptRecord{Seq: 4, Account: "bad\xffname", Adapter: "up", Model: "m", Start: time.Unix(4, 0)})
	if len(s.buckets) != 3 || !s.buckets[2].Truncated || !strings.Contains(s.buckets[2].Account, "\uFFFD") {
		t.Fatalf("invalid UTF-8: %+v", s.buckets)
	}

	var skips skipSummarizer
	skips.add(1, "a", contract.SkipCooling, strings.Repeat("c", 128), time.Unix(1, 0), time.Unix(1, 0), 1)
	if skips.buckets[0].Truncated {
		t.Fatalf("128 characters: %+v", skips.buckets[0])
	}
	skips.add(1, "a", contract.SkipCooling, strings.Repeat("c", 129), time.Unix(2, 0), time.Unix(2, 0), 1)
	if len(skips.buckets) != 2 || !skips.buckets[1].Truncated || utf8.RuneCountInString(skips.buckets[1].Cause) != 129 {
		t.Fatalf("129 characters: %+v", skips.buckets)
	}
	skips.add(1, "a", contract.SkipCooling, strings.Repeat("c", 128)+"x", time.Unix(3, 0), time.Unix(3, 0), 1)
	if len(skips.buckets) != 2 || skips.buckets[1].Count != 2 || !skips.buckets[1].Truncated {
		t.Fatalf("two causes that clip to one key: %+v", skips.buckets)
	}
}

func TestTriggersFollowOmittedAttempts(t *testing.T) {
	c := summaryRun(2, true)
	first := beginAttempt(c, 1, "a", "up", "m")
	endAttempt(first, okVerdict(), 0)
	second := beginAttempt(c, 2, "b", "up", "m")
	endAttempt(second, okVerdict(), 0)
	third := &attempt{c: c, acct: contract.UpstreamAccount{ID: "c"}, up: hook.Part[contract.Upstream]{PluginID: "up"}}
	third.candidateModel, third.model = "m", "m"
	third.noteTrigger()
	c.seq = 3
	c.counters.noteAttempt(third.acct.ID)
	third.startRecord(false)
	if len(c.trace.summaries.attempts.triggers) != 0 {
		t.Fatalf("a trigger bound before the attempt was omitted: %+v", c.trace.summaries.attempts.triggers)
	}
	second.noteTrigger()
	if len(c.trace.summaries.attempts.triggers) != 1 || c.trace.summaries.attempts.triggers[0].Seq != 2 {
		t.Fatalf("deferred trigger of an omitted attempt: %+v", c.trace.summaries.attempts.triggers)
	}
	second.noteTrigger()
	if len(c.trace.summaries.attempts.triggers) != 1 {
		t.Fatalf("the same attempt triggered twice: %+v", c.trace.summaries.attempts.triggers)
	}
	fourth := beginAttempt(c, 4, "d", "up", "m")
	endAttempt(fourth, okVerdict(), 0)
	if got := c.trace.summaries.attempts.triggers; len(got) != 2 || got[0].Seq != 2 || got[1].Seq != 3 {
		t.Fatalf("triggers after the next eviction: %+v", got)
	}
	fifth := beginAttempt(c, 5, "e", "up", "m")
	endAttempt(fifth, okVerdict(), 0)
	fifth.noteTrigger()
	if got := c.trace.summaries.attempts.triggers; len(got) != 2 || got[len(got)-1].Seq != 3 {
		t.Fatalf("a retained attempt's trigger entered the side table: %+v", got)
	}

	wide := summaryRun(2, true)
	for i := 1; i <= 40; i++ {
		at := beginAttempt(wide, i, fmt.Sprint("a", i), "up", "m")
		endAttempt(at, okVerdict(), 0)
		at.noteTrigger()
	}
	if len(wide.trace.summaries.attempts.triggers) != triggerRefLimit || wide.trace.summaries.attempts.triggerOverflow != 22 {
		t.Fatalf("trigger bound: %d refs, %d overflow", len(wide.trace.summaries.attempts.triggers), wide.trace.summaries.attempts.triggerOverflow)
	}
}

func TestSlowestAndWatchdogSideTables(t *testing.T) {
	var s attemptSummarizer
	for i := 1; i <= 20; i++ {
		s.add(contract.AttemptRecord{Seq: i, Account: "a", Adapter: "up", Model: "m", End: contract.AttemptSuccess, FirstEvent: time.Duration(i) * time.Second, Start: time.Unix(int64(i), 0)})
	}
	if len(s.slowest) != slowestLimit || s.slowestOverflow != 4 || s.slowestDroppedMaxNS != int64(4*time.Second) {
		t.Fatalf("slowest %d overflow %d dropped max %d", len(s.slowest), s.slowestOverflow, s.slowestDroppedMaxNS)
	}
	if s.slowest[0].FirstEventNS != int64(20*time.Second) || s.slowest[len(s.slowest)-1].FirstEventNS != int64(5*time.Second) {
		t.Fatalf("slowest order %+v", s.slowest)
	}
	var ties attemptSummarizer
	for i := 1; i <= 3; i++ {
		ties.add(contract.AttemptRecord{Seq: i, Account: "a", Adapter: "up", Model: "m", End: contract.AttemptSuccess, FirstEvent: time.Second, Start: time.Unix(int64(i), 0)})
	}
	if ties.slowest[0].Seq != 1 || ties.slowest[2].Seq != 3 {
		t.Fatalf("ties are not in sequence order: %+v", ties.slowest)
	}

	var w attemptSummarizer
	for i := 1; i <= 12; i++ {
		w.add(contract.AttemptRecord{Seq: i, Account: "a", Adapter: "up", Model: "m", End: contract.AttemptStopped, StopReason: contract.StopWatchdog, Start: time.Unix(int64(i), 0)})
	}
	if len(w.watchdog) != watchdogLimit || w.watchdogOverflow != 4 || len(w.slowest) != 0 {
		t.Fatalf("watchdog %d overflow %d slowest %d", len(w.watchdog), w.watchdogOverflow, len(w.slowest))
	}
	if w.watchdog[0].Seq != 1 || w.watchdog[len(w.watchdog)-1].Seq != watchdogLimit {
		t.Fatalf("watchdog order %+v", w.watchdog)
	}
	var gap attemptSummarizer
	gap.add(contract.AttemptRecord{Seq: 1, Account: "a", Adapter: "up", Model: "m", End: contract.AttemptStopped, StopReason: contract.StopWatchdog, FirstEvent: time.Second, Start: time.Unix(1, 0)})
	if len(gap.watchdog) != 0 || len(gap.slowest) != 1 {
		t.Fatalf("an event gap timeout is not a first event timeout: watchdog %d slowest %d", len(gap.watchdog), len(gap.slowest))
	}
}

func TestSkipsMergeInTwoStages(t *testing.T) {
	c := summaryRun(2, true)
	v := roundView{skipSummary: &viewSkipSummary{}}
	for i := 1; i <= 5; i++ {
		skip := contract.SkipRecord{Account: fmt.Sprint(i), Model: "m", Reason: contract.SkipCooling, Cause: strings.Repeat("c", 200), Until: time.Unix(int64(i), 0)}
		v.skips = retain(v.skips, skip, &v.omittedSkips, c.detailLimit(), func(gone contract.SkipRecord) { v.skipSummary.add(gone) })
	}
	if len(v.skips) != 2 || v.omittedSkips != 3 || len(v.skipSummary.buckets) != 3 {
		t.Fatalf("view: %d retained, %d omitted, %d view buckets", len(v.skips), v.omittedSkips, len(v.skipSummary.buckets))
	}
	if len(c.trace.record.Skips) != 0 || len(c.trace.summaries.skips.buckets) != 0 {
		t.Fatal("a view that was never recorded reached the call")
	}
	c.recordView(v, 7)
	total := len(c.trace.record.Skips) + c.trace.summaries.skips.overflow.Count
	for _, b := range c.trace.summaries.skips.buckets {
		total += b.Count
		if b.Round != 7 || utf8.RuneCountInString(b.Cause) != 129 {
			t.Fatalf("call bucket %+v", b)
		}
	}
	if total != 5 || c.trace.record.OmittedSkips != 3 {
		t.Fatalf("call: %d skips in all, %d omitted", total, c.trace.record.OmittedSkips)
	}

	dropped := roundView{skipSummary: &viewSkipSummary{}}
	for i := 1; i <= 40; i++ {
		dropped.skipSummary.add(contract.SkipRecord{Account: fmt.Sprint(i), Model: "m", Reason: contract.SkipCooling, Until: time.Unix(int64(i), 0)})
	}
	other := summaryRun(2, true)
	other.recordView(dropped, 1)
	if len(other.trace.summaries.skips.buckets) != summaryBucketLimit || other.trace.summaries.skips.overflow.Count != 8 {
		t.Fatalf("view overflow: %d buckets, %+v", len(other.trace.summaries.skips.buckets), other.trace.summaries.skips.overflow)
	}
}

func TestRecordedCandidatesOnlyCollects(t *testing.T) {
	f := newFx(t, accountsFor("a1", "a2"))
	t.Cleanup(f.stop)
	if err := f.acct.Fail("a1", 1, "m", &contract.Failure{Category: contract.SourceDead}, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, _, skips := recordedCandidates(f.acct, "m", time.Now(), nil, nil)
	if len(skips) != 1 || skips[0].Account != "a1" {
		t.Fatalf("collected %+v", skips)
	}
}

func TestStatsAndSummariesAgreeWithRetainedAndBuckets(t *testing.T) {
	for _, limit := range []int{2, 64, 96} {
		c := summaryRun(limit, true)
		for i := 1; i <= 65; i++ {
			at := beginAttempt(c, i, fmt.Sprint("a", i%3), "up", fmt.Sprint("m", i%2))
			switch i % 4 {
			case 0:
				endAttempt(at, failedVerdict(contract.Transient), 0)
			case 1:
				endAttempt(at, internalVerdict(), 0)
			default:
				endAttempt(at, okVerdict(), 0)
			}
		}
		retained := 0
		for _, a := range c.trace.attempts {
			if a.rec.Category != "" {
				retained++
			}
		}
		bucketed := 0
		for _, b := range c.trace.summaries.attempts.buckets {
			if b.Category != "" {
				bucketed += b.Count
			}
		}
		if c.counters.failed != retained+bucketed+c.trace.summaries.attempts.overflow.Failed {
			t.Fatalf("limit %d: failed %d, retained %d, buckets %d, overflow %d", limit, c.counters.failed, retained, bucketed, c.trace.summaries.attempts.overflow.Failed)
		}
		if c.counters.failed != 16 {
			t.Fatalf("limit %d: failed %d want 16", limit, c.counters.failed)
		}
	}
}

func TestCallEndCarriesTheSameCountersWithAndWithoutObservers(t *testing.T) {
	var want callCounters
	for _, observed := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			var sent attemptLog
			f := newFx(t, accountsFor("a1", "a2"), scripted(&sent, func(n int, _ string) error {
				if n == 1 {
					return fail()
				}
				return nil
			}), func(f *fx) { f.noObserver = !observed })
			set, release := f.rt.Acquire()
			in, ok := set.Ingress(contract.Route{Method: http.MethodPost, Path: callPath})
			if !ok {
				t.Fatal("missing ingress")
			}
			c := newRun(f.eng, set, in, httptest.NewRecorder(), f.req(body("m", false)))
			c.serve()
			release()
			if !observed {
				if c.trace != nil || len(f.obs.records()) != 0 {
					t.Fatal("a call without observers collected records")
				}
				if c.counters != want {
					t.Fatalf("counters without observers %+v, want %+v", c.counters, want)
				}
				return
			}
			rec := endRecord(t, f)
			stats := rec.Call.Stats
			if stats == nil || stats.Version != 1 || rec.Call.Summaries != nil {
				t.Fatalf("stats %+v summaries %+v", stats, rec.Call.Summaries)
			}
			if stats.FailedAttempts != 1 || stats.BlockedFailures != 1 || stats.Switches != 1 {
				t.Fatalf("stats %+v", stats)
			}
			if len(rec.Call.Attempts) != 2 || rec.Call.Attempts[0].Category != contract.Transient {
				t.Fatalf("attempts %+v", rec.Call.Attempts)
			}
			want = c.counters
		})
	}
}

func TestEngineValidatesTheDetailLimit(t *testing.T) {
	for _, limit := range []int{-2, 1, 3, 98} {
		f := newFx(t, func(f *fx) { f.opts.DetailLimit = limit; f.expectNewErr = true })
		if f.newErr == nil || !strings.Contains(f.newErr.Error(), "detail_limit") {
			t.Fatalf("New took %d: %v", limit, f.newErr)
		}
	}
	f := newFx(t)
	if got := f.eng.opts.Load().DetailLimit; got != DefaultDetailLimit {
		t.Fatalf("New normalized the zero limit to %d", got)
	}
	opts := f.opts
	opts.DetailLimit = 2
	if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, opts)); err != nil {
		t.Fatal(err)
	}
	if got := f.eng.opts.Load().DetailLimit; got != 2 {
		t.Fatalf("reload kept %d", got)
	}
	old := *f.eng.opts.Load()
	bad := f.opts
	bad.DetailLimit = 7
	if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, bad)); err == nil {
		t.Fatal("reload took an odd limit")
	}
	if got := *f.eng.opts.Load(); got.DetailLimit != old.DetailLimit {
		t.Fatalf("a refused reload changed the options: %+v", got)
	}
	c := refusalRun(t, f, false)
	c.opts = old
	if c.detailLimit() != 2 {
		t.Fatalf("an in-flight call reads %d", c.detailLimit())
	}
	opts.DetailLimit = 96
	if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, opts)); err != nil {
		t.Fatal(err)
	}
	if c.detailLimit() != 2 || f.eng.opts.Load().DetailLimit != 96 {
		t.Fatalf("snapshot %d, published %d", c.detailLimit(), f.eng.opts.Load().DetailLimit)
	}
}

func completeRun(t *testing.T, f *fx) *run {
	t.Helper()
	set, release := f.rt.Acquire()
	in, ok := set.Ingress(contract.Route{Method: http.MethodPost, Path: callPath})
	if !ok {
		t.Fatal("missing ingress")
	}
	c := newRun(f.eng, set, in, httptest.NewRecorder(), f.req(body("m", false)))
	c.serve()
	release()
	return c
}

func TestCompleteSecondWriteAndPropagationCounters(t *testing.T) {
	subFails := func(f *fx) {
		f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			if try.Sub {
				return contract.Reply{}, fail()
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
	}
	for _, tc := range []struct {
		name     string
		mods     []func(*fx)
		failed   int
		category contract.Category
	}{
		{"complete fails on its own", []func(*fx){func(f *fx) {
			f.kind.complete = func(context.Context, *contract.Call, contract.Answer, contract.SubAttempter) (contract.Answer, error) {
				return contract.Answer{}, &contract.Failure{Category: contract.RequestRejected, Status: 422, Message: "kind says no"}
			}
		}}, 1, contract.RequestRejected},
		{"sub failure propagated as is", []func(*fx){noRetries, subFails, func(f *fx) {
			f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
				_, err := sub.SubAttempt(ctx, reqIR{Model: "m"})
				return contract.Answer{}, err //nolint:wrapcheck
			}
		}}, 1, contract.Transient},
		{"sub failure replaced by the kind", []func(*fx){noRetries, subFails, func(f *fx) {
			f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
				_, _ = sub.SubAttempt(ctx, reqIR{Model: "m"})
				return contract.Answer{}, &contract.InternalError{Message: "kind broke"}
			}
		}}, 0, ""},
	} {
		var want callCounters
		for _, observed := range []bool{true, false} {
			synctest.Test(t, func(t *testing.T) {
				mods := append([]func(*fx){}, tc.mods...)
				mods = append(mods, func(f *fx) { f.noObserver = !observed })
				f := newFx(t, mods...)
				c := completeRun(t, f)
				if !observed {
					if c.trace != nil || len(f.obs.records()) != 0 {
						t.Fatal("a call without observers collected records")
					}
					if c.counters != want {
						t.Fatalf("%s: counters differ with and without observers: %+v vs %+v", tc.name, c.counters, want)
					}
					return
				}
				rec := endRecord(t, f)
				if c.counters.failed != tc.failed {
					t.Fatalf("%s: failed %d want %d", tc.name, c.counters.failed, tc.failed)
				}
				if rec.Call.Stats == nil || rec.Call.Stats.FailedAttempts != tc.failed {
					t.Fatalf("%s: stats %+v", tc.name, rec.Call.Stats)
				}
				last := rec.Call.Attempts[len(rec.Call.Attempts)-1]
				if last.Category != tc.category {
					t.Fatalf("%s: latest attempt %+v", tc.name, last)
				}
				want = c.counters
			})
		}
	}
}

func TestAdmissionWaitsCountedOnceWithAndWithoutObservers(t *testing.T) {
	lims := admission.Limits{MaxConcurrency: 1, QueueWait: time.Second}
	for _, observed := range []bool{true, false} {
		for _, released := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, noRetries, limitedAccounts(lims), func(f *fx) { f.noObserver = !observed })
				p, err := f.eng.admit.Admit(t.Context(), "a1", lims)
				if err != nil {
					t.Fatal(err)
				}
				set, release := f.rt.Acquire()
				in, ok := set.Ingress(contract.Route{Method: http.MethodPost, Path: callPath})
				if !ok {
					t.Fatal("missing ingress")
				}
				c := newRun(f.eng, set, in, httptest.NewRecorder(), f.req(body("m", false)))
				done := make(chan struct{})
				go func() { defer close(done); c.serve() }()
				if released {
					time.Sleep(500 * time.Millisecond)
					p.Release()
				}
				<-done
				release()
				want := int64(time.Second)
				if released {
					want = int64(500 * time.Millisecond)
				}
				if c.counters.queuedNS != want {
					t.Fatalf("observed %v released %v: queued %d want %d", observed, released, c.counters.queuedNS, want)
				}
				if !observed {
					if c.trace != nil || len(f.obs.records()) != 0 {
						t.Fatal("a call without observers collected records")
					}
					return
				}
				rec := endRecord(t, f)
				var sum int64
				for _, w := range rec.Call.Waits {
					if w.Stage == contract.WaitAdmission || w.Stage == contract.WaitRPM {
						sum += int64(w.Duration)
					}
				}
				if sum != want || rec.Call.Stats.QueuedNS != want {
					t.Fatalf("retained waits %d stats %d want %d", sum, rec.Call.Stats.QueuedNS, want)
				}
			})
		}
	}
}

func TestWaitsCutShortAreCountedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := summaryRun(64, false)
		c.scope = hook.NewCallScope(t.Context(), time.Time{})
		defer c.scope.End()
		go func() {
			time.Sleep(200 * time.Millisecond)
			c.scope.StopRetryBudget()
		}()
		if v := c.recordedPause(time.Second, contract.WaitContinuation, "a", 1); v.Kind == hook.VerdictOK {
			t.Fatal("the pause ran to its end")
		}
		if c.counters.waitedNS != int64(200*time.Millisecond) {
			t.Fatalf("waited %d", c.counters.waitedNS)
		}
		if c.trace != nil {
			t.Fatal("a pause without observers built a trace")
		}
	})
}

func sameCounts(a, b callCounters) bool {
	return a.failed == b.failed && a.switches == b.switches && a.queuedNS == b.queuedNS
}

func streamRun(t *testing.T, f *fx) *run {
	t.Helper()
	set, release := f.rt.Acquire()
	in, ok := set.Ingress(contract.Route{Method: http.MethodPost, Path: callPath})
	if !ok {
		t.Fatal("missing ingress")
	}
	c := newRun(f.eng, set, in, httptest.NewRecorder(), f.req(body("m", true)))
	c.serve()
	release()
	return c
}

func recordInvariant(t *testing.T, rec contract.Record) {
	t.Helper()
	st := rec.Call.Stats
	if st == nil || st.Version != 1 {
		t.Fatalf("stats %+v", st)
	}
	retained, buckets, overflow := 0, 0, 0
	for _, a := range rec.Call.Attempts {
		if a.Category != "" {
			retained++
		}
	}
	var queued, waited int64
	queuedStage := func(stage contract.WaitStage) bool {
		return stage == contract.WaitAdmission || stage == contract.WaitRPM
	}
	for _, w := range rec.Call.Waits {
		if queuedStage(w.Stage) {
			queued += int64(w.Duration)
		} else {
			waited += int64(w.Duration)
		}
	}
	summarized := 0
	if s := rec.Call.Summaries; s != nil {
		for _, b := range s.Attempts.Buckets {
			if b.Category != "" {
				buckets += b.Count
			}
			summarized += b.Count
		}
		overflow = s.Attempts.Overflow.Failed
		summarized += s.Attempts.Overflow.Count
		for _, b := range s.Waits.Buckets {
			if queuedStage(b.Stage) {
				queued += b.TotalNS
			} else {
				waited += b.TotalNS
			}
		}
		for _, o := range s.Waits.Overflow.Stages {
			if queuedStage(o.Stage) {
				queued += o.TotalNS
			} else {
				waited += o.TotalNS
			}
		}
	} else if rec.Call.OmittedAttempts > 0 || rec.Call.OmittedWaits > 0 || rec.Call.OmittedSkips > 0 {
		t.Fatal("omissions without summaries")
	}
	if retained+buckets+overflow != st.FailedAttempts {
		t.Fatalf("failed %d, retained %d, buckets %d, overflow %d", st.FailedAttempts, retained, buckets, overflow)
	}
	if summarized != rec.Call.OmittedAttempts {
		t.Fatalf("summarized attempts %d, omitted %d", summarized, rec.Call.OmittedAttempts)
	}
	want := 0
	if rec.Outcome == contract.OutcomeSuccess {
		want = st.FailedAttempts
	}
	if st.BlockedFailures != want {
		t.Fatalf("blocked %d want %d", st.BlockedFailures, want)
	}
	if queued != st.QueuedNS || waited != st.WaitedNS {
		t.Fatalf("waits queued %d/%d waited %d/%d", queued, st.QueuedNS, waited, st.WaitedNS)
	}
}

func TestHeldStreamCompleteFailureIsRetriedAndCountedOnce(t *testing.T) {
	var want callCounters
	for _, observed := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, accountsFor("a1", "a2"), func(f *fx) {
				f.noObserver = !observed
				f.ups[0].send = func(_ context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
					return contract.Reply{Stream: f.stream(metadata("head"), endEv())}, nil
				}
				f.kind.complete = func(context.Context, *contract.Call, contract.Answer, contract.SubAttempter) (contract.Answer, error) {
					return contract.Answer{}, &contract.Failure{Category: contract.Transient, Message: "the kind judged the held stream"}
				}
			})
			t.Cleanup(f.stop)
			c := streamRun(t, f)
			if c.counters.failed < 2 || c.counters.failed != c.seq || c.counters.switches != c.seq-1 {
				t.Fatalf("observed %v: %+v for %d attempts", observed, c.counters, c.seq)
			}
			if !observed {
				if c.trace != nil || len(f.obs.records()) != 0 {
					t.Fatal("a call without observers collected records")
				}
				if !sameCounts(c.counters, want) {
					t.Fatalf("held stream: counters %+v vs %+v", want, c.counters)
				}
				return
			}
			rec := endRecord(t, f)
			recordInvariant(t, rec)
			want = c.counters
			if rec.Outcome == contract.OutcomeSuccess || rec.Call.Stats.BlockedFailures != 0 {
				t.Fatalf("outcome %s stats %+v", rec.Outcome, rec.Call.Stats)
			}
			for _, a := range rec.Call.Attempts {
				if a.Category != contract.Transient || a.End != contract.AttemptFailure || a.Judge != "kind" {
					t.Fatalf("a held attempt finished by Complete: %+v", a)
				}
			}
		})
	}
}

func TestReleasedStreamCompleteFailureRewritesTheLatestAttempt(t *testing.T) {
	var want callCounters
	for _, observed := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, accountsFor("a1", "a2"), func(f *fx) {
				f.noObserver = !observed
				f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					if try.Target.AccountID == "a1" {
						return contract.Reply{Stream: f.stream(metadata("head"), errEv(fail()))}, nil
					}
					return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
				}
				f.kind.complete = func(context.Context, *contract.Call, contract.Answer, contract.SubAttempter) (contract.Answer, error) {
					return contract.Answer{}, &contract.Failure{Category: contract.RequestRejected, Status: 422, Message: "the kind rejects the released stream"}
				}
			})
			t.Cleanup(f.stop)
			c := streamRun(t, f)
			if c.counters.failed != 2 || c.counters.switches != 1 {
				t.Fatalf("observed %v: counters %+v", observed, c.counters)
			}
			if !observed {
				if c.trace != nil || len(f.obs.records()) != 0 {
					t.Fatal("a call without observers collected records")
				}
				if !sameCounts(c.counters, want) {
					t.Fatalf("released stream: counters %+v vs %+v", want, c.counters)
				}
				return
			}
			rec := endRecord(t, f)
			recordInvariant(t, rec)
			want = c.counters
			if rec.Outcome == contract.OutcomeSuccess || rec.Call.Stats.BlockedFailures != 0 {
				t.Fatalf("outcome %s stats %+v", rec.Outcome, rec.Call.Stats)
			}
			last := rec.Call.Attempts[len(rec.Call.Attempts)-1]
			if len(rec.Call.Attempts) != 2 || last.Category != contract.RequestRejected || last.End != contract.AttemptFailure || last.Judge != "kind" || rec.Call.Attempts[0].Category != contract.Transient {
				t.Fatalf("attempts %+v", rec.Call.Attempts)
			}
		})
	}
}

func TestHeldStreamCompleteFailureThenSuccessBlocksIt(t *testing.T) {
	var want callCounters
	for _, limit := range []int{96, 2} {
		for _, observed := range []bool{true, false} {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, accountsFor("a1", "a2"), func(f *fx) {
					f.noObserver = !observed
					f.opts.DetailLimit = limit
					f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
						if try.Target.AccountID == "a1" {
							return contract.Reply{Stream: f.stream(metadata("head"), endEv())}, nil
						}
						return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
					}
					f.kind.complete = func(_ context.Context, _ *contract.Call, ans contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
						if len(ans.Events) == 2 {
							return contract.Answer{}, &contract.Failure{Category: contract.Transient, Message: "held"}
						}
						return ans, nil
					}
				})
				t.Cleanup(f.stop)
				c := streamRun(t, f)
				if c.counters.failed != 1 || c.counters.switches != 1 {
					t.Fatalf("L%d observed %v: counters %+v", limit, observed, c.counters)
				}
				if !observed {
					if c.trace != nil || len(f.obs.records()) != 0 {
						t.Fatal("a call without observers collected records")
					}
					if !sameCounts(c.counters, want) {
						t.Fatalf("L%d: counters %+v vs %+v", limit, want, c.counters)
					}
					return
				}
				rec := endRecord(t, f)
				recordInvariant(t, rec)
				want = c.counters
				if rec.Outcome != contract.OutcomeSuccess || rec.Call.Stats.BlockedFailures != 1 {
					t.Fatalf("L%d: outcome %s stats %+v", limit, rec.Outcome, rec.Call.Stats)
				}
			})
		}
	}
}

func TestWrappedSubAttemptFailurePropagatesUnchanged(t *testing.T) {
	var want callCounters
	for _, observed := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, accountsFor("a1", "a2"), func(f *fx) {
				f.noObserver = !observed
				f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					if try.Sub {
						return contract.Reply{}, &contract.Failure{Category: contract.RequestRejected, Status: http.StatusBadRequest, Message: "bad"}
					}
					return contract.Reply{Result: defaultResult()}, nil
				}
				f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
					_, err := sub.SubAttempt(ctx, reqIR{Model: "m"})
					return contract.Answer{}, fmt.Errorf("sub-attempt: %w", err)
				}
			})
			t.Cleanup(f.stop)
			c := completeRun(t, f)
			if !observed {
				if c.trace != nil || len(f.obs.records()) != 0 {
					t.Fatal("a call without observers collected records")
				}
				if !sameCounts(c.counters, want) {
					t.Fatalf("wrapped: counters %+v vs %+v", want, c.counters)
				}
				return
			}
			rec := endRecord(t, f)
			recordInvariant(t, rec)
			want = c.counters
			last := rec.Call.Attempts[len(rec.Call.Attempts)-1]
			if len(rec.Call.Attempts) < 2 || last.Category != contract.RequestRejected || last.Judge != "up-up" {
				t.Fatalf("the wrapped failure was rewritten: %+v", rec.Call.Attempts)
			}
			if rec.Call.Stats.FailedAttempts != len(rec.Call.Attempts)-1 || rec.Call.Stats.BlockedFailures != 0 {
				t.Fatalf("failed %d for %d attempts", rec.Call.Stats.FailedAttempts, len(rec.Call.Attempts))
			}
		})
	}
}

func TestFinishUsesFinalVerdictInsteadOfReport(t *testing.T) {
	for _, observed := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, noRetries, sendErr(&contract.Failure{
				Category: contract.Transient,
				Message:  "the original failure must only be the report",
				Usage:    contract.Usage{"undeclared": {Value: 5, Source: contract.SourceMeasured}},
			}), func(f *fx) { f.noObserver = !observed })
			t.Cleanup(f.stop)
			c := completeRun(t, f)
			if c.counters.failed != 0 {
				t.Fatalf("observed %v: report replaced the final internal verdict: %+v", observed, c.counters)
			}
			if !observed {
				if c.trace != nil || len(f.obs.records()) != 0 {
					t.Fatal("a call without observers collected records")
				}
				return
			}
			rec := endRecord(t, f)
			recordInvariant(t, rec)
			if len(rec.Call.Attempts) != 1 || rec.Call.Attempts[0].Category != "" || rec.Call.Attempts[0].End != contract.AttemptInternal {
				t.Fatalf("the final verdict was not internal: %+v", rec.Call.Attempts)
			}
			attempts := recordsOf(f.obs.records(), contract.RecordAttempt)
			if len(attempts) != 1 || attempts[0].Category != contract.Transient {
				t.Fatalf("the standalone attempt report changed: %+v", attempts)
			}
		})
	}
}
