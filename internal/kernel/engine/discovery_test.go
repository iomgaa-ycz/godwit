package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type listProbe struct {
	mu   sync.Mutex
	seen []contract.UpstreamAccount
	list func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error)
}

type listUpstream struct {
	contract.Upstream
	p *listProbe
}

func (u *listUpstream) ListModels(ctx context.Context, a contract.UpstreamAccount) ([]contract.ListedModel, error) {
	u.p.mu.Lock()
	u.p.seen = append(u.p.seen, a)
	fn := u.p.list
	u.p.mu.Unlock()
	if fn != nil {
		return fn(ctx, a)
	}
	return []contract.ListedModel{{Name: "listed"}}, nil
}

func (p *listProbe) calls() []contract.UpstreamAccount {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.seen)
}

func (p *listProbe) ids() []string {
	var out []string
	for _, a := range p.calls() {
		out = append(out, a.ID)
	}
	return out
}

func newListFx(t *testing.T, p *listProbe, mods ...func(*fx)) *fx {
	t.Helper()
	mods = append(mods, func(f *fx) {
		f.upstreamWrap = func(up contract.Upstream) contract.Upstream {
			if u, ok := up.(*fakeUpstream); ok && u.name == "up" {
				return &listUpstream{Upstream: up, p: p}
			}
			return up
		}
	})
	return newFx(t, mods...)
}

func autoAccount(id string, models ...string) account.Account {
	return account.Account{ID: id, Adapter: "up", Models: models, AutoModels: true, AutoModelsSet: true}
}

func plainAccount(id, adapter string, models ...string) account.Account {
	return account.Account{ID: id, Adapter: adapter, Models: models}
}

func manualDiscovery(e *Engine) *ModelDiscovery {
	return &ModelDiscovery{
		e: e, stop: make(chan struct{}), done: make(chan struct{}),
		results: make(chan discoveryResult),
		states:  map[string]*discoveryState{}, active: map[string]*discoveryJob{},
	}
}

func holdPulls() (chan struct{}, func()) {
	hold := make(chan struct{})
	var once sync.Once
	return hold, func() { once.Do(func() { close(hold) }) }
}

func drainPulls(d *ModelDiscovery) {
	synctest.Wait()
	for {
		select {
		case <-d.results:
		default:
			return
		}
	}
}

func discoveryOf(t *testing.T, f *fx, id string) *account.DiscoveryStatus {
	t.Helper()
	for _, s := range f.acct.AdminStatuses() {
		if s.ID == id {
			return s.Discovery
		}
	}
	t.Fatalf("no status for account %q", id)
	return nil
}

func identityOf(t *testing.T, f *fx, id string) string {
	t.Helper()
	for _, v := range f.acct.DiscoveryAccounts() {
		if v.Account.ID == id {
			return v.Identity
		}
	}
	t.Fatalf("no discovery view for account %q", id)
	return ""
}

func TestDiscoveryFirstPullAppliesTheListWithoutGovernanceSideEffects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &listProbe{}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{autoAccount("a1", "hand")} })
		defer f.stop()
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		d.dispatch(t.Context())
		synctest.Wait()
		d.complete(<-d.results)

		if got := p.ids(); len(got) != 1 || got[0] != "a1" {
			t.Fatalf("pulled %v, want the never-discovered account once", got)
		}
		served := f.acct.ServedAccounts()
		if len(served) != 1 || strings.Join(served[0].Configured, "|") != "hand" || strings.Join(served[0].Auto, "|") != "listed" {
			t.Fatalf("served %+v, want the written entry plus the listed name", served)
		}
		if f.count(SlotEngine, "", EventModelDiscoverySucceeded) != 1 || f.count(SlotEngine, "", EventModelDiscoveryFailed) != 0 {
			t.Fatal("one successful discovery must be counted once")
		}
		if recs := f.obs.records(); len(recs) != 0 {
			t.Fatalf("discovery sent %d observer records, want none", len(recs))
		}
		if got := f.eng.admit.Snapshot(); len(got) != 0 {
			t.Fatalf("discovery took admission slots: %+v", got)
		}
		if got := f.eng.breakers.Snapshot(time.Now()); len(got) != 0 {
			t.Fatalf("discovery touched the breakers: %+v", got)
		}
		if s := f.acct.AdminStatuses()[0]; !s.CooldownUntil.IsZero() || len(s.ModelCooldowns) != 0 || s.CredentialLocked {
			t.Fatalf("discovery cooled or locked the account: %+v", s)
		}
		if st := discoveryOf(t, f, "a1"); st.LastError != "" || st.LastErrorStatus != 0 || st.AttemptedAt.IsZero() {
			t.Fatalf("status %+v, want a clean last discovery", st)
		}
	})
}

func TestDiscoveryDispatchesFirstDiscoveriesBeforeRebooksAndKeepsFourSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold, release := holdPulls()
		p := &listProbe{list: func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			<-hold
			return []contract.ListedModel{{Name: "listed"}}, nil
		}}
		f := newListFx(t, p, func(f *fx) {
			f.accounts = nil
			for _, id := range []string{"a5", "a6", "a1", "a2", "a3", "a4"} {
				f.accounts = append(f.accounts, autoAccount(id))
			}
		})
		defer f.stop()
		for _, id := range []string{"a5", "a6"} {
			if err := f.acct.RecordDiscoveryEnd(id, identityOf(t, f, id), time.Now().Add(-2*time.Hour), "", 0); err != nil {
				t.Fatalf("could not record an ended discovery for %q", id)
			}
		}
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		defer release()
		d.dispatch(t.Context())
		synctest.Wait()

		d.mu.Lock()
		bg := d.bg
		d.mu.Unlock()
		if bg != discoverySlots {
			t.Fatalf("%d background pulls, want %d", bg, discoverySlots)
		}
		got := p.ids()
		slices.Sort(got)
		if !slices.Equal(got, []string{"a1", "a2", "a3", "a4"}) {
			t.Fatalf("pulled %v, want the first four never-discovered accounts in table order", got)
		}
		release()
		synctest.Wait()
	})
}

func TestDiscoverySkipsCredentialLockedAccounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &listProbe{}
		f := newListFx(t, p, func(f *fx) {
			f.accounts = []account.Account{autoAccount("locked"), autoAccount("free")}
		})
		defer f.stop()
		if err := f.acct.Fail("locked", 1, "", &contract.Failure{
			Category: contract.SourceDead,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange},
		}, false, time.Now()); err != nil {
			t.Fatal(err)
		}
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		d.dispatch(t.Context())
		synctest.Wait()
		if got := p.ids(); len(got) != 1 || got[0] != "free" {
			t.Fatalf("pulled %v, want only the account that is not credential-locked", got)
		}
	})
}

func TestDiscoveryIgnoresAdaptersThatCannotList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &listProbe{}
		f := newListFx(t, p, func(f *fx) {
			f.ups = append(f.ups, &fakeUpstream{f: f, name: "plain", proto: protoIn})
			f.accounts = []account.Account{autoAccount("a1"), plainAccount("a2", "plain", "m")}
		})
		defer f.stop()
		d := f.eng.StartModelDiscovery(t.Context())
		defer d.Stop()
		synctest.Wait()
		if slices.Contains(p.ids(), "a2") {
			t.Fatalf("pulled %v, want no pull for an adapter that cannot list", p.ids())
		}
		if _, err := d.Refresh(t.Context(), "a2"); !errors.Is(err, ErrDiscoveryUnsupported) {
			t.Fatalf("Refresh of an adapter that cannot list = %v, want ErrDiscoveryUnsupported", err)
		}
	})
}

func TestDiscoveryAbandonsAtTheDeadlineAndReleasesTheSlotAfterSixtySeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold, release := holdPulls()
		p := &listProbe{list: func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			<-hold
			return []contract.ListedModel{{Name: "late"}}, nil
		}}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		defer release()
		d.dispatch(t.Context())
		synctest.Wait()

		time.Sleep(discoveryTimeout + time.Second)
		d.reap()
		st := discoveryOf(t, f, "a1")
		if st.LastError != CategoryTimeout || st.LastErrorStatus != 0 {
			t.Fatalf("status %+v, want a timeout with no status", st)
		}
		if f.count(SlotEngine, "", EventModelDiscoveryFailed) != 1 {
			t.Fatal("the abandoned pull must be counted as a failure")
		}
		d.mu.Lock()
		held := d.bg
		d.mu.Unlock()
		if held != 1 {
			t.Fatalf("%d slots held after abandonment, want the abandoned pull to keep its slot", held)
		}

		time.Sleep(discoveryAbandonHold - discoveryTimeout)
		d.reap()
		d.mu.Lock()
		held, stillActive := d.bg, len(d.active)
		d.mu.Unlock()
		if held != 0 || stillActive != 0 {
			t.Fatalf("%d slots and %d active pulls after sixty seconds, want both released", held, stillActive)
		}
		if f.count(SlotEngine, "", EventModelDiscoveryAbandoned) != 1 {
			t.Fatal("releasing an abandoned pull must be counted")
		}

		release()
		d.complete(<-d.results)
		if f.count(SlotEngine, "", EventModelDiscoveryDiscarded) != 1 {
			t.Fatal("the result of an abandoned pull must be discarded and counted")
		}
		if got := f.acct.ServedAccounts()[0].Auto; len(got) != 0 {
			t.Fatalf("served %q, want nothing from the abandoned pull", got)
		}
	})
}

func TestDiscoveryKeepsAResultThatEndedBeforeTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &listProbe{}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		job := d.tryStart(t.Context(), "a1", false, true)
		if job == nil {
			t.Fatal("the pull did not start")
		}
		synctest.Wait()

		time.Sleep(discoveryTimeout + time.Second)
		d.reap()
		if job.abandoned {
			t.Fatal("a pull that already returned before its deadline must not be abandoned by the reaper")
		}
		d.complete(<-d.results)
		if f.count(SlotEngine, "", EventModelDiscoveryDiscarded) != 0 {
			t.Fatal("a result that ended before the deadline must not be discarded")
		}
		if got := f.acct.ServedAccounts()[0].Auto; strings.Join(got, "|") != "listed" {
			t.Fatalf("served %q, want the listed name", got)
		}
	})
}

func TestDiscoveryClassifiesEveryFailure(t *testing.T) {
	tooMany := make([]contract.ListedModel, account.MaxListedNames+1)
	for i := range tooMany {
		tooMany[i] = contract.ListedModel{Name: fmt.Sprintf("m%d", i)}
	}
	for _, c := range []struct {
		name   string
		list   func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error)
		want   string
		status int
	}{
		{"panic", func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			panic("the adapter panics")
		}, CategoryInternal, 0},
		{"connection", func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			return nil, &contract.Failure{Category: contract.Transient, Message: "no connection"}
		}, CategoryConnection, 0},
		{"redirect", func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			return nil, &contract.Failure{Category: contract.Transient, Status: 302, Message: "moved"}
		}, CategoryRedirect, 302},
		{"http status", func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			return nil, &contract.Failure{Category: contract.Transient, Status: 503, Message: "busy"}
		}, CategoryHTTPStatus, 503},
		{"other error", func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			return nil, errors.New("the answer is not a model list")
		}, CategoryInvalidResponse, 0},
		{"too many names", func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			return tooMany, nil
		}, CategoryInvalidResponse, 0},
		{"empty", func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			return nil, nil
		}, CategoryEmpty, 0},
		{"no valid names", func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			return []contract.ListedModel{{Name: " padded"}, {Name: ""}}, nil
		}, CategoryNoValidNames, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &listProbe{list: c.list}
				f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
				defer f.stop()
				d := manualDiscovery(f.eng)
				defer drainPulls(d)
				d.dispatch(t.Context())
				synctest.Wait()
				d.complete(<-d.results)
				st := discoveryOf(t, f, "a1")
				if st.LastError != c.want || st.LastErrorStatus != c.status {
					t.Fatalf("category %q status %d, want %q %d", st.LastError, st.LastErrorStatus, c.want, c.status)
				}
				if len(st.Models) != 0 {
					t.Fatalf("a failed discovery kept %d names, want the previous list untouched", len(st.Models))
				}
				if f.count(SlotEngine, "", EventModelDiscoveryFailed) != 1 {
					t.Fatal("a failed discovery must be counted once")
				}
			})
		})
	}
}

func TestDiscoveryKeepsThePreviousGoodListWhenAPullFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := 0
		p := &listProbe{list: func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			n++
			if n == 1 {
				return []contract.ListedModel{{Name: "one"}, {Name: "two"}}, nil
			}
			return nil, errors.New("the upstream broke")
		}}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		d.dispatch(t.Context())
		synctest.Wait()
		d.complete(<-d.results)
		first := discoveryOf(t, f, "a1")
		if strings.Join(first.Models, "|") != "one|two" {
			t.Fatalf("models %q, want one|two", first.Models)
		}

		time.Sleep(2 * time.Hour)
		d.dispatch(t.Context())
		synctest.Wait()
		d.complete(<-d.results)
		second := discoveryOf(t, f, "a1")
		if strings.Join(second.Models, "|") != "one|two" || !second.FetchedAt.Equal(first.FetchedAt) {
			t.Fatalf("models %q fetched %v, want the previous list and its time", second.Models, second.FetchedAt)
		}
		if second.LastError != CategoryInvalidResponse {
			t.Fatalf("category %q, want invalid_response", second.LastError)
		}
	})
}

func TestDiscoveryUsesTheReloadedSetOptionsAndAccountTable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &listProbe{}
		f := newListFx(t, p, func(f *fx) {
			f.opts.Proxy = "http://old-proxy.test:80"
			f.accounts = []account.Account{autoAccount("a1")}
		})
		defer f.stop()
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		d.dispatch(t.Context())
		synctest.Wait()
		d.complete(<-d.results)
		if got := p.calls(); len(got) != 1 || got[0].Proxy != "http://old-proxy.test:80" {
			t.Fatalf("first pull %+v, want the old global proxy", got)
		}

		opts := f.opts
		opts.Proxy = "http://new-proxy.test:80"
		if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, opts)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Hour)
		d.dispatch(t.Context())
		synctest.Wait()
		d.complete(<-d.results)
		got := p.calls()
		if len(got) != 2 || got[1].Proxy != "http://new-proxy.test:80" {
			t.Fatalf("pulls %+v, want the next pull to use the reloaded proxy", got)
		}

		if err := f.eng.Reload(t.Context(), PutAccount(autoAccount("a2"))); err != nil {
			t.Fatal(err)
		}
		d.dispatch(t.Context())
		synctest.Wait()
		if ids := p.ids(); !slices.Contains(ids, "a2") {
			t.Fatalf("pulled %v, want the added account", ids)
		}
	})
}

func TestDiscoveryDiscardsTheResultOfARemovedAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold, release := holdPulls()
		p := &listProbe{list: func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			<-hold
			return []contract.ListedModel{{Name: "late"}}, nil
		}}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		defer release()
		started := d.tryStart(t.Context(), "a1", false, true) != nil
		synctest.Wait()
		err := f.eng.Reload(t.Context(), RemoveAccount("a1"))
		release()
		d.complete(<-d.results)
		if !started {
			t.Fatal("the pull did not start")
		}
		if err != nil {
			t.Fatal(err)
		}
		if f.count(SlotEngine, "", EventModelDiscoveryDiscarded) != 1 {
			t.Fatal("the result of a removed account must be discarded and counted")
		}
		if f.count(SlotEngine, "", EventModelDiscoverySucceeded) != 0 {
			t.Fatal("a discarded result must not count as a success")
		}
	})
}

func TestDiscoveryDiscardsTheResultOfAChangedListIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold, release := holdPulls()
		p := &listProbe{list: func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			<-hold
			return []contract.ListedModel{{Name: "late"}}, nil
		}}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		defer release()
		started := d.tryStart(t.Context(), "a1", false, true) != nil
		synctest.Wait()
		a := f.acct.Accounts()[0]
		a.Credential = contract.NewCredential([]byte("another-key"))
		err := f.eng.Reload(t.Context(), PutAccount(a))
		release()
		d.complete(<-d.results)
		if !started {
			t.Fatal("the pull did not start")
		}
		if err != nil {
			t.Fatal(err)
		}
		if f.count(SlotEngine, "", EventModelDiscoveryDiscarded) != 1 {
			t.Fatal("the result of a changed list identity must be discarded and counted")
		}
		if got := f.acct.ServedAccounts()[0].Auto; len(got) != 0 {
			t.Fatalf("served %q, want nothing from the stale identity", got)
		}
	})
}

func TestDiscoveryKeepsOnePullPerAccountAcrossBackgroundAndManual(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold, release := holdPulls()
		p := &listProbe{list: func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			<-hold
			return []contract.ListedModel{{Name: "listed"}}, nil
		}}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		defer release()
		d.dispatch(t.Context())
		synctest.Wait()

		out := make(chan RefreshOutcome, 1)
		go func() {
			o, err := d.Refresh(t.Context(), "a1")
			if err != nil {
				t.Errorf("Refresh: %v", err)
			}
			out <- o
		}()
		synctest.Wait()
		if got := p.ids(); len(got) != 1 {
			t.Fatalf("pulled %v, want the manual refresh to join the pull in flight", got)
		}
		release()
		d.complete(<-d.results)
		if o := <-out; o.Result != "succeeded" {
			t.Fatalf("outcome %+v, want the joined pull to succeed", o)
		}
		if got := p.ids(); len(got) != 1 {
			t.Fatalf("pulled %v, want one pull in total", got)
		}
	})
}

func TestDiscoveryStopsDispatchingAndCountsResultsAfterShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold, release := holdPulls()
		p := &listProbe{list: func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			<-hold
			return []contract.ListedModel{{Name: "late"}}, nil
		}}
		f := newListFx(t, p, func(f *fx) {
			f.accounts = []account.Account{autoAccount("a1"), autoAccount("a2")}
		})
		defer f.stop()
		defer release()
		d := f.eng.StartModelDiscovery(t.Context())
		synctest.Wait()
		if len(p.ids()) != 2 {
			t.Fatalf("pulled %v, want both accounts", p.ids())
		}

		done := d.StopDispatch()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("the scheduler stopped before its pulls were given the shutdown wait")
		default:
		}

		time.Sleep(discoveryStopWait + time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("the scheduler did not stop after the shutdown wait")
		}
		if got := f.count(SlotEngine, "", EventModelDiscoveryStopTimeout); got != 2 {
			t.Fatalf("stop timeouts %d, want one per pull that did not return", got)
		}
		if got := f.count(SlotEngine, "", EventModelDiscoveryDiscarded); got != 0 {
			t.Fatalf("discards %d before an actual result returned, want zero", got)
		}

		release()
		synctest.Wait()
		if got := p.ids(); len(got) != 2 {
			t.Fatalf("pulled %v, want no pull after the scheduler stopped", got)
		}
		if got := f.count(SlotEngine, "", EventModelDiscoveryDiscarded); got != 2 {
			t.Fatalf("discards %d, want one count per actual late result", got)
		}
		if f.count(SlotEngine, "", EventModelDiscoverySucceeded) != 0 {
			t.Fatal("no result may be applied after the scheduler stopped")
		}
	})
}

func TestDiscoveryHoldsItsPluginSnapshotUntilThePullReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold, release := holdPulls()
		p := &listProbe{list: func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			<-hold
			return []contract.ListedModel{{Name: "listed"}}, nil
		}}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{plainAccount("a1", "up", "m")} })
		defer f.stop()
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		defer release()
		started := d.tryStart(t.Context(), "a1", false, true) != nil
		synctest.Wait()

		f.upVariants = map[string]*fakeUpstream{"v2": {f: f, name: "other", proto: protoIn}}
		entries := slices.Clone(f.entries)
		for i := range entries {
			if entries[i].ID == "up-up" {
				entries[i].Config = []byte(`"v2"`)
			}
		}
		err := f.eng.Reload(t.Context(), ReplaceConfig(entries, f.opts))
		canList := f.eng.ListsModels("up")
		release()
		d.complete(<-d.results)
		if !started {
			t.Fatal("the pull did not start")
		}
		if err != nil {
			t.Fatal(err)
		}
		if canList {
			t.Fatal("the republished set must not be able to list models")
		}
		if st := discoveryOf(t, f, "a1"); strings.Join(st.Models, "|") != "listed" {
			t.Fatalf("models %q, want the list of the snapshot the pull started with", st.Models)
		}
	})
}
