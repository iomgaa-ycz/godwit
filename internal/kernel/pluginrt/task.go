package pluginrt

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

const taskStopTimeout = 10 * time.Second

type task struct {
	name   string
	run    func(context.Context) error
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu      sync.Mutex
	started bool
	exited  bool
	stuck   bool
	err     string
}

func newTask(name string, run func(context.Context) error) *task {
	ctx, cancel := context.WithCancel(context.Background())
	return &task{name: name, run: run, ctx: ctx, cancel: cancel, done: make(chan struct{})}
}

type TaskStatus struct {
	Name string

	Running bool

	Err string

	Stuck bool
}

func (t *task) status() TaskStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	return TaskStatus{Name: t.name, Running: t.started && !t.exited, Err: t.err, Stuck: t.stuck}
}

func (rt *Runtime) startTask(in *instance, t *task) {
	t.mu.Lock()
	t.started = true
	t.mu.Unlock()
	go func() {
		defer close(t.done)
		var failed bool
		var msg string
		key := hook.Key{Slot: hook.SlotRuntime, PluginID: in.id, Event: hook.EventTaskPanic}
		perr := rt.guard.Call(key, func() error {
			runErr := t.run(t.ctx)

			if runErr == nil || (t.ctx.Err() != nil && errors.Is(runErr, context.Canceled)) {
				return nil
			}
			failed, msg = true, runErr.Error()
			return nil
		})
		t.mu.Lock()
		defer t.mu.Unlock()
		t.exited = true
		switch {
		case perr != nil:

			t.err = perr.Error()
		case failed:
			t.err = msg
			rt.count(in.id, hook.EventTaskFailed)
			rt.log.Error("plugin background task failed; not restarted",
				"plugin", in.id, "task", t.name, "err", msg)
		}
	}()
}

func (rt *Runtime) stopTask(in *instance, t *task) {
	t.cancel()
	t.mu.Lock()
	started := t.started
	t.mu.Unlock()
	if !started {
		return
	}
	timer := time.NewTimer(taskStopTimeout)
	defer timer.Stop()
	select {
	case <-t.done:
	case <-timer.C:
		t.mu.Lock()
		t.stuck = true
		t.mu.Unlock()
		rt.count(in.id, hook.EventTaskStuck)
		rt.log.Warn("plugin background task did not stop; given up on, going on with the cleanup",
			"plugin", in.id, "task", t.name, "waited", taskStopTimeout.String())
	}
}
