package engine

import (
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

const (
	stallWindow = 300 * time.Second

	stallSlack = 50 * time.Millisecond
)

type progress struct {
	mu sync.Mutex
	at map[string]map[string]success
}

type success struct {
	adapter string
	at      time.Time
}

func (p *progress) mark(model, id, adapter string, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.at == nil {
		p.at = map[string]map[string]success{}
	}
	if p.at[model] == nil {
		p.at[model] = map[string]success{}
	}
	p.at[model][id] = success{adapter: adapter, at: now}
}

func (p *progress) since(model string, scope *account.Scope, now time.Time) (d time.Duration, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var last time.Time
	for id, s := range p.at[model] {
		if scope.Admits(id, s.adapter) && (!ok || s.at.After(last)) {
			last, ok = s.at, true
		}
	}
	if !ok {
		return 0, false
	}
	return now.Sub(last), true
}

func (l *ledger) unproductive(now time.Time) time.Duration {
	return now.Sub(l.start) - l.productive
}

func (c *run) stall(now time.Time) (v hook.Verdict, stalled bool) {
	waited := c.led.unproductive(now)
	if waited <= c.own.policy.StallWindow {
		return hook.Verdict{}, false
	}
	idle, succeeded := c.e.progress.since(c.modelKey, c.pool, now)
	if succeeded && idle <= c.own.policy.StallWindow {
		return hook.Verdict{}, false
	}
	attrs := []any{"call", c.id, "model", c.model, "policy", c.own.policyName, "unproductive_wait", waited}
	if succeeded {
		attrs = append(attrs, "since_last_success", idle)
	} else {
		attrs = append(attrs, "since_last_success", "never")
	}
	c.e.count(EventStalled)
	c.e.log.Warn("the call is given up as stalled: it has waited past the stall window and no call for its model has succeeded in it", attrs...)
	c.scope.StopStalled()
	v, _ = c.stopped()
	return v, true
}

func (c *run) held(d time.Duration, now time.Time) time.Duration {
	if left := c.own.policy.StallWindow - c.led.unproductive(now); left >= 0 {
		return min(d, left+stallSlack)
	}
	return d
}
