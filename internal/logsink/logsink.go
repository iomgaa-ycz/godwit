package logsink

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const (
	Slot = "log"

	EventDropped = "lines_dropped"

	EventSampled = "lines_sampled"

	queueLines = 4096

	tickEvery = time.Second
)

type Log struct {
	out    io.Writer
	outMu  sync.Mutex
	lines  chan []byte
	quit   chan struct{}
	done   chan struct{}
	gate   sync.RWMutex
	closed bool
	once   sync.Once

	notice  *slog.Logger
	dropped atomic.Uint64

	counts  *counts
	sampler *sampler
}

func New(ctx context.Context, out io.Writer, opts *slog.HandlerOptions) *Log {
	l := &Log{
		out:    out,
		lines:  make(chan []byte, queueLines),
		quit:   make(chan struct{}),
		done:   make(chan struct{}),
		counts: &counts{early: map[string]uint64{}},
	}
	l.notice = slog.New(slog.NewJSONHandler(lockedWriter{l}, opts))
	root := slog.NewJSONHandler(l, opts)
	l.sampler = &sampler{next: root, state: &sampling{root: root, keys: map[sampleKey]*window{}, counts: l.counts}}
	go l.run(context.WithoutCancel(ctx))
	return l
}

func (l *Log) Handler() slog.Handler { return l.sampler }

func (l *Log) Write(p []byte) (int, error) {
	l.gate.RLock()
	defer l.gate.RUnlock()
	if l.closed {
		l.outMu.Lock()
		defer l.outMu.Unlock()
		return l.out.Write(p) //nolint:wrapcheck
	}
	select {
	case l.lines <- bytes.Clone(p):
	default:
		l.dropped.Add(1)
		l.counts.add(EventDropped, 1)
	}
	return len(p), nil
}

func (l *Log) Close(ctx context.Context, wait time.Duration) {
	l.once.Do(func() {
		l.sampler.state.flush(context.WithoutCancel(ctx), time.Now(), true)
		close(l.quit)
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-l.done:
		case <-t.C:
		}
		l.gate.Lock()
		defer l.gate.Unlock()
		l.closed = true
		select {
		case <-l.done:
		default:
			return
		}
		for {
			select {
			case line := <-l.lines:
				l.writeLine(line)
			default:
				return
			}
		}
	})
}

func (l *Log) run(ctx context.Context) {
	defer close(l.done)
	tick := time.NewTicker(tickEvery)
	defer tick.Stop()
	var said uint64
	for {
		select {
		case line := <-l.lines:
			l.writeLine(line)
		case now := <-tick.C:
			l.sampler.state.flush(ctx, now, false)
			said = l.sayDropped(said)
		case <-l.quit:
			for {
				select {
				case line := <-l.lines:
					l.writeLine(line)
				default:
					l.sayDropped(said)
					return
				}
			}
		}
	}
}

func (l *Log) writeLine(line []byte) {
	l.outMu.Lock()
	defer l.outMu.Unlock()
	_, _ = l.out.Write(line)
}

func (l *Log) sayDropped(said uint64) uint64 {
	n := l.dropped.Load()
	if n != said {
		l.notice.Warn("log lines were dropped: the log output fell behind the gateway", "dropped", n-said, "dropped_so_far", n)
	}
	return n
}

type lockedWriter struct{ l *Log }

func (w lockedWriter) Write(p []byte) (int, error) {
	w.l.outMu.Lock()
	defer w.l.outMu.Unlock()
	return w.l.out.Write(p) //nolint:wrapcheck
}

type counts struct {
	mu     sync.Mutex
	report func(event string, n uint64)
	early  map[string]uint64
}

func (c *counts) add(event string, n uint64) {
	c.mu.Lock()
	report := c.report
	if report == nil {
		c.early[event] += n
	}
	c.mu.Unlock()
	if report != nil {
		report(event, n)
	}
}

func (c *counts) reportTo(report func(event string, n uint64)) {
	c.mu.Lock()
	c.report = report
	early := c.early
	c.early = nil
	c.mu.Unlock()
	for event, n := range early {
		report(event, n)
	}
}
