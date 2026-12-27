package engine

import (
	"math/rand/v2"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func backoff(base, limit time.Duration, n int) time.Duration {
	d := min(base, limit)
	for i := 1; i < n && d < limit; i++ {
		d = min(2*d, limit)
	}
	jitter := 0.8 + 0.4*rand.Float64() //nolint:gosec
	return min(time.Duration(float64(d)*jitter), limit)
}

func (c *run) roundWait(v roundView, hint time.Duration, now time.Time) (wait time.Duration, comes bool) {
	if len(v.cands) == 0 && v.back.IsZero() && !v.shut {
		return 0, false
	}
	n := c.led.nonPushback
	if c.direct() {
		n = c.led.counted
	}
	wait = backoff(c.own.policy.BackoffBase, c.own.policy.BackoffMax, n)
	if len(v.cands) == 0 && !v.back.IsZero() && !v.shut {
		if cool := v.back.Sub(now); cool > max(wait, hint) {
			return jitteredCooldownWait(cool, c.own.policy.RoundWaitMax), true
		}
	}
	return max(wait, hint), true
}

const cooldownJitterCap = 2 * time.Second

func jitteredCooldownWait(wait, limit time.Duration) time.Duration {
	spread := min(wait/4, cooldownJitterCap, limit-wait)
	if spread <= 0 {
		return wait
	}
	return wait + rand.N(spread) //nolint:gosec
}

func (c *run) pause(d time.Duration) hook.Verdict {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-c.scope.Ctx().Done():
	}
	if v, stopped := c.stopped(); stopped {
		return v
	}
	return hook.Verdict{Kind: hook.VerdictOK}
}
