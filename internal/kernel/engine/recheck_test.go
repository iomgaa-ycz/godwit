package engine

import (
	"net/http"
	"net/http/httptest"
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
)

func TestQueuedAttemptFindsTheAccountCooledAndPassesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		lim := admission.Limits{MaxConcurrency: 1, MaxRPM: 3}
		f := newFx(t, limitedAccounts(lim), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				<-hold
				return &contract.Failure{Category: contract.Transient, Pushback: true, Status: http.StatusTooManyRequests}
			}
			return nil
		}))
		defer f.stop()
		var wg sync.WaitGroup
		recs := make([]*httptest.ResponseRecorder, 3)
		for i := range recs {
			wg.Go(func() { recs[i] = f.serve(false) })

			synctest.Wait()
		}
		close(hold)
		wg.Wait()

		l.want(t, "a1")
		want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: time.Minute}
		outcomes, _, _, _, _ := f.in.written()
		if len(outcomes) != 3 {
			t.Fatalf("%d outcomes written, want 3: %+v", len(outcomes), outcomes)
		}
		for i, o := range outcomes {
			if !reflect.DeepEqual(o, want) {
				t.Errorf("outcome %d: %+v, want %+v", i, o, want)
			}
		}
		for i, rec := range recs {
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "60" {
				t.Errorf("call %d: status %d, Retry-After %q; want 503, 60", i+1, rec.Code, rec.Header().Get("Retry-After"))
			}
		}
		f.wantUnusable("cooling", "cooling")
		if n := f.count(SlotEngine, "", EventAdmissionExhausted); n != 0 {
			t.Errorf("%s counted %d times: a place given back is no account without room", EventAdmissionExhausted, n)
		}
		if !f.eng.admit.Ready("a1", lim) {
			t.Error("a1 is not ready: the places of the calls that were not sent were kept")
		}
	})
}

func pacedAccounts(key string) func(*fx) {
	return func(f *fx) {
		f.accounts = []account.Account{
			{ID: "a1", Adapter: "up", Models: []string{"m"}, Limits: admission.Limits{MaxRPM: 1}, Credential: contract.NewCredential([]byte(key))},
			{ID: "a2", Adapter: "up", Models: []string{"x"}},
		}
	}
}

func TestQueuedAttemptOfARemovedAccountIsNotSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, pacedAccounts(poolKey), scripted(&l, func(int, string) error { return nil }))
		defer f.stop()
		f.serve(false)
		var wg sync.WaitGroup
		var rec *httptest.ResponseRecorder
		wg.Go(func() { rec = f.serve(false) })
		synctest.Wait()
		time.Sleep(time.Second)
		if err := f.eng.Reload(t.Context(), RemoveAccount("a1")); err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		l.want(t, "a1")
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("status %d, Retry-After %q; want 503 and none", rec.Code, rec.Header().Get("Retry-After"))
		}
		f.wantUnusable("removed")
	})
}

func TestQueuedAttemptOfAChangedAccountTakesTheNewKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const newKey = "tok-pool-2"
		var l attemptLog
		f := newFx(t, pacedAccounts(poolKey), scripted(&l, func(int, string) error { return nil }))
		defer f.stop()
		f.serve(false)
		var wg sync.WaitGroup
		var rec *httptest.ResponseRecorder
		wg.Go(func() { rec = f.serve(false) })
		synctest.Wait()
		time.Sleep(time.Second)
		changed := account.Account{ID: "a1", Adapter: "up", Models: []string{"m"}, Limits: admission.Limits{MaxRPM: 1}, Credential: contract.NewCredential([]byte(newKey))}
		if err := f.eng.Reload(t.Context(), PutAccount(changed)); err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", rec.Code)
		}
		l.want(t, "a1", "a1")
		f.ups[0].mu.Lock()
		keys := []string{string(f.ups[0].accts[0].Credential.Reveal()), string(f.ups[0].accts[1].Credential.Reveal())}
		f.ups[0].mu.Unlock()
		if !slices.Equal(keys, []string{poolKey, newKey}) {
			t.Fatalf("the two requests were sent with the keys %q, want the old then the new", keys)
		}
		f.wantUnusable("changed")
	})
}

func (f *fx) wantUnusable(whys ...string) {
	f.t.Helper()
	var got []string
	for _, m := range f.logged("INFO") {
		if msg, _ := m["msg"].(string); strings.HasPrefix(msg, "an admitted attempt is not sent") {
			why, _ := m["why"].(string)
			got = append(got, why)
		}
	}
	if n := f.count(SlotEngine, "", EventAdmittedUnusable); !slices.Equal(got, whys) || n != uint64(len(whys)) {
		f.t.Fatalf("passed over for %q, counted %d times; want %q", got, n, whys)
	}
}

func TestQueuedAttemptWaitsOutAShortCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		f := newFx(t, limitedAccounts(admission.Limits{MaxConcurrency: 1}), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				<-hold
				return pushedFor(5 * time.Second)
			}
			return nil
		}))
		defer f.stop()
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i := range codes {
			wg.Go(func() { codes[i] = f.serve(false).Code })
			synctest.Wait()
		}
		close(hold)
		wg.Wait()
		l.want(t, "a1", "a1", "a1")
		if !slices.Equal(codes, []int{http.StatusOK, http.StatusOK}) {
			t.Fatalf("statuses %v, want both 200", codes)
		}
		f.wantUnusable("cooling")
	})
}

func TestQueuedAttemptPassesOnWithinTheRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold1, hold2 := make(chan struct{}), make(chan struct{})
		one := admission.Limits{MaxConcurrency: 1}
		f := newFx(t, limitedAccounts(one, one), func(f *fx) { f.kind.retries = 1 }, scripted(&l, func(n int, _ string) error {
			switch n {
			case 1:
				<-hold1
				return &contract.Failure{Category: contract.Transient, Pushback: true, Status: http.StatusTooManyRequests}
			case 2:
				<-hold2
			case 3:
				return fail()
			}
			return nil
		}))
		defer f.stop()
		var wg sync.WaitGroup
		wg.Go(func() { f.serveReq(f.req(body("oa1", false))) })
		synctest.Wait()
		wg.Go(func() { f.serveReq(f.req(body("oa2", false))) })
		synctest.Wait()
		var code int
		wg.Go(func() { code = f.serve(false).Code })
		synctest.Wait()
		close(hold1)
		synctest.Wait()
		close(hold2)
		wg.Wait()
		l.want(t, "a1", "a2", "a2", "a2")
		if n := f.count(SlotEngine, "", EventRoundWait); code != http.StatusOK || n != 1 {
			t.Fatalf("status %d, %d waits before a round; want 200 and 1", code, n)
		}
		f.wantUnusable("cooling")
	})
}

func TestQueuedAttemptFindsTheModelCooledByTheCallersName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		hold := make(chan struct{})
		f := newFx(t, func(f *fx) {
			f.accounts = []account.Account{{
				ID: "a1", Adapter: "up", Models: []string{"m"}, UpstreamNames: map[string]string{"m": "up-m"},
				Limits: admission.Limits{MaxConcurrency: 1},
			}}
		}, scripted(&l, func(n int, _ string) error {
			if n == 1 {
				<-hold
				return &contract.Failure{
					Category: contract.SourceDead, Status: http.StatusNotFound,
					Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "up-m", Until: time.Now().Add(time.Minute)},
				}
			}
			return nil
		}))
		defer f.stop()
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() { f.serve(false) })
			synctest.Wait()
		}
		close(hold)
		wg.Wait()
		l.want(t, "a1")
		f.wantUnusable("model cooling")
	})
}
