package hook

import (
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	SlotRuntime = "runtime"

	SlotObserver = "observer"
)

const EventPolicyRepublishRejected = "policy_republish_rejected"

const (
	EventPanic = "panic"

	EventApplyFailed      = "apply_failed"
	EventApplyPanic       = "apply_panic"
	EventDisposePanic     = "dispose_panic"
	EventDisposeStuck     = "dispose_stuck"
	EventTaskFailed       = "task_failed"
	EventTaskPanic        = "task_panic"
	EventTaskStuck        = "task_stuck"
	EventUndeclared       = "undeclared_service"
	EventCtxAfterApply    = "ctx_after_apply"
	EventUndoWhileRunning = "undo_while_running"
	EventRepublishBusy    = "republish_busy"
	EventRepublishPanic   = "republish_panic"
	EventRollback         = "rollback"
	EventKeepConflict     = "keep_conflict"
	EventUnrequired       = "unrequired_service"

	EventDropped           = "dropped"
	EventStuck             = "stuck"
	EventStopDropped       = "stop_dropped"
	EventRecordDropped     = "record_dropped"
	EventRecordStopDropped = "record_stop_dropped"
	EventNoObserver        = "no_observer"
)

type Key struct {
	Slot     string
	PluginID string
	Event    string
}

type Guard struct {
	log    *slog.Logger
	counts sync.Map
}

func NewGuard(log *slog.Logger) *Guard {
	if log == nil {
		panic("hook: NewGuard needs a logger")
	}
	return &Guard{log: log}
}

func (g *Guard) Call(key Key, f func() error) (err error) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		var cause error
		if e, ok := r.(error); ok {
			cause = fmt.Errorf("panic: %w", e)
		} else {
			cause = fmt.Errorf("panic: %v", r)
		}
		err = &contract.InternalError{
			Message: fmt.Sprintf("plugin %q in slot %q", key.PluginID, key.Slot),
			Err:     cause,
		}
		g.Count(key)
		g.log.Error("plugin panicked",
			"slot", key.Slot, "plugin", key.PluginID, "event", key.Event,
			"panic", fmt.Sprint(r), "stack", string(debug.Stack()))
	}()
	return f()
}

func (g *Guard) Count(key Key) { g.Add(key, 1) }

func (g *Guard) Add(key Key, n uint64) {
	if n == 0 {
		return
	}
	c, ok := g.counts.Load(key)
	if !ok {
		c, _ = g.counts.LoadOrStore(key, new(atomic.Uint64))
	}
	c.(*atomic.Uint64).Add(n)
}

func (g *Guard) Counts() map[Key]uint64 {
	out := map[Key]uint64{}
	g.counts.Range(func(k, v any) bool {
		out[k.(Key)] = v.(*atomic.Uint64).Load()
		return true
	})
	return out
}
