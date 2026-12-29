package weighted

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

func (s *strategy) poolSizes() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for key, p := range s.pools {
		out[key] = len(p.seats)
	}
	return out
}

func TestSweepDropsExpiredSeatsAndEmptyPools(t *testing.T) {
	now := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	s := newStrategy()
	s.pools["gone"] = &pool{seats: map[string]*seat{"a": {expiresAt: now}, "b": {expiresAt: now.Add(-time.Hour)}}}
	s.pools["part"] = &pool{seats: map[string]*seat{"a": {expiresAt: now}, "b": {weight: 2, current: 5, expiresAt: now.Add(1)}}}
	s.pools["live"] = &pool{seats: map[string]*seat{"a": {expiresAt: now.Add(time.Hour)}}}
	s.pools["bare"] = &pool{seats: map[string]*seat{}}
	s.sweep(now)
	if got := s.poolSizes(); !maps.Equal(got, map[string]int{"part": 1, "live": 1}) {
		t.Fatalf("pools %v", got)
	}
	if st := s.pools["part"].seats["b"]; st == nil || st.weight != 2 || st.current != 5 {
		t.Fatalf("the seat still in use became %+v", st)
	}
}

func TestSweepRunsHourlyAndStopsWithThePlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := slog.New(slog.DiscardHandler)
		i := slices.IndexFunc(contract.Registered(), func(m contract.Manifest) bool { return m.ID == ID })
		rt, err := pluginrt.New([]contract.Manifest{contract.Registered()[i]}, hook.NewGuard(log), log)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := rt.Stop(context.Background()); err != nil {
				t.Error(err)
			}
		}()
		if err := rt.Reconcile([]pluginrt.Entry{{ID: ID}}); err != nil {
			t.Fatal(err)
		}
		set, release := rt.Acquire()
		part, ok := set.Strategy(ID)
		release()
		if !ok {
			t.Fatal("the strategy is not registered")
		}
		s := part.Impl.(*strategy)

		m, scoped := modelkey.Key("m"), modelkey.Key("m")+"\x00scope/0011223344556677"
		pooled(t, s, "scope/0011223344556677", "m", cands(1, 1))
		time.Sleep(30 * time.Minute)
		pooled(t, s, "", "m", cands(1))
		want := func(when string, pools map[string]int) {
			t.Helper()
			synctest.Wait()
			if got := s.poolSizes(); !maps.Equal(got, pools) {
				t.Fatalf("%s: pools %v, want %v", when, got, pools)
			}
		}
		time.Sleep(23*time.Hour + 29*time.Minute)
		want("before a day has passed", map[string]int{m: 1, scoped: 2})
		time.Sleep(time.Minute)
		want("when the scoped pool is a day old", map[string]int{m: 1})
		pooled(t, s, "", "m", cands(1))
		time.Sleep(23 * time.Hour)
		want("the refreshed pool within its day", map[string]int{m: 1})
		time.Sleep(time.Hour)
		want("after the last pool expired", map[string]int{})

		if got := pooled(t, s, "scope/0011223344556677", "m", cands(1, 1)); got != "a" {
			t.Fatalf("a collected pool started again with %s", got)
		}
		if err := rt.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if tasks := rt.Statuses()[0]; tasks.Current != nil || len(tasks.Retiring) != 0 {
			t.Fatalf("the stopped plugin still runs %+v", tasks)
		}
		time.Sleep(48 * time.Hour)
		want("after the plugin stopped", map[string]int{scoped: 2})
	})
}

func TestSweepRunsBesideCalls(t *testing.T) {
	s := newStrategy()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			s.sweep(time.Now().Add(2 * seatKeep))
		}
	}()
	for range 200 {
		pooled(t, s, "p", "m", cands(2, 1))
	}
	<-done
}
