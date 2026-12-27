package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type watchdogExpiry struct {
	account string
	first   bool
	wait    time.Duration
}

func watchdogExpiries(t *testing.T, f *fx) []watchdogExpiry {
	t.Helper()
	var out []watchdogExpiry
	for _, e := range watchdogExpiryTimes(t, f) {
		out = append(out, e.watchdogExpiry)
	}
	return out
}

type timedExpiry struct {
	watchdogExpiry
	at time.Time
}

func watchdogExpiryTimes(t *testing.T, f *fx) []timedExpiry {
	t.Helper()
	var out []timedExpiry
	dec := json.NewDecoder(strings.NewReader(f.logs.String()))
	for dec.More() {
		var rec struct {
			Msg     string    `json:"msg"`
			Time    time.Time `json:"time"`
			Account string    `json:"account"`
			First   bool      `json:"first"`
			Wait    int64     `json:"wait"`
		}
		if err := dec.Decode(&rec); err != nil {
			t.Fatal(err)
		}
		if rec.Msg == "stream watchdog expired" {
			out = append(out, timedExpiry{watchdogExpiry{rec.Account, rec.First, time.Duration(rec.Wait)}, rec.Time})
		}
	}
	return out
}

func withWaits(a account.Account, w account.WatchdogWaits) account.Account {
	a.Watchdog = w
	return a
}

func waitsOn(id string, w account.WatchdogWaits) func(*fx) {
	return func(f *fx) {
		for i := range f.accounts {
			if f.accounts[i].ID == id {
				f.accounts[i].Watchdog = w
			}
		}
	}
}

func reloadWaits(t *testing.T, f *fx, accts ...account.Account) {
	t.Helper()
	plan, err := account.NewPlan(accts,
		func(string, json.RawMessage) (any, error) { return struct{}{}, nil },
		func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	f.acct.Apply(plan)
}

func kindWaits(first, gap time.Duration) func(*fx) {
	return func(f *fx) { f.kind.firstTimeout, f.kind.gapTimeout = first, gap }
}

func stall(ctx context.Context, delay time.Duration) *timedStream {
	s := timed(ctx, nil, delay)
	s.ignoreContext = true
	return s
}

func TestAccountEventGapWait(t *testing.T) {
	for _, tc := range []struct {
		name   string
		waits  account.WatchdogWaits
		delay  time.Duration
		expiry time.Duration
	}{
		{"account gap of 30s", account.WatchdogWaits{EventGap: 30 * time.Second}, 40 * time.Second, 30 * time.Second},
		{"account gap of 120s outlasts a 20s pause", account.WatchdogWaits{EventGap: 120 * time.Second}, 20 * time.Second, 0},
		{"unset keeps the kind gap of 15s", account.WatchdogWaits{}, 20 * time.Second, 15 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, streamDefaults, waitsOn("a1", tc.waits), func(f *fx) {
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						return contract.Reply{Stream: timed(ctx, []contract.Event{content("first"), content("second"), endEv()}, time.Second, tc.delay, 0)}, nil
					}
				})
				defer f.stop()
				start := time.Now()
				f.serve(true)
				if tc.expiry == 0 {
					if got := f.count(SlotEngine, "", EventWatchdog); got != 0 {
						t.Fatalf("watchdogs=%d, want 0", got)
					}
					f.wantOutcome(contract.OutcomeSuccess, 200)
					return
				}
				if elapsed := time.Since(start); elapsed != tc.expiry+time.Second {
					t.Fatalf("elapsed=%v, want %v", elapsed, tc.expiry+time.Second)
				}
				want := []watchdogExpiry{{account: "a1", first: false, wait: tc.expiry}}
				if got := watchdogExpiries(t, f); !reflect.DeepEqual(got, want) {
					t.Fatalf("expiries=%+v, want %+v", got, want)
				}
			})
		})
	}
}

func TestAccountFirstEventWait(t *testing.T) {
	for _, tc := range []struct {
		name   string
		waits  account.WatchdogWaits
		delay  time.Duration
		expiry time.Duration
	}{
		{"account first of 60s under the kind 240s", account.WatchdogWaits{FirstEvent: 60 * time.Second}, 100 * time.Second, 60 * time.Second},
		{"unset keeps the kind first of 240s", account.WatchdogWaits{}, 300 * time.Second, 240 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, accountsFor("a1", "a2"), streamDefaults, waitsOn("a1", tc.waits), func(f *fx) {
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						if at.Target.AccountID == "a2" {
							return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
						}
						time.Sleep(time.Second)
						return contract.Reply{Stream: stall(ctx, tc.delay)}, nil
					}
				})
				defer f.stop()
				start := time.Now()
				f.serve(true)
				if elapsed := time.Since(start); elapsed != tc.expiry+time.Second {
					t.Fatalf("elapsed=%v, want %v", elapsed, tc.expiry+time.Second)
				}
				want := []watchdogExpiry{{account: "a1", first: true, wait: tc.expiry}}
				if got := watchdogExpiries(t, f); !reflect.DeepEqual(got, want) {
					t.Fatalf("expiries=%+v, want %+v", got, want)
				}
			})
		})
	}
}

func TestWatchdogWaitsFollowTheAccountOfEachAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sends := 0
		f := newFx(t, accountsFor("a1", "a2"), streamDefaults, waitsOn("a1", account.WatchdogWaits{FirstEvent: 60 * time.Second}), func(f *fx) {
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				sends++
				if sends > 2 {
					return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
				}
				time.Sleep(time.Second)
				return contract.Reply{Stream: stall(ctx, 300*time.Second)}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		want := []watchdogExpiry{
			{account: "a1", first: true, wait: 60 * time.Second},
			{account: "a2", first: true, wait: 240 * time.Second},
		}
		if got := watchdogExpiries(t, f); !reflect.DeepEqual(got, want) {
			t.Fatalf("expiries=%+v, want %+v", got, want)
		}
	})
}

func TestTemplateAccountWatchdogWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withDirect, streamDefaults, noRetries, waitsOn("t1", account.WatchdogWaits{EventGap: 90 * time.Second}), func(f *fx) {
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{Stream: timed(ctx, []contract.Event{content("first"), content("second"), endEv()}, time.Second, 100*time.Second, 0)}, nil
			}
		})
		defer f.stop()
		f.serveReq(f.directReq("m", true))
		want := []watchdogExpiry{{account: "t1", first: false, wait: 90 * time.Second}}
		if got := watchdogExpiries(t, f); !reflect.DeepEqual(got, want) {
			t.Fatalf("expiries=%+v, want %+v", got, want)
		}
	})
}

func TestAccountWaitsCannotOpenADisabledLayer(t *testing.T) {
	for _, tc := range []struct {
		name       string
		first, gap time.Duration
		waits      account.WatchdogWaits
		delays     []time.Duration
	}{
		{"kind first disabled, account writes first", 0, 15 * time.Second, account.WatchdogWaits{FirstEvent: 30 * time.Second}, []time.Duration{5 * time.Minute, time.Second, 0}},
		{"kind gap disabled, account writes gap", 4 * time.Minute, 0, account.WatchdogWaits{EventGap: 30 * time.Second}, []time.Duration{time.Second, 5 * time.Minute, 0}},
		{"kind first disabled, account writes both", 0, 15 * time.Second, account.WatchdogWaits{FirstEvent: 30 * time.Second, EventGap: 60 * time.Second}, []time.Duration{5 * time.Minute, 16 * time.Second, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, kindWaits(tc.first, tc.gap), waitsOn("a1", tc.waits), func(f *fx) {
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						return contract.Reply{Stream: timed(ctx, []contract.Event{content("one"), content("two"), endEv()}, tc.delays...)}, nil
					}
				})
				defer f.stop()
				f.serve(true)
				if got := f.count(SlotEngine, "", EventWatchdog); got != 0 {
					t.Fatalf("watchdogs=%d, want 0: %s", got, f.logs.String())
				}
				if got := watchdogExpiries(t, f); len(got) != 0 {
					t.Fatalf("expiries=%+v, want none", got)
				}
				f.wantOutcome(contract.OutcomeSuccess, 200)
			})
		})
	}
}

func TestWatchdogWaitsFreezeAtAttemptStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		original := account.WatchdogWaits{FirstEvent: 60 * time.Second}
		reloaded := account.WatchdogWaits{FirstEvent: 120 * time.Second}
		sends := 0
		f := newFx(t, kindWaits(240*time.Second, 15*time.Second), waitsOn("a1", original), func(f *fx) {
			f.kind.retries = 1
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				sends++
				if sends == 1 {
					reloadWaits(t, f, withWaits(f.accounts[0], reloaded))
				}
				time.Sleep(time.Second)
				return contract.Reply{Stream: stall(ctx, 300*time.Second)}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		want := []watchdogExpiry{
			{account: "a1", first: true, wait: 60 * time.Second},
			{account: "a1", first: true, wait: 120 * time.Second},
		}
		if got := watchdogExpiries(t, f); !reflect.DeepEqual(got, want) {
			t.Fatalf("expiries=%+v, want %+v", got, want)
		}
	})
}

func TestWatchdogWaitsSurviveAnEmptyReplyReask(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		original := account.WatchdogWaits{FirstEvent: 60 * time.Second}
		reloaded := account.WatchdogWaits{FirstEvent: 120 * time.Second}
		sends := 0
		var reasked time.Time
		f := newFx(t, continuationFixture, kindWaits(240*time.Second, 15*time.Second), waitsOn("a1", original), func(f *fx) {
			f.ups[1].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				sends++
				switch sends {
				case 1:
					reloadWaits(t, f, withWaits(f.accounts[0], reloaded))
					return contract.Reply{Stream: f.stream(thought("old"), errEv(emptyFailure()))}, nil
				case 2:
					reasked = time.Now()
					return contract.Reply{Stream: stall(ctx, 300*time.Second)}, nil
				}
				return contract.Reply{Stream: f.stream(content("done"), endEv())}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		if f.count(SlotEngine, "", EventEmptyReask) != 1 {
			t.Fatalf("reasks=%d journal=%v", f.count(SlotEngine, "", EventEmptyReask), f.j.all())
		}
		got := watchdogExpiryTimes(t, f)
		if len(got) != 1 || got[0].watchdogExpiry != (watchdogExpiry{account: "a1", first: true, wait: 60 * time.Second}) {
			t.Fatalf("expiries=%+v, want one at the frozen 60s", got)
		}
		if elapsed := got[0].at.Sub(reasked); elapsed != 60*time.Second {
			t.Fatalf("reask expired after %v, want the frozen 60s", elapsed)
		}
	})
}

func TestContinuationKeepsTheOriginalWatchdogWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		original := account.WatchdogWaits{FirstEvent: 60 * time.Second}
		reloaded := account.WatchdogWaits{FirstEvent: 120 * time.Second}
		var continued time.Time
		f := newFx(t, continuationFixture, kindWaits(240*time.Second, 15*time.Second), waitsOn("a1", original), func(f *fx) {
			f.ups[1].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				switch at.Seq {
				case 1:
					reloadWaits(t, f, withWaits(f.accounts[0], reloaded))
					return contract.Reply{Stream: f.stream(metadata("head"), content("hel"), errEv(fail()))}, nil
				case 2:
					continued = time.Now()
					return contract.Reply{Stream: stall(ctx, 300*time.Second)}, nil
				}
				return contract.Reply{Stream: f.stream(content("lo"), endEv())}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		if f.count(SlotEngine, "", EventContinuation) < 1 {
			t.Fatalf("no continuation: journal=%v", f.j.all())
		}
		got := watchdogExpiryTimes(t, f)
		if len(got) != 1 || got[0].watchdogExpiry != (watchdogExpiry{account: "a1", first: true, wait: 60 * time.Second}) {
			t.Fatalf("expiries=%+v, want one at the original 60s", got)
		}
		if elapsed := got[0].at.Sub(continued); elapsed != 60*time.Second {
			t.Fatalf("continuation expired after %v, want the original 60s", elapsed)
		}
	})
}

func TestAccountFirstEventWaitAboveTheKindDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, noRetries, streamDefaults, waitsOn("a1", account.WatchdogWaits{FirstEvent: 600 * time.Second}), func(f *fx) {
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				s := timed(ctx, []contract.Event{content("late"), endEv()}, 700*time.Second, 0)
				s.ignoreContext = true
				return contract.Reply{Stream: s}, nil
			}
		})
		defer f.stop()
		start := time.Now()
		f.serve(true)
		if elapsed := time.Since(start); elapsed != 600*time.Second {
			t.Fatalf("elapsed=%v, want the account's 600s, not the kind's 240s", elapsed)
		}
		want := []watchdogExpiry{{account: "a1", first: true, wait: 600 * time.Second}}
		if got := watchdogExpiries(t, f); !reflect.DeepEqual(got, want) {
			t.Fatalf("expiries=%+v, want %+v", got, want)
		}
	})
}

func TestContinuationKeepsTheOriginalEventGapWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		original := account.WatchdogWaits{EventGap: 20 * time.Second}
		reloaded := account.WatchdogWaits{EventGap: 40 * time.Second}
		var continued time.Time
		f := newFx(t, continuationFixture, kindWaits(240*time.Second, 15*time.Second), waitsOn("a1", original), func(f *fx) {
			f.ups[1].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				switch at.Seq {
				case 1:
					reloadWaits(t, f, withWaits(f.accounts[0], reloaded))
					return contract.Reply{Stream: f.stream(metadata("head"), content("hel"), errEv(fail()))}, nil
				case 2:
					continued = time.Now()
					s := timed(ctx, []contract.Event{content("a"), content("b"), endEv()}, time.Second, 300*time.Second, 0)
					s.ignoreContext = true
					return contract.Reply{Stream: s}, nil
				}
				return contract.Reply{Stream: f.stream(content("lo"), endEv())}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		got := watchdogExpiryTimes(t, f)
		if len(got) != 1 || got[0].watchdogExpiry != (watchdogExpiry{account: "a1", first: false, wait: 20 * time.Second}) {
			t.Fatalf("expiries=%+v, want one at the original 20s gap", got)
		}
		if elapsed := got[0].at.Sub(continued); elapsed != 21*time.Second {
			t.Fatalf("continuation expired after %v, want 1s plus the original 20s", elapsed)
		}
	})
}

func TestEngineReloadOfWatchdogWaitsKeepsTheBreaker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, accountsFor("a1", "a2"))
		defer f.stop()
		f.openBreaker("a1")
		pushback := &contract.Failure{Category: contract.Transient, Pushback: true, Status: http.StatusTooManyRequests}
		if err := f.acct.Fail("a1", 1, "m", pushback, false, time.Now()); err != nil {
			t.Fatal(err)
		}
		waits := account.WatchdogWaits{FirstEvent: 90 * time.Second, EventGap: 240 * time.Second}
		changed := account.Account{ID: "a1", Adapter: "up", Models: []string{"m"}, Watchdog: waits}
		if err := f.eng.Reload(context.Background(), PutAccount(changed)); err != nil {
			t.Fatal(err)
		}
		if st, ok := f.brk("a1"); !ok || st.State != breaker.Open || st.Generation != 1 {
			t.Fatalf("breaker of a1: %+v, want it kept, open, generation 1", st)
		}
		cands, _ := f.acct.Candidates("m", time.Now().Add(time.Minute), nil, nil)
		if len(cands) != 2 {
			t.Fatalf("candidates %+v, want both accounts", cands)
		}
		for _, c := range cands {
			want := account.WatchdogWaits{}
			if c.Account.ID == "a1" {
				want = waits
			}
			if c.Watchdog != want || c.Generation != 1 {
				t.Fatalf("candidate %s carries %+v at generation %d, want %+v at generation 1", c.Account.ID, c.Watchdog, c.Generation, want)
			}
		}
		for _, a := range f.acct.Accounts() {
			want := account.WatchdogWaits{}
			if a.ID == "a1" {
				want = waits
			}
			if a.Watchdog != want {
				t.Fatalf("the table holds %+v for %s, want %+v", a.Watchdog, a.ID, want)
			}
		}
	})
}

func TestWatchdogWaitsOfAWholeRoundOutliveAReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		original := account.WatchdogWaits{FirstEvent: 60 * time.Second}
		reloaded := account.WatchdogWaits{FirstEvent: 120 * time.Second}
		sends := 0
		f := newFx(t, accountsFor("a1", "a2"), kindWaits(240*time.Second, 15*time.Second), waitsOn("a2", original), func(f *fx) {
			f.kind.retries = 3
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				sends++
				switch sends {
				case 1:
					reloadWaits(t, f, f.accounts[0], withWaits(f.accounts[1], reloaded))
				case 3:
					return contract.Reply{}, fail()
				}
				time.Sleep(time.Second)
				return contract.Reply{Stream: stall(ctx, 300*time.Second)}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		if sends != 4 {
			t.Fatalf("sends=%d, want 4: journal=%v", sends, f.j.all())
		}
		want := []watchdogExpiry{
			{account: "a1", first: true, wait: 240 * time.Second},
			{account: "a2", first: true, wait: 60 * time.Second},
			{account: "a2", first: true, wait: 120 * time.Second},
		}
		if got := watchdogExpiries(t, f); !reflect.DeepEqual(got, want) {
			t.Fatalf("expiries=%+v, want %+v: a2 keeps the round's 60s, then the next round takes 120s", got, want)
		}
	})
}

func TestEffectiveStreamWaitsLayers(t *testing.T) {
	d := contract.GovernanceDefaults{FirstEventTimeout: 240 * time.Second, EventGapTimeout: 15 * time.Second}
	for _, tc := range []struct {
		name       string
		d          contract.GovernanceDefaults
		o          account.WatchdogWaits
		first, gap time.Duration
	}{
		{"nothing written", d, account.WatchdogWaits{}, 240 * time.Second, 15 * time.Second},
		{"both written", d, account.WatchdogWaits{FirstEvent: 60 * time.Second, EventGap: 120 * time.Second}, 60 * time.Second, 120 * time.Second},
		{"only the gap written", d, account.WatchdogWaits{EventGap: 120 * time.Second}, 240 * time.Second, 120 * time.Second},
		{"kind first disabled", contract.GovernanceDefaults{EventGapTimeout: 15 * time.Second}, account.WatchdogWaits{FirstEvent: 60 * time.Second}, 0, 15 * time.Second},
		{"kind gap disabled", contract.GovernanceDefaults{FirstEventTimeout: 240 * time.Second}, account.WatchdogWaits{EventGap: 120 * time.Second}, 240 * time.Second, 0},
		{"both kind layers disabled", contract.GovernanceDefaults{}, account.WatchdogWaits{FirstEvent: 60 * time.Second, EventGap: 120 * time.Second}, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := effectiveStreamWaits(tc.d, tc.o); got.first != tc.first || got.gap != tc.gap {
				t.Fatalf("waits = %+v, want first %v and gap %v", got, tc.first, tc.gap)
			}
		})
	}
}
