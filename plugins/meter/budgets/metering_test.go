package budgets

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi/budgetstest"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

func TestEveryEndingIsMetered(t *testing.T) {
	worked := contract.Usage{
		"input_tokens": {Value: 1000}, "output_tokens": {Value: 500}, "cache_read_tokens": {Value: 20_000},
		"cache_write_tokens": {Value: 4000}, "cache_write_1h_tokens": {Value: 1000}, "images": {Value: 9},
	}
	type counts struct{ used, estimated, unpriced int64 }
	for name, tc := range map[string]struct {
		direct                 bool
		run                    func(*running)
		requests, tokens, cost counts
	}{
		"success": {
			run:      func(r *running) { r.try("up-big", worked, 123, "USD").end(contract.OutcomeSuccess) },
			requests: counts{1, 0, 0}, tokens: counts{11_250, 0, 0}, cost: counts{123, 0, 0},
		},
		"failure with usage": {
			run:      func(r *running) { r.try("up-big", worked, 123, "USD").end(contract.OutcomeExhausted) },
			requests: counts{1, 0, 0}, tokens: counts{11_250, 0, 0}, cost: counts{123, 0, 0},
		},
		"two attempts": {
			run: func(r *running) {
				r.try("up-big", tokens(1, 1), 100, "USD").try("up-big", worked, 23, "USD").end(contract.OutcomeSuccess)
			},
			requests: counts{1, 0, 0}, tokens: counts{11_256, 0, 0}, cost: counts{123, 0, 0},
		},
		"no list cost": {
			run:      func(r *running) { r.try("up-big", worked, -1, "USD").end(contract.OutcomeSuccess) },
			requests: counts{1, 0, 0}, tokens: counts{11_250, 0, 0}, cost: counts{0, 0, 1},
		},
		"failure without usage": {run: func(r *running) { r.end(contract.OutcomeExhausted) }},
		"success without usage": {
			run:      func(r *running) { r.end(contract.OutcomeSuccess) },
			requests: counts{1, 0, 0}, tokens: counts{6120, 6120, 0}, cost: counts{18_264, 18_264, 0},
		},
		"direct key": {
			direct:   true,
			run:      func(r *running) { r.try("up-big", worked, 123, "USD").end(contract.OutcomeSuccess) },
			requests: counts{1, 0, 0}, tokens: counts{11_250, 0, 0},
		},
		"direct key without usage": {
			direct: true, run: func(r *running) { r.end(contract.OutcomeSuccess) },
			requests: counts{1, 0, 0}, tokens: counts{6120, 6120, 0},
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, t.TempDir(), epoch)
			w.store(stored("r", "requests", 100, "day"), stored("t", "tokens", 1<<50, "day"), stored("c", "list_cost", 1<<50, "day"))
			w.load("")
			tc.run(w.begin(caller{input: 1000, direct: tc.direct}))
			for restarts := range 2 {
				if restarts > 0 {
					w = w.restarted()
					w.load("")
				}
				w.expect("bud_r", tc.requests.used, tc.requests.estimated, tc.requests.unpriced, 0)
				w.expect("bud_t", tc.tokens.used, tc.tokens.estimated, tc.tokens.unpriced, 0)
				w.expect("bud_c", tc.cost.used, tc.cost.estimated, tc.cost.unpriced, 0)
				w.nothingReserved()
			}
		})
	}
}

func TestACacheHitCountsOneRequestEvenWhenFull(t *testing.T) {
	w := newWorld(t, "", epoch)
	w.store(stored("r", "requests", 0, "day"), stored("t", "tokens", 0, "day"), stored("c", "list_cost", 0, "day"))
	w.load("")
	r := w.session(caller{input: 1000})
	r.CacheHit(tokens(1000, 1000))
	r.end(contract.OutcomeSuccess)
	w.expect("bud_r", 1, 0, 0, 0)
	w.expect("bud_t", 0, 0, 0, 0)
	w.expect("bud_c", 0, 0, 0, 0)
	w.begin(caller{}).refused(t, 429, "budget_exceeded", `budget "bud_c" (list cost per day) is used up; it resets at 2031-03-06T00:00:00Z`, 12*time.Hour)
	w.expect("bud_r", 1, 0, 0, 0)
}

func TestUsageFollowsTheServingModel(t *testing.T) {
	w := newWorld(t, "", epoch)
	w.host.change(func(h *budgetstest.FakeHost) {
		h.Callers = map[budgetstest.Served]string{
			{Account: accountName, UpstreamModel: "up-big"}: "big", {Account: accountName, UpstreamModel: "up-small"}: "small",
			{Account: "acct-two", UpstreamModel: "up-big"}: "alias",
		}
	})
	var list []budgetsapi.Rule
	for _, model := range []string{"big", "small", "alias"} {
		for _, metric := range []string{"requests", "tokens", "list_cost"} {
			r := stored(model+"-"+metric, metric, 1<<40, "day")
			r.ModelPattern = model
			list = append(list, r)
		}
	}
	w.store(list...)
	w.load("")
	r := w.begin(caller{model: "big", input: 10})
	r.try("up-big", tokens(100, 0), 7, "USD").try("up-small", tokens(1000, 0), 9, "USD")
	if w.rule("bud_big-requests").Reserved != 1 || w.rule("bud_small-requests").Reserved != 0 {
		t.Error("the reservation moved to the fallback")
	}
	r.end(contract.OutcomeSuccess)
	w.expect("bud_big-tokens", 100, 0, 0, 0)
	w.expect("bud_big-list_cost", 7, 0, 0, 0)
	w.expect("bud_big-requests", 0, 0, 0, 0)
	w.expect("bud_small-tokens", 1000, 0, 0, 0)
	w.expect("bud_small-list_cost", 9, 0, 0, 0)
	w.expect("bud_small-requests", 1, 0, 0, 0)
	r = w.begin(caller{model: "alias"})
	cost := int64(5)
	w.relay.Put(r.call.ID, "USD", "v", pricingapi.AttemptCost{Seq: 1, ListCostMicros: &cost})
	r.Record(&contract.Attempt{CallID: r.call.ID, Seq: 1, Target: contract.Target{AccountID: "acct-two", Model: "up-big"}}, tokens(3, 0))
	r.end(contract.OutcomeSuccess)
	w.expect("bud_alias-tokens", 3, 0, 0, 0)
	w.expect("bud_alias-list_cost", 5, 0, 0, 0)
	w.expect("bud_alias-requests", 1, 0, 0, 0)
	w.expect("bud_big-tokens", 100, 0, 0, 0)
	w.begin(caller{model: "big"}).try("gone", tokens(11, 0), 1, "USD").end(contract.OutcomeSuccess)
	w.expect("bud_big-tokens", 111, 0, 0, 0)
	w.nothingReserved()
}

func TestABudgetWrittenDuringACallCountsWhatFollows(t *testing.T) {
	w := newWorld(t, "", epoch)
	w.store(stored("old", "tokens", 1<<40, "day"))
	w.load("")
	r, silent := w.begin(caller{input: 50}), w.begin(caller{input: 50})
	r.try("up-big", tokens(100, 0), 1, "USD")
	w.store(stored("new", "tokens", 1<<40, "day"), stored("cost", "list_cost", 1<<40, "day"), stored("count", "requests", 9, "day"))
	r.try("up-big", tokens(30, 0), 2, "USD").end(contract.OutcomeSuccess)
	w.expect("bud_new", 30, 0, 0, 0)
	w.expect("bud_cost", 2, 0, 0, 0)
	w.expect("bud_count", 1, 0, 0, 0)
	silent.end(contract.OutcomeSuccess)
	w.expect("bud_new", 30+50+5120, 50+5120, 0, 0)
	w.expect("bud_cost", 2+350+11_264, 350+11_264, 0, 0)
	w.expect("bud_count", 2, 0, 0, 0)
	w.nothingReserved()
}

func TestTheCycleTurnsOnlyForward(t *testing.T) {
	w := newWorld(t, "", epoch)
	w.store(stored("d", "requests", 3, "day"), stored("t", "tokens", 1<<40, "day"), stored("m", "requests", 100, "month"))
	w.load("")
	w.spend(caller{}, 10, 0, 1)
	long := w.begin(caller{input: 1})
	long.try("up-big", tokens(7, 0), 1, "USD")
	w.expect("bud_t", 17, 0, 0, 0)
	w.advance(12 * time.Hour)
	if d := w.rule("bud_d"); d.Reserved != 1 || d.Used != 0 || !d.CycleStart.Equal(moment(t, "2031-03-06T00:00:00Z")) || !d.CycleEnd.Equal(moment(t, "2031-03-07T00:00:00Z")) {
		t.Errorf("after midnight = %+v", d)
	}
	long.try("up-big", tokens(9, 0), 1, "USD").end(contract.OutcomeSuccess)
	w.expect("bud_t", 9, 0, 0, 0)
	w.expect("bud_d", 1, 0, 0, 0)
	w.expect("bud_m", 2, 0, 0, 0)
	w.advance(-18 * time.Hour)
	w.spend(caller{}, 1, 0, 1)
	w.expect("bud_t", 10, 0, 0, 0)
	w.expect("bud_d", 2, 0, 0, 0)
	if start := w.rule("bud_d").CycleStart; !start.Equal(moment(t, "2031-03-06T00:00:00Z")) {
		t.Errorf("the cycle went back to %s", start)
	}
	w.nothingReserved()
}

func TestNewWeightsApplyToWhatEndsLater(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	const budget = `{"id": "t", "metric": "tokens", "cap": 1000000, "cycle": "month"}`
	w.load(rules(budget))
	w.spend(caller{}, 100, 10, 1)
	old := w.begin(caller{input: 100})
	w.load(`, "token_weights": {"input": 0.5, "output": 2.5}` + rules(budget))
	if got := w.view().Weights; got.Input != 500 || got.Output != 2500 {
		t.Errorf("weights = %+v", got)
	}
	w.store()
	old.try("up-big", tokens(101, 10), 1, "USD").end(contract.OutcomeSuccess)
	w.expect("t", 150+76, 0, 0, 0)
	wrong := w.config(`, "token_weights": {"input": -1}` + rules(budget))
	must(t, w.rt.Reconcile(wrong))
	if got := w.view().Weights.Input; got != 500 {
		t.Errorf("after a refused configuration the input weight is %d", got)
	}
	w.spend(caller{}, 100, 10, 1)
	w.expect("t", 226+75, 0, 0, 0)
	w = w.killedAfterFlush()
	w.load(rules(budget, written("again", "tokens", "5", "month", `, "enforce": false`)))
	w.expect("t", 301, 0, 0, 0)
	w.expect("again", 301, 0, 0, 0)
}

func (w *world) killedAfterFlush() *world {
	w.t.Helper()
	w.flush()
	return w.killed()
}

func TestTotalsStartWhenTheyAreFirstUsed(t *testing.T) {
	const total = `{"id": "t", "metric": "requests", "cap": 100, "cycle": "total"}`
	began := epoch.Add(-time.Minute)
	for _, dir := range []string{"", t.TempDir()} {
		w := newWorld(t, dir, epoch)
		w.load(rules(total))
		if r := w.rule("t"); !r.CycleStart.Equal(began) || !r.CountedSince.Equal(began) || !r.CycleEnd.IsZero() {
			t.Errorf("empty total = %+v", r)
		}
		w.advance(time.Hour)
		w.spend(caller{}, 1, 1, 1)
		if r := w.rule("t"); r.Used != 1 || !r.CycleStart.Equal(began) {
			t.Errorf("total = %+v", r)
		}
	}
}

func TestLargeCountsStopAtTheLargestAmount(t *testing.T) {
	w := newWorld(t, "", epoch)
	w.store(stored("t", "tokens", budgetsapi.MaxCap, "day"), stored("c", "list_cost", budgetsapi.MaxCap, "day"))
	w.load("")
	a, b := w.begin(caller{input: 1 << 60}), w.begin(caller{input: 1 << 60})
	if !a.admitted() || b.admitted() {
		t.Error("a full reservation must keep the next call out")
	}
	b.release()
	a.try("up-big", tokens(1<<52, 1<<52), budgetsapi.MaxCap-1, "USD").try("up-big", tokens(1<<52, 0), 5, "USD").end(contract.OutcomeSuccess)
	w.expect("bud_t", budgetsapi.MaxCap, 0, 0, 0)
	w.expect("bud_c", budgetsapi.MaxCap, 0, 0, 0)
	w.nothingReserved()
	shadow := stored("shadow", "tokens", 0, "week")
	shadow.Enforce = false
	w.store(shadow)
	var open []*running
	for range 1100 {
		open = append(open, w.begin(caller{input: 1 << 60}))
	}
	if r := w.rule("bud_shadow"); r.Reserved != budgetsapi.MaxCap || r.WouldRejectCalls != 1100 {
		t.Errorf("1100 full reservations = %+v", r)
	}
	for _, r := range open {
		r.end(contract.OutcomeCanceled)
	}
	w.nothingReserved()
}
