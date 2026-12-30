package budgets

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestAReloadKeepsCountsAndReservations(t *testing.T) {
	for _, dir := range []string{"", t.TempDir()} {
		w := newWorld(t, dir, epoch)
		w.load(rules(written("r", "requests", "3", "day"), written("t", "tokens", "100000", "day")))
		w.spend(caller{}, 100, 0, 1)
		old := w.begin(caller{input: 50})
		w.load(rules(written("r", "requests", "2", "day"), written("t", "tokens", "100000", "day")))
		if r := w.rule("r"); r.Used != 1 || r.Reserved != 1 || r.Cap != 2 || !r.CapReached {
			t.Errorf("after the reload = %+v", r)
		}
		w.begin(caller{}).refused(t, 429, "budget_exceeded", `budget "r" (requests per day) is used up; it resets at 2031-03-06T00:00:00Z`, 12*time.Hour)
		old.try("up-big", tokens(7, 0), 1, "USD").end(contract.OutcomeSuccess)
		w.expect("r", 2, 0, 0, 0)
		w.expect("t", 107, 0, 0, 0)
		w.nothingReserved()
		w.load(rules(written("r", "requests", "3", "day"), written("t", "tokens", "100000", "day")))
		w.spend(caller{}, 1, 0, 1)
		running := w.begin(caller{model: "small"})
		if running.admitted() {
			t.Error("a full budget admits a call")
		}
		running.release()
		must(t, w.rt.Reconcile(nil))
		set, release := w.rt.Acquire()
		if len(set.Meter()) != 0 {
			t.Error("the meter is still there")
		}
		release()
		w.abandoned()
		w.load(rules(written("r", "requests", "9", "day")))
		w.expect("r", 3, 0, 0, 0)
	}
}

func TestAPreparedSetChangesNothing(t *testing.T) {
	for _, dir := range []string{"", t.TempDir()} {
		w := newWorld(t, dir, epoch)
		first, err := w.rt.Prepare(w.config(rules(written("r", "requests", "2", "total"))))
		must(t, err)
		if v := stateOf(t, first.Set()).View(); len(v.Rules) != 1 || v.Rules[0].Backfilling != (dir != "") || !v.Rules[0].CycleStart.Equal(epoch.Add(-time.Minute)) {
			t.Errorf("before the first commit = %+v", v)
		}
		must(t, first.Discard())
		w.load(rules(written("r", "requests", "2", "day")))
		w.spend(caller{}, 1, 0, 1)
		w.spend(caller{}, 1, 0, 1)
		w.store(stored("s", "requests", 9, "day"))
		next, err := w.rt.Prepare(w.config(`, "unpriced": "allow", "token_weights": {"input": 9}` + rules(written("r", "requests", "5", "day"), written("new", "tokens", "5", "day"))))
		must(t, err)
		view := stateOf(t, next.Set()).View()
		if len(view.Rules) != 3 || view.Unpriced != "allow" || view.Weights.Input != 9000 {
			t.Fatalf("the prepared view = %+v", view)
		}
		if r := view.Rules[1]; r.ID != "r" || r.Used != 2 || r.Cap != 5 || r.CapReached || r.Backfilling {
			t.Errorf("a known budget = %+v", r)
		}
		if r := view.Rules[0]; r.ID != "new" || r.Used != 0 || r.Backfilling != (dir != "") {
			t.Errorf("an unknown budget = %+v", r)
		}
		if v := w.view(); v.Unpriced != "deny" || v.Weights != budgetsapi.DefaultTokenWeights() || w.rule("r").Cap != 2 {
			t.Errorf("the running view = %+v", v)
		}
		w.begin(caller{}).refused(t, 429, "budget_exceeded", `budget "r" (requests per day) is used up; it resets at 2031-03-06T00:00:00Z`, 12*time.Hour)
		must(t, next.Discard())
		w.expect("r", 2, 0, 0, 0)
	}
}

func TestTheZoneOfTheServerIsCalledLocal(t *testing.T) {
	saved := time.Local
	t.Cleanup(func() { time.Local = saved })
	dir := t.TempDir()
	w := newWorld(t, dir, moment(t, "2031-03-05T10:00:00Z"))
	time.Local = zone(t, "UTC")
	w.store(stored("d", "tokens", 1<<40, "day"))
	entries := w.config("")
	entries[0].Config = []byte(`{"dir": "` + dir + `"}`)
	start := func() {
		must(t, w.rt.Reconcile(entries))
		must(t, w.rt.CheckActive(entries))
		w.counted()
		if got := w.view().Timezone; got != "Local" {
			t.Errorf("timezone = %q", got)
		}
	}
	start()
	w.spend(caller{}, 100, 0, 1)
	w.expect("bud_d", 100, 0, 0, 0)
	w.advance(10 * time.Hour)
	w.spend(caller{}, 7, 0, 1)
	w = w.restarted()
	time.Local = zone(t, "Asia/Shanghai")
	start()
	if r := w.rule("bud_d"); r.Used != 7 || !r.CycleStart.Equal(moment(t, "2031-03-06T00:00:00+08:00")) {
		t.Errorf("in another zone = %+v", r)
	}
}
