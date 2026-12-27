package engine

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

func reversed(cands []contract.Candidate) ([]int, error) {
	order := make([]int, len(cands))
	for i := range order {
		order[i] = len(cands) - 1 - i
	}
	return order, nil
}

func (f *fx) strategyOf(name string) *fakeStrategy {
	f.t.Helper()
	for _, s := range f.strategies {
		if s.name == name {
			return s
		}
	}
	f.t.Fatalf("no fake strategy %q", name)
	return nil
}

func accountsAt(ids []string, priorities []int) func(*fx) {
	return func(f *fx) {
		f.accounts = nil
		for i, id := range ids {
			f.accounts = append(f.accounts, account.Account{ID: id, Adapter: "up", Models: []string{"m"}, Priority: priorities[i]})
		}
	}
}

func TestRoundByPriorityThenStrategy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsAt([]string{"x", "top", "y"}, []int{1, 2, 1}),
			scripted(&l, func(int, string) error { return fail() }),
			withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1"}}),
			func(f *fx) { f.strategyOf("s1").order = reversed })
		defer f.stop()
		f.serve(false)
		l.want(t, "top", "y", "x")
		asked, models := f.strategyOf("s1").seen()
		if !reflect.DeepEqual(asked, [][]string{{"x", "y"}}) || !slices.Equal(models, []string{"m"}) {
			t.Fatalf("the strategy was asked about %v for the models %v, want once, about [x y] for m", asked, models)
		}
	})
}

func TestStrategyAskedOnceARound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a1", "a2"), scripted(&l, func(int, string) error { return fail() }),
			withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1"}}))
		defer f.stop()
		f.serve(false)
		l.want(t, "a1", "a2", "a1")
		if n := f.j.count("s1.Order"); n != 2 {
			t.Fatalf("the strategy was asked %d times, want 2, once for each round", n)
		}
	})
}

func TestNoStrategyAsked(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mods   []func(*fx)
		models map[string]ModelPolicy
		want   []string
	}{
		{
			"the model is given none",
			[]func(*fx){accountsAt([]string{"a", "b", "c"}, []int{0, 3, 0})},
			map[string]ModelPolicy{"m2": {Strategy: "s1"}},
			[]string{"b", "a", "c"},
		},
		{
			"one candidate in each bucket",
			[]func(*fx){accountsAt([]string{"a", "b"}, []int{-1, 5})},
			map[string]ModelPolicy{"m": {Strategy: "s1"}},
			[]string{"b", "a"},
		},

		{
			"the two ends of an int",
			[]func(*fx){accountsAt([]string{"lo", "mid", "hi"}, []int{math.MinInt, 0, math.MaxInt})},
			nil,
			[]string{"hi", "mid", "lo"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				mods := append(slices.Clone(tc.mods), scripted(&l, func(int, string) error { return fail() }),
					withStrategies("s1"), withModels(tc.models), func(f *fx) { f.kind.retries = len(tc.want) - 1 })
				f := newFx(t, mods...)
				defer f.stop()
				f.serve(false)
				l.want(t, tc.want...)
				if n := f.j.count("s1.Order"); n != 0 {
					t.Fatalf("the strategy was asked %d times, want none", n)
				}
			})
		})
	}
}

func TestStrategyThatFailsFallsBackToTheConfiguredOrder(t *testing.T) {
	for _, tc := range []struct {
		name  string
		order func([]contract.Candidate) ([]int, error)
		panic bool
	}{
		{name: "it panics", panic: true},
		{name: "an index twice", order: func([]contract.Candidate) ([]int, error) { return []int{1, 1}, nil }},
		{name: "too few", order: func([]contract.Candidate) ([]int, error) { return []int{1}, nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, accountsFor("a1", "a2"), scripted(&l, func(int, string) error { return nil }),
					withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1"}}),
					func(f *fx) { f.strategyOf("s1").order = tc.order })
				defer f.stop()
				if tc.panic {
					f.panicAt("s1.Order")
				}
				if rec := f.serve(false); rec.Code != http.StatusOK {
					t.Fatalf("status %d, want 200", rec.Code)
				}
				l.want(t, "a1")
				if n := f.count(hook.SlotStrategy, "strategy-s1", hook.EventFailOpen); n != 1 {
					t.Errorf("fail_open counted %d times, want 1", n)
				}
				if n := f.count(hook.SlotStrategy, "strategy-s1", hook.EventPanic); tc.panic != (n == 1) {
					t.Errorf("panic counted %d times; the strategy panicked: %v", n, tc.panic)
				}
				var warned bool
				for _, m := range f.logged("WARN") {
					warned = warned || m["slot"] == hook.SlotStrategy && m["plugin"] == "strategy-s1"
				}
				if !warned {
					t.Errorf("no warning of the strategy's failure:\n%s", f.logs.String())
				}
			})
		})
	}
}

func TestMissingStrategyFallsBackToTheConfiguredOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a1", "a2"), scripted(&l, func(int, string) error { return nil }),
			withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1"}}),
			func(f *fx) { f.strategyOf("s1").order = reversed })
		defer f.stop()
		opts := *f.eng.opts.Load()
		opts.Models = map[string]ModelPolicy{"m": {Strategy: "gone"}}
		f.eng.setOptions(opts)
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", rec.Code)
		}
		l.want(t, "a1")
		if n := f.count(SlotEngine, "", EventStrategyMissing); n != 1 {
			t.Errorf("%s counted %d times, want 1", EventStrategyMissing, n)
		}
		var warned bool
		for _, m := range f.logged("WARN") {
			warned = warned || m["strategy"] == "gone" && m["model"] == "m"
		}
		if !warned || f.j.count("s1.Order") != 0 {
			t.Errorf("warned %v, s1 asked %d times; want a warning and s1 not asked:\n%s", warned, f.j.count("s1.Order"), f.logs.String())
		}
	})
}

func aliased(f *fx) {
	f.accounts = []account.Account{
		{ID: "a1", Adapter: "up", Models: []string{"m"}, UpstreamNames: map[string]string{"m": "up-m"}},
		{ID: "a2", Adapter: "up", Models: []string{"m"}},
	}
}

func (f *fx) targets() []contract.Target {
	_, snaps, _ := f.ups[0].sent()
	out := make([]contract.Target, len(snaps))
	for i, s := range snaps {
		out[i] = s.Target
	}
	return out
}

func TestAttemptSentForTheUpstreamName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, aliased, scripted(&l, func(n int, _ string) error {
			if n != 1 {
				return nil
			}
			return &contract.Failure{
				Category: contract.SourceDead, Status: http.StatusNotFound,
				Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "up-m", Until: time.Now().Add(time.Minute)},
			}
		}))
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", rec.Code)
		}
		want := []contract.Target{{AccountID: "a1", Adapter: "up", Model: "up-m"}, {AccountID: "a2", Adapter: "up", Model: "m"}}
		if got := f.targets(); !reflect.DeepEqual(got, want) {
			t.Fatalf("targets %+v, want %+v", got, want)
		}
		var cooled []contract.CooldownRecord
		for _, c := range f.eng.AccountState(time.Now()).Cooldowns {
			if c.AccountID == "a1" {
				cooled = append(cooled, c)
			}
		}
		if len(cooled) != 1 || cooled[0].Model != "m" {
			t.Fatalf("cooldowns of a1 %+v, want one, of the model m", cooled)
		}
		if n := f.count(SlotEngine, "", EventAccountFail); n != 0 {
			t.Fatalf("the account table refused the failure %d times:\n%s", n, f.logs.String())
		}
		f.serve(false)
		time.Sleep(time.Minute)
		f.serve(false)
		l.want(t, "a1", "a2", "a2", "a1")
		if _, ok := f.eng.progress.since(modelkey.Key("m"), nil, time.Now()); !ok {
			t.Error("no progress of m")
		}
		if _, ok := f.eng.progress.since(modelkey.Key("up-m"), nil, time.Now()); ok {
			t.Error("progress of up-m, the upstream name")
		}
	})
}

func TestDirectKeyCallTakesNoStrategy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withDirect, scripted(&l, func(n int, _ string) error {
			if n == 1 {
				return nil
			}
			return fail()
		}), withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1", Affinity: AffinitySession}}),
			func(f *fx) {
				f.accounts = []account.Account{
					{ID: "a1", Adapter: "up", Models: []string{"m"}, Credential: contract.NewCredential([]byte(poolKey))},
					{ID: "t1", Adapter: "up", Models: []string{"m"}, UpstreamNames: map[string]string{"m": "up-m"}, Template: true},
					{ID: "t2", Adapter: "up", Models: []string{"m"}, Template: true},
				}
			})
		defer f.stop()
		if rec := f.serveReq(f.directReq("m", false)); rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", rec.Code)
		}
		f.serveReq(f.directReq("m", false))
		l.want(t, "t1", "t1", "t1", "t1")
		for i, tg := range f.targets() {
			if tg.Model != "up-m" {
				t.Errorf("attempt %d is sent for %q, want the upstream name up-m", i+1, tg.Model)
			}
		}
		if n := f.j.count("s1.Order"); n != 0 {
			t.Errorf("the strategy was asked %d times, want none", n)
		}
		if st := f.eng.AccountState(time.Now()); len(st.Affinities) != 0 {
			t.Errorf("session records %+v, want none", st.Affinities)
		}
		if strings.Contains(f.logs.String(), EventStrategyMissing) {
			t.Error("a strategy was looked for")
		}
	})
}

func TestStrategyToldTheModelTheEngineRoutesBy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, accountsFor("a1", "a2"), withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1"}}),
			func(f *fx) { f.kind.onEstimate = func(call *contract.Call) { call.Model = "written" } })
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", rec.Code)
		}
		if _, models := f.strategyOf("s1").seen(); !slices.Equal(models, []string{"m"}) {
			t.Fatalf("the strategy was told the models %v, want [m]", models)
		}
	})
}

func TestFullAccountGivesWayAcrossPriorities(t *testing.T) {
	one := admission.Limits{MaxConcurrency: 1}
	for _, tc := range []struct {
		name   string
		lo     admission.Limits
		hi2    bool
		calls  int
		waitLo int
		want   []string
	}{
		{name: "a lower account has room", calls: 2, want: []string{"hi", "lo"}},
		{name: "an account of the same priority comes first", hi2: true, calls: 2, want: []string{"hi", "hi2"}},
		{name: "all are full: the call waits on both and takes the first freed", lo: one, calls: 3, waitLo: 1, want: []string{"hi", "lo", "lo"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				holds := map[int]chan struct{}{1: make(chan struct{}), 2: make(chan struct{})}
				f := newFx(t, func(f *fx) {
					f.accounts = []account.Account{
						{ID: "hi", Adapter: "up", Models: []string{"m"}, Priority: 10, Limits: one},
						{ID: "lo", Adapter: "up", Models: []string{"m"}, Limits: tc.lo},
					}
					if tc.hi2 {
						f.accounts = append(f.accounts, account.Account{ID: "hi2", Adapter: "up", Models: []string{"m"}, Priority: 10})
					}
				}, scripted(&l, holding(holds)))
				defer f.stop()
				var wg sync.WaitGroup
				codes := make([]int, tc.calls)
				for i := range codes {
					wg.Go(func() { codes[i] = f.serve(false).Code })
					synctest.Wait()
				}
				if want := tc.calls - 2; f.eng.admit.Waiting("hi") != want || f.eng.admit.Waiting("lo") != tc.waitLo {
					t.Errorf("waiting on hi %d, on lo %d; want %d and %d", f.eng.admit.Waiting("hi"), f.eng.admit.Waiting("lo"), want, tc.waitLo)
				}
				close(holds[2])
				synctest.Wait()
				close(holds[1])
				wg.Wait()
				l.want(t, tc.want...)
				for i, code := range codes {
					if code != http.StatusOK {
						t.Errorf("call %d: status %d, want 200", i+1, code)
					}
				}
			})
		})
	}
}

func (f *fx) coolModelOn(id, model string, d time.Duration) {
	f.t.Helper()
	err := f.acct.Fail(id, 1, model, &contract.Failure{
		Category: contract.Transient,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: model, Until: time.Now().Add(d)},
	}, false, time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
}

func TestGiveWayAfterTheDemotion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		var mu sync.Mutex
		hi1 := 0
		one := admission.Limits{MaxConcurrency: 1}
		f := newFx(t, func(f *fx) {
			f.accounts = []account.Account{
				{ID: "hi1", Adapter: "up", Models: []string{"m"}, Priority: 10, Limits: one},
				{ID: "hi2", Adapter: "up", Models: []string{"m", "ohi2"}, Priority: 10, Limits: one},
				{ID: "lo", Adapter: "up", Models: []string{"m", "olo"}, Limits: one},
			}
			f.kind.retries = 5
			f.kind.backoffBase = 10 * time.Second
			f.kind.backoffMax = 30 * time.Second
		}, scripted(&l, func(_ int, acct string) error {
			switch acct {
			case "hi1":
				mu.Lock()
				hi1++
				n := hi1
				mu.Unlock()
				if n <= 2 {
					return fail()
				}
			case "hi2", "lo":
				<-hold
			}
			return nil
		}))
		defer f.stop()
		f.coolModelOn("hi2", "m", 14*time.Second)
		f.coolModelOn("lo", "m", 14*time.Second)
		var wg sync.WaitGroup
		var code int
		wg.Go(func() { code = f.serve(false).Code })
		synctest.Wait()
		time.Sleep(15 * time.Second)
		f.callFor(&wg, "ohi2")
		synctest.Wait()
		f.callFor(&wg, "olo")
		synctest.Wait()
		time.Sleep(25 * time.Second)
		synctest.Wait()
		sent, waiting := l.sent(), f.eng.admit.Waiting("lo")
		close(hold)
		wg.Wait()
		if waiting != 0 || !slices.Equal(sent, []string{"hi1", "hi1", "hi2", "lo", "hi1"}) {
			t.Fatalf("by second 40 sent %v, %d waiting on lo; want hi1 hi1 hi2 lo hi1 and none", sent, waiting)
		}
		if code != http.StatusOK {
			t.Fatalf("status %d, want 200", code)
		}
	})
}

func TestStrategyOrderIsIndexesToTry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a1", "a2", "a3"), scripted(&l, func(int, string) error { return fail() }),
			withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1"}}),
			func(f *fx) {
				f.strategyOf("s1").order = func([]contract.Candidate) ([]int, error) { return []int{1, 2, 0}, nil }
			})
		defer f.stop()
		f.serve(false)
		l.want(t, "a2", "a3", "a1")
	})
}

func TestRankKeepsTheConfiguredOrderWithinAPriority(t *testing.T) {
	var cands []account.Candidate
	var high, low []string
	for i := range 20 {
		id := fmt.Sprintf("c%02d", i)
		p := 0
		if i%3 == 0 {
			p = 1
			high = append(high, id)
		} else {
			low = append(low, id)
		}
		cands = append(cands, account.Candidate{Account: contract.UpstreamAccount{ID: id}, Priority: p})
	}
	var got []string
	for _, c := range (&run{}).rank(cands) {
		got = append(got, c.Account.ID)
	}
	if want := slices.Concat(high, low); !slices.Equal(got, want) {
		t.Fatalf("the order is %v, want %v", got, want)
	}
}

func TestTranslationFailureCoolsTheCallersName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTranslated, func(f *fx) {
			f.translator.reqErr = errors.New("cannot translate")
			f.accounts = []account.Account{
				{ID: "a1", Adapter: "up2", Models: []string{"m"}, UpstreamNames: map[string]string{"m": "up-m"}},
				{ID: "a2", Adapter: "up", Models: []string{"m"}},
			}
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", rec.Code)
		}
		var cooled []contract.CooldownRecord
		for _, c := range f.eng.AccountState(time.Now()).Cooldowns {
			if c.AccountID == "a1" {
				cooled = append(cooled, c)
			}
		}
		if len(cooled) != 1 || cooled[0].Model != "m" || f.count(SlotEngine, "", EventAccountFail) != 0 {
			t.Fatalf("cooldowns of a1 %+v, refusals %d; want one, of m, and none refused", cooled, f.count(SlotEngine, "", EventAccountFail))
		}
	})
}
