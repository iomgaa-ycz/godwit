package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func applyNames(t *testing.T, f *fx, names ...string) {
	t.Helper()
	if _, err := f.acct.SetGoodList("a1", identityOf(t, f, "a1"), names, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryUnknownModelIs503UntilTheServiceSetIsDetermined(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newListFx(t, &listProbe{}, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		if rec := f.serveReq(f.req(body("unknown", false))); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("unknown before discovery: %d", rec.Code)
		}
		if o := f.outcomeWritten(); o.Reason != contract.ReasonNoSources {
			t.Fatal(o)
		}
		for range 3 {
			if err := f.acct.RecordDiscoveryEnd("a1", identityOf(t, f, "a1"), time.Now(), CategoryConnection, 0); err != nil {
				t.Fatal(err)
			}
		}
		if rec := f.serveReq(f.req(body("unknown", false))); rec.Code != http.StatusNotFound {
			t.Fatalf("unknown after three failures: %d", rec.Code)
		}
		applyNames(t, f, "unknown")
		if rec := f.serveReq(f.req(body("unknown", false))); rec.Code != http.StatusOK {
			t.Fatalf("known after discovery: %d", rec.Code)
		}
	})
}

func TestDiscoveryQueuedModelLeavesTheServiceSetBeforeSend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newListFx(t, &listProbe{}, func(f *fx) {
			a := autoAccount("a1")
			a.Limits = admission.Limits{MaxRPM: 1}
			f.accounts = []account.Account{a}
		})
		defer f.stop()
		applyNames(t, f, "m")
		f.serve(false)
		finished := make(chan *httptest.ResponseRecorder, 1)
		go func() { finished <- f.serve(false) }()
		synctest.Wait()
		applyNames(t, f, "other")
		time.Sleep(62 * time.Second)
		rec := <-finished
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("queued call status %d", rec.Code)
		}
		f.wantUnusable("unserved")
		if f.j.count("up.Send") != 1 {
			t.Fatal("the queued attempt reached Send after its model left")
		}
		f.stop()
		var seen bool
		for _, r := range f.obs.records() {
			if r.Call == nil {
				continue
			}
			for _, s := range r.Call.Skips {
				if s.Reason == contract.SkipUnusable && s.Cause == "unserved" {
					seen = true
				}
			}
		}
		if !seen {
			t.Fatal("no SkipUnusable record with cause unserved")
		}
	})
}

func TestDiscoveryLateFailureDropsTheWholeWriteback(t *testing.T) {
	for _, advice := range []string{"m", "unrelated"} {
		t.Run(advice, func(t *testing.T) {
			f := newListFx(t, &listProbe{}, func(f *fx) {
				f.accounts = []account.Account{autoAccount("a1")}
				f.kind.retries = 0
			})
			defer f.stop()
			applyNames(t, f, "m")
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				applyNames(t, f, "other")
				return contract.Reply{}, &contract.Failure{
					Category: contract.SourceDead,
					Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: advice, Until: time.Now().Add(time.Hour)},
				}
			}
			f.serve(false)
			s := f.acct.AdminStatuses()[0]
			if !s.CooldownUntil.IsZero() || len(s.ModelCooldowns) != 0 || s.Generation != 1 {
				t.Fatalf("writeback mutated account %+v", s)
			}
			if advice == "m" {
				if f.count(SlotEngine, "", EventModelLeftServed) != 1 || f.count(SlotEngine, "", EventAccountFail) != 0 || len(f.dropped("a1")) != 1 {
					t.Fatal("late model report did not follow the Info path")
				}
			} else if f.count(SlotEngine, "", EventAccountFail) != 1 || len(f.logged("ERROR")) == 0 {
				t.Fatal("unknown advice must remain an Error")
			}
		})
	}
}

func TestDiscoveryCooldownCauseComesFromTheRealScheduler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newListFx(t, &listProbe{}, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		applyNames(t, f, "m")
		until := time.Now().Add(time.Hour)
		if err := f.acct.Fail("a1", 1, "m", &contract.Failure{
			Category: contract.SourceDead,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: until, Reason: "gone"},
		}, false, time.Now()); err != nil {
			t.Fatal(err)
		}
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		if d.tryStart(t.Context(), "a1", false, true) == nil {
			t.Fatal("no pull")
		}
		d.complete(<-d.results)
		f.stop()
		var cleared int
		for _, r := range f.obs.records() {
			c := r.AccountChange
			if c == nil || c.Transition != contract.TransitionModelCooldownCleared {
				continue
			}
			cleared++
			if c.Cause != contract.CauseDiscovery || c.Model != "m" || !c.Until.Equal(until) || c.Reason != "gone" || c.Generation != 1 || r.CallID != "" || r.Seq != 0 {
				t.Fatalf("bad discovery record %+v / %+v", r, c)
			}
		}
		if cleared != 1 {
			t.Fatalf("cleared %d cooldowns", cleared)
		}
		if strings.Join(f.acct.Accounts()[0].Models, "|") != "" {
			t.Fatal("discovery mutated configured models")
		}
	})
}
