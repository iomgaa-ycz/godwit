package persist_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
)

func TestFinalSavesBeforeStopCleansUp(t *testing.T) {
	st := newFakeStore()
	w := newWorld(t, st, accts(1))
	if _, err := w.saver.Restore(context.Background(), false, now); err != nil {
		t.Fatal(err)
	}
	w.rateLimit(t, "a0")

	if err := w.saver.Final(); err != nil {
		t.Fatal(err)
	}
	disposed, atSave := st.wasDisposed()
	if disposed || len(atSave) != 1 || atSave[0] {
		t.Fatalf("after Final: disposed = %v, disposed when each Save began = %v; want a store that is not disposed and one Save, made before it", disposed, atSave)
	}

	w.stop(t)
	if disposed, _ := st.wasDisposed(); !disposed {
		t.Error("the store's OnDispose has not run after Stop")
	}
}

func TestSaverChoiceMemoryOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newFakeStore()
		w := newSwapWorld(t, map[string]*fakeStore{"a": st}, "", accts(1))
		defer w.stop(t)
		defer w.finish(t, st)

		where, err := w.saver.Restore(context.Background(), true, now)
		if err != nil || where != "memory only" {
			t.Fatalf("Restore = %q, %v; want memory only", where, err)
		}
		w.useStore(t, "a")
		w.saver.Start()
		w.rateLimit(t, "a0")
		time.Sleep(5 * time.Second)
		wantSaves(t, st, "5s with the choice memory only", 0)

		w.choose(t, false)
		w.rateLimit(t, "a0")
		time.Sleep(3 * time.Second)
		wantSaves(t, st, "3s after the choice became a store", 1)
	})
}

func TestSaverChoiceFollowsStoreInstance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		oldSt, newSt := newFakeStore(), newFakeStore()
		w := newSwapWorld(t, map[string]*fakeStore{"old": oldSt, "new": newSt}, "old", accts(2))
		defer w.stop(t)
		defer w.finish(t, newSt)

		where, err := w.saver.Restore(context.Background(), false, now)
		if err != nil || where != storeID {
			t.Fatalf("Restore = %q, %v; want %q", where, err, storeID)
		}
		w.saver.Start()
		w.rateLimit(t, "a0")
		time.Sleep(3 * time.Second)
		wantSaves(t, oldSt, "the old instance", 1)

		w.useStore(t, "new")
		w.choose(t, false)
		w.rateLimit(t, "a1")
		time.Sleep(3 * time.Second)
		wantSaves(t, oldSt, "the old instance after the swap", 1)
		wantSaves(t, newSt, "the new instance", 1)
		if n := len(newSt.firstSaved().Cooldowns); n != 2 {
			t.Errorf("the new instance was given %d cooldowns, want the 2 of the table", n)
		}
	})
}

func wantSettled(t *testing.T, settled <-chan struct{}, at string, want bool) {
	t.Helper()
	synctest.Wait()
	select {
	case <-settled:
		if !want {
			t.Errorf("at %s: settled is closed, want it open: the Save has not returned", at)
		}
	default:
		if want {
			t.Errorf("at %s: settled is open, want it closed", at)
		}
	}
}

func saveToWorld(t *testing.T, cur, next *fakeStore) (*world, hook.Part[contract.Store]) {
	t.Helper()
	w := newSwapWorld(t, map[string]*fakeStore{"cur": cur, "next": next}, "cur", accts(2))
	t.Cleanup(func() { w.stop(t) })
	t.Cleanup(func() { w.finish(t, cur) })
	pr, part := w.prepareStore(t, "next")
	t.Cleanup(func() { w.discard(t, pr) })
	t.Cleanup(next.openGate)
	return w, part
}

func TestSaveTo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cur, next := newFakeStore(), newFakeStore()
		w, part := saveToWorld(t, cur, next)
		w.saver.Start()
		w.rateLimit(t, "a0")

		settled, err := w.saver.SaveTo(context.Background(), part)
		if err != nil {
			t.Fatal(err)
		}
		wantSettled(t, settled, "the return of SaveTo", true)
		wantSaves(t, next, "SaveTo", 1)
		if n := len(next.firstSaved().Cooldowns); n != 1 {
			t.Errorf("the new store was given %d cooldowns, want the one of a0", n)
		}
		wantSaves(t, cur, "SaveTo", 0)

		time.Sleep(3 * time.Second)
		wantSaves(t, cur, "3s later", 1)
		wantSaves(t, next, "3s later", 1)
	})
}

func TestSaveToFailure(t *testing.T) {
	cases := []struct {
		name       string
		outcome    string
		wantErr    error
		wantPanics uint64
	}{
		{name: "an error", outcome: outcomeErr, wantErr: errDisk},
		{name: "a panic", outcome: outcomePanic, wantPanics: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cur, next := newFakeStore(), newFakeStore(c.outcome)
				w, part := saveToWorld(t, cur, next)
				w.saver.Start()
				w.rateLimit(t, "a0")
				time.Sleep(3 * time.Second)
				wantSaves(t, cur, "the change settled", 1)

				settled, err := w.saver.SaveTo(context.Background(), part)
				wantSettled(t, settled, "the return of SaveTo", true)
				if err == nil || (c.wantErr != nil && !errors.Is(err, c.wantErr)) || !strings.Contains(err.Error(), storeID) {
					t.Fatalf("SaveTo = %v, want an error naming the plugin %q (%v)", err, storeID, c.wantErr)
				}
				if got := w.count(persist.EventSaveFailed); got != 1 {
					t.Errorf("save_failed = %d, want 1", got)
				}
				if got := w.count(hook.EventPanic); got != c.wantPanics {
					t.Errorf("panic = %d, want %d", got, c.wantPanics)
				}
				warns := w.logs.at(slog.LevelWarn)
				if len(warns) != 1 {
					t.Fatalf("%d warnings, want 1: %+v", len(warns), warns)
				}
				if _, ok := warns[0].attrs["retry_in"]; ok || strings.Contains(warns[0].msg, "again") {
					t.Errorf("the warning promises a retry that nobody makes: %+v", warns[0])
				}
				time.Sleep(10 * time.Second)
				wantSaves(t, cur, "10s after the failed SaveTo", 1)
				wantSaves(t, next, "10s after the failed SaveTo", 1)
			})
		})
	}
}

func TestSaveToTimeout(t *testing.T) {
	cases := []struct {
		name    string
		callers time.Duration
		want    time.Duration
	}{
		{name: "the limit of Final", want: 10 * time.Second},
		{name: "a limit of the caller that is shorter", callers: 3 * time.Second, want: 3 * time.Second},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cur, next := newFakeStore(), newFakeStore(outcomeBlock)
				w, part := saveToWorld(t, cur, next)
				w.saver.Start()

				ctx := context.Background()
				if c.callers > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, c.callers)
					defer cancel()
				}
				start := time.Now()
				settled, err := w.saver.SaveTo(ctx, part)
				if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), storeID) {
					t.Fatalf("SaveTo = %v, want a deadline error naming the plugin %q", err, storeID)
				}
				wantSettled(t, settled, "the limit", false)
				if took := time.Since(start); took != c.want {
					t.Errorf("SaveTo took %v, want %v", took, c.want)
				}
				wantSaves(t, next, "the limit", 1)

				w.rateLimit(t, "a0")
				waitBegan := time.Now().Add(2 * time.Second)
				for _, step := range []struct {
					at   time.Duration
					want uint64
				}{{9900 * time.Millisecond, 0}, {10100 * time.Millisecond, 1}} {
					sleepTo(waitBegan, step.at)
					synctest.Wait()
					if got := w.count(persist.EventSaveLockWait); got != step.want {
						t.Errorf("%v after the wait began: save_lock_wait = %d, want %d", step.at, got, step.want)
					}
					if got := len(w.logs.at(slog.LevelError)); uint64(got) != step.want {
						t.Errorf("%v after the wait began: %d error records, want %d", step.at, got, step.want)
					}
					wantSaves(t, cur, "while the Save into the new store has not returned", 0)
					wantSettled(t, settled, "while the Save into the new store has not returned", false)
				}

				next.gate <- struct{}{}
				wantSettled(t, settled, "the Save into the new store returned", true)
				wantSaves(t, cur, "the Save into the new store returned", 1)
				wantSaves(t, next, "the Save into the new store returned", 1)
			})
		})
	}
}

func TestSaveToWaitsForLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cur, next := newFakeStore(outcomeBlock), newFakeStore()
		w, part := saveToWorld(t, cur, next)
		t.Cleanup(cur.openGate)
		w.saver.Start()
		w.rateLimit(t, "a0")
		time.Sleep(2*time.Second + time.Millisecond)
		wantSaves(t, cur, "the write of the change", 1)

		start := time.Now()
		settled, err := w.saver.SaveTo(context.Background(), part)
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "has not returned") {
			t.Fatalf("SaveTo = %v, want the error that the Save before it has not returned", err)
		}
		wantSettled(t, settled, "the limit: no Save into the new store was started", true)
		if took := time.Since(start); took != 10*time.Second {
			t.Errorf("SaveTo took %v, want 10s", took)
		}
		wantSaves(t, next, "the limit", 0)

		cur.gate <- struct{}{}
		synctest.Wait()
		settled, err = w.saver.SaveTo(context.Background(), part)
		if err != nil {
			t.Fatalf("SaveTo after the Save returned = %v, want nil", err)
		}
		wantSettled(t, settled, "the second SaveTo", true)
		wantSaves(t, next, "the second SaveTo", 1)
	})
}

func TestSaverRequestSave(t *testing.T) {
	cases := []struct {
		name       string
		memoryOnly bool
		wantSaves  int
	}{
		{name: "a burst of requests is one write", wantSaves: 1},
		{name: "memory only writes nothing", memoryOnly: true, wantSaves: 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st := newFakeStore()
				w := newWorld(t, st, accts(1))
				defer w.stop(t)
				defer w.finish(t, st)
				w.saver.SetChoice(persist.Choice{MemoryOnly: c.memoryOnly})
				start := time.Now()
				w.saver.Start()

				w.saver.RequestSave()
				time.Sleep(500 * time.Millisecond)
				w.saver.RequestSave()
				sleepTo(start, 1900*time.Millisecond)
				wantSaves(t, st, "1.9s, before the delay of the first request is over", 0)
				sleepTo(start, 2100*time.Millisecond)
				wantSaves(t, st, "2.1s", c.wantSaves)
				sleepTo(start, 6*time.Second)
				wantSaves(t, st, "6s: the second request was in the same write", c.wantSaves)
			})
		})
	}
}
