package breaker

import (
	"log/slog"
	"time"
)

type State uint8

const (
	Closed State = iota

	Open

	HalfOpen
)

const (
	reasonConsecutive = "consecutive_failures"
	reasonFailureRate = "failure_rate"
	reasonProbeFailed = "probe_failed"
	reasonCooldown    = "cooldown_over"
	reasonLease       = "probe_lease_expired"
	reasonProbeOK     = "probe_succeeded"

	reasonProbeNoResult = "probe_no_result"
)

type gate struct {
	gen   uint64
	state State

	fails int

	epoch uint64

	until time.Time

	probeHolder  string
	probeExpires time.Time

	winID          int64
	a0, f0, a1, f1 int

	streak      int
	closedSince time.Time
	health      float64
}

func newGate(gen uint64) *gate {
	return &gate{gen: gen, winID: -1, health: initialHealth}
}

func (g *gate) rotate(now time.Time) {
	wid := now.Unix() / int64(halfWindow/time.Second)
	if wid >= g.winID-1 && wid <= g.winID {
		return
	}
	if wid == g.winID+1 {
		g.a1, g.f1 = g.a0, g.f0
	} else {
		g.a1, g.f1 = 0, 0
	}
	g.a0, g.f0 = 0, 0
	g.winID = wid
}

func (g *gate) add(now time.Time, failed bool) {
	g.rotate(now)
	g.a0++
	if failed {
		g.f0++
	}
}

func (g *gate) rate(now time.Time) (attempts, failures int) {
	g.rotate(now)
	return g.a0 + g.a1, g.f0 + g.f1
}

func (g *gate) evidentlyHealthy(now time.Time) bool {
	n, f := g.rate(now)
	return n >= minSamples && float64(f)/float64(n) < failRate
}

func (g *gate) rateOpen(now time.Time) bool {
	n, f := g.rate(now)
	return n >= minSamples && float64(f)/float64(n) >= failRate
}

func (g *gate) cooldownEff() time.Duration {
	d := cooldown
	for i := 1; i < g.streak && d < maxCooldown; i++ {
		d *= 2
	}
	return min(d, maxCooldown)
}

func (g *gate) open(id string, now time.Time, bump bool, threshold int, reason string) *note {
	if bump {
		g.streak++
	}
	g.state = Open
	g.epoch++
	d := g.cooldownEff()
	g.until = now.Add(d)
	g.fails = max(g.fails, threshold)
	g.probeHolder, g.probeExpires = "", time.Time{}
	g.closedSince = time.Time{}
	return &note{
		level: slog.LevelWarn, event: EventOpened,
		msg: "breaker opened: the account takes no attempts until the cooldown ends",
		attrs: []any{
			"account", id, "reason", reason, "epoch", g.epoch, "cooldown", d, "until", g.until,
			"reopen_streak", g.streak, "consecutive_failures", g.fails,
		},
	}
}

func (g *gate) grant(id, holder string, now time.Time, reason string) (*Ticket, *note) {
	g.state = HalfOpen
	g.probeHolder, g.probeExpires = holder, now.Add(probeLease)
	return &Ticket{Probe: true, Epoch: g.epoch, id: id, gen: g.gen, holder: holder}, &note{
		level: slog.LevelInfo, event: EventHalfOpen,
		msg:   "breaker half open: one probe attempt may go to the account",
		attrs: []any{"account", id, "reason", reason, "epoch", g.epoch, "probe_until", g.probeExpires},
	}
}

func (g *gate) giveBack(now time.Time) {
	g.state = Open
	g.until = now
	g.probeHolder, g.probeExpires = "", time.Time{}
}

func (g *gate) feed(f feed) {
	switch f {
	case feedGood:
		g.health += healthAlpha * (1 - g.health)
	case feedBad:
		g.health += healthAlpha * (0 - g.health)
	}
}

func (g *gate) record(tk *Ticket, now time.Time, e effect, threshold int) *note {
	switch e {
	case effNone:
		if tk.Probe {
			g.giveBack(now)
			return &note{
				level: slog.LevelInfo, event: EventProbeReturned,
				msg: "breaker returned to open: the probe attempt had no result",
				attrs: []any{
					"account", tk.id, "reason", reasonProbeNoResult, "epoch", g.epoch,
				},
			}
		}
	case effAnswered, effSuccess:
		if e == effSuccess {
			g.add(now, false)
		}

		if g.streak > 0 && !g.closedSince.IsZero() && now.Sub(g.closedSince) >= 2*g.cooldownEff() {
			g.streak = 0
		}
		g.fails = 0
		if tk.Probe {
			g.state = Closed
			g.closedSince = now
			g.probeHolder, g.probeExpires = "", time.Time{}
			return &note{
				level: slog.LevelInfo, event: EventClosed,
				msg:   "breaker closed: the probe attempt succeeded",
				attrs: []any{"account", tk.id, "reason", reasonProbeOK, "epoch", g.epoch, "reopen_streak", g.streak},
			}
		}
	case effFailure:
		if tk.Probe {
			return g.open(tk.id, now, true, threshold, reasonProbeFailed)
		}
		g.add(now, true)
		g.fails++

		switch {
		case g.rateOpen(now):
			return g.open(tk.id, now, true, threshold, reasonFailureRate)
		case g.fails >= threshold && !g.evidentlyHealthy(now):
			return g.open(tk.id, now, false, threshold, reasonConsecutive)
		}
	}
	return nil
}
