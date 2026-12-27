package persist_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
)

func sleepTo(start time.Time, d time.Duration) { time.Sleep(time.Until(start.Add(d))) }

func wantSaves(t *testing.T, st *fakeStore, at string, want int) {
	t.Helper()
	synctest.Wait()
	saves, maxRunning := st.stats()
	if saves != want || maxRunning > 1 {
		t.Fatalf("at %s: %d Saves started, up to %d at once; want %d and at most 1", at, saves, maxRunning, want)
	}
}

func TestSaverDebounce(t *testing.T) {
	cases := []struct {
		name   string
		script []string

		final      bool
		wantSaves  int
		wantFailed uint64
		wantPanics uint64
		wantWarns  int
	}{
		{name: "the changes of two seconds are one write", wantSaves: 1},
		{name: "a Save that panics is an error, counted, and the process lives", script: []string{outcomePanic}, wantSaves: 2, wantFailed: 1, wantPanics: 1, wantWarns: 1},
		{name: "Final writes at once and no debounced write follows it", final: true, wantSaves: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st := newFakeStore(c.script...)
				w := newWorld(t, st, accts(5))
				defer w.stop(t)
				defer w.finish(t, st)
				start := time.Now()
				w.saver.Start()
				for _, id := range []string{"a0", "a1", "a2", "a3", "a4"} {
					w.rateLimit(t, id)
					time.Sleep(200 * time.Millisecond)
				}
				if c.final {
					if err := w.saver.Final(); err != nil {
						t.Fatal(err)
					}
				} else {

					sleepTo(start, 1900*time.Millisecond)
					if saves, _ := st.stats(); saves != 0 {
						t.Fatalf("%d Saves at 1.9s, before the delay is over", saves)
					}
					sleepTo(start, 2100*time.Millisecond)
					if saves, _ := st.stats(); saves != 1 {
						t.Fatalf("%d Saves at 2.1s, want the one write", saves)
					}
				}

				sleepTo(start, 4900*time.Millisecond)
				saves, _ := st.stats()
				if saves != c.wantSaves {
					t.Errorf("%d Saves at 4.9s, want %d", saves, c.wantSaves)
				}
				if n := len(st.firstSaved().Cooldowns); n != 5 {
					t.Errorf("the first write has %d cooldowns, want the 5 of the whole burst", n)
				}
				if got := w.count(persist.EventSaveFailed); got != c.wantFailed {
					t.Errorf("save_failed = %d, want %d", got, c.wantFailed)
				}
				if got := w.count(hook.EventPanic); got != c.wantPanics {
					t.Errorf("panic = %d, want %d", got, c.wantPanics)
				}
				if got := len(w.logs.at(slog.LevelWarn)); got != c.wantWarns {
					t.Errorf("%d warnings, want %d", got, c.wantWarns)
				}
				if !c.final {
					if err := w.saver.Final(); err != nil {
						t.Fatal(err)
					}
				}
			})
		})
	}
}

func TestSaverRetryInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newFakeStore(outcomeErr, outcomeErr, outcomeErr)
		w := newWorld(t, st, accts(1))
		defer w.stop(t)
		defer w.finish(t, st)
		start := time.Now()
		w.saver.Start()
		w.rateLimit(t, "a0")

		for _, step := range []struct {
			at    time.Duration
			saves int
			fails uint64
		}{{1900 * time.Millisecond, 0, 0}, {2100 * time.Millisecond, 1, 1}, {3900 * time.Millisecond, 1, 1}, {4100 * time.Millisecond, 2, 2}, {5900 * time.Millisecond, 2, 2}, {6100 * time.Millisecond, 3, 3}} {
			sleepTo(start, step.at)
			wantSaves(t, st, step.at.String(), step.saves)
			if got := w.count(persist.EventSaveFailed); got != step.fails {
				t.Errorf("at %v: save_failed = %d, want %d", step.at, got, step.fails)
			}
			if got := len(w.logs.at(slog.LevelWarn)); got != step.saves {
				t.Errorf("at %v: %d warnings, want %d", step.at, got, step.saves)
			}
		}
		for _, rec := range w.logs.at(slog.LevelWarn) {
			if _, ok := rec.attrs["retry_in"]; !ok {
				t.Errorf("warning %+v while the saver runs lacks retry_in", rec)
			}
		}
		if err := w.saver.Final(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSaverFinalSaveFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newFakeStore(outcomeErr)
		w := newWorld(t, st, accts(1))
		defer w.stop(t)
		w.rateLimit(t, "a0")

		err := w.saver.Final()
		if !errors.Is(err, errDisk) || !strings.Contains(err.Error(), storeID) {
			t.Fatalf("Final = %v, want the Save's error naming the plugin %q", err, storeID)
		}
		warns := w.logs.at(slog.LevelWarn)
		if len(warns) != 1 {
			t.Fatalf("%d warnings, want 1: %+v", len(warns), warns)
		}
		if _, ok := warns[0].attrs["retry_in"]; ok || strings.Contains(warns[0].msg, "again") {
			t.Errorf("the warning of a failed last write promises a retry: %+v", warns[0])
		}
		if got := w.count(persist.EventSaveFailed); got != 1 {
			t.Errorf("save_failed = %d, want 1", got)
		}
		time.Sleep(10 * time.Second)
		wantSaves(t, st, "ten seconds after Final", 1)
	})
}

func TestSaverMemoryOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, nil, accts(1))
		defer w.stop(t)
		defer w.finish(t, nil)
		w.saver.Start()
		w.rateLimit(t, "a0")
		time.Sleep(3 * time.Second)
		if err := w.saver.Final(); err != nil {
			t.Fatal(err)
		}
		for _, level := range []slog.Level{slog.LevelWarn, slog.LevelError} {
			if recs := w.logs.at(level); len(recs) != 0 {
				t.Errorf("%s records with memory only: %+v", level, recs)
			}
		}
	})
}

func TestSaverStuckSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newFakeStore(outcomeBlock, outcomeBlock)
		w := newWorld(t, st, accts(2))
		defer w.stop(t)
		defer w.finish(t, st)
		lockWaits := func(at time.Duration, want uint64) {
			t.Helper()
			if got := w.count(persist.EventSaveLockWait); got != want {
				t.Errorf("%v after the wait began: save_lock_wait = %d, want %d", at, got, want)
			}
			if got := uint64(len(w.logs.at(slog.LevelError))); got != want {
				t.Errorf("%v after the wait began: %d error records, want %d", at, got, want)
			}
		}

		w.saver.Start()
		w.rateLimit(t, "a0")
		time.Sleep(2*time.Second + time.Millisecond)
		wantSaves(t, st, "the first write", 1)

		w.rateLimit(t, "a1")
		waitBegan := time.Now().Add(2 * time.Second)
		for _, step := range []struct {
			at   time.Duration
			want uint64
		}{{9900 * time.Millisecond, 0}, {10100 * time.Millisecond, 1}, {19900 * time.Millisecond, 1}, {20100 * time.Millisecond, 2}} {
			sleepTo(waitBegan, step.at)
			synctest.Wait()
			lockWaits(step.at, step.want)
		}
		errs := w.logs.at(slog.LevelError)
		if len(errs) == 0 {
			t.Fatal("no error record of a write waiting for the Save before it")
		}
		if errs[0].attrs["plugin"] != storeID {
			t.Errorf("error record %+v does not name the plugin", errs[0])
		}
		wantSaves(t, st, "the second error line", 1)

		st.gate <- struct{}{}
		wantSaves(t, st, "the first Save's return", 2)

		start := time.Now()
		err := w.saver.Final()
		if err == nil || !strings.Contains(err.Error(), "has not returned") {
			t.Errorf("Final = %v, want the error that the Save before it has not returned", err)
		}
		if took := time.Since(start); took != 10*time.Second {
			t.Errorf("Final took %v, want 10s", took)
		}
		wantSaves(t, st, "Final's timeout", 2)
		lockWaits(0, 2)

		st.gate <- struct{}{}
		time.Sleep(5 * time.Second)
		wantSaves(t, st, "five seconds after Final", 2)
		if err := w.saver.Final(); err != nil {
			t.Errorf("second Final = %v, want nil", err)
		}
		wantSaves(t, st, "the second Final", 3)
	})
}

func TestSaverFinalSaveStuck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := newFakeStore(outcomeBlock)
		w := newWorld(t, st, accts(1))
		defer w.stop(t)
		defer w.finish(t, st)

		start := time.Now()
		err := w.saver.Final()
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), storeID) {
			t.Errorf("Final = %v, want a deadline error naming the plugin %q", err, storeID)
		}
		if took := time.Since(start); took != 10*time.Second {
			t.Errorf("Final took %v, want 10s", took)
		}
		wantSaves(t, st, "Final's timeout", 1)

		st.gate <- struct{}{}
		if err := w.saver.Final(); err != nil {
			t.Errorf("second Final = %v, want nil", err)
		}
		wantSaves(t, st, "the second Final", 2)
	})
}
