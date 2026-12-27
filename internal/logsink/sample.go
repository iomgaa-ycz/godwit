package logsink

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

const (
	sampleWindow = time.Minute

	sampleFirst = 10
)

type sampleKey struct {
	level slog.Level
	msg   string
}

type window struct {
	start      time.Time
	n          int
	suppressed uint64
}

type summary struct {
	key        sampleKey
	suppressed uint64
}

type sampling struct {
	root   slog.Handler
	counts *counts

	mu   sync.Mutex
	keys map[sampleKey]*window
}

func (s *sampling) admit(level slog.Level, msg string, at time.Time) (bool, *summary) {
	if level < slog.LevelInfo {
		return true, nil
	}
	k := sampleKey{level: level, msg: msg}
	s.mu.Lock()
	w := s.keys[k]
	if w == nil {
		w = &window{start: at}
		s.keys[k] = w
	}
	var due *summary
	if at.Sub(w.start) >= sampleWindow {
		if w.suppressed > 0 {
			due = &summary{key: k, suppressed: w.suppressed}
		}
		w.start, w.n, w.suppressed = at, 0, 0
	}
	w.n++
	pass := w.n <= sampleFirst
	if !pass {
		w.suppressed++
	}
	s.mu.Unlock()
	if !pass {
		s.counts.add(EventSampled, 1)
	}
	return pass, due
}

func (s *sampling) flush(ctx context.Context, now time.Time, all bool) {
	var due []summary
	s.mu.Lock()
	for k, w := range s.keys {
		if !all && now.Sub(w.start) < sampleWindow {
			continue
		}
		if w.suppressed > 0 {
			due = append(due, summary{key: k, suppressed: w.suppressed})
		}
		delete(s.keys, k)
	}
	s.mu.Unlock()
	for _, d := range due {
		s.say(ctx, now, d)
	}
}

func (s *sampling) say(ctx context.Context, now time.Time, d summary) {
	r := slog.NewRecord(now, d.key.level, "log lines suppressed: the same message came more often than the log keeps", 0)
	r.AddAttrs(slog.String("message", d.key.msg), slog.Uint64("suppressed", d.suppressed), slog.Int("kept", sampleFirst), slog.String("window", sampleWindow.String()))
	_ = s.root.Handle(ctx, r)
}

type sampler struct {
	next  slog.Handler
	state *sampling
}

func (h *sampler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *sampler) Handle(ctx context.Context, r slog.Record) error {
	at := r.Time
	if at.IsZero() {
		at = time.Now()
	}
	pass, due := h.state.admit(r.Level, r.Message, at)
	if due != nil {
		h.state.say(ctx, at, *due)
	}
	if !pass {
		return nil
	}
	return h.next.Handle(ctx, r) //nolint:wrapcheck
}

func (h *sampler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &sampler{next: h.next.WithAttrs(attrs), state: h.state}
}

func (h *sampler) WithGroup(name string) slog.Handler {
	return &sampler{next: h.next.WithGroup(name), state: h.state}
}

func (h *sampler) ReportTo(report func(event string, n uint64)) {
	h.state.counts.reportTo(report)
}
