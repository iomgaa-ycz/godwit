package pluginrt

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type Entry struct {
	ID     string
	Config json.RawMessage
}

var errStopped = errors.New("pluginrt: the runtime is stopped")

type instance struct {
	id     string
	m      contract.Manifest
	config json.RawMessage
	seq    uint64
	cx     *pctx

	provided map[string]any
	took     map[string]*instance
	parts    []*part
	tasks    []*task

	repub *bundle

	disposing atomic.Bool

	mu    sync.Mutex
	stack []func()

	stuckCleanups int

	hung []*hook.ObserveQueue

	sets int
}

type bundle struct {
	owner *instance
	parts []*part
	stops []func()

	sets int
}

func (bd *bundle) stop() {
	for _, f := range slices.Backward(bd.stops) {
		f()
	}
	in := bd.owner
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.repub == bd {
		return
	}
	for _, p := range bd.parts {
		if q, ok := p.impl.(*hook.ObserveQueue); ok && q.Abandoned() > 0 {
			in.hung = append(in.hung, q)
		}
	}
}

func (in *instance) push(f func()) {
	in.mu.Lock()
	in.stack = append(in.stack, f)
	in.mu.Unlock()
}

func (in *instance) unwind() {
	in.disposing.Store(true)
	in.mu.Lock()
	stack := in.stack
	in.stack = nil
	in.mu.Unlock()
	for _, f := range slices.Backward(stack) {
		f()
	}
}

type plug struct {
	m        contract.Manifest
	in       *instance
	state    contract.PluginState
	why      string
	spreadBy []string

	failed    bool
	failedCfg json.RawMessage
	failProv  map[string]*instance

	rolledBack bool
	rbCfg      json.RawMessage
}

func (p *plug) keeps(cfg json.RawMessage) bool {
	return bytes.Equal(p.in.config, cfg) || (p.rolledBack && bytes.Equal(p.rbCfg, cfg))
}

type Runtime struct {
	log          *slog.Logger
	guard        *hook.Guard
	manifests    map[string]contract.Manifest
	hostReads    map[string]bool
	hostProvides map[string]any

	lock    chan struct{}
	stopped atomic.Bool
	emptied atomic.Bool

	entries []Entry
	pos     map[string]int
	plugs   map[string]*plug
	gen     uint64
	seq     uint64

	cur atomic.Pointer[Set]
	cl  *cleaner

	stMu      sync.Mutex
	view      map[string]view
	live      map[*Set]struct{}
	disposing map[*instance]struct{}
	hanging   map[*instance]struct{}
	ran       map[string]bool
	queues    map[*hook.ObserveQueue]struct{}
}

type view struct {
	state    contract.PluginState
	why      string
	spreadBy []string
	in       *instance
	wanted   bool
}

type Host struct {
	Reads    []string
	Provides map[string]any
}

func New(ms []contract.Manifest, g *hook.Guard, log *slog.Logger, reads ...string) (*Runtime, error) {
	return NewWithHost(ms, g, log, Host{Reads: reads})
}

func NewWithHost(ms []contract.Manifest, g *hook.Guard, log *slog.Logger, host Host) (*Runtime, error) {
	if g == nil || log == nil {
		return nil, errors.New("pluginrt: New needs a guard and a logger")
	}
	rt := &Runtime{
		log:          log,
		guard:        g,
		manifests:    map[string]contract.Manifest{},
		hostReads:    map[string]bool{},
		hostProvides: maps.Clone(host.Provides),
		lock:         make(chan struct{}, 1),
		plugs:        map[string]*plug{},
		pos:          map[string]int{},
		view:         map[string]view{},
		live:         map[*Set]struct{}{},
		disposing:    map[*instance]struct{}{},
		hanging:      map[*instance]struct{}{},
		ran:          map[string]bool{},
		queues:       map[*hook.ObserveQueue]struct{}{},
	}
	for _, name := range host.Reads {
		rt.hostReads[name] = true
	}
	for name, v := range rt.hostProvides {
		if name == "" || v == nil {
			return nil, fmt.Errorf("pluginrt: host service %q has no name or no value", name)
		}
	}
	rt.cl = newCleaner(rt)
	for _, m := range ms {
		if m.ID == "" || m.Apply == nil {
			return nil, fmt.Errorf("pluginrt: manifest %q has no ID or no Apply", m.ID)
		}
		if _, dup := rt.manifests[m.ID]; dup {
			return nil, fmt.Errorf("pluginrt: two manifests %q", m.ID)
		}
		if err := checkSlots(m); err != nil {
			return nil, err
		}
		for _, name := range m.Provides {
			if _, taken := rt.hostProvides[name]; taken {
				return nil, fmt.Errorf("pluginrt: manifest %q provides the service %q, which only the host provides", m.ID, name)
			}
		}
		m.Slots = slices.Clone(m.Slots)
		rt.manifests[m.ID] = m
		rt.plugs[m.ID] = &plug{m: m, state: contract.PluginOff}
		rt.view[m.ID] = view{state: contract.PluginOff}
	}

	rt.cur.Store(rt.hostedBuilder(nil).freeze(0, rt.cl))
	return rt, nil
}

func (rt *Runtime) tryLock() bool {
	select {
	case rt.lock <- struct{}{}:
		return true
	default:
		return false
	}
}

func (rt *Runtime) unlock() { <-rt.lock }

func (rt *Runtime) count(pluginID, event string) {
	rt.guard.Count(hook.Key{Slot: hook.SlotRuntime, PluginID: pluginID, Event: event})
}

func (rt *Runtime) validate(entries []Entry) error {
	seen := map[string]bool{}
	for i, e := range entries {
		switch {
		case e.ID == "":
			return fmt.Errorf("pluginrt: plugin entry %d has no ID", i)
		case seen[e.ID]:
			return fmt.Errorf("pluginrt: plugin %q is configured twice", e.ID)
		}
		if _, ok := rt.manifests[e.ID]; !ok {
			return fmt.Errorf("pluginrt: plugin %q is configured but not registered", e.ID)
		}
		seen[e.ID] = true
	}
	return nil
}

func sameEntries(a, b []Entry) bool {
	return slices.EqualFunc(a, b, func(x, y Entry) bool {
		return x.ID == y.ID && bytes.Equal(x.Config, y.Config)
	})
}

type swapLog struct {
	applied, replaced, rolledBack, kept, failed, pending, off []string
}

func (rt *Runtime) prepare(entries []Entry) (*Prepared, error) {
	if rt.stopped.Load() {
		return nil, errStopped
	}
	if sameEntries(rt.entries, entries) {
		return &Prepared{rt: rt, same: true, set: rt.cur.Load(), statuses: preparedStatuses(rt.plugs, nil)}, nil
	}
	cur := rt.cur.Load()
	want := map[string]Entry{}
	pos := map[string]int{}
	for i, e := range entries {
		want[e.ID], pos[e.ID] = e, i
	}

	next := map[string]*plug{}
	for id, p := range rt.plugs {
		np := *p
		next[id] = &np
	}

	going := map[string]bool{}
	changed := map[string]bool{}
	for id, p := range next {
		if p.in == nil {
			continue
		}
		e, ok := want[id]
		if !ok || !p.keeps(e.Config) {
			going[id], changed[id] = true, ok
		}
	}
	for more := true; more; {
		more = false
		for id, p := range next {
			if p.in != nil && !going[id] && len(goingProviders(p, cur, going)) > 0 {
				going[id], more = true, true
			}
		}
	}

	b := rt.hostedBuilder(pos)
	for _, m := range cur.members {
		if going[m.id] {
			continue
		}
		if err := b.adopt(m, true); err != nil {
			return nil, fmt.Errorf("pluginrt: carrying plugin %s over: %w", m.id, err)
		}

		if p := next[m.id]; p.rolledBack && bytes.Equal(p.in.config, want[m.id].Config) {
			p.rolledBack, p.rbCfg, p.why = false, nil, ""
		}
	}

	var lg swapLog
	var fresh []*instance
	resolved := map[string]bool{}
	for progress := true; progress; {
		progress = false
		for _, e := range entries {
			p := next[e.ID]
			if resolved[e.ID] || (p.in != nil && !going[e.ID]) {
				continue
			}
			old := p.in
			if miss := b.missing(p.m); len(miss) > 0 {
				if !p.failed || !bytes.Equal(p.failedCfg, e.Config) {
					p.state, p.why = contract.PluginPending, "waiting for "+strings.Join(miss, ", ")
				}
				continue
			}

			if old != nil && !changed[e.ID] && sameProviders(b, old.m.Requires, cur) {
				err := b.adopt(old, true)
				if err == nil {
					resolved[e.ID], progress = true, true
					p.state, p.spreadBy = contract.PluginActive, nil
					if !p.rolledBack {
						p.why = ""
					}
					lg.kept = append(lg.kept, e.ID)
					continue
				}

				rt.count(e.ID, hook.EventKeepConflict)
				rt.log.Warn("plugin instance could not be kept after all; applying a new one",
					"plugin", e.ID, "err", err)
			}
			if old == nil && p.failed && bytes.Equal(p.failedCfg, e.Config) && sameFailProviders(b, p) {
				resolved[e.ID] = true
				continue
			}
			spreadBy := goingProviders(p, cur, going)
			in, err := rt.apply(b, p.m, e.Config)
			resolved[e.ID] = true
			if err == nil {
				progress = true
				fresh = append(fresh, in)
				p.in, p.state, p.why = in, contract.PluginActive, ""
				p.failed, p.failedCfg, p.failProv = false, nil, nil
				p.rolledBack, p.rbCfg = false, nil
				p.spreadBy = nil
				switch {
				case old == nil:
					lg.applied = append(lg.applied, e.ID)
				case changed[e.ID]:
					lg.replaced = append(lg.replaced, e.ID)
				default:
					p.spreadBy = spreadBy
					lg.replaced = append(lg.replaced, e.ID+" (for "+strings.Join(spreadBy, ", ")+")")
				}
				continue
			}
			why, ok := rollback(b, old, err)
			if ok {
				progress = true
				p.state, p.why = contract.PluginActive, why
				if changed[e.ID] {
					p.rolledBack, p.rbCfg = true, e.Config
				}
				lg.rolledBack = append(lg.rolledBack, e.ID)
				continue
			}
			p.in, p.state, p.why = nil, contract.PluginFailed, err.Error()+"; "+why
			p.failed, p.failedCfg = true, e.Config
			p.failProv = map[string]*instance{}
			for _, s := range p.m.Requires {
				p.failProv[s] = b.provider(s)
			}
		}
	}

	for id, p := range next {
		if _, ok := want[id]; !ok {
			if p.in != nil || p.state != contract.PluginOff {
				lg.off = append(lg.off, id)
			}
			p.in, p.state, p.why, p.spreadBy = nil, contract.PluginOff, "", nil
			p.failed, p.failedCfg, p.failProv = false, nil, nil
			p.rolledBack, p.rbCfg = false, nil
			continue
		}
		if going[id] && !resolved[id] {
			p.in = nil
		}
		switch p.state {
		case contract.PluginPending:
			if !resolved[id] {
				lg.pending = append(lg.pending, id)
			}
		case contract.PluginFailed:
			lg.failed = append(lg.failed, id)
		}
	}

	return &Prepared{
		rt: rt, set: b.freeze(rt.gen+1, rt.cl), entries: slices.Clone(entries), pos: pos,
		plugs: next, want: want, fresh: fresh, lg: lg, statuses: preparedStatuses(next, lg.rolledBack),
	}, nil
}

func goingProviders(p *plug, cur *Set, going map[string]bool) []string {
	var out []string
	for _, s := range p.m.Requires {
		if sv, ok := cur.services[s]; ok && sv.by != nil && going[sv.by.id] && !slices.Contains(out, sv.by.id) {
			out = append(out, sv.by.id)
		}
	}
	sort.Strings(out)
	return out
}

func sameProviders(b *builder, requires []string, cur *Set) bool {
	for _, s := range requires {
		if b.provider(s) != cur.services[s].by {
			return false
		}
	}
	return true
}

func sameFailProviders(b *builder, p *plug) bool {
	for _, s := range p.m.Requires {
		if b.provider(s) != p.failProv[s] {
			return false
		}
	}
	return true
}

func rollback(b *builder, old *instance, applyErr error) (string, bool) {
	if old == nil {
		return "no running instance to roll back to", false
	}
	for s, from := range old.took {
		if b.provider(s) != from {
			return "cannot roll back: the service " + s + " the running instance took is now provided by another instance", false
		}
	}
	if err := b.adopt(old, true); err != nil {
		return "cannot roll back: " + err.Error(), false
	}
	return "new configuration failed to apply; still running the previous one: " + applyErr.Error(), true
}

func (rt *Runtime) apply(b *builder, m contract.Manifest, cfg json.RawMessage) (*instance, error) {
	rt.seq++
	in := &instance{
		id: m.ID, m: m, config: bytes.Clone(cfg), seq: rt.seq,
		provided: map[string]any{}, took: map[string]*instance{},
	}
	s := &session{rt: rt, mu: b.mu, b: b, in: in, open: true}
	in.cx = &pctx{s: s}
	b.mu.Lock()
	b.members = append(b.members, in)
	b.mu.Unlock()

	panicked := true
	key := hook.Key{Slot: hook.SlotRuntime, PluginID: m.ID, Event: hook.EventApplyPanic}
	err := rt.guard.Call(key, func() error {
		err := m.Apply(in.cx)
		panicked = false
		if err != nil {
			return fmt.Errorf("plugin %s: %w", m.ID, err)
		}
		return nil
	})
	b.mu.Lock()
	if err == nil {
		err = s.err
	}
	if err == nil {
		err = sameSlots(m.Slots, slotSet(s.parts))
		if err != nil {
			err = fmt.Errorf("plugin %s: %w", m.ID, err)
		}
	}
	if err == nil {
		s.open, s.b = false, nil
		in.parts = slices.Clone(s.parts)
	}
	b.mu.Unlock()
	if err != nil {
		if !panicked {
			rt.count(m.ID, hook.EventApplyFailed)
		}
		rt.log.Error("plugin failed to apply", "plugin", m.ID, "err", err)

		in.unwind()
		b.mu.Lock()
		s.open, s.b = false, nil
		b.drop(in)
		b.mu.Unlock()

		in.unwind()
		return nil, fmt.Errorf("apply: %w", err)
	}
	return in, nil
}

func (rt *Runtime) commitView(want map[string]Entry) {
	rt.stMu.Lock()
	defer rt.stMu.Unlock()
	for id, p := range rt.plugs {
		_, wanted := want[id]
		rt.view[id] = view{state: p.state, why: p.why, spreadBy: slices.Clone(p.spreadBy), in: p.in, wanted: wanted}
	}
}

type Status struct {
	ID    string
	State contract.PluginState

	Why string

	SpreadBy []string

	Current *InstanceStatus

	Retiring []InstanceStatus
}

type InstanceStatus struct {
	Sets []SetInFlight

	Cleaning bool
	Tasks    []TaskStatus

	StuckCleanups int

	ObserverCallsHanging int
}

type SetInFlight struct {
	Gen      uint64
	InFlight int64
}

func (in *instance) status() InstanceStatus {
	in.mu.Lock()
	defer in.mu.Unlock()
	st := InstanceStatus{StuckCleanups: in.stuckCleanups}
	for _, t := range in.tasks {
		st.Tasks = append(st.Tasks, t.status())
	}
	ps := slices.Clone(in.parts)
	if in.repub != nil {
		ps = append(ps, in.repub.parts...)
	}
	for _, p := range ps {
		if q, ok := p.impl.(*hook.ObserveQueue); ok {
			st.ObserverCallsHanging += q.Abandoned()
		}
	}
	in.hung = slices.DeleteFunc(in.hung, func(q *hook.ObserveQueue) bool { return q.Abandoned() == 0 })
	for _, q := range in.hung {
		st.ObserverCallsHanging += q.Abandoned()
	}
	return st
}

func (st InstanceStatus) hanging() bool {
	return st.StuckCleanups > 0 || st.ObserverCallsHanging > 0 ||
		slices.ContainsFunc(st.Tasks, func(t TaskStatus) bool { return t.Running })
}

func (rt *Runtime) Statuses() []Status {
	rt.stMu.Lock()
	defer rt.stMu.Unlock()
	cur := rt.cur.Load()
	retiring := map[*instance][]SetInFlight{}
	for s := range rt.live {
		if s == cur {
			continue
		}
		for _, m := range s.members {
			if !slices.Contains(cur.members, m) {
				retiring[m] = append(retiring[m], SetInFlight{Gen: s.gen, InFlight: s.inflight.Load()})
			}
		}
	}
	for m := range rt.disposing {
		if _, ok := retiring[m]; !ok {
			retiring[m] = nil
		}
	}
	hung := map[*instance]InstanceStatus{}
	for m := range rt.hanging {
		if is := m.status(); is.hanging() {
			hung[m] = is
		} else {
			delete(rt.hanging, m)
		}
	}
	out := make([]Status, 0, len(rt.view))
	for _, id := range slices.Sorted(maps.Keys(rt.view)) {
		v := rt.view[id]
		st := Status{ID: id, State: v.state, Why: v.why, SpreadBy: v.spreadBy}
		if v.in != nil {
			is := v.in.status()
			st.Current = &is
		}
		for m, sets := range retiring {
			if m.id != id {
				continue
			}
			is := m.status()
			slices.SortFunc(sets, func(x, y SetInFlight) int { return compareSeq(x.Gen, y.Gen) })
			is.Sets = sets
			_, is.Cleaning = rt.disposing[m]
			st.Retiring = append(st.Retiring, is)
		}

		if !v.wanted && rt.ran[id] && len(st.Retiring) == 0 {
			st.State = contract.PluginDisposed
		}
		for m, is := range hung {
			if m.id == id {
				st.Retiring = append(st.Retiring, is)
			}
		}
		out = append(out, st)
	}
	return out
}
