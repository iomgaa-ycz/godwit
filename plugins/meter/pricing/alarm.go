package pricing

import (
	"log/slog"
	"sync"
	"time"
)

const alarmEvery = 10 * time.Minute

type alarm struct {
	message string

	mu             sync.Mutex
	total, pending uint64
	warned, last   time.Time
}

func (a *alarm) raise(now time.Time, args ...any) {
	a.mu.Lock()
	a.total++
	a.pending++
	a.last = now
	due := a.warned.IsZero() || now.Sub(a.warned).Abs() >= alarmEvery
	count := a.pending
	if due {
		a.pending, a.warned = 0, now
	}
	a.mu.Unlock()
	if due {
		slog.Warn(ID+": "+a.message, append(args, "count", count)...)
	}
}

func (a *alarm) read() (total uint64, last time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.total, a.last
}
