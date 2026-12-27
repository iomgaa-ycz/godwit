package pluginrt

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync/atomic"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

var errPreparedDone = errors.New("pluginrt: the prepared plugin set was already committed or discarded")

type PreparedStatus struct {
	Status

	RolledBack bool
}

func preparedStatuses(plugs map[string]*plug, rolledBack []string) []PreparedStatus {
	out := make([]PreparedStatus, 0, len(plugs))
	for _, id := range slices.Sorted(maps.Keys(plugs)) {
		p := plugs[id]
		out = append(out, PreparedStatus{
			Status:     Status{ID: id, State: p.state, Why: p.why, SpreadBy: slices.Clone(p.spreadBy)},
			RolledBack: slices.Contains(rolledBack, id),
		})
	}
	return out
}

type Prepared struct {
	rt   *Runtime
	done atomic.Bool

	set      *Set
	statuses []PreparedStatus

	same bool

	after <-chan struct{}

	entries []Entry
	pos     map[string]int
	plugs   map[string]*plug
	want    map[string]Entry
	fresh   []*instance
	lg      swapLog
}

func (pr *Prepared) Set() *Set { return pr.set }

func (pr *Prepared) Statuses() []PreparedStatus { return pr.statuses }

func (pr *Prepared) CheckActive(entries []Entry) error { return checkActive(entries, pr.statuses) }

func (pr *Prepared) CleanupAfter(after <-chan struct{}) { pr.after = after }

func (rt *Runtime) Prepare(entries []Entry) (*Prepared, error) {
	if err := rt.validate(entries); err != nil {
		return nil, err
	}
	rt.lock <- struct{}{}
	handedOver := false
	defer func() {
		if !handedOver {
			rt.unlock()
		}
	}()
	pr, err := rt.prepare(entries)
	if err != nil {
		return nil, err
	}
	handedOver = true
	return pr, nil
}

func (rt *Runtime) Reconcile(entries []Entry) error {
	pr, err := rt.Prepare(entries)
	if err != nil {
		return err
	}
	return pr.Commit()
}

func (pr *Prepared) Commit() error {
	if !pr.done.CompareAndSwap(false, true) {
		return errPreparedDone
	}
	rt := pr.rt
	defer rt.unlock()
	if rt.stopped.Load() {

		pr.cleanFresh()
		return errStopped
	}
	if pr.same {
		return nil
	}
	rt.entries = pr.entries
	rt.pos = pr.pos
	rt.plugs = pr.plugs
	set := rt.publishSet(pr.set)
	for _, in := range pr.fresh {
		for _, t := range in.tasks {
			rt.startTask(in, t)
		}
		startQueues(in.parts)
	}
	rt.commitView(pr.want)

	for _, id := range pr.lg.rolledBack {
		rt.count(id, hook.EventRollback)
		rt.log.Warn("plugin rolled back to its previous configuration", "plugin", id, "why", pr.plugs[id].why)
	}
	rt.log.Info("plugin set published", "gen", set.gen,
		"applied", pr.lg.applied, "replaced", pr.lg.replaced, "rolled_back", pr.lg.rolledBack,
		"kept_after_all", pr.lg.kept, "failed", pr.lg.failed, "pending", pr.lg.pending, "off", pr.lg.off)

	for _, name := range set.unrequired(rt.hostServices) {
		by := set.services[name].by.id
		rt.count(by, hook.EventUnrequired)
		rt.log.Warn("service is provided but no plugin in the set requires it; a plugin that needs it may be missing from the configuration",
			"gen", set.gen, "plugin", by, "service", name)
	}
	return nil
}

func (pr *Prepared) Discard() error {
	if !pr.done.CompareAndSwap(false, true) {
		return errPreparedDone
	}
	rt := pr.rt
	defer rt.unlock()
	if pr.same {
		return nil
	}
	for _, id := range pr.lg.rolledBack {
		rt.log.Warn("new configuration rejected: the plugin's new instance failed to apply, and it keeps its previous instance",
			"plugin", id, "why", pr.plugs[id].why)
	}
	pr.cleanFresh()
	return nil
}

func (pr *Prepared) cleanFresh() {
	if len(pr.fresh) == 0 {
		return
	}
	slices.Reverse(pr.fresh)
	ev := cleanEvent{dispose: pr.fresh}

	if pr.after != nil {
		select {
		case <-pr.after:
		default:
			go func() {
				<-pr.after
				pr.rt.cl.post(ev)
			}()
			return
		}
	}
	pr.rt.cl.post(ev)
}

func (rt *Runtime) CheckActive(entries []Entry) error {
	sts := rt.Statuses()
	prepared := make([]PreparedStatus, len(sts))
	for i, s := range sts {
		prepared[i] = PreparedStatus{Status: s}
	}
	return checkActive(entries, prepared)
}

func checkActive(entries []Entry, statuses []PreparedStatus) error {
	byID := make(map[string]PreparedStatus, len(statuses))
	for _, s := range statuses {
		byID[s.ID] = s
	}
	var errs []error
	for _, e := range entries {
		s := byID[e.ID]
		switch {
		case s.State != contract.PluginActive:
			errs = append(errs, fmt.Errorf("plugin %q is %s: %s", e.ID, s.State, s.Why))
		case s.RolledBack:
			errs = append(errs, fmt.Errorf("plugin %q rolled back to its previous instance: %s", e.ID, s.Why))
		}
	}
	return errors.Join(errs...)
}
