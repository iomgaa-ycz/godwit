package pluginrt

import (
	"slices"
	"sync"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func (rt *Runtime) Acquire() (*Set, func()) {
	for {
		s := rt.cur.Load()
		s.enter()
		if !s.isRetired() {
			var once sync.Once
			return s, func() { once.Do(s.leave) }
		}

		s.leave()
	}
}

func (s *Set) enter() { s.inflight.Add(1) }

func (s *Set) isRetired() bool { return s.retired.Load() }

func (s *Set) leave() {
	if s.inflight.Add(-1) == 0 && s.retired.Load() {
		s.drain()
	}
}

func (s *Set) retire() {
	s.retired.Store(true)
	if s.inflight.Load() == 0 {
		s.drain()
	}
}

func (s *Set) drain() {
	s.drained.Do(func() {
		s.cl.post(cleanEvent{drained: s})
		close(s.drainedCh)
	})
}

func (rt *Runtime) publish(b *builder) *Set {
	return rt.publishSet(b.freeze(rt.gen+1, rt.cl))
}

func (rt *Runtime) publishSet(s *Set) *Set {
	if !rt.stopped.Load() {
		before := len(rt.cur.Load().observers) > 0
		after := len(s.observers) > 0
		if !after && (rt.gen == 0 || before) {
			rt.count("", hook.EventNoObserver)
			rt.log.Warn("no observer is enabled; call records will not be saved")
		} else if after && !before {
			rt.log.Info("observers enabled; call records can be saved")
		}
	}
	rt.gen = s.gen
	rt.cl.post(cleanEvent{published: s})

	rt.stMu.Lock()
	rt.live[s] = struct{}{}
	for _, q := range s.observers {
		rt.queues[q.Impl] = struct{}{}
	}
	for _, m := range s.members {
		rt.ran[m.id] = true
	}
	old := rt.cur.Swap(s)
	rt.stMu.Unlock()
	old.retire()
	return s
}

type cleanEvent struct {
	published *Set
	drained   *Set
	dispose   []*instance
}

type cleaner struct {
	rt      *Runtime
	mu      sync.Mutex
	queue   []cleanEvent
	running bool
	idle    chan struct{}
}

func newCleaner(rt *Runtime) *cleaner {
	idle := make(chan struct{})
	close(idle)
	return &cleaner{rt: rt, idle: idle}
}

func (c *cleaner) post(e cleanEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queue = append(c.queue, e)
	if !c.running {
		c.running = true
		c.idle = make(chan struct{})
		go c.loop()
	}
}

func (c *cleaner) idleCh() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.idle
}

func (c *cleaner) loop() {
	for {
		c.mu.Lock()
		if len(c.queue) == 0 {
			c.running = false
			close(c.idle)
			c.mu.Unlock()
			return
		}
		e := c.queue[0]

		c.queue[0] = cleanEvent{}
		c.queue = c.queue[1:]
		c.mu.Unlock()
		c.handle(e)
	}
}

func (c *cleaner) handle(e cleanEvent) {
	switch {
	case e.published != nil:
		for _, m := range e.published.members {
			m.sets++
		}
		for _, bd := range e.published.bundles {
			bd.sets++
		}
	case e.drained != nil:
		var done []*instance
		for _, m := range e.drained.members {
			m.sets--

			if m.sets == 0 {
				done = append(done, m)
			}
		}
		var spent []*bundle
		for _, bd := range e.drained.bundles {
			bd.sets--
			if bd.sets == 0 {
				spent = append(spent, bd)
			}
		}

		for _, bd := range spent {
			if !slices.Contains(done, bd.owner) {
				bd.stop()
			}
		}

		slices.SortFunc(done, func(x, y *instance) int { return compareSeq(y.seq, x.seq) })

		c.rt.stMu.Lock()
		delete(c.rt.live, e.drained)
		for _, m := range done {
			c.rt.disposing[m] = struct{}{}
		}
		c.rt.stMu.Unlock()
		for _, m := range done {
			for _, bd := range spent {
				if bd.owner == m {
					bd.stop()
				}
			}
			c.rt.dispose(m)
		}
	default:
		c.rt.stMu.Lock()
		for _, m := range e.dispose {
			c.rt.disposing[m] = struct{}{}
		}
		c.rt.stMu.Unlock()
		for _, m := range e.dispose {
			c.rt.dispose(m)
		}
	}
}

func compareSeq(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func (rt *Runtime) dispose(in *instance) {
	in.unwind()

	hanging := in.status().hanging()
	rt.stMu.Lock()
	delete(rt.disposing, in)
	if hanging {
		rt.hanging[in] = struct{}{}
	}
	rt.stMu.Unlock()
	rt.log.Info("plugin instance cleaned up", "plugin", in.id, "seq", in.seq)
}
