package codex

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestResetExpiringTimingAndNextLook(t *testing.T) {
	for _, tc := range []struct {
		name          string
		used          float64
		expires, back time.Duration
		spend         bool
		next          time.Duration
	}{
		{"at lead", 40, 30 * time.Minute, 3 * time.Hour, true, 5 * time.Minute},
		{"before lead", 40, 31 * time.Minute, 3 * time.Hour, false, 5 * time.Minute},
		{"soon", 40, 20 * time.Minute, 3 * time.Hour, true, 5 * time.Minute},
		{"unused", 0, 20 * time.Minute, 3 * time.Hour, false, 5 * time.Minute},
		{"blocked unknown", 100, 2 * time.Hour, 0, true, 5 * time.Minute},
		{"blocked until lead", 100, 2 * time.Hour, 90 * time.Minute, true, 5 * time.Minute},
		{"blocked beyond lead", 100, 2 * time.Hour, 3 * time.Hour, true, 5 * time.Minute},
		{"blocked free early", 100, 2 * time.Hour, 30 * time.Minute, false, 30 * time.Minute},
		{"block expired", 100, 2 * time.Hour, -time.Minute, false, 30 * time.Minute},
		{"expiry past", 40, -time.Minute, 3 * time.Hour, false, 5 * time.Minute},
		{"expiry now", 40, 0, 3 * time.Hour, false, 5 * time.Minute},
		{"tomorrow", 40, 24 * time.Hour, 3 * time.Hour, false, 30 * time.Minute},
		{"near transition", 40, 70 * time.Minute, 3 * time.Hour, false, 10 * time.Minute},
		{"last hour", 40, 60 * time.Minute, 3 * time.Hour, false, 5 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResetFixture(t)
			now := f.clock.now()
			back := time.Time{}
			if tc.back != 0 {
				back = now.Add(tc.back)
			}
			f.usage = resetUsage(tc.used, 5*time.Hour, back, "2")
			f.credits = resetCredits(now.Add(tc.expires))
			out := f.restore(t, contract.RestoreScheduled)
			if out.Restored != tc.spend || (f.consumes == 1) != tc.spend {
				t.Fatal(out, f.consumes)
			}
			if !f.state.expiryNext["a"].Equal(now.Add(tc.next)) {
				t.Fatal("next", f.state.expiryNext["a"].Sub(now))
			}
			if len(f.state.spent) != 0 {
				t.Fatal("expiring use wrote weekly record")
			}
			n := f.reads
			f.clock.add(tc.next - time.Second)
			f.restore(t, contract.RestoreScheduled)
			if f.reads != n {
				t.Fatal("expiry throttle bypassed")
			}
		})
	}
}

func TestResetExpiringReadFailuresAndIntervals(t *testing.T) {
	for _, tc := range []struct {
		name, credits, count string
		status               int
		prior                time.Duration
		next                 time.Duration
		fail                 bool
	}{
		{"usage fails no prior", `{}`, "1", 502, 0, 30 * time.Minute, true},
		{"usage fails far prior", `{}`, "1", 502, 80 * time.Minute, 20 * time.Minute, true},
		{"usage fails near prior", `{}`, "1", 502, 40 * time.Minute, 5 * time.Minute, true},
		{"no count", `{}`, "0", 200, 0, 6 * time.Hour, false},
		{"no expiring credit", `{"credits":[{"id":"x","status":"available"}]}`, "1", 200, 0, 6 * time.Hour, false},
		{"invalid expiry", `{"credits":[{"id":"x","status":"available","expires_at":"invalid"}]}`, "1", 200, 0, 6 * time.Hour, false},
		{"no available credit", `{"credits":[{"id":"x","status":"redeemed","expires_at":"2027-01-01T00:00:00Z"}]}`, "1", 200, 0, 6 * time.Hour, false},
		{"list malformed", `oops`, "1", 200, 0, 6 * time.Hour, false},
		{"list HTTP", `{}`, "1", 200, 0, 6 * time.Hour, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResetFixture(t)
			now := f.clock.now()
			f.usage = resetUsage(40, resetWeek, now.Add(3*24*time.Hour), tc.count)
			f.usageStatus = tc.status
			f.credits = tc.credits
			if tc.name == "list HTTP" {
				f.listStatus = 503
			}
			if tc.prior != 0 {
				f.state.until["a"] = now.Add(tc.prior)
			}
			out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreScheduled)
			if out.Restored || (err != nil) != tc.fail || f.consumes != 0 {
				t.Fatal(out, err)
			}
			if !f.state.expiryNext["a"].Equal(now.Add(tc.next)) {
				t.Fatal("next", f.state.expiryNext["a"].Sub(now))
			}
			if tc.count == "0" && f.lists != 0 {
				t.Fatal("read list with no credits")
			}
		})
	}
}

func TestResetExpiringLockedRecheck(t *testing.T) {
	for _, tc := range []struct {
		name          string
		used          float64
		count         string
		back, expires time.Duration
		fail          bool
	}{
		{"still due", 40, "1", time.Hour, 20 * time.Minute, false},
		{"fresh meanwhile", 0, "1", time.Hour, 20 * time.Minute, false},
		{"none held", 40, "0", time.Hour, 20 * time.Minute, false},
		{"expired meanwhile", 40, "1", time.Hour, -time.Minute, false},
		{"no longer due", 40, "1", time.Hour, 2 * time.Hour, false},
		{"reread fails", 40, "1", time.Hour, 20 * time.Minute, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResetFixture(t)
			now := f.clock.now()
			f.usageAt = func(n int) (int, string) {
				if n == 1 {
					return 200, f.usage
				}
				if tc.fail {
					return 502, `{}`
				}
				f.credits = resetCredits(now.Add(tc.expires))
				return 200, resetUsage(tc.used, 5*time.Hour, now.Add(tc.back), tc.count)
			}
			out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreScheduled)
			want := tc.name == "still due"
			if out.Restored != want || (f.consumes == 1) != want || (err != nil) != tc.fail || f.reads < 2 {
				t.Fatal(out, err, f.reads, f.consumes)
			}
		})
	}
}

func TestResetExpiringIndependentOfWeeklyRecord(t *testing.T) {
	f := newResetFixture(t)
	now := f.clock.now()
	f.state.spent["a"] = resetSpent{At: now.Add(-time.Hour), Until: now.Add(resetWeek), Result: contract.RestoreResult{Restored: true}}
	f.state.blockedUntil = now.Add(resetWeek)
	if !f.restore(t, contract.RestoreScheduled).Restored || f.consumes != 1 {
		t.Fatal("weekly records blocked expiring use")
	}
	if !f.state.spent["a"].At.Equal(now.Add(-time.Hour)) {
		t.Fatal("expiring changed weekly record")
	}
	if len(f.state.uses) != 1 || f.state.uses[0].Reason != "expiring" {
		t.Fatal("missing expiry history")
	}
}

func TestResetExpiringFailuresAreThrottled(t *testing.T) {
	for _, status := range []int{200, 503} {
		f := newResetFixture(t)
		f.consumeStatus = status
		f.answer = `{"code":"nothing_to_reset"}`
		out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreScheduled)
		if out.Restored || (err != nil) != (status == 503) || f.consumes != 1 {
			t.Fatal(out, err)
		}
		if !f.state.expiryNext["a"].Equal(f.clock.now().Add(5 * time.Minute)) {
			t.Fatal("expiry failure throttle")
		}
	}
}

func TestResetBlockedLatestAndUnknownReset(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	q := contract.QuotaSignal{Windows: []contract.QuotaWindow{{Used: 100, Resets: now.Add(time.Hour)}, {Used: 100, Resets: now.Add(3 * time.Hour)}}}
	blocked, back := resetBlocked(q, now)
	if !blocked || !back.Equal(now.Add(3*time.Hour)) {
		t.Fatal(blocked, back)
	}
	q.Windows = append(q.Windows, contract.QuotaWindow{Used: 100})
	blocked, back = resetBlocked(q, now)
	if !blocked || !back.IsZero() {
		t.Fatal("unknown reset not preserved")
	}
}

func TestResetProcessStateAcrossReplacement(t *testing.T) {
	f := newResetFixture(t)
	old := resetProcess
	resetProcess = f.state
	t.Cleanup(func() { resetProcess = old })
	f.a.resets = nil
	first := f.restore(t, contract.RestoreNoCandidate)
	if !first.Restored {
		t.Fatal("first inquiry")
	}
	replacement := &adapter{client: f.a.client, resetClient: f.a.resetClient, tokens: f.a.tokens}
	if replacement.resetState() != f.state {
		t.Fatal("instance replaced process state")
	}
	f.clock.add(11 * time.Minute)
	if out, err := replacement.RestoreQuota(t.Context(), f.acct, contract.RestoreNoCandidate); err != nil || out.Restored || f.consumes != 1 {
		t.Fatal(out, err)
	}
	f.state.expiryNext["a"] = f.clock.now().Add(2 * time.Hour)
	n := f.reads
	if _, err := replacement.RestoreQuota(t.Context(), f.acct, contract.RestoreScheduled); err != nil || f.reads != n {
		t.Fatal("replacement reset expiry clock", err)
	}
}

func TestResetSharedMutexBetweenAccountsAndCauses(t *testing.T) {
	f := newResetFixture(t)
	f.state.mu.Lock()
	var wg sync.WaitGroup
	started := make(chan struct{}, 2)
	var once sync.Once
	f.state.now = func() time.Time { once.Do(func() { started <- struct{}{} }); return f.clock.now() }
	ctx, cancel := context.WithCancel(t.Context())
	results := make(chan error, 2)
	for _, cause := range []contract.RestoreCause{contract.RestoreNoCandidate, contract.RestoreScheduled} {
		wg.Go(func() { _, err := f.a.RestoreQuota(ctx, f.acct, cause); results <- err })
	}
	<-started
	cancel()
	f.state.mu.Unlock()
	wg.Wait()
	for range 2 {
		if err := <-results; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if f.consumes != 0 {
		t.Fatal("cancelled waiter consumed")
	}
}

func TestResetWeeklyConsumeBetweenExpiryInspections(t *testing.T) {
	f := newResetFixture(t)
	listSeen, releaseList := make(chan struct{}), make(chan struct{})
	base := f.a.resetClient.Transport
	var first atomic.Bool
	f.a.resetClient.Transport = resetTransportFunc(func(r *http.Request) (*http.Response, error) {
		res, err := base.RoundTrip(r)
		if strings.HasSuffix(r.URL.Path, "/rate-limit-reset-credits") && first.CompareAndSwap(false, true) {
			close(listSeen)
			<-releaseList
		}
		if err != nil {
			return res, fmt.Errorf("test reset transport: %w", err)
		}
		return res, nil
	})
	f.usageAt = func(int) (int, string) {
		if f.consumes > 0 {
			return 200, resetUsage(0, resetWeek, f.clock.now().Add(48*time.Hour), "1")
		}
		return 200, f.usage
	}
	done := make(chan contract.RestoreResult, 1)
	errs := make(chan error, 1)
	go func() {
		out, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreScheduled)
		done <- out
		errs <- err
	}()
	<-listSeen

	other := &adapter{client: f.a.client, resetClient: f.a.resetClient, tokens: f.a.tokens, resets: f.state}
	out, err := other.RestoreQuota(t.Context(), f.acct, contract.RestoreNoCandidate)
	close(releaseList)
	scheduled := <-done
	if scheduledErr := <-errs; scheduledErr != nil || err != nil || !out.Restored || scheduled.Restored || f.consumes != 1 {
		t.Fatal(out, scheduled, err, scheduledErr, f.consumes)
	}
}

func TestResetAllAccountsSerializeConsumes(t *testing.T) {
	f := newResetFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	base := f.a.resetClient.Transport
	var first atomic.Bool
	var active, most atomic.Int32
	f.a.resetClient.Transport = resetTransportFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/consume") {
			n := active.Add(1)
			if n > most.Load() {
				most.Store(n)
			}
			defer active.Add(-1)
			if first.CompareAndSwap(false, true) {
				close(entered)
				<-release
			}
		}
		return base.RoundTrip(r)
	})
	errs := make(chan error, 2)
	go func() { _, err := f.a.RestoreQuota(t.Context(), f.acct, contract.RestoreNoCandidate); errs <- err }()
	<-entered
	second := f.acct
	second.ID = "b"
	go func() { _, err := f.a.RestoreQuota(t.Context(), second, contract.RestoreNoCandidate); errs <- err }()
	close(release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if f.consumes != 2 || most.Load() != 1 {
		t.Fatal("accounts did not share consume lock", f.consumes, most.Load())
	}
}
