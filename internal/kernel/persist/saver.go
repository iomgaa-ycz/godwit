package persist

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

const (
	saveDelay = 2 * time.Second

	lockWarnEvery = 10 * time.Second

	saveTimeout = 10 * time.Second
)

type Saver struct {
	rt       *pluginrt.Runtime
	accounts *account.Table
	g        *hook.Guard
	log      *slog.Logger

	lock chan struct{}

	holder atomic.Value

	again chan struct{}

	memoryOnly atomic.Bool

	ctx    context.Context //nolint:containedctx
	cancel context.CancelFunc

	started atomic.Bool
	done    chan struct{}
}

func NewSaver(rt *pluginrt.Runtime, accounts *account.Table, g *hook.Guard, log *slog.Logger) *Saver {
	ctx, cancel := context.WithCancel(context.Background())
	return &Saver{
		rt: rt, accounts: accounts, g: g, log: log,
		lock:  make(chan struct{}, 1),
		again: make(chan struct{}, 1),
		ctx:   ctx, cancel: cancel,
		done: make(chan struct{}),
	}
}

func (s *Saver) SetChoice(c Choice) { s.memoryOnly.Store(c.MemoryOnly) }

func (s *Saver) Start() {
	if s.started.CompareAndSwap(false, true) {
		go s.loop()
	}
}

func (s *Saver) loop() {
	defer close(s.done)
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.accounts.Changed():
		case <-s.again:
		}
		if !s.sleep(saveDelay) {
			return
		}

		if _, _, err := s.begin(s.ctx, context.Background()); err != nil {
			return
		}
	}
}

func (s *Saver) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-s.ctx.Done():
		return false
	}
}

func (s *Saver) Final() error {
	s.cancel()
	if s.started.Load() {
		<-s.done
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	return s.saveWait(ctx)
}

func (s *Saver) saveWait(ctx context.Context) error {
	done, plugin, err := s.begin(ctx, ctx)
	if err != nil {
		return err
	}
	if done == nil {
		return nil
	}
	return waitSave(ctx, done, plugin)
}

func waitSave(ctx context.Context, done <-chan error, plugin string) error {
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("persist: Save of store plugin %q has not returned: %w", plugin, ctx.Err())
	}
}

func (s *Saver) SaveTo(ctx context.Context, st hook.Part[contract.Store]) (settled <-chan struct{}, err error) {
	ctx, cancel := context.WithTimeout(ctx, saveTimeout)
	defer cancel()
	ch := make(chan struct{})
	if err := s.acquire(ctx); err != nil {
		close(ch)
		return ch, err
	}
	done := s.run(ctx, st, func() { close(ch) }, false)
	if done == nil {
		return ch, nil
	}
	return ch, waitSave(ctx, done, st.PluginID)
}

func (s *Saver) RequestSave() {
	select {
	case s.again <- struct{}{}:
	default:
	}
}

func (s *Saver) begin(lockCtx, saveCtx context.Context) (done <-chan error, plugin string, err error) {
	if err := s.acquire(lockCtx); err != nil {
		return nil, "", err
	}
	set, releaseSet := s.rt.Acquire()
	st, ok := set.Store()
	if !ok || s.memoryOnly.Load() {
		releaseSet()
		s.release()
		return nil, "", nil
	}

	s.clearNotices()
	return s.run(saveCtx, st, releaseSet, true), st.PluginID, nil
}

func (s *Saver) acquire(ctx context.Context) error {
	var tick <-chan time.Time
	if _, bounded := ctx.Deadline(); !bounded {
		t := time.NewTicker(lockWarnEvery)
		defer t.Stop()
		tick = t.C
	}
	var waited time.Duration
	for {
		select {
		case s.lock <- struct{}{}:
			return nil
		case <-ctx.Done():
			return fmt.Errorf("persist: the Save before this one has not returned: %w", ctx.Err())
		case <-tick:
			waited += lockWarnEvery
			id, _ := s.holder.Load().(string)
			s.log.Error("a state write is waiting for the Save before it, which has not returned",
				"plugin", id, "waited", waited)
			s.g.Count(hook.Key{Slot: hook.SlotStore, PluginID: id, Event: EventSaveLockWait})
		}
	}
}

func (s *Saver) release() { <-s.lock }

func (s *Saver) run(ctx context.Context, st hook.Part[contract.Store], releaseSet func(), retry bool) <-chan error {
	state, ok := s.accounts.SnapshotForSave(time.Now())
	if !ok {
		releaseSet()
		s.release()
		return nil
	}
	s.holder.Store(st.PluginID)
	done := make(chan error, 1)
	go func() {
		_, err := hook.Do(s.g, hook.Site{Method: hook.StoreSave, PluginID: st.PluginID}, func() (struct{}, error) {
			return struct{}{}, st.Impl.Save(ctx, state)
		})
		releaseSet()
		s.release()
		if err != nil {
			s.failed(st.PluginID, err, retry)
		}
		done <- err
	}()
	return done
}

func (s *Saver) failed(plugin string, err error, retry bool) {
	s.g.Count(hook.Key{Slot: hook.SlotStore, PluginID: plugin, Event: EventSaveFailed})
	if !retry || s.ctx.Err() != nil {
		s.log.Warn("saving the state failed", "plugin", plugin, "error", err)
		return
	}
	s.log.Warn("saving the state failed, trying again", "plugin", plugin, "retry_in", saveDelay, "error", err)
	s.RequestSave()
}

func (s *Saver) clearNotices() {
	select {
	case <-s.accounts.Changed():
	default:
	}
	select {
	case <-s.again:
	default:
	}
}
