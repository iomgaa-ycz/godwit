package hook

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const closingTimeout = 5 * time.Second

const (
	EventEndTwice = "end_twice"

	EventSessionMisuse = "session_misuse"

	EventNoUsage = "success_no_usage"
)

type MeterSession struct {
	g      *Guard
	scope  *CallScope
	meters []Part[contract.Meter]
	call   *contract.Call

	mu       sync.Mutex
	reserved int

	reservedOnce   bool
	reserveVerdict Verdict
	recorded       bool
	hit            bool
	hitUsage       contract.Usage
	ended          bool

	selfEnded bool
}

func (g *Guard) NewMeterSession(scope *CallScope, meters []Part[contract.Meter], call *contract.Call) *MeterSession {
	return &MeterSession{g: g, scope: scope, meters: meters, call: call}
}

func (m *MeterSession) Reserve() Verdict {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reservedOnce || m.hit || m.ended {
		m.misuse("reserved twice, or after a cache hit or the end")
		if m.reservedOnce {
			return m.reserveVerdict
		}
		return Verdict{Kind: VerdictOK}
	}
	ran, v := runPre(m.meters, func(p Part[contract.Meter]) Verdict {
		site := Site{Method: MeterReserve, PluginID: p.PluginID}
		err := m.g.Invoke(site, func() error { return p.Impl.Reserve(m.scope.Ctx(), m.call) })
		return m.g.Read(site, m.scope.Stop(), err)
	})
	m.reserved, m.reservedOnce, m.reserveVerdict = ran, true, v
	if v.Kind != VerdictOK {
		runPost(m.meters, ran, m.refund)
		m.ended, m.selfEnded = true, true
	}
	return v
}

func (m *MeterSession) Record(try *contract.Attempt, u contract.Usage) {
	if !contract.Counted(u) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ended || m.hit {
		m.misuse("usage recorded after the session ended or on a cache hit")
		return
	}
	if !m.reservedOnce {

		m.misuse("usage recorded before the reservation")
		return
	}
	m.recorded = true
	for _, p := range m.meters[:m.reserved] {
		m.closing(MeterRecord, p, func(ctx context.Context) error {
			return p.Impl.Record(ctx, m.call, try, u)
		})
	}
}

func (m *MeterSession) CacheHit(cached contract.Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reservedOnce || m.ended {
		m.misuse("cache hit marked after a reservation or the end")
		return
	}
	m.hit, m.hitUsage = true, maps.Clone(cached)
}

func (m *MeterSession) End(outcome contract.OutcomeKind) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ended {
		if !m.selfEnded {
			m.g.Count(Key{Slot: SlotMeter, Event: EventEndTwice})
			m.g.log.Error("meter session ended twice; the second end does nothing", "call", m.call.ID)
		}
		return
	}
	m.ended = true
	if m.hit {
		runPost(m.meters, len(m.meters), func(p Part[contract.Meter]) {
			m.settle(p, contract.Settlement{Outcome: outcome, CacheHit: true, CachedUsage: maps.Clone(m.hitUsage)})
		})
		return
	}
	if !m.recorded && outcome == contract.OutcomeSuccess {
		m.g.Count(Key{Slot: SlotMeter, Event: EventNoUsage})
		m.g.log.Warn("successful call with no usage; is an upstream adapter's usage switch off?",
			"call", m.call.ID)
	}
	settles := m.recorded || outcome == contract.OutcomeSuccess
	runPost(m.meters, m.reserved, func(p Part[contract.Meter]) {
		if settles {
			m.settle(p, contract.Settlement{Outcome: outcome})
		} else {
			m.refund(p)
		}
	})
}

func (m *MeterSession) settle(p Part[contract.Meter], s contract.Settlement) {
	m.closing(MeterSettle, p, func(ctx context.Context) error { return p.Impl.Settle(ctx, m.call, s) })
}

func (m *MeterSession) refund(p Part[contract.Meter]) {
	m.closing(MeterRefund, p, func(ctx context.Context) error { return p.Impl.Refund(ctx, m.call) })
}

func (m *MeterSession) closing(method Method, p Part[contract.Meter], f func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(m.scope.Request()), closingTimeout)
	defer cancel()
	site := Site{Method: method, PluginID: p.PluginID}
	m.g.Read(site, Stop{}, m.g.Invoke(site, func() error { return f(ctx) }))
}

func (m *MeterSession) misuse(what string) {
	m.g.Count(Key{Slot: SlotMeter, Event: EventSessionMisuse})
	m.g.log.Error("meter session misused by the call engine", "what", what, "call", m.call.ID)
}
