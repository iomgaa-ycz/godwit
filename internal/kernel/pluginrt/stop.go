package pluginrt

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func (rt *Runtime) Stop(ctx context.Context) error {
	rt.stopped.Store(true)
	if !rt.emptied.Load() {
		select {
		case rt.lock <- struct{}{}:
		case <-ctx.Done():
			return fmt.Errorf("pluginrt: stop: a plugin set swap still holds the swap lock: %w", ctx.Err())
		}
		if !rt.emptied.Load() {
			rt.empty()
		}
		rt.unlock()
	}
	return rt.waitClean(ctx)
}

func (rt *Runtime) empty() {
	var off []string
	for id, p := range rt.plugs {
		if p.in != nil {
			off = append(off, id)
		}
		*p = plug{m: p.m, state: contract.PluginOff}
	}
	slices.Sort(off)
	rt.entries = nil
	set := rt.publish(newBuilder(nil))
	rt.emptied.Store(true)

	rt.commitView(nil)
	rt.log.Info("plugin runtime stopping: empty plugin set published", "gen", set.gen, "off", off)
}

func (rt *Runtime) waitClean(ctx context.Context) error {
	rt.stMu.Lock()
	cur := rt.cur.Load()
	var older []*Set
	for s := range rt.live {
		if s != cur {
			older = append(older, s)
		}
	}
	rt.stMu.Unlock()
	for _, s := range older {
		select {
		case <-s.drainedCh:
		case <-ctx.Done():
			return rt.notClean(ctx)
		}
	}
	select {
	case <-rt.cl.idleCh():
	case <-ctx.Done():
		return rt.notClean(ctx)
	}
	rt.log.Info("plugin runtime stopped: every instance cleaned up")
	return nil
}

func (rt *Runtime) notClean(ctx context.Context) error {
	rt.stMu.Lock()
	cur := rt.cur.Load()
	held := map[string][]string{}
	for s := range rt.live {
		if s == cur {
			continue
		}
		for _, m := range s.members {
			held[m.id] = append(held[m.id], fmt.Sprintf("generation %d: %d calls in flight", s.gen, s.inflight.Load()))
		}
	}
	for m := range rt.disposing {
		held[m.id] = append(held[m.id], "being cleaned up")
	}
	rt.stMu.Unlock()
	parts := make([]string, 0, len(held))
	for _, id := range slices.Sorted(maps.Keys(held)) {
		slices.Sort(held[id])
		parts = append(parts, id+" ("+strings.Join(held[id], "; ")+")")
	}
	return fmt.Errorf("pluginrt: stop: not every plugin instance is cleaned up: %s: %w",
		strings.Join(parts, ", "), ctx.Err())
}

func (rt *Runtime) ReportSkippedObserverStop() {
	rt.stMu.Lock()
	seen := make(map[*hook.ObserveQueue]bool)
	for q := range rt.queues {
		seen[q] = true
	}
	rt.stMu.Unlock()
	for q := range seen {
		q.ReportSkippedStop()
	}
}

func (rt *Runtime) stopObserver(q *hook.ObserveQueue) {
	q.Stop()
	rt.stMu.Lock()
	delete(rt.queues, q)
	rt.stMu.Unlock()
}
