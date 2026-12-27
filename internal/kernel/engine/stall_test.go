package engine

import (
	"context"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

func pushedFor(d time.Duration) error {
	return &contract.Failure{
		Category: contract.Transient, Pushback: true, Status: http.StatusTooManyRequests,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now().Add(d)},
	}
}

func cooldownLimit(d time.Duration) func(*fx) {
	return func(f *fx) { f.kind.roundWaitMax = d }
}

func TestStallEndsACallThatKeepsBeingPushedBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, cooldownLimit(5*time.Second), scripted(&l, func(int, string) error { return pushedFor(5 * time.Second) }))
		defer f.stop()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		guard := time.AfterFunc(400*time.Second, cancel)
		defer guard.Stop()

		start := time.Now()
		rec := f.serveReq(f.req(body("m", false)).WithContext(ctx))
		elapsed := time.Since(start)

		if elapsed <= 300*time.Second || elapsed > 300*time.Second+50*time.Millisecond {
			t.Fatalf("the call ended after %v, want just past 300 seconds, within 50 milliseconds", elapsed)
		}

		if n := len(l.sent()); n != 61 {
			t.Fatalf("%d sends, want 61", n)
		}

		want := contract.Outcome{Kind: contract.OutcomeStalled, RetryAfter: 4950 * time.Millisecond}
		if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || !reflect.DeepEqual(o, want) {
			t.Fatalf("status %d, outcome %+v, want 503, %+v", rec.Code, o, want)
		}
		if n := f.count(SlotEngine, "", EventStalled); n != 1 {
			t.Fatalf("%s counted %d times, want 1", EventStalled, n)
		}
	})
}

func (f *fx) directCalls(wg *sync.WaitGroup, model string, first, gap, until time.Duration) {
	start := time.Now()
	wg.Go(func() {
		time.Sleep(first)
		for time.Since(start) <= until {
			if rec := f.serveReq(f.directReq(model, false)); rec.Code != http.StatusOK {
				f.t.Errorf("a call that brings its own key got %d", rec.Code)
			}
			time.Sleep(gap)
		}
	})
}

func TestStallNeedsNoSuccessOfTheModelToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withDirect, cooldownLimit(5*time.Second), scripted(&l, func(_ int, acct string) error {
			if acct == "a1" {
				return pushedFor(5 * time.Second)
			}
			return nil
		}))
		defer f.stop()
		var wg sync.WaitGroup
		f.directCalls(&wg, "m", 0, 90*time.Second, 720*time.Second)

		start := time.Now()
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderDeadline, "702")
		rec := f.serveReq(r)
		elapsed := time.Since(start)
		wg.Wait()
		if elapsed < 700*time.Second || elapsed >= 701*time.Second {
			t.Fatalf("status %d after %v, want the last round that fits before the deadline, 700 seconds", rec.Code, elapsed)
		}
		n := 0
		for _, a := range l.sent() {
			if a == "a1" {
				n++
			}
		}
		if n != 141 {
			t.Fatalf("the pool's account was asked %d times, want 141, one a round of 5 seconds", n)
		}
		if got := f.count(SlotEngine, "", EventStalled); got != 0 {
			t.Fatalf("%s counted %d times", EventStalled, got)
		}
		f.wantOutcome(contract.OutcomeExhausted, http.StatusServiceUnavailable)
		wantDeadlineWait(t, f, rec, 5*time.Second, 5*time.Second, 702*time.Second-elapsed, "standard")
	})

	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withDirect, cooldownLimit(5*time.Second), func(f *fx) {
			f.accounts = append(f.accounts,
				account.Account{ID: "a2", Adapter: "up", Models: []string{"other"}},
				account.Account{ID: "t2", Adapter: "up", Models: []string{"other"}, Template: true})
		}, scripted(&l, func(_ int, acct string) error {
			if acct == "a1" {
				return pushedFor(5 * time.Second)
			}
			return nil
		}))
		defer f.stop()
		var wg sync.WaitGroup
		f.directCalls(&wg, "other", 0, 60*time.Second, 320*time.Second)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		guard := time.AfterFunc(400*time.Second, cancel)
		defer guard.Stop()

		start := time.Now()
		f.serveReq(f.req(body("m", false)).WithContext(ctx))
		elapsed := time.Since(start)
		wg.Wait()
		if elapsed <= 300*time.Second || elapsed > 300*time.Second+50*time.Millisecond {
			t.Fatalf("the call ended after %v, want just past 300 seconds, whatever else succeeds", elapsed)
		}
		f.wantOutcome(contract.OutcomeStalled, http.StatusServiceUnavailable)
	})
}

func TestStallWaitsForBothConditions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withDirect, cooldownLimit(5*time.Second), scripted(&l, func(_ int, acct string) error {
			if acct == "a1" {
				return pushedFor(5 * time.Second)
			}
			return nil
		}))
		defer f.stop()
		var wg sync.WaitGroup
		f.directCalls(&wg, "m", 150*time.Second, time.Hour, 150*time.Second)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		guard := time.AfterFunc(700*time.Second, cancel)
		defer guard.Stop()

		time.Sleep(100 * time.Second)
		start := time.Now()
		f.serveReq(f.req(body("m", false)).WithContext(ctx))
		elapsed := time.Since(start)
		wg.Wait()
		if elapsed <= 350*time.Second || elapsed >= 350*time.Second+50*time.Millisecond {
			t.Fatalf("the call ended after %v, want 350 seconds and a jitter of under 50 milliseconds", elapsed)
		}
		n := 0
		for _, a := range l.sent() {
			if a == "a1" {
				n++
			}
		}
		if n != 70 {
			t.Fatalf("the pool's account was asked %d times, want 70", n)
		}
		f.wantOutcome(contract.OutcomeStalled, http.StatusServiceUnavailable)
	})
}

func TestStallCountsTheTimeOfAPushedBackAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, cooldownLimit(3*time.Second), scripted(&l, func(int, string) error {
			time.Sleep(2 * time.Second)
			return pushedFor(3 * time.Second)
		}))
		defer f.stop()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		guard := time.AfterFunc(600*time.Second, cancel)
		defer guard.Stop()
		start := time.Now()
		f.serveReq(f.req(body("m", false)).WithContext(ctx))
		if elapsed := time.Since(start); elapsed != 302*time.Second {
			t.Fatalf("the call ended after %v, want 302 seconds", elapsed)
		}
		if n := len(l.sent()); n != 61 {
			t.Fatalf("%d sends, want 61", n)
		}
		want := contract.Outcome{Kind: contract.OutcomeStalled, RetryAfter: 3 * time.Second}
		if o := f.outcomeWritten(); !reflect.DeepEqual(o, want) {
			t.Fatalf("outcome %+v, want %+v", o, want)
		}
	})
}

func TestProgressIsWrittenBySuccessOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		defer f.stop()
		if rec := f.serveReq(f.req(body("nobody", false))); rec.Code != http.StatusNotFound {
			t.Fatalf("status %d, want 404", rec.Code)
		}
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		time.Sleep(time.Minute)
		if _, ok := f.eng.progress.since(modelkey.Key("nobody"), nil, time.Now()); ok {
			t.Fatal("a model with no success is in the table")
		}
		if d, ok := f.eng.progress.since(modelkey.Key("m"), nil, time.Now()); !ok || d != time.Minute {
			t.Fatalf("the model that succeeded is %v, %t; want a minute ago", d, ok)
		}
	})
}

func TestHeldWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t0 := time.Now()
		c := &run{led: ledger{start: t0}, own: ownCall{policy: mergePolicy(contract.PolicyTable{}, contract.GovernanceDefaults{})}}
		for _, tc := range []struct {
			name         string
			sinceStart   time.Duration
			wait, expect time.Duration
		}{
			{"the window is far", 0, 5 * time.Second, 5 * time.Second},
			{"the window is 10 milliseconds off", 299*time.Second + 990*time.Millisecond, 5 * time.Second, 60 * time.Millisecond},
			{"a wait shorter than what is left is kept", 299*time.Second + 900*time.Millisecond, 100 * time.Millisecond, 100 * time.Millisecond},
			{"the window is spent exactly", 300 * time.Second, 5 * time.Second, 50 * time.Millisecond},
			{"the window is past by 10 milliseconds", 300*time.Second + 10*time.Millisecond, 5 * time.Second, 5 * time.Second},
			{"the window is long past", 1000 * time.Second, 5 * time.Second, 5 * time.Second},
		} {
			if got := c.held(tc.wait, t0.Add(tc.sinceStart)); got != tc.expect {
				t.Errorf("%s: a wait of %v is held to %v, want %v", tc.name, tc.wait, got, tc.expect)
			}
		}

		c.led.productive = 100 * time.Second
		if got := c.held(5*time.Second, t0.Add(300*time.Second)); got != 5*time.Second {
			t.Errorf("with 100 productive seconds a wait at second 300 is held to %v, want 5 seconds", got)
		}
	})
}

func TestStallBoundaries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		defer f.stop()
		t0 := time.Now()
		const window = 300 * time.Second
		for _, tc := range []struct {
			name    string
			waited  time.Duration
			ago     time.Duration
			stalled bool
		}{
			{"waited exactly the window, never a success", window, -1, false},
			{"waited past it, never a success", window + 1, -1, true},
			{"waited past it, a success exactly the window ago", window + 1, window, false},
			{"waited past it, a success past the window", window + 1, window + 1, true},
			{"waited past it, a success a second ago", window + 1, time.Second, false},
		} {
			c := &run{e: f.eng, scope: hook.NewCallScope(context.Background(), time.Time{}), id: "t", model: tc.name, modelKey: modelkey.Key(tc.name), led: ledger{start: t0}, own: ownCall{policy: mergePolicy(contract.PolicyTable{}, contract.GovernanceDefaults{})}}
			now := t0.Add(tc.waited)
			if tc.ago >= 0 {
				f.eng.progress.mark(modelkey.Key(tc.name), "a1", "up", now.Add(-tc.ago))
			}
			if _, stalled := c.stall(now); stalled != tc.stalled {
				t.Errorf("%s: stalled %t, want %t", tc.name, stalled, tc.stalled)
			}
			c.scope.End()
		}
	})
}
