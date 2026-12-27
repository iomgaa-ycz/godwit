package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func reaskCapturing(got *error) func(*fx) {
	return func(f *fx) {
		f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
			res, err := sub.SubAttempt(ctx, reqIR{Model: "m", Text: "again"})
			*got = err
			if err != nil {
				return contract.Answer{}, fmt.Errorf("re-ask: %w", err)
			}
			return contract.Answer{Result: res}, nil
		}
	}
}

func TestSubAttemptFailsAndIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, reask, scripted(&l, func(n int, _ string) error {
			if n == 2 {
				return fail()
			}
			return nil
		}))
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1", "a1", "a1")
		if gaps := l.gaps(); gaps[0] != 0 || gaps[1] < 1600*time.Millisecond || gaps[1] > 2400*time.Millisecond {
			t.Fatalf("the waits were %v, want none and then 1.6 to 2.4 seconds", gaps)
		}
		_, snaps, _ := f.ups[0].sent()
		if len(snaps) != 3 || snaps[0].Sub || !snaps[1].Sub || !snaps[2].Sub || snaps[2].Seq != 3 {
			t.Fatalf("attempts %+v, want the call's and two sub-attempts, numbered 1 to 3", snaps)
		}
		f.wantOutcome(contract.OutcomeSuccess, http.StatusOK)
	})
}

func TestSubAttemptSpendsTheCallsBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var subErr error
		f := newFx(t, reaskCapturing(&subErr), scripted(&l, func(n int, _ string) error {
			if n == 1 || n == 3 {
				return fail()
			}
			return nil
		}), func(f *fx) { f.kind.retries = 1 })
		defer f.stop()
		rec := f.serve(false)
		l.want(t, "a1", "a1", "a1")
		var stopped *contract.Stopped
		if !errors.As(subErr, &stopped) || stopped.Reason != contract.StopRetryBudget {
			t.Fatalf("the sub-attempt returned %v, want a *Stopped with the retry budget as its reason", subErr)
		}
		want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonRetryExhausted}
		if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || !reflect.DeepEqual(o, want) {
			t.Fatalf("status %d, outcome %+v, want 503, %+v", rec.Code, o, want)
		}
	})
}

func TestSubAttemptIsGivenUpAsStalled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var subErr error
		f := newFx(t, reaskCapturing(&subErr), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				return nil
			}
			return pushedFor(5 * time.Second)
		}))
		defer f.stop()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		guard := time.AfterFunc(400*time.Second, cancel)
		defer guard.Stop()
		start := time.Now()
		rec := f.serveReq(f.req(body("m", false)).WithContext(ctx))
		if elapsed := time.Since(start); elapsed <= 300*time.Second || elapsed > 300*time.Second+50*time.Millisecond {
			t.Fatalf("the call ended after %v, want just past 300 seconds", elapsed)
		}
		var stopped *contract.Stopped
		if !errors.As(subErr, &stopped) || stopped.Reason != contract.StopStalled {
			t.Fatalf("the sub-attempt returned %v, want a *Stopped with the stall as its reason", subErr)
		}
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d", rec.Code)
		}
		f.wantOutcome(contract.OutcomeStalled, http.StatusServiceUnavailable)
	})
}

func TestSubAttemptOutOfCandidatesEndsTheCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var subErr error
		f := newFx(t, reaskCapturing(&subErr), scripted(&l, func(n int, _ string) error {
			if n == 2 {
				return &contract.Failure{Category: contract.Transient, Status: http.StatusServiceUnavailable, RetryAfter: 40 * time.Second}
			}
			return nil
		}), func(f *fx) { f.kind.retries = 1 })
		defer f.stop()
		start := time.Now()
		rec := f.serve(false)
		l.want(t, "a1", "a1")
		want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: 40 * time.Second}
		if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "40" || !reflect.DeepEqual(o, want) {
			t.Fatalf("status %d, Retry-After %q, outcome %+v, want 503, 40, %+v", rec.Code, rec.Header().Get("Retry-After"), o, want)
		}
		var failure *contract.Failure
		if !errors.As(subErr, &failure) || failure.RetryAfter != 40*time.Second {
			t.Fatalf("the sub-attempt returned %v, want the failure of its attempt", subErr)
		}
		if d := time.Since(start); d != 0 {
			t.Fatalf("the call waited %v", d)
		}
		if st, _ := f.brk("a1"); st.Consecutive != 1 || st.Samples != 2 || st.Failures != 1 {
			t.Fatalf("breaker of a1: %+v, want one failure after one success", st)
		}
		if n := f.count(SlotEngine, "", EventAccountFail); n != 0 {
			t.Fatalf("%s counted %d times", EventAccountFail, n)
		}
		if recs := recordsOf(f.records(), contract.RecordAttempt); len(recs) != 2 {
			t.Fatalf("%d attempt records, want 2", len(recs))
		}
	})
}

func TestSubAttemptWithNoCandidateEndsTheCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var subErr error
		f := newFx(t, reaskCapturing(&subErr))
		f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
			f.coolUntil("a1", 90*time.Second)
			return contract.Reply{Result: defaultResult()}, nil
		}
		defer f.stop()
		rec := f.serve(false)
		want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: 90 * time.Second}
		if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || !reflect.DeepEqual(o, want) {
			t.Fatalf("status %d, outcome %+v, want 503, %+v", rec.Code, o, want)
		}
		var failure *contract.Failure
		if !errors.As(subErr, &failure) || failure.Category != contract.Transient || !strings.Contains(failure.Message, "no candidate") {
			t.Fatalf("the sub-attempt returned %v, want a Transient failure made for it", subErr)
		}
		if f.j.count("up.Send") != 1 {
			t.Fatalf("%d sends, want the call's own only", f.j.count("up.Send"))
		}
	})
}
