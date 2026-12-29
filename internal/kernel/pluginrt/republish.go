package pluginrt

import (
	"errors"
	"fmt"
	"slices"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type republisher struct {
	rt *Runtime
	in *instance
}

var errNotCurrent = errors.New("pluginrt: the instance is no longer in the current plugin set (replaced, turned off or stopped)")

func (r *republisher) Republish(fn func(contract.Registry) error) error {
	rt, in := r.rt, r.in
	if in.cx.applying() {
		return fmt.Errorf("plugin %s: %w", in.id, errNotApplied)
	}

	if !rt.tryLock() {
		rt.count(in.id, hook.EventRepublishBusy)
		rt.log.Info("plugin Republish refused: a swap is under way; the caller retries",
			"plugin", in.id)
		return fmt.Errorf("plugin %s: %w", in.id, contract.ErrRepublishBusy)
	}
	defer rt.unlock()
	if rt.stopped.Load() {
		return fmt.Errorf("plugin %s: %w", in.id, errStopped)
	}
	cur := rt.cur.Load()
	if !slices.Contains(cur.members, in) {
		return fmt.Errorf("plugin %s: %w", in.id, errNotCurrent)
	}

	b := rt.hostedBuilder(rt.pos)
	for _, m := range cur.members {
		if err := b.adopt(m, m != in); err != nil {
			return fmt.Errorf("pluginrt: rebuilding generation %d: %w", cur.gen, err)
		}
	}
	s := &session{rt: rt, mu: b.mu, b: b, in: in, republish: true, open: true}
	key := hook.Key{Slot: hook.SlotRuntime, PluginID: in.id, Event: hook.EventRepublishPanic}
	err := rt.guard.Call(key, func() error {
		if err := fn(registry{s}); err != nil {
			return fmt.Errorf("fn: %w", err)
		}
		return nil
	})
	b.mu.Lock()
	s.open, s.b = false, nil
	if err == nil {
		err = s.err
	}
	b.mu.Unlock()

	if err == nil && rt.stopped.Load() {
		err = errStopped
	}
	if err != nil {

		for _, f := range slices.Backward(s.stops) {
			f()
		}
		return fmt.Errorf("plugin %s: republish: %w", in.id, err)
	}

	bd := &bundle{owner: in, parts: s.parts, stops: s.stops}
	b.mu.Lock()
	b.bundles = append(b.bundles, bd)
	b.mu.Unlock()
	in.mu.Lock()
	in.repub = bd
	in.mu.Unlock()
	set := rt.publish(b)
	startQueues(s.parts)
	rt.log.Info("plugin parts republished", "plugin", in.id, "gen", set.gen, "parts", len(s.parts))
	return nil
}

func startQueues(ps []*part) {
	for _, p := range ps {
		if q, ok := p.impl.(*hook.ObserveQueue); ok {
			q.Start()
		}
	}
}
