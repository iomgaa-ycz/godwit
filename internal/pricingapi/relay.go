package pricingapi

import (
	"slices"
	"sync"
	"time"
)

const (
	RelayAttempts = 96
	RelayCalls    = 4096
)

type Relay struct {
	attempts, calls int

	mu      sync.Mutex
	start   time.Time
	open    map[string]*CallCost
	sealed  map[string]CallCost
	order   []string
	oldest  int
	evicted uint64
}

var (
	_ Costs       = (*Relay)(nil)
	_ CostsWriter = (*Relay)(nil)
)

func NewRelay(attempts, calls int) *Relay {
	return &Relay{attempts: max(attempts, 2), calls: max(calls, 1), open: map[string]*CallCost{}, sealed: map[string]CallCost{}}
}

type relayReader struct{ r *Relay }

func (s relayReader) Lookup(callID string) (CallCost, bool) { return s.r.Lookup(callID) }

func (s relayReader) Attempt(callID string, seq int) (AttemptCost, string, bool) {
	return s.r.Attempt(callID, seq)
}

type relayWriter struct{ r *Relay }

func (s relayWriter) ProcessStart() time.Time { return s.r.ProcessStart() }

func (s relayWriter) Put(callID, currency, priceVersion string, cost AttemptCost) {
	s.r.Put(callID, currency, priceVersion, cost)
}

func (s relayWriter) Seal(callID string) { s.r.Seal(callID) }

func (r *Relay) Reader() Costs { return relayReader{r: r} }

func (r *Relay) Writer() CostsWriter { return relayWriter{r: r} }

func (r *Relay) SetProcessStart(at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.start = at
}

func (r *Relay) ProcessStart() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.start
}

func (r *Relay) Put(callID, currency, priceVersion string, cost AttemptCost) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, done := r.sealed[callID]; done {
		return
	}
	c := r.open[callID]
	if c == nil {
		c = &CallCost{Currency: currency, PriceVersion: priceVersion}
		r.open[callID] = c
	}
	if len(c.Attempts) == r.attempts {
		half := r.attempts / 2
		c.omit(c.Attempts[half])
		c.Attempts = slices.Delete(c.Attempts, half, half+1)
	}
	c.Attempts = append(c.Attempts, cloneAttempt(cost))
}

func (r *Relay) Seal(callID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.open[callID]
	if c == nil {
		return
	}
	delete(r.open, callID)
	r.sealed[callID] = *c
	if len(r.order) < r.calls {
		r.order = append(r.order, callID)
		return
	}
	delete(r.sealed, r.order[r.oldest])
	r.order[r.oldest] = callID
	r.oldest = (r.oldest + 1) % r.calls
	r.evicted++
}

func (r *Relay) Lookup(callID string) (CallCost, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.sealed[callID]
	c.Attempts, c.Omitted = cloneAttempts(c.Attempts), slices.Clone(c.Omitted)
	return c, ok
}

func (r *Relay) Attempt(callID string, seq int) (cost AttemptCost, currency string, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, sealed := r.sealed[callID]
	if !sealed {
		open := r.open[callID]
		if open == nil {
			return AttemptCost{}, "", false
		}
		c = *open
	}
	i := slices.IndexFunc(c.Attempts, func(a AttemptCost) bool { return a.Seq == seq })
	if i < 0 {
		return AttemptCost{}, "", false
	}
	return cloneAttempt(c.Attempts[i]), c.Currency, true
}

func (r *Relay) Evicted() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.evicted
}
