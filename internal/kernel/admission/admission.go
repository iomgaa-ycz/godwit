package admission

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"
)

type Reason string

const (
	ReasonQueueFull Reason = "queue_full"

	ReasonQueueWait Reason = "queue_wait"

	ReasonRPM Reason = "rpm"

	ReasonRemoved Reason = "removed"
)

const retryShortly = time.Second

type Rejected struct {
	Account string
	Reason  Reason

	RetryAfter time.Duration

	DeadlineLeft time.Duration
}

func (e *Rejected) Error() string {
	return fmt.Sprintf("account %s not admitted (%s); retry after %s", e.Account, e.Reason, e.RetryAfter)
}

func ended(ctx context.Context, id string) error {
	return fmt.Errorf("account %s: waiting for admission: %w", id, ctx.Err())
}

type Table struct {
	mu     sync.Mutex
	lanes  map[string]*lane
	sends  map[string][]time.Time
	active map[string]int
	limits map[string]Limits
}

func New() *Table {
	return &Table{lanes: map[string]*lane{}, sends: map[string][]time.Time{}, active: map[string]int{}}
}

type Permit struct {
	t  *Table
	id string
	ln *lane
	at time.Time

	slotBack, placeBack bool
	active              bool
}

func (p *Permit) Release() {
	if p == nil {
		return
	}
	p.t.mu.Lock()
	defer p.t.mu.Unlock()
	p.giveSlotBack()
}

func (p *Permit) Withdraw() {
	if p == nil {
		return
	}
	p.t.mu.Lock()
	defer p.t.mu.Unlock()
	if !p.placeBack && !p.at.IsZero() {
		p.placeBack = true
		p.t.unreserve(p.id, p.at)
	}
	p.giveSlotBack()
}

func (p *Permit) giveSlotBack() {
	if p.active {
		p.active = false
		p.t.active[p.id]--
		if p.t.active[p.id] == 0 {
			delete(p.t.active, p.id)
		}
	}
	if p.slotBack || p.ln == nil {
		return
	}
	p.slotBack = true
	p.t.free(p.id, p.ln)
}

func (t *Table) Admit(ctx context.Context, id string, lim Limits, timings ...*Timing) (*Permit, error) {
	p, _, _, err := t.AdmitAny(ctx, []Want{{ID: id, Limits: lim}}, 1, timings...)
	return p, err
}

type Want struct {
	ID     string
	Limits Limits
}

func (t *Table) AdmitAny(ctx context.Context, wants []Want, queueIn int, timings ...*Timing) (*Permit, int, []*Rejected, error) {
	if len(wants) == 0 {
		return nil, -1, nil, nil
	}
	if ctx.Err() != nil {
		return nil, -1, nil, ended(ctx, wants[0].ID)
	}
	t.mu.Lock()
	k, ln, rejs, err := t.takeLocked(ctx, wants, queueIn, timings...)
	if err != nil {
		return nil, -1, rejs, err
	}
	id, lim := wants[k].ID, wants[k].Limits
	p := &Permit{t: t, id: id, ln: ln}
	if lim.MaxRPM > 0 {
		if p.at, err = t.pace(ctx, id, lim, timings...); err != nil {
			p.Release()
			var r *Rejected
			if errors.As(err, &r) {
				return t.passOver(ctx, wants, queueIn, k, r, timings...)
			}
			return nil, -1, nil, err
		}
	}
	t.mu.Lock()
	t.active[id]++
	p.active = true
	t.mu.Unlock()
	return p, k, nil, nil
}

func (t *Table) passOver(ctx context.Context, wants []Want, queueIn, k int, r *Rejected, timings ...*Timing) (*Permit, int, []*Rejected, error) {
	if len(wants) == 1 {
		return nil, -1, []*Rejected{r}, r
	}
	rest := slices.Delete(slices.Clone(wants), k, k+1)
	if k == 0 {
		queueIn = len(rest)
	}
	if len(timings) > 0 {
		timings[0].QueueStart, timings[0].QueueWait = time.Time{}, 0
	}
	p, j, rejs, err := t.AdmitAny(ctx, rest, queueIn, timings...)
	if rejs == nil {
		rejs = make([]*Rejected, len(rest))
	}
	rejs = slices.Insert(rejs, k, r)
	if j >= k {
		j++
	}
	if errors.As(err, new(*Rejected)) {
		err = lastOf(rejs)
	}
	return p, j, rejs, err
}

func (t *Table) Configure(limits map[string]Limits) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.limits = limits
	for id, ln := range t.lanes {
		ln.limit = limits[id].MaxConcurrency
		ln.grant()
	}
}

func (t *Table) AdmitConfigured(ctx context.Context, id string, onFullWait bool, timings ...*Timing) (*Permit, error) {
	if ctx.Err() != nil {
		return nil, ended(ctx, id)
	}
	t.mu.Lock()
	lim := t.limits[id]
	if onFullWait {
		lim.QueueLimit, lim.QueueWait = 0, 0
	}
	_, ln, _, err := t.takeLocked(ctx, []Want{{ID: id, Limits: lim}}, 1, timings...)
	if err != nil || ln == nil {
		return nil, err
	}
	return &Permit{t: t, id: id, ln: ln}, nil
}

func (t *Table) Full() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []string
	for id, ln := range t.lanes {
		if ln.limit > 0 && ln.busy >= ln.limit {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func (t *Table) Ready(id string, lim Limits) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if ln := t.lanes[id]; lim.MaxConcurrency > 0 && ln != nil && (ln.busy >= lim.MaxConcurrency || len(ln.queue) > 0) {
		return false
	}
	return lim.MaxRPM <= 0 || len(t.prune(id, time.Now())) < lim.MaxRPM
}

func (t *Table) Retain(ids []string) {
	keep := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		keep[id] = struct{}{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, ln := range t.lanes {
		if _, ok := keep[id]; ok {
			continue
		}
		for _, w := range ln.queue {
			w.drop(ln)
			if len(w.lanes) == 0 {
				w.gone = true
				close(w.ready)
			}
		}
		ln.queue = nil
		delete(t.lanes, id)
	}
	maps.DeleteFunc(t.sends, func(id string, _ []time.Time) bool {
		_, ok := keep[id]
		return !ok
	})
}

func (t *Table) Busy(id string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if ln := t.lanes[id]; ln != nil {
		return ln.busy
	}
	return 0
}

func (t *Table) Waiting(id string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if ln := t.lanes[id]; ln != nil {
		return len(ln.queue)
	}
	return 0
}

type Status struct{ InFlight, Queued int }

func (t *Table) Snapshot() map[string]Status {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]Status, len(t.active)+len(t.lanes))
	for id, n := range t.active {
		out[id] = Status{InFlight: n}
	}
	for id, ln := range t.lanes {
		s := out[id]
		s.Queued = len(ln.queue)
		out[id] = s
	}
	return out
}
