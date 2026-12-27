package engine

import (
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestBackoff(t *testing.T) {
	const base, limit = 2 * time.Second, 30 * time.Second
	for _, tc := range []struct {
		n        int
		low, top time.Duration
	}{
		{0, 1600 * time.Millisecond, 2400 * time.Millisecond},
		{1, 1600 * time.Millisecond, 2400 * time.Millisecond},
		{2, 3200 * time.Millisecond, 4800 * time.Millisecond},
		{4, 12800 * time.Millisecond, 19200 * time.Millisecond},
		{5, 24 * time.Second, limit},
		{200, 24 * time.Second, limit},
	} {
		for range 500 {
			if got := backoff(base, limit, tc.n); got < tc.low || got > tc.top {
				t.Fatalf("backoff after %d failures is %v, want %v to %v", tc.n, got, tc.low, tc.top)
			}
		}
	}

	var low, high bool
	for range 500 {
		got := backoff(base, limit, 1)
		low = low || got < 1800*time.Millisecond
		high = high || got > 2200*time.Millisecond
	}
	if !low || !high {
		t.Fatalf("the backoff has no jitter of 0.8 to 1.2: under 1.8 seconds %t, over 2.2 %t", low, high)
	}

	for range 500 {
		if got := backoff(time.Second, time.Second, 3); got < 800*time.Millisecond || got > time.Second {
			t.Fatalf("flat backoff is %v, want 0.8 to 1 second", got)
		}
	}
	if got := backoff(0, 0, 3); got != 0 {
		t.Fatalf("backoff of a kind with none is %v", got)
	}
}

func firstWaits(t *testing.T, n int, fail func() error) []time.Duration {
	t.Helper()
	var waits []time.Duration
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, scripted(&l, func(i int, _ string) error {
			if i%2 == 1 {
				return fail()
			}
			return nil
		}))
		defer f.stop()
		for range n {
			f.serve(false)
		}
		for i, gap := range l.gaps() {
			if i%2 == 0 {
				waits = append(waits, gap)
			}
		}
	})
	return waits
}

func TestCooldownWaitJitter(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cool       time.Duration
		low, under time.Duration
	}{
		{"a quarter is under the cap", 4 * time.Second, 4 * time.Second, 5 * time.Second},
		{"a quarter is the cap of 2 seconds", 8 * time.Second, 8 * time.Second, 10 * time.Second},
		{"a quarter is over the cap", 20 * time.Second, 20 * time.Second, 22 * time.Second},
		{"the room under the limit is the smallest", 29 * time.Second, 29 * time.Second, 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			waits := firstWaits(t, 200, func() error { return pushedFor(tc.cool) })
			if len(waits) != 200 {
				t.Fatalf("%d waits, want 200", len(waits))
			}
			for _, w := range waits {
				if w < tc.low || w >= tc.under {
					t.Fatalf("a wait of %v, want %v to under %v", w, tc.low, tc.under)
				}
			}
			if spread := slices.Max(waits) - slices.Min(waits); spread <= (tc.under-tc.low)/2 {
				t.Fatalf("the waits spread over %v only, want a jitter over the range of %v", spread, tc.under-tc.low)
			}
		})
	}

	t.Run("a Retry-After has none", func(t *testing.T) {
		for _, w := range firstWaits(t, 20, func() error {
			return &contract.Failure{Category: contract.Transient, Status: 503, RetryAfter: 8 * time.Second}
		}) {
			if w != 8*time.Second {
				t.Fatalf("a wait of %v, want 8 seconds as the upstream said", w)
			}
		}
	})
}

func TestCooldownJitterIsNotOnTheHint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, func(f *fx) { f.kind.roundWaitMax = 120 * time.Second }, scripted(&l, func(n int, _ string) error {
			if n == 1 {
				return &contract.Failure{Category: contract.Transient, Status: 503, RetryAfter: 70 * time.Second}
			}
			return nil
		}))
		defer f.stop()
		for i := range breaker.DefaultThreshold - 1 {
			tk, _ := f.eng.breakers.Enter("a1", 1, time.Now(), "t/"+string(rune('a'+i)))
			f.eng.breakers.Write(tk, time.Now(), breaker.Failure, breaker.DefaultThreshold)
		}
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		if gaps := l.gaps(); len(gaps) != 1 || gaps[0] != 70*time.Second {
			t.Fatalf("the wait was %v, want the hint's 70 seconds to the nanosecond", gaps)
		}
	})
}

func TestCooldownJitterLeavesTheRetryAfterOfAKindThatNeverWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, cooldownLimit(0), scripted(&l, func(int, string) error { return pushedFor(8 * time.Second) }))
		defer f.stop()
		f.wantExhausted(f.serve(false), 8*time.Second)
	})
}
