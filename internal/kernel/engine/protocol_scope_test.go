package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const farProto = "p-far"

type poolRun struct {
	Status     int
	RetryAfter string
	Sent       []string
	Skips      []string
	Took       time.Duration
}

func farAccounts(model string, ids ...string) func(*fx) {
	return func(f *fx) {
		f.ups = append(f.ups, &fakeUpstream{f: f, name: "far", proto: farProto})
		for _, id := range ids {
			f.accounts = append(f.accounts, account.Account{ID: id, Adapter: "far", Models: []string{model}})
		}
	}
}

func samePool(t *testing.T, run func(t *testing.T, mixed bool) poolRun) {
	var pure poolRun
	for _, mixed := range []bool{false, true} {
		name := "pure pool"
		if mixed {
			name = "mixed pool"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got := run(t, mixed)
				if !mixed {
					pure = got
					return
				}
				if !reflect.DeepEqual(got, pure) {
					t.Fatalf("the mixed pool gave %+v, the pure pool %+v", got, pure)
				}
			})
		})
	}
}

func far(mixed bool, model string, ids ...string) func(*fx) {
	if !mixed {
		return func(*fx) {}
	}
	return farAccounts(model, ids...)
}

func measured(t *testing.T, f *fx, l *attemptLog, r *http.Request) poolRun {
	t.Helper()
	start := time.Now()
	rec := f.serveReq(r)
	run := poolRun{Status: rec.Code, RetryAfter: rec.Header().Get("Retry-After"), Took: time.Since(start)}
	if l != nil {
		run.Sent = l.sent()
	}
	for _, s := range endRecord(t, f).Call.Skips {
		run.Skips = append(run.Skips, s.Account+"/"+string(s.Reason))
	}
	if n := f.count(SlotEngine, "", EventTranslatorMissing); n != 0 {
		t.Errorf("%d accounts were skipped for a missing translator; an account the protocol cannot reach does not exist for the call", n)
	}
	return run
}

func TestUnreachedAccountsAreNotSources(t *testing.T) {
	samePool(t, func(t *testing.T, mixed bool) poolRun {
		var l attemptLog
		var pools []string
		f := newFx(t, accountsFor("a1", "a2"), far(mixed, "m", "z1"))
		defer f.stop()
		f.ups[0].send = func(_ context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			l.add(try.Target.AccountID)
			pools = append(pools, call.Pool)
			if try.Target.AccountID == "a1" {
				return contract.Reply{}, fail()
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
		run := measured(t, f, &l, f.req(body("m", false)))
		want := ""
		if mixed {
			want = "protocol/" + protoIn
		}
		if slices.ContainsFunc(pools, func(p string) bool { return p != want }) {
			t.Fatalf("pools %q, want each %q", pools, want)
		}
		f.eng.progress.mu.Lock()
		adapter := f.eng.progress.at[modelkey.Key("m")]["a2"].adapter
		f.eng.progress.mu.Unlock()
		if adapter != "up" {
			t.Fatalf("the success of a2 was kept under adapter %q, want up", adapter)
		}
		return run
	})
}

func TestUnreachedAccountsDecideNotFound(t *testing.T) {
	samePool(t, func(t *testing.T, mixed bool) poolRun {
		mods := []func(*fx){accountsFor("a1"), far(mixed, "x", "z1")}
		listed, code, _ := listAndCall(t, "x", mods...)
		if code != http.StatusNotFound || !slices.Equal(listed, []string{"m"}) {
			t.Fatalf("status %d, listed %v; want 404 and only m", code, listed)
		}
		return poolRun{Status: code, Sent: listed}
	})
}

func TestUnreachedAccountsDoNotEndTheWait(t *testing.T) {
	samePool(t, func(t *testing.T, mixed bool) poolRun {
		var l attemptLog
		f := newFx(t, accountsFor("a1"), far(mixed, "m", "z1"), cooldownLimit(5*time.Second), scripted(&l, func(int, string) error { return nil }))
		defer f.stop()
		coolFor(t, f, "a1", 2*time.Second)
		run := measured(t, f, &l, f.req(body("m", false)))
		if run.Status != http.StatusOK || run.Took < 2*time.Second || run.Took >= 3*time.Second {
			t.Fatalf("%+v: the call must wait out the 2 second cooldown", run)
		}
		run.Took = 0
		return run
	})
}

func TestUnreachedAccountsDoNotSetRetryAfter(t *testing.T) {
	samePool(t, func(t *testing.T, mixed bool) poolRun {
		f := newFx(t, accountsFor("a1"), far(mixed, "m", "z1"), cooldownLimit(time.Second))
		defer f.stop()
		coolFor(t, f, "a1", 30*time.Second)
		if mixed {
			coolFor(t, f, "z1", 10*time.Second)
		}
		run := measured(t, f, nil, f.req(body("m", false)))
		if run.Status != http.StatusServiceUnavailable || run.RetryAfter != "30" {
			t.Fatalf("%+v: want 503 with Retry-After 30", run)
		}
		return run
	})
}

func TestUnreachedAccountsDoNotHoldOffTheStall(t *testing.T) {
	samePool(t, func(t *testing.T, mixed bool) poolRun {
		var l attemptLog
		f := newFx(t, accountsFor("a1"), far(mixed, "m", "z1"), cooldownLimit(5*time.Second), scripted(&l, func(int, string) error { return pushedFor(5 * time.Second) }))
		defer f.stop()
		var wg sync.WaitGroup
		defer wg.Wait()
		if mixed {
			wg.Go(func() {
				for range 9 {
					f.eng.progress.mark(modelkey.Key("m"), "z1", "far", time.Now())
					time.Sleep(90 * time.Second)
				}
			})
		}
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderDeadline, "702")
		run := measured(t, f, nil, r)
		wg.Wait()
		if run.Took <= 300*time.Second || run.Took > 300*time.Second+time.Second {
			t.Fatalf("the call ended after %v, want just past the 300 second stall window", run.Took)
		}
		f.wantOutcome(contract.OutcomeStalled, http.StatusServiceUnavailable)
		run.Sent = nil
		return run
	})
}

func TestUnreachedAccountsDoNotHoldTheSession(t *testing.T) {
	samePool(t, func(t *testing.T, mixed bool) poolRun {
		var l attemptLog
		f := newFx(t, accountsFor("a1"), far(mixed, "m", "z1"), noRetries, withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}),
			scripted(&l, func(int, string) error {
				return &contract.Failure{Category: contract.RequestRejected, Status: http.StatusBadRequest}
			}))
		defer f.stop()
		if mixed {
			now := time.Now()
			f.acct.PutAffinity(contract.AffinityRecord{Session: sessionKey("m", "S"), AccountID: "z1", Model: "m", At: now}, now)
		}
		run := measured(t, f, &l, f.req(sessionBody("m", "S", 2, false, false)))
		if mixed {
			if rs := f.sessions(); len(rs) != 1 || rs[0].AccountID != "z1" {
				t.Fatalf("session records %+v, want the one of z1 kept for the calls that can reach it", rs)
			}
			if n := f.count(SlotEngine, "", EventAffinitySkipped); n != 1 {
				t.Fatalf("affinity skipped %d times, want 1", n)
			}
		}
		return run
	})
}

func TestUnreachedAccountsAreNotLaneMates(t *testing.T) {
	samePool(t, func(t *testing.T, mixed bool) poolRun {
		var l attemptLog
		limits := admission.Limits{MaxConcurrency: 1, QueueWait: 10 * time.Second}
		f := newFx(t, accountsFor("a2"), func(f *fx) { f.accounts[0].Limits = limits }, far(mixed, "m", "z1"), scripted(&l, func(int, string) error { return nil }))
		defer f.stop()
		p, err := f.eng.admit.Admit(context.Background(), "a2", limits)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		defer wg.Wait()
		wg.Go(func() {
			time.Sleep(5 * time.Second)
			p.Release()
		})
		run := measured(t, f, &l, f.req(body("m", false)))
		wg.Wait()
		if run.Status != http.StatusOK || run.Took != 5*time.Second {
			t.Fatalf("%+v: the call must queue for a2 and be served when it frees after 5 seconds", run)
		}
		return run
	})
}

func TestUnreachedBreakersDoNotShapeTheEnd(t *testing.T) {
	for _, halfOpen := range []bool{false, true} {
		t.Run(map[bool]string{false: "open", true: "half-open"}[halfOpen], func(t *testing.T) {
			samePool(t, func(t *testing.T, mixed bool) poolRun {
				f := newFx(t, accountsFor("a1"), far(mixed, "m", "z1"), cooldownLimit(time.Second))
				defer f.stop()
				if mixed {
					f.openBreaker("z1")
				}
				if halfOpen {
					time.Sleep(time.Minute)
				}
				coolFor(t, f, "a1", 30*time.Second)
				run := measured(t, f, nil, f.req(body("m", false)))
				if run.Status != http.StatusServiceUnavailable || run.RetryAfter != "30" {
					t.Fatalf("%+v: want 503 with Retry-After 30", run)
				}
				if mixed && halfOpen {
					if tk, _ := f.eng.breakers.Enter("z1", 1, time.Now(), "after"); tk == nil {
						t.Fatal("the probe of z1 was taken by a call that cannot reach it")
					}
				}
				return run
			})
		})
	}
}

func TestUnreachedPoolNames(t *testing.T) {
	for _, tc := range []struct {
		name    string
		project bool
		far     bool
		want    string
	}{
		{"neither", false, false, ""},
		{"project only", true, false, "project/eval"},
		{"protocol only", false, true, "protocol/" + protoIn},
		{"both", true, true, "project/eval protocol/" + protoIn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				mods := []func(*fx){accountsFor("a1")}
				if tc.far {
					mods = append(mods, farAccounts("m", "z1"))
				}
				if tc.project {
					mods = append(mods, func(f *fx) {
						withProject("eval", nil)(f)
						f.opts.Projects = map[string]Project{"eval": {Accounts: []string{"a1", "z1"}}}
					})
				}
				f := newFx(t, mods...)
				defer f.stop()
				var pools []string
				f.ups[0].send = func(_ context.Context, call *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
					pools = append(pools, call.Pool)
					return contract.Reply{Result: defaultResult()}, nil
				}
				rec := f.serveReq(f.req(body("m", false)))
				if rec.Code != http.StatusOK || !slices.Equal(pools, []string{tc.want}) {
					t.Fatalf("status %d, pools %q, want 200 and %q", rec.Code, pools, tc.want)
				}
			})
		})
	}
}

func TestUnreachedDirectKeyCallHasNoPool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, twoTemplates("up", protoIn), farAccounts("m", "z1"))
		defer f.stop()
		var pools []string
		f.ups[0].send = func(_ context.Context, call *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
			pools = append(pools, call.Pool)
			return contract.Reply{Result: defaultResult()}, nil
		}
		rec := f.serveReq(f.directReq("m", false))
		if rec.Code != http.StatusOK || !slices.Equal(pools, []string{""}) {
			t.Fatalf("status %d, pools %q, want 200 and one empty pool", rec.Code, pools)
		}
	})
}

func TestUnreachedAccountsLeaveBlankProtocolAdapters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		blank := func(f *fx) {
			f.ups = append(f.ups, &fakeUpstream{f: f, name: "blank"})
			f.accounts = []account.Account{{ID: "e1", Adapter: "blank", Models: []string{"m"}}}
		}
		if listed, _, _ := listAndCall(t, "m", blank, farAccounts("m", "z1")); !slices.Equal(listed, []string{"m"}) {
			t.Fatalf("listed %v, want [m]: a model served by an adapter whose protocol is empty must be listed", listed)
		}
		f := newFx(t, blank, farAccounts("m", "z1"))
		defer f.stop()
		var pools []string
		f.ups[1].send = func(_ context.Context, call *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
			pools = append(pools, call.Pool)
			return contract.Reply{Result: defaultResult()}, nil
		}
		if rec := f.serveReq(f.req(body("m", false))); rec.Code != http.StatusOK || !slices.Equal(pools, []string{"protocol/" + protoIn}) {
			t.Fatalf("status %d, pools %q: an adapter whose protocol is empty is reachable from every ingress", rec.Code, pools)
		}
	})
}

func TestUnreachedAccountsAreNotFallbackSources(t *testing.T) {
	samePool(t, func(t *testing.T, mixed bool) poolRun {
		var l attemptLog
		f := newFx(t, withPolicy("online", fallbackOnline()), withModels(map[string]ModelPolicy{"m": {Policy: "online", Fallback: []string{"b"}}}),
			func(f *fx) {
				f.accounts = []account.Account{{ID: "a1", Adapter: "up", Models: []string{"m"}}, {ID: "b1", Adapter: "up", Models: []string{"b"}}}
			},
			far(mixed, "b", "zb"),
			scripted(&l, func(_ int, acct string) error {
				if acct == "a1" {
					return fail()
				}
				return nil
			}))
		defer f.stop()
		run := measured(t, f, &l, f.req(body("m", false)))
		if run.Status != http.StatusOK || slices.Contains(run.Sent, "zb") {
			t.Fatalf("%+v: want 200 served on b1, never on zb", run)
		}
		return run
	})
}

func TestUnreachedAccountsAreNotRestored(t *testing.T) {
	samePool(t, func(t *testing.T, mixed bool) poolRun {
		p := &restoreProbe{}
		var l attemptLog
		f := newRestoreFx(t, p, accountsFor("a1"), far(mixed, "m", "z1"), func(f *fx) { slices.Reverse(f.accounts) }, scripted(&l, func(int, string) error { return nil }))
		defer f.stop()
		coolFor(t, f, "a1", 7*24*time.Hour)
		if mixed {
			coolFor(t, f, "z1", 7*24*time.Hour)
		}
		run := measured(t, f, &l, f.req(body("m", false)))
		wantRestores(t, p, "a1")
		return run
	})
}

func TestUnreachedListedAccountsDoNotHoldOffTheStall(t *testing.T) {
	samePool(t, func(t *testing.T, mixed bool) poolRun {
		var l attemptLog
		f := newFx(t, accountsFor("a1"), far(mixed, "m", "z1"), cooldownLimit(5*time.Second),
			scripted(&l, func(int, string) error { return pushedFor(5 * time.Second) }),
			func(f *fx) {
				withProject("eval", nil)(f)
				f.opts.Projects = map[string]Project{"eval": {Accounts: []string{"a1", "z1"}}}
			})
		defer f.stop()
		var wg sync.WaitGroup
		defer wg.Wait()
		if mixed {
			wg.Go(func() {
				for range 9 {
					f.eng.progress.mark(modelkey.Key("m"), "z1", "far", time.Now())
					time.Sleep(90 * time.Second)
				}
			})
		}
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderDeadline, "702")
		run := measured(t, f, nil, r)
		if run.Took <= 300*time.Second || run.Took > 301*time.Second {
			t.Fatalf("the call ended after %v, want just past the 300 second stall window", run.Took)
		}
		run.Sent = nil
		return run
	})
}

type panicProtocol struct{ contract.Upstream }

func (panicProtocol) Protocol() string { panic("protocol boom") }

type namedProtocol struct {
	contract.Upstream
	p string
}

func (u namedProtocol) Protocol() string { return u.p }

func TestRegistrationProtocolPanicFailsOnlyThatPlugin(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	g := hook.NewGuard(log)
	up := func(id string, u contract.Upstream) contract.Manifest {
		return plugin(id, func(c contract.Ctx) error {
			if _, err := c.Registry().Upstream(id, u); err != nil {
				return fmt.Errorf("register %s: %w", id, err)
			}
			return nil
		}, "upstream")
	}
	ms := []contract.Manifest{up("up-bad", panicProtocol{}), up("up-good", namedProtocol{p: "x"})}
	rt, err := pluginrt.New(ms, g, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Stop(context.Background()) }()
	var entries []pluginrt.Entry
	for _, m := range ms {
		entries = append(entries, pluginrt.Entry{ID: m.ID, Config: json.RawMessage(strconv.Quote(""))})
	}
	_ = rt.Reconcile(entries)
	states := map[string]contract.PluginState{}
	for _, s := range rt.Statuses() {
		states[s.ID] = s.State
	}
	if states["up-bad"] != contract.PluginFailed || states["up-good"] != contract.PluginActive {
		t.Fatalf("states %v, want up-bad failed and up-good active", states)
	}
	if n := g.Counts()[hook.Key{Slot: hook.SlotRuntime, PluginID: "up-bad", Event: hook.EventApplyPanic}]; n != 1 {
		t.Fatalf("apply_panic for up-bad = %d, want 1", n)
	}
	set, release := rt.Acquire()
	defer release()
	if got := set.UpstreamProtocols(); len(got) != 1 || got["up-good"] != "x" {
		t.Fatalf("registered protocols %v, want only up-good", got)
	}
	set.UpstreamProtocols()["up-good"] = "changed"
	if got := set.UpstreamProtocols()["up-good"]; got != "x" {
		t.Fatalf("protocol after changing a returned copy %q, want x", got)
	}
}
