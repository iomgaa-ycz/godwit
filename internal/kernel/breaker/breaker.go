package breaker

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	DefaultThreshold = 5

	cooldown = 60 * time.Second

	maxCooldown = 300 * time.Second

	exhaustedCooldown = 15 * time.Second

	probeLease = 240 * time.Second

	halfWindow = 30 * time.Second

	minSamples = 10
	failRate   = 0.6

	healthAlpha   = 0.2
	initialHealth = 1.0
)

const (
	EventOpened = "breaker_opened"

	EventHalfOpen = "breaker_half_open"

	EventClosed = "breaker_closed"

	EventProbeReturned = "breaker_probe_returned"

	EventProbeAdvanced = "breaker_probe_advanced"

	EventManuallyReset = "breaker_manually_reset"

	EventWriteAccountChanged = "breaker_write_account_changed"

	EventWriteSuperseded = "breaker_write_superseded"
)

type note struct {
	level  slog.Level
	event  string
	msg    string
	attrs  []any
	change *contract.Record
}

type Ticket struct {
	Probe bool

	Epoch uint64

	id     string
	gen    uint64
	holder string
	early  bool
}

type OpenAccount struct {
	ID         string
	Generation uint64
	Until      time.Time
}

type Table struct {
	log   *slog.Logger
	count func(event string)

	mu    sync.Mutex
	gates map[string]*gate
	next  func() uint64
}

func New(log *slog.Logger, count func(event string)) (*Table, error) {
	if log == nil || count == nil {
		return nil, errors.New("breaker table needs a logger and a counter")
	}
	return &Table{log: log, count: count, gates: map[string]*gate{}}, nil
}

func (t *Table) emit(n *note) {
	if n == nil || n.event == "" {
		return
	}
	t.count(n.event)
	t.log.Log(context.Background(), n.level, n.msg, n.attrs...)
}

func (t *Table) Look(id string, gen uint64, now time.Time) (shut bool, until time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	g, ok := t.gates[id]
	if !ok || g.gen != gen {
		return false, time.Time{}
	}
	switch {
	case g.state == Open && now.Before(g.until):
		return true, g.until
	case g.state == HalfOpen && now.Before(g.probeExpires):
		return true, time.Time{}
	}
	return false, time.Time{}
}

func (t *Table) AdvanceProbes(seen []OpenAccount, now time.Time) (moved bool) {
	for _, a := range seen {
		until, n := t.advance(a, now)
		t.emit(n)
		moved = moved || !until.Equal(a.Until)
	}
	return moved
}

func (t *Table) advance(a OpenAccount, now time.Time) (until time.Time, n *note) {
	t.mu.Lock()
	defer t.mu.Unlock()
	g, ok := t.gates[a.ID]
	if !ok || g.gen != a.Generation {
		return time.Time{}, nil
	}
	n = g.advance(a.ID, now)
	return g.until, n
}

func (t *Table) Reset(id string, gen uint64, now time.Time) (reset bool, current *Status) {
	reset, current, n := t.reset(id, gen, now)
	t.emit(n)
	return reset, current
}

func (t *Table) reset(id string, gen uint64, now time.Time) (reset bool, current *Status, n *note) {
	t.mu.Lock()
	defer t.mu.Unlock()
	g, ok := t.gates[id]
	if !ok || g.gen != gen {
		return false, nil, nil
	}
	reset, n = g.reset(id, now)
	s := g.status(id, now)
	return reset, &s, n
}

func (t *Table) Enter(id string, gen uint64, now time.Time, holder string) (*Ticket, time.Time) {
	tk, until, _ := t.EnterChanges(id, gen, now, holder, false)
	return tk, until
}

func (t *Table) EnterChanges(id string, gen uint64, now time.Time, holder string, collect ...bool) (*Ticket, time.Time, *contract.Record) {
	tk, until, n := t.enter(id, gen, now, holder, len(collect) == 0 || collect[0])
	t.emit(n)
	if n != nil {
		return tk, until, n.change
	}
	return tk, until, nil
}

func (t *Table) enter(id string, gen uint64, now time.Time, holder string, collect bool) (ticket *Ticket, until time.Time, n *note) {
	t.mu.Lock()
	defer t.mu.Unlock()
	defer func() {
		if collect {
			t.stamp(id, gen, n)
		}
	}()
	g, ok := t.gates[id]
	switch {
	case !ok || g.gen < gen:
		g = newGate(gen)
		t.gates[id] = g
	case g.gen > gen:
		return &Ticket{id: id, gen: gen, holder: holder}, time.Time{}, nil
	}
	switch g.state {
	case Open:
		if now.Before(g.until) {
			return nil, g.until, nil
		}
		tk, n := g.grant(id, holder, now, g.probeReason(now))
		return tk, time.Time{}, n
	case HalfOpen:
		if now.Before(g.probeExpires) {
			return nil, time.Time{}, nil
		}
		tk, n := g.grant(id, holder, now, reasonLease)
		return tk, time.Time{}, n
	}
	return &Ticket{Epoch: g.epoch, id: id, gen: g.gen, holder: holder}, time.Time{}, nil
}

func (t *Table) Write(tk *Ticket, now time.Time, o Outcome, threshold int) {
	t.WriteChanges(tk, now, o, threshold, false)
}

func (t *Table) WriteChanges(tk *Ticket, now time.Time, o Outcome, threshold int, collect ...bool) *contract.Record {
	r := ruleOf(o)
	if r.effect == effNone && r.health == feedNone && !tk.Probe {
		return nil
	}
	n := t.write(tk, now, r, threshold, len(collect) == 0 || collect[0])
	t.emit(n)
	if n != nil {
		return n.change
	}
	return nil
}

func (t *Table) write(tk *Ticket, now time.Time, r rule, threshold int, collect bool) (n *note) {
	t.mu.Lock()
	defer t.mu.Unlock()
	defer func() {
		if collect {
			t.stamp(tk.id, tk.gen, n)
		}
	}()
	g, ok := t.gates[tk.id]
	if !ok || g.gen != tk.gen {
		return dropped(tk, EventWriteAccountChanged, "its account was removed or changed while the attempt was in flight")
	}
	g.feed(r.health)
	if tk.Epoch != g.epoch {
		return dropped(tk, EventWriteSuperseded, "the breaker opened again while the attempt was in flight")
	}
	if tk.Probe && (g.state != HalfOpen || g.probeHolder != tk.holder) {
		return dropped(tk, EventWriteSuperseded, "the attempt no longer holds the probe")
	}
	return g.record(tk, now, r.effect, threshold)
}

func dropped(tk *Ticket, event, why string) *note {
	return &note{
		level: slog.LevelInfo, event: event,
		msg:   "an attempt's result is dropped by the breaker: " + why,
		attrs: []any{"account", tk.id, "probe", tk.Probe, "epoch", tk.Epoch},
	}
}

func (t *Table) Health(id string, gen uint64) float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if g, ok := t.gates[id]; ok && g.gen == gen {
		return g.health
	}
	return initialHealth
}

func (t *Table) Retain(ids []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	keep := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		keep[id] = struct{}{}
	}
	maps.DeleteFunc(t.gates, func(id string, _ *gate) bool {
		_, ok := keep[id]
		return !ok
	})
}

type Status struct {
	ID         string
	Generation uint64
	State      State

	Until      time.Time
	LeaseUntil time.Time

	Consecutive int
	Samples     int
	Failures    int

	Epoch        uint64
	ReopenStreak int
	Health       float64
}

func (s Status) FailureRate() float64 {
	if s.Samples == 0 {
		return 0
	}
	return float64(s.Failures) / float64(s.Samples)
}

func (t *Table) Snapshot(now time.Time) []Status {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Status, 0, len(t.gates))
	for id, g := range t.gates {
		out = append(out, g.status(id, now))
	}
	slices.SortFunc(out, func(a, b Status) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

var fallbackOrder atomic.Uint64

func (t *Table) SetOrder(next func() uint64) { t.mu.Lock(); defer t.mu.Unlock(); t.next = next }

func (t *Table) stamp(id string, gen uint64, n *note) {
	if n == nil {
		return
	}
	tr := map[string]contract.Transition{EventOpened: contract.TransitionBreakerOpened, EventHalfOpen: contract.TransitionBreakerHalfOpen, EventClosed: contract.TransitionBreakerClosed, EventProbeReturned: contract.TransitionBreakerProbeReturned}[n.event]
	if tr == "" {
		return
	}
	g := t.gates[id]
	if g == nil || g.gen != gen {
		return
	}
	next := t.next
	if next == nil {
		next = func() uint64 { return fallbackOrder.Add(1) }
	}
	reason := reasonProbeNoResult
	for i := 0; i+1 < len(n.attrs); i += 2 {
		if n.attrs[i] == "reason" {
			reason, _ = n.attrs[i+1].(string)
		}
	}
	until := g.until
	if g.state == HalfOpen {
		until = g.probeExpires
	}
	if g.state == Closed {
		until = time.Time{}
	}
	n.change = &contract.Record{
		Kind: contract.RecordAccountChange, At: time.Now(), AccountID: id,
		AccountChange: &contract.AccountChange{Transition: tr, Order: next(), Until: until, Reason: reason, Generation: gen},
	}
}
