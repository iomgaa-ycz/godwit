package pluginrt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

const disposeTimeout = 10 * time.Second

type session struct {
	rt        *Runtime
	mu        *sync.Mutex
	b         *builder
	in        *instance
	republish bool

	open  bool
	parts []*part
	err   error
	stops []func()
}

func (s *session) closed(what string) {
	s.rt.count(s.in.id, hook.EventCtxAfterApply)
	s.rt.log.Warn("plugin used its Ctx after Apply returned; ignored",
		"plugin", s.in.id, "call", what)
}

func (s *session) register(p *part, isNil bool) (contract.Undo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.open {
		s.closed("register " + string(p.key.slot))
		return noUndo, errClosed
	}
	if !slices.Contains(s.in.m.Slots, string(p.key.slot)) {
		return noUndo, s.fail(fmt.Errorf("pluginrt: plugin %s registered in the slot %s, which its manifest's Slots does not list", s.in.id, p.key.slot))
	}
	if p.key.slot == slotPolicy && s.republish {
		s.rt.count(s.in.id, hook.EventPolicyRepublishRejected)
		s.rt.log.Warn("policy registration refused during Republish", "plugin", s.in.id,
			"reason", "policy_requires_configuration_validation")
		return noUndo, s.fail(errors.New("pluginrt: Policy can only be registered during Apply; its table requires configuration validation"))
	}
	if p.key.slot == slotPolicy && p.key.key == contract.StandardPolicy {
		return noUndo, s.fail(fmt.Errorf("pluginrt: policy name %q is reserved for the kernel", contract.StandardPolicy))
	}
	if isNil {
		return noUndo, s.fail(fmt.Errorf("pluginrt: plugin %s registered a nil %s", s.in.id, p.key.slot))
	}
	p.owner, p.republished = s.in, s.republish
	if err := s.b.add(p); err != nil {
		return noUndo, s.fail(fmt.Errorf("pluginrt: plugin %s: %w", s.in.id, err))
	}
	s.parts = append(s.parts, p)
	if q, ok := p.impl.(*hook.ObserveQueue); ok {
		rt := s.rt
		s.pushStop(func() { rt.stopObserver(q) })
	}
	return s.undo(p), nil
}

func (s *session) chain(sl slot, pluginID string, impl any, isNil bool) (contract.Undo, error) {
	if pluginID != s.in.id {
		err := fmt.Errorf("pluginrt: plugin %s registered on the %s chain as %q; a plugin registers under its own ID", s.in.id, sl, pluginID)
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.open {
			s.closed("register " + string(sl))
			return noUndo, errClosed
		}
		return noUndo, s.fail(err)
	}
	return s.register(&part{key: partKey{sl, pluginID}, impl: impl}, isNil)
}

func (s *session) fail(err error) error {
	if s.err == nil {
		s.err = err
	}
	return err
}

func (s *session) pushStop(f func()) {
	if s.republish {
		s.stops = append(s.stops, f)
		return
	}
	s.in.push(f)
}

func noUndo() {}

func (s *session) undo(p *part) contract.Undo {
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case s.open:
			if !p.removed {
				p.removed = true
				s.b.remove(p)
				s.parts = slices.DeleteFunc(s.parts, func(q *part) bool { return q == p })
			}
		case s.in.disposing.Load():
		default:
			s.rt.count(s.in.id, hook.EventUndoWhileRunning)
			s.rt.log.Warn("plugin called an Undo while running; ignored, use Republish",
				"plugin", s.in.id, "slot", string(p.key.slot), "key", p.key.key)
		}
	}
}

type pctx struct {
	s *session
}

var _ contract.Ctx = (*pctx)(nil)

func (c *pctx) ID() string { return c.s.in.id }

func (c *pctx) Config() json.RawMessage { return bytes.Clone(c.s.in.config) }

func (c *pctx) Registry() contract.Registry { return registry{c.s} }

func (c *pctx) applying() bool {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	return c.s.open
}

func (c *pctx) OnDispose(f func()) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	if !c.s.open {
		c.s.closed("OnDispose")
		return
	}
	in, rt := c.s.in, c.s.rt

	if f == nil {

		err := c.s.fail(fmt.Errorf("pluginrt: plugin %s registered a nil OnDispose cleanup", in.id))
		rt.log.Error("plugin registered a nil OnDispose cleanup; this Apply fails", "plugin", in.id, "err", err)
		return
	}
	in.push(func() { rt.runCleanup(in, f) })
}

func (c *pctx) Provide(name string, v any) error {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	in := c.s.in
	if !c.s.open {
		c.s.closed("Provide")
		return errClosed
	}
	if !slices.Contains(in.m.Provides, name) {
		return fmt.Errorf("pluginrt: plugin %s provides %q, which its manifest's Provides does not list", in.id, name)
	}
	if s, ok := c.s.b.services[name]; ok {
		return fmt.Errorf("pluginrt: plugin %s provides %q, which plugin %s already provides in this plugin set", in.id, name, s.by.id)
	}
	c.s.b.services[name] = service{v: v, by: in}
	in.provided[name] = v
	return nil
}

func (c *pctx) Service(name string) (any, bool) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	in := c.s.in
	if !c.s.open {
		c.s.closed("Service")
		return nil, false
	}
	if !slices.Contains(in.m.Requires, name) {
		c.s.rt.count(in.id, hook.EventUndeclared)
		c.s.rt.log.Warn("plugin asked for a service its manifest's Requires does not list",
			"plugin", in.id, "service", name)
		return nil, false
	}
	s, ok := c.s.b.services[name]
	if !ok {
		return nil, false
	}

	in.took[name] = s.by
	return s.v, true
}

func (c *pctx) Go(name string, run func(context.Context) error) error {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	in := c.s.in
	if !c.s.open {
		c.s.closed("Go")
		return errClosed
	}
	if run == nil {
		return fmt.Errorf("pluginrt: plugin %s: task %q has no function", in.id, name)
	}
	if slices.ContainsFunc(in.tasks, func(t *task) bool { return t.name == name }) {
		return fmt.Errorf("pluginrt: plugin %s registered task %q twice", in.id, name)
	}
	t := newTask(name, run)
	in.mu.Lock()
	in.tasks = append(in.tasks, t)
	in.mu.Unlock()
	rt := c.s.rt
	in.push(func() { rt.stopTask(in, t) })
	return nil
}

func (c *pctx) Republisher() (contract.Republisher, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	if !c.s.open {
		c.s.closed("Republisher")
		return nil, errClosed
	}
	return &republisher{rt: c.s.rt, in: c.s.in}, nil
}

func (rt *Runtime) runCleanup(in *instance, f func()) {
	var returned, gaveUp bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		key := hook.Key{Slot: hook.SlotRuntime, PluginID: in.id, Event: hook.EventDisposePanic}
		if err := rt.guard.Call(key, func() error { f(); return nil }); err != nil {
			rt.log.Error("plugin cleanup panicked; going on with the next", "plugin", in.id, "err", err)
		}
		in.mu.Lock()
		returned = true
		if gaveUp {
			in.stuckCleanups--
		}
		in.mu.Unlock()
	}()
	t := time.NewTimer(disposeTimeout)
	defer t.Stop()
	select {
	case <-done:
		return
	case <-t.C:
	}
	in.mu.Lock()
	if returned {
		in.mu.Unlock()
		return
	}
	gaveUp = true
	in.stuckCleanups++
	in.mu.Unlock()
	rt.count(in.id, hook.EventDisposeStuck)
	rt.log.Warn("plugin cleanup did not return; given up on, going on with the next",
		"plugin", in.id, "waited", disposeTimeout.String())
}

var errNotApplied = errors.New("pluginrt: Republish called during the plugin's own Apply; use Ctx.Registry there")
