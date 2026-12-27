package persist

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

const (
	EventSaveFailed = "save_failed"

	EventSaveLockWait = "save_lock_wait"

	EventRestoreSkippedPrefix = "restore_skipped_"
)

const memoryOnly = "memory only"

type Choice struct {
	Store hook.Part[contract.Store]

	MemoryOnly bool
}

func (c Choice) Where() string {
	if c.MemoryOnly {
		return memoryOnly
	}
	return c.Store.PluginID
}

var errNoStore = errors.New("persist: no store plugin is enabled, Godwit does not start: " +
	"every restart would begin with empty cooldowns and quotas and hit accounts that are known to be limited" +
	". Enable a store plugin under `plugins`, " +
	"or set `allow_memory_only_state: true` to keep the state in memory only")

func Select(set *pluginrt.Set, allowMemoryOnly bool) (Choice, error) {
	st, has := set.Store()
	switch {
	case has && allowMemoryOnly:
		return Choice{}, fmt.Errorf("persist: store plugin %q is enabled and allow_memory_only_state is true, "+
			"which contradict each other (the state would be saved, and would not): "+
			"remove the plugin from `plugins` to keep the state in memory only, "+
			"or remove allow_memory_only_state to save it", st.PluginID)
	case has:
		return Choice{Store: st}, nil
	case allowMemoryOnly:
		return Choice{MemoryOnly: true}, nil
	default:
		return Choice{}, errNoStore
	}
}

func WarnMemoryOnly(log *slog.Logger) {
	log.Warn("the state is kept in memory only (allow_memory_only_state): " +
		"a restart loses the cooldowns, quotas and session affinity, " +
		"and accounts that were limited before it will be tried again")
}

func (s *Saver) Restore(ctx context.Context, allowMemoryOnly bool, now time.Time) (where string, err error) {
	set, release := s.rt.Acquire()
	defer release()
	c, err := Select(set, allowMemoryOnly)
	if err != nil {
		return "", err
	}
	s.SetChoice(c)
	if c.MemoryOnly {
		WarnMemoryOnly(s.log)
		return c.Where(), nil
	}
	id := c.Store.PluginID
	state, err := hook.Do(s.g, hook.Site{Method: hook.StoreLoad, PluginID: id}, func() (contract.State, error) {
		return c.Store.Impl.Load(ctx)
	})
	if err != nil {
		return "", fmt.Errorf("persist: the saved state could not be read, Godwit does not start: %w", err)
	}
	res := s.accounts.Restore(state, now)

	attrs := []any{"plugin", id, "placed", res.Placed}
	if len(res.Skipped) > 0 {
		var skipped []any
		for _, r := range slices.Sorted(maps.Keys(res.Skipped)) {
			n := res.Skipped[r]
			skipped = append(skipped, slog.Int(string(r), n))
			for range n {
				s.g.Count(hook.Key{Slot: hook.SlotStore, PluginID: id, Event: EventRestoreSkippedPrefix + string(r)})
			}
		}
		attrs = append(attrs, slog.Group("skipped", skipped...))
	}
	s.log.Info("saved state read back", attrs...)
	return c.Where(), nil
}
