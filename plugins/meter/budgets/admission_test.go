package budgets

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/budgetsapi"
	"github.com/iomgaa-ycz/godwit/internal/budgetsapi/budgetstest"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

func (r *running) refusal(t *testing.T) (*contract.Reject, *budgetsapi.Refusal) {
	t.Helper()
	r.release()
	var why *budgetsapi.Refusal
	if r.verdict.Kind != hook.VerdictRefused || !errors.As(r.verdict.Reject, &why) {
		t.Fatalf("the call is not refused by a budget: %+v", r.verdict)
	}
	return r.verdict.Reject, why
}

func (r *running) refused(t *testing.T, status int, code, message string, wait time.Duration) {
	t.Helper()
	out, why := r.refusal(t)
	if out.Status != status || out.Code != code || out.Type != "" || out.Message != message || why.Reason != code || why.RetryAfter() != wait {
		t.Errorf("refusal = %+v, %+v\nwant %d %s %q after %s", out, why, status, code, message, wait)
	}
	if want := fmt.Sprintf("budget %q: %s", why.RuleID, code); why.Error() != want {
		t.Errorf("cause = %s, want %s", why, want)
	}
}

func TestEveryScopeCountsItsOwnCalls(t *testing.T) {
	w := newWorld(t, "", epoch)
	scoped := func(id, project, user, key string) budgetsapi.Rule {
		r := stored(id, "requests", 100, "day")
		r.Project, r.UserID, r.KeyID = project, user, key
		return r
	}
	w.store(scoped("all", "", "", ""), scoped("project", "paper", "", ""), scoped("user", "", "usr", ""),
		scoped("both", "paper", "usr", ""), scoped("parent", "", "", "key"), scoped("child", "", "", "child"))
	w.load("")
	for _, c := range []caller{{key: "key", project: "paper"}, {key: "child"}, {key: "child", project: "other"}, {key: "config", project: "paper"}, {}} {
		w.spend(c, 1, 1, 1)
	}
	for id, want := range map[string]int64{"all": 5, "project": 2, "user": 3, "both": 1, "parent": 3, "child": 2} {
		w.expect("bud_"+id, want, 0, 0, 0)
	}
	var order []string
	for _, r := range w.view().Rules {
		order = append(order, strings.TrimPrefix(r.ID, "bud_"))
	}
	if got := strings.Join(order, " "); got != "all project user both child parent" {
		t.Errorf("order = %s", got)
	}
}

func TestModelPatternsMatchTheNormalizedName(t *testing.T) {
	names := []string{"claude-opus-5", "CLAUDE-Opus-5", "vendor/claude-opus-5", "claude-opus-5x", "İ", "i"}
	for pattern, want := range map[string]string{
		"":                       "111111",
		"Claude-OPUS-5":          "110000",
		"claude-*":               "110100",
		"*/CLAUDE-*":             "001000",
		"re:claude-(opus|x)-.*":  "110100",
		"re:(?-i)claude-opus-5":  "110000",
		"re:(?-i)CLAUDE-opus-5":  "000000",
		"re:.*opus-5":            "111000",
		"İ":                      "000010",
		"re:claude-opus-5|other": "110000",
	} {
		w := newWorld(t, "", epoch)
		r := stored("p", "requests", 100, "day")
		r.ModelPattern = pattern
		w.store(r)
		w.load("")
		got := ""
		for _, name := range names {
			before := w.rule("bud_p").Used
			w.begin(caller{model: name}).try("unknown", tokens(1, 1), 1, "USD").end(contract.OutcomeSuccess)
			got += fmt.Sprint(w.rule("bud_p").Used - before)
		}
		if got != want {
			t.Errorf("%q covers %s of %q, want %s", pattern, got, names, want)
		}
	}
}

func TestTheVerdictsOfPatternsAreBounded(t *testing.T) {
	w := newWorld(t, "", epoch)
	r := stored("p", "requests", 1<<40, "day")
	r.ModelPattern = "model-*"
	w.store(r)
	w.load("")
	for i := range 3 * rememberedModels {
		w.begin(caller{model: fmt.Sprintf("model-%d", i)}).try("unknown", tokens(1, 1), 1, "USD").end(contract.OutcomeSuccess)
	}
	w.expect("bud_p", 3*rememberedModels, 0, 0, 0)
	for _, d := range w.env.domains.domains {
		if n := len(d.set.Load().verdicts); n > rememberedModels {
			t.Errorf("%d models are remembered", n)
		}
	}
}

func TestStackedBudgetsRefuseSeparately(t *testing.T) {
	w := newWorld(t, "", epoch)
	all, opus, daily := stored("all", "list_cost", 100_000_000, "week"), stored("opus", "list_cost", 20_000_000, "week"), stored("daily", "requests", 11, "day")
	all.UserID, opus.UserID, opus.ModelPattern, daily.UserID = "usr", "usr", "big", "usr"
	w.store(all, opus, daily)
	w.load("")
	me := caller{key: "child"}
	for range 5 {
		w.spend(me, 1, 1, 4_000_000)
	}
	w.begin(me).refused(t, 429, "budget_exceeded", `budget "bud_opus" (list cost per week) is used up; it resets at 2031-03-10T00:00:00Z`, 108*time.Hour)
	other := caller{key: "key", model: "small"}
	for range 5 {
		w.spend(other, 1, 1, 15_000_000)
	}
	w.expect("bud_all", 95_000_000, 0, 0, 0)
	w.spend(other, 1, 1, 6_000_000)
	w.begin(other).refused(t, 429, "budget_exceeded", `budget "bud_all" (list cost per week) is used up; it resets at 2031-03-10T00:00:00Z`, 108*time.Hour)
	w.expect("bud_all", 101_000_000, 0, 0, 0)
	w.expect("bud_opus", 20_000_000, 0, 0, 0)
	w.expect("bud_daily", 11, 0, 0, 0)
	if !w.rule("bud_opus").CapReached || !w.rule("bud_daily").CapReached {
		t.Error("a full budget does not say so")
	}
	w.spend(caller{key: "stranger"}, 1, 1, 1)
}

func TestTheRefusalNamesTheBudgetThatResetsLast(t *testing.T) {
	for _, tc := range []struct{ full, want string }{
		{"day week month", `budget "bud_month" (requests per month) is used up; it resets at 2031-04-01T00:00:00+08:00`},
		{"month total day", `budget "bud_total" (requests in total) is used up; it does not reset`},
		{"week b-week a-week", `budget "bud_a-week" (requests per week) is used up; it resets at 2031-03-10T00:00:00+08:00`},
		{"b-total a-total", `budget "bud_a-total" (requests in total) is used up; it does not reset`},
	} {
		w := newWorld(t, "", epoch)
		var list []budgetsapi.Rule
		for _, id := range strings.Fields(tc.full) {
			list = append(list, stored(id, "requests", 0, id[strings.Index(id, "-")+1:]))
		}
		w.store(append(list, stored("open", "requests", 5, "total"))...)
		w.load(`, "timezone": "Asia/Shanghai"`)
		out, why := w.begin(caller{}).refusal(t)
		if out.Message != tc.want || (why.Wait == 0) != strings.Contains(tc.want, "in total") {
			t.Errorf("%s: %s after %s\nwant %s", tc.full, out.Message, why.Wait, tc.want)
		}
		w.expect("bud_open", 0, 0, 0, 0)
		w.nothingReserved()
	}
}

func TestTheRefusalNamesMetricAndCycle(t *testing.T) {
	for _, tc := range []struct {
		metric, cycle, want string
		hours               int
	}{
		{"tokens", "day", `budget "bud_x" (standard tokens per day) is used up; it resets at 2031-03-06T00:00:00Z`, 0},
		{"list_cost", "hours", `budget "bud_x" (list cost per 5 hours) is used up; it resets at 2031-03-05T13:00:00Z`, 5},
		{"requests", "hours", `budget "bud_x" (requests per hour) is used up; it resets at 2031-03-05T13:00:00Z`, 1},
		{"tokens", "total", `budget "bud_x" (standard tokens in total) is used up; it does not reset`, 0},
	} {
		w := newWorld(t, "", epoch)
		r := stored("x", tc.metric, 0, tc.cycle)
		r.CycleHours = tc.hours
		w.store(r)
		w.load("")
		if got, _ := w.begin(caller{}).refusal(t); got.Message != tc.want {
			t.Errorf("%s %s: %s\nwant %s", tc.metric, tc.cycle, got.Message, tc.want)
		}
	}
}

func TestOneOfAHundredCallsTakesTheLastPlace(t *testing.T) {
	w := newWorld(t, "", epoch)
	w.store(stored("one", "requests", 1, "day"), stored("wide", "tokens", 1<<50, "week"))
	w.load("")
	var admitted atomic.Int64
	var group sync.WaitGroup
	open := make(chan *running, 100)
	for range 100 {
		group.Go(func() {
			r := w.begin(caller{input: 10})
			if r.admitted() {
				admitted.Add(1)
			}
			open <- r
		})
	}
	group.Wait()
	close(open)
	if admitted.Load() != 1 || w.rule("bud_one").Reserved != 1 || w.rule("bud_wide").Reserved != 10+5*1024 {
		t.Errorf("%d calls are admitted, reserved %d and %d", admitted.Load(), w.rule("bud_one").Reserved, w.rule("bud_wide").Reserved)
	}
	for r := range open {
		r.end(contract.OutcomeCanceled)
	}
	w.nothingReserved()
	w.expect("bud_one", 0, 0, 0, 0)
}

type failingMeter struct {
	contract.Meter
	fail func() error
}

func (m failingMeter) Reserve(context.Context, *contract.Call) error { return m.fail() }

func TestNoReservationOutlivesItsCall(t *testing.T) {
	w := newWorld(t, "", epoch)
	w.store(stored("r", "requests", 100, "day"), stored("t", "tokens", 1<<50, "day"), stored("c", "list_cost", 1<<50, "day"))
	w.load("")
	for name, fail := range map[string]func() error{
		"refused": func() error { return &contract.Reject{Status: http.StatusForbidden, Message: "no"} },
		"error":   func() error { return errors.New("broken") },
		"panic":   func() error { panic("broken") },
	} {
		if r := w.begin(caller{input: 1}, failingMeter{fail: fail}); r.admitted() {
			t.Errorf("%s: the call is admitted", name)
		} else {
			r.release()
		}
	}
	for _, outcome := range []contract.OutcomeKind{contract.OutcomeCanceled, contract.OutcomeDeadline, contract.OutcomeExhausted, contract.OutcomeInternal, contract.OutcomeStalled} {
		r := w.begin(caller{input: 1})
		if w.rule("bud_r").Reserved != 1 {
			t.Error("nothing is reserved while the call runs")
		}
		r.end(outcome)
	}
	r := w.begin(caller{input: 1})
	set, release := w.rt.Acquire()
	must(t, set.Meter()[0].Impl.Settle(t.Context(), r.call, contract.Settlement{Outcome: contract.OutcomeExhausted}))
	release()
	r.release()
	w.nothingReserved()
	w.expect("bud_r", 0, 0, 0, 0)
	r = w.begin(caller{input: 1})
	w.store(stored("t", "tokens", 1<<50, "day"))
	w.view()
	w.store(stored("r", "requests", 100, "day"), stored("t", "tokens", 1<<50, "day"))
	r.try("up-big", tokens(1, 1), 1, "USD").end(contract.OutcomeSuccess)
	w.nothingReserved()
	w.expect("bud_r", 1, 0, 0, 0)
}

func TestTheReservationFollowsTheAverageOutput(t *testing.T) {
	w := newWorld(t, t.TempDir(), epoch)
	w.store(stored("t", "tokens", 1<<50, "day"))
	w.load("")
	reserves := func(w *world, want int64) {
		t.Helper()
		before := w.rule("bud_t").Reserved
		r := w.begin(caller{input: 1000})
		if got := w.rule("bud_t").Reserved - before; got != want {
			t.Errorf("reserved %d, want %d", got, want)
		}
		r.end(contract.OutcomeCanceled)
	}
	reserves(w, 6120)
	w.spend(caller{}, 0, 700, 0)
	w.spend(caller{}, 0, 900, 0)
	reserves(w, 6120)
	w.advance(24 * time.Hour)
	for range 9 {
		w.spend(caller{}, 0, 500, 0)
	}
	reserves(w, 5000)
	w = w.restarted()
	w.load("")
	reserves(w, 5000)
	w.spend(caller{}, 0, 500, 0)
	reserves(w, 3500)
	w.advance(48 * time.Hour)
	reserves(w, 6120)
}

func TestTheDearestServingModelIsReserved(t *testing.T) {
	w := newWorld(t, "", epoch)
	tiered := price(1, 1)
	tiered.Tiers = []pricingapi.Tier{{Above: 200_000, Rates: price(9, 13).Rates}, {Above: 400_000, Rates: price(90, 130).Rates}}
	w.host.change(func(h *budgetstest.FakeHost) {
		h.Prices = budgetstest.Prices{"flat": price(7, 11), "tiered": tiered}
		h.Serving["big"] = []budgetsapi.Route{{Account: "a", UpstreamModel: "flat"}, {Account: "b", UpstreamModel: "tiered"}, {Account: "c", UpstreamModel: "tiered"}, {Account: "d", UpstreamModel: "unlisted"}}
	})
	w.store(stored("c", "list_cost", 1<<50, "day"))
	w.load("")
	for input, want := range map[float64]int64{100_000: 700_000 + 11_264, 200_000: 1_400_000 + 11_264, 300_000: 2_700_000 + 13_312, 400_001: 36_000_090 + 133_120} {
		r := w.begin(caller{input: input})
		if got := w.rule("bud_c").Reserved; got != want {
			t.Errorf("%.0f input tokens reserve %d, want %d", input, got, want)
		}
		r.end(contract.OutcomeCanceled)
	}
}

func TestCostBudgetsNeedAListPrice(t *testing.T) {
	const (
		unlisted = `model "BIG" has no list price`
		off      = `pricing is unavailable for cost budget "bud_a"`
		changed  = `budget currency does not match active pricing for budget "bud_a"`
	)
	noPrice := func(h *budgetstest.FakeHost) { h.Prices = budgetstest.Prices{"up-small": price(1, 2)} }
	pricingOff := func(h *budgetstest.FakeHost) { h.Prices, h.Currency = nil, "" }
	yuan := func(h *budgetstest.FakeHost) { h.Currency = "CNY" }
	for name, tc := range map[string]struct {
		change        func(*budgetstest.FakeHost)
		metric, unset string
		want, problem string
		routes        []string
		allowUsed     int64
		allowMissing  int64
	}{
		"priced":                {metric: "list_cost", routes: []string{"up-big"}, allowUsed: 5},
		"one of two is priced":  {metric: "list_cost", routes: []string{"up-none", "up-big"}, allowUsed: 5},
		"no list price":         {change: noPrice, metric: "list_cost", routes: []string{"up-big"}, want: unlisted, allowMissing: 1},
		"only the fallback":     {change: noPrice, metric: "list_cost", allowMissing: 1},
		"pricing off":           {change: pricingOff, metric: "list_cost", routes: []string{"up-big"}, want: off, problem: "pricing_unavailable", allowMissing: 1},
		"another currency":      {change: yuan, metric: "list_cost", routes: []string{"up-big"}, want: changed, problem: "currency_changed", allowMissing: 1},
		"currency before price": {change: func(h *budgetstest.FakeHost) { noPrice(h); yuan(h) }, metric: "list_cost", routes: []string{"up-big"}, want: changed, problem: "currency_changed", allowMissing: 1},
		"only token budgets":    {change: pricingOff, metric: "requests", routes: []string{"up-big"}, allowUsed: 1},
	} {
		t.Run(name, func(t *testing.T) {
			logged := captureLog(t)
			for _, policy := range []string{"deny", "allow"} {
				w := newWorld(t, "", epoch)
				w.host.change(func(h *budgetstest.FakeHost) {
					h.Serving = map[string][]budgetsapi.Route{}
					for _, upstream := range tc.routes {
						h.Serving["BIG"] = append(h.Serving["BIG"], budgetsapi.Route{Account: accountName, UpstreamModel: upstream})
					}
					if tc.change != nil {
						tc.change(h)
					}
				})
				shadow := stored("shadow", tc.metric, 1000, "day")
				shadow.Enforce = false
				w.store(stored("b", tc.metric, 1000, "day"), stored("a", tc.metric, 1000, "week"), shadow)
				w.load(`, "unpriced": "` + policy + `"`)
				if got := w.rule("bud_a").Problem; got != tc.problem {
					t.Errorf("problem = %q, want %q", got, tc.problem)
				}
				r := w.begin(caller{model: "BIG"})
				if policy == "deny" && tc.want != "" {
					r.refused(t, 403, "model_unpriced", tc.want, 0)
					w.expect("bud_shadow", 0, 0, 0, 0)
					w.store(shadow)
					w.begin(caller{model: "BIG"}).end(contract.OutcomeCanceled)
					w.expect("bud_shadow", 0, 0, 0, 1)
					continue
				}
				if !r.admitted() {
					t.Fatalf("%s: %+v", policy, r.verdict)
				}
				listCost, currency := tc.allowUsed, "USD"
				if tc.metric == "requests" || tc.allowMissing > 0 {
					listCost = -1
				}
				if tc.problem == "currency_changed" {
					listCost, currency = 9, "CNY"
				}
				r.try("up-big", tokens(1, 1), listCost, currency).end(contract.OutcomeSuccess)
				w.expect("bud_a", tc.allowUsed, 0, tc.allowMissing, 0)
				w.nothingReserved()
			}
			if text := logged.String(); strings.Contains(text, accountName) || strings.Contains(text, fmt.Sprint(actualCost)) || strings.Contains(text, "price_rate") ||
				(name == "no list price" || name == "only the fallback") != strings.Contains(text, "set=pricing.models.up-big") {
				t.Errorf("log = %s", text)
			}
		})
	}
}

func TestShadowBudgetsCountWhatTheyWouldRefuse(t *testing.T) {
	w := newWorld(t, "", epoch)
	shadow := stored("shadow", "requests", 2, "day")
	shadow.Enforce = false
	w.store(shadow, stored("hard", "requests", 4, "day"))
	w.load("")
	for range 4 {
		w.spend(caller{}, 1, 1, 1)
	}
	w.begin(caller{}).refused(t, 429, "budget_exceeded", `budget "bud_hard" (requests per day) is used up; it resets at 2031-03-06T00:00:00Z`, 12*time.Hour)
	w.expect("bud_shadow", 4, 0, 0, 2)
	w.expect("bud_hard", 4, 0, 0, 0)
}

func TestTheVerdictSurvivesTheHostReplacingItsRules(t *testing.T) {
	w := newWorld(t, "", epoch)
	w.store(stored("r", "requests", 1<<40, "day"), stored("t", "tokens", 1<<50, "day"))
	w.load("")
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			for range 50 {
				w.spend(caller{input: 3}, 2, 1, 1)
			}
		})
	}
	for i := range 200 {
		w.store(stored("r", "requests", 1<<40-int64(i), "day"), stored("t", "tokens", 1<<50, "day"))
		w.view()
	}
	group.Wait()
	w.expect("bud_r", 400, 0, 0, 0)
	w.expect("bud_t", 400*7, 0, 0, 0)
	w.nothingReserved()
}

func TestRefusalsAreValidRejects(t *testing.T) {
	for c := causePricingUnavailable; c <= causeExceeded; c++ {
		r := &rule{Rule: stored("x", "tokens", 1, "day"), location: time.UTC}
		out := (&refusal{cause: c, rule: r, end: epoch.Add(time.Hour), now: epoch}).reject("m")
		if err := out.Validate(); err != nil || out.Type != "" || out.Code == "" {
			t.Errorf("cause %d: %+v, %v", c, out, err)
		}
	}
}
