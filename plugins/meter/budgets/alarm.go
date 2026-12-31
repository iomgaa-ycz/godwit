package budgets

import (
	"log/slog"
	"sync"
	"time"
)

const (
	alarmEvery = 10 * time.Minute
	alarmNames = 1024
)

type alarm struct {
	message string

	mu     sync.Mutex
	raised map[string]*raised
}

type raised struct {
	pending uint64
	warned  time.Time
}

func (a *alarm) raise(now time.Time, name string, args ...any) {
	a.mu.Lock()
	r := a.raised[name]
	if r == nil {
		if a.raised == nil || len(a.raised) >= alarmNames {
			a.raised = map[string]*raised{}
		}
		r = &raised{}
		a.raised[name] = r
	}
	r.pending++
	due := r.warned.IsZero() || now.Sub(r.warned).Abs() >= alarmEvery
	count := r.pending
	if due {
		r.pending, r.warned = 0, now
	}
	a.mu.Unlock()
	if due {
		slog.Warn(ID+": "+a.message, append(args, "count", count)...)
	}
}
