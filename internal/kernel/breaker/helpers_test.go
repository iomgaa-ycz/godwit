package breaker

import (
	"bytes"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2026, 10, 23, 10, 0, 0, 0, time.UTC)

func at(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }

const gen1 = 1

type rig struct {
	t      *testing.T
	tb     *Table
	logs   *bytes.Buffer
	mu     sync.Mutex
	counts map[string]int
	seq    int
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, logs: &bytes.Buffer{}, counts: map[string]int{}}
	tb, err := New(slog.New(slog.NewTextHandler(r.logs, nil)), func(event string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.counts[event]++
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	r.tb = tb
	return r
}

func (r *rig) n(event string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.counts[event]
}

func (r *rig) enter(id string, now time.Time) *Ticket {
	r.t.Helper()
	r.seq++
	tk, until := r.tb.Enter(id, gen1, now, fmt.Sprintf("h%d", r.seq))
	if tk == nil {
		r.t.Fatalf("Enter(%s) at t0+%v was turned away, until t0+%v", id, now.Sub(t0), until.Sub(t0))
	}
	return tk
}

func (r *rig) write(tk *Ticket, now time.Time, o Outcome) {
	r.t.Helper()
	r.tb.Write(tk, now, o, DefaultThreshold)
}

func (r *rig) run(id string, now time.Time, seq string) {
	r.t.Helper()
	for _, c := range seq {
		o := Success
		if c == 'F' {
			o = Failure
		}
		r.write(r.enter(id, now), now, o)
	}
}

func (r *rig) st(id string, now time.Time) Status {
	r.t.Helper()
	for _, s := range r.tb.Snapshot(now) {
		if s.ID == id {
			return s
		}
	}
	r.t.Fatalf("no state for account %s", id)
	return Status{}
}

func (r *rig) openByRate(id string, now time.Time) {
	r.t.Helper()
	r.run(id, now, "FSFSFSFSFF")
	if s := r.st(id, now); s.State != Open {
		r.t.Fatalf("not open after the ten attempts: %+v", s)
	}
}

func (r *rig) probe(id string, now time.Time) *Ticket {
	r.t.Helper()
	tk := r.enter(id, now)
	if !tk.Probe {
		r.t.Fatalf("the attempt at t0+%v is not the probe", now.Sub(t0))
	}
	return tk
}

func (r *rig) gate(id string) gate {
	r.t.Helper()
	r.tb.mu.Lock()
	defer r.tb.mu.Unlock()
	g, ok := r.tb.gates[id]
	if !ok {
		r.t.Fatalf("no state for account %s", id)
	}
	return *g
}

func near(a, b float64) bool {
	d := a - b
	return d < 1e-9 && d > -1e-9
}
