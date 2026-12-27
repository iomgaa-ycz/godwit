package engine

import (
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

const (
	streamHoldBytes         = 1 << 20
	streamHoldDuration      = 4 * time.Minute
	streamKeepaliveInterval = 15 * time.Second
)

type keepalive struct {
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

func (c *run) startKeepalive() {
	k := &keepalive{stop: make(chan struct{}), done: make(chan struct{})}
	c.alive = k
	c.wr.SetWriteActivity(c.writeActivity)
	go func() {
		defer close(k.done)
		defer func() {
			if recover() != nil {
				c.e.count(EventKeepalivePanic)
				c.e.log.Error("keepalive worker panicked", "call", c.id, "stack", string(debug.Stack()))
			}
		}()

		timer := time.NewTimer(time.Until(c.started.Add(streamKeepaliveInterval)))
		defer timer.Stop()
		tick := timer.C
		for {
			select {
			case <-k.stop:
				return
			case <-c.r.Context().Done():
				return
			case <-c.scope.Ctx().Done():
				return
			case <-c.wr.WriteDone():
			case <-tick:
			}
			select {
			case <-k.stop:
				return
			default:
			}
			header, account := c.keepaliveState()
			opened, sent, next, v := c.wr.TryKeepAlive(header, c.started, streamKeepaliveInterval, account)
			if v.Kind != hook.VerdictOK {
				return
			}
			if opened {
				c.e.log.Debug("stream opened for keepalive", "call", c.id)
			}
			if sent {
				c.e.count(EventKeepalive)
				c.noteKeepalive()
			}
			timer.Stop()
			tick = nil
			if next > 0 {
				timer.Reset(next)
				tick = timer.C
			}
		}
	}()
}

func (c *run) stopKeepalive() {
	if c.alive == nil {
		return
	}
	c.alive.once.Do(func() { close(c.alive.stop) })
	<-c.alive.done
}

func (c *run) publishStreamHeader(at *attempt) {
	c.streamMu.Lock()
	defer c.streamMu.Unlock()
	var h http.Header
	if at != nil {
		h = at.header
	}
	c.streamHeader = c.responseHeaders(h, at, "")
	c.streamAccount = ""
	if at != nil {
		c.streamAccount = at.acct.ID
	}
}

func (c *run) keepaliveState() (http.Header, string) {
	c.streamMu.Lock()
	defer c.streamMu.Unlock()
	if c.streamHeader == nil {
		return c.responseHeaders(nil, nil, ""), ""
	}
	return c.streamHeader.Clone(), c.streamAccount
}

type streamWatchdog struct {
	mu        sync.Mutex
	wake      chan struct{}
	stop      chan struct{}
	done      chan struct{}
	remaining time.Duration
	since     time.Time
	gap       time.Duration
	firstWait time.Duration
	first     bool
	active    int
	stopped   bool
}

func (at *attempt) startWatchdog(st *hook.Stream) *streamWatchdog {
	c := at.c
	wd := &streamWatchdog{
		wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
		remaining: at.frozen.first, gap: at.frozen.gap, firstWait: at.frozen.first,
		since: at.received, first: true,
	}
	c.streamMu.Lock()
	wd.active = c.streamWrites
	c.watchdog = wd
	c.streamMu.Unlock()
	go wd.watch(at, st)
	return wd
}

func (wd *streamWatchdog) watch(at *attempt, st *hook.Stream) {
	defer close(wd.done)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		wd.mu.Lock()
		if wd.stopped {
			wd.mu.Unlock()
			return
		}
		remaining := wd.remaining
		limit := wd.gap
		if wd.first {
			limit = wd.firstWait
		}
		enabled := limit > 0 && wd.active == 0
		if enabled {
			remaining -= time.Since(wd.since)
		}
		if enabled && remaining <= 0 {
			first := wd.first
			wd.mu.Unlock()
			at.a.StopWatchdog()
			at.c.e.count(EventWatchdog)
			at.c.e.log.Warn("stream watchdog expired", "call", at.c.id, "account", at.acct.ID, "first", first, "wait", limit, "released", at.released.Load())
			at.c.g.Read(hook.Site{Method: hook.StreamClose, PluginID: at.up.PluginID}, hook.Stop{}, st.Close())
			return
		}
		wd.mu.Unlock()
		var tick <-chan time.Time
		if enabled {
			timer.Reset(remaining)
			tick = timer.C
		}
		select {
		case <-wd.stop:
			return
		case <-wd.wake:
		case <-tick:
		}
		timer.Stop()
	}
}

func (wd *streamWatchdog) signal() {
	select {
	case wd.wake <- struct{}{}:
	default:
	}
}

func (c *run) writeActivity(start bool) {
	c.streamMu.Lock()
	defer c.streamMu.Unlock()
	if start {
		c.streamWrites++
	} else {
		c.streamWrites--
	}
	wd := c.watchdog
	if wd == nil {
		return
	}
	wd.mu.Lock()
	defer wd.mu.Unlock()
	if start {
		if wd.active == 0 {
			wd.remaining -= time.Since(wd.since)
		}
		wd.active++
	} else {
		wd.active--
		if wd.active == 0 {
			wd.since = time.Now()
		}
	}
	wd.signal()
}

func (c *run) refreshWatchdog() {
	c.streamMu.Lock()
	defer c.streamMu.Unlock()
	wd := c.watchdog
	if wd == nil {
		return
	}
	wd.mu.Lock()
	defer wd.mu.Unlock()
	wd.first, wd.remaining, wd.since = false, wd.gap, time.Now()
	wd.signal()
}

func (at *attempt) stopWatchdog(wd *streamWatchdog) {
	at.c.streamMu.Lock()
	wd.mu.Lock()
	wd.stopped = true
	wd.mu.Unlock()
	at.c.watchdog = nil
	at.c.streamMu.Unlock()
	close(wd.stop)
	<-wd.done
}
