package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestDiscoveryDueIntervals(t *testing.T) {
	d := &ModelDiscovery{states: map[string]*discoveryState{}}
	now := time.Now()
	v := account.DiscoveryAccount{Account: contract.UpstreamAccount{ID: "a"}, Identity: "i", AutoModels: true}
	if class, due := d.dueLocked(v, now); !due || class != 1 {
		t.Fatal(class, due)
	}
	v.Ended, v.AttemptedAt = 1, now
	_, _ = d.dueLocked(v, now)
	if factor := d.states["a"].factor; factor < .9 || factor > 1.1 {
		t.Fatal(factor)
	}
	if _, due := d.dueLocked(v, now.Add(53*time.Minute)); due {
		t.Fatal("success became due before 54 minutes")
	}
	if _, due := d.dueLocked(v, now.Add(67*time.Minute)); !due {
		t.Fatal("success did not become due by 66 minutes")
	}
	v.LastError = CategoryConnection
	if _, due := d.dueLocked(v, now.Add(59*time.Second)); due {
		t.Fatal("failure without a list retried too soon")
	}
	if _, due := d.dueLocked(v, now.Add(time.Minute)); !due {
		t.Fatal("failure without a list did not retry")
	}
	v.HasGood = true
	if _, due := d.dueLocked(v, now.Add(14*time.Minute)); due {
		t.Fatal("failure with a list retried too soon")
	}
	if _, due := d.dueLocked(v, now.Add(15*time.Minute)); !due {
		t.Fatal("failure with a list did not retry")
	}
	v.AutoModels = false
	if _, due := d.dueLocked(v, now.Add(24*time.Hour)); due {
		t.Fatal("manual-only account retried in background")
	}
}

func TestDiscoveryNewJobPairsParsedSettingsWithTheAdapterAndOptions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &listProbe{}
		f := newListFx(t, p, func(f *fx) {
			f.opts.Proxy = "http://old.test:80"
			f.accounts = []account.Account{autoAccount("a1")}
		})
		defer f.stop()
		d := manualDiscovery(f.eng)
		defer drainPulls(d)
		_, launch, _ := d.newJob(t.Context(), "a1", false)
		f.upVariants = map[string]*fakeUpstream{"v2": {f: f, name: "up", proto: protoIn, parse: func(json.RawMessage) (any, error) { return "new-parser", nil }}}
		entries := append(f.entries[:0:0], f.entries...)
		for i := range entries {
			if entries[i].ID == "up-up" {
				entries[i].Config = []byte(`"v2"`)
			}
		}
		opts := f.opts
		opts.Proxy = "http://new.test:80"
		if err := f.eng.Reload(t.Context(), ReplaceConfig(entries, opts)); err != nil {
			t.Fatal(err)
		}
		launch()
		d.complete(<-d.results)
		if d.tryStart(t.Context(), "a1", false, true) == nil {
			t.Fatal("new snapshot did not start")
		}
		d.complete(<-d.results)
		calls := p.calls()
		if len(calls) != 2 || calls[0].Proxy != "http://old.test:80" || calls[1].Proxy != opts.Proxy {
			t.Fatal(calls)
		}
		if _, ok := calls[0].Settings.(parsedSettings); !ok {
			t.Fatalf("old adapter got %T", calls[0].Settings)
		}
		if calls[1].Settings != "new-parser" {
			t.Fatalf("new adapter got old settings: %v", calls[1].Settings)
		}
	})
}

func TestDiscoveryShutdownHandlesAResultWithinTenSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &listProbe{list: func(ctx context.Context, _ contract.UpstreamAccount) ([]contract.ListedModel, error) {
			<-ctx.Done()
			time.Sleep(9 * time.Second)
			return []contract.ListedModel{{Name: "in-time"}}, nil
		}}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		d := f.eng.StartModelDiscovery(t.Context())
		synctest.Wait()
		d.Stop()
		if strings.Join(f.acct.ServedAccounts()[0].Auto, "|") != "in-time" || f.count(SlotEngine, "", EventModelDiscoveryStopTimeout) != 0 {
			t.Fatal("result within the shutdown wait was lost")
		}
	})
}

func TestModelListProtocolPanicRespectsAuthenticationAndMethodOrder(t *testing.T) {
	f := newModelListFx(t)
	defer f.stop()
	f.panicAt("ingress.Protocol")
	for _, c := range []struct {
		key, method string
		status      int
	}{
		{"unknown", "GET", 401}, {goodKey, "HEAD", 405}, {goodKey, "GET", 500},
	} {
		h := modelListHeader()
		h.Set("X-Key", c.key)
		r := f.modelList(c.method, "/v1/models", h)
		if r.Code != c.status || strings.Contains(r.Body.String(), "page not found") {
			t.Fatalf("%s %s: %d %s", c.key, c.method, r.Code, r.Body)
		}
	}
	if f.j.count("ingress.Protocol") != 1 {
		t.Fatal("Protocol ran before authentication or method validation")
	}
}

func TestDiscoveryShutdownDiscardsContextCanceledPullWithoutFailing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		p := &listProbe{list: func(ctx context.Context, _ contract.UpstreamAccount) ([]contract.ListedModel, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{plainAccount("a1", "up", "m")} })
		defer f.stop()
		d := f.eng.StartModelDiscovery(t.Context())
		<-started
		type refreshRes struct {
			out RefreshOutcome
			err error
		}
		got := make(chan refreshRes, 1)
		go func() {
			out, err := d.Refresh(t.Context(), "a1")
			got <- refreshRes{out, err}
		}()
		synctest.Wait()
		d.Stop()
		res := <-got
		if res.err != nil || res.out.Discarded != DiscoveryDiscardedShuttingDown {
			t.Fatalf("refresh = %+v, %v; want discarded %q", res.out, res.err, DiscoveryDiscardedShuttingDown)
		}
		if f.count(SlotEngine, "", EventModelDiscoveryFailed) != 0 {
			t.Fatal("shutdown cancellation must not count as a discovery failure")
		}
		if f.count(SlotEngine, "", EventModelDiscoveryDiscarded) != 1 {
			t.Fatal("shutdown cancellation must count as discarded")
		}
		if s := discoveryOf(t, f, "a1"); s.LastError != "" || !s.AttemptedAt.IsZero() {
			t.Fatalf("shutdown cancellation polluted discovery status: %+v", s)
		}
	})
}

func TestDiscoveryShutdownDoesNotWaitForAbandonedPull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold, release := holdPulls()
		defer release()
		p := &listProbe{list: func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			<-hold
			return []contract.ListedModel{{Name: "late"}}, nil
		}}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		d := f.eng.StartModelDiscovery(t.Context())
		synctest.Wait()
		time.Sleep(discoveryTimeout + discoveryTick)
		synctest.Wait()
		if f.count(SlotEngine, "", EventModelDiscoveryFailed) != 1 {
			t.Fatal("pull did not time out and become abandoned")
		}
		before := time.Now()
		d.Stop()
		if elapsed := time.Since(before); elapsed >= time.Second {
			t.Fatalf("shutdown waited %v for an already abandoned pull", elapsed)
		}
		if f.count(SlotEngine, "", EventModelDiscoveryStopTimeout) != 0 {
			t.Fatal("already abandoned pull must not count as stop_timeout")
		}
		release()
		synctest.Wait()
		if f.count(SlotEngine, "", EventModelDiscoveryDiscarded) != 1 {
			t.Fatal("late return of abandoned pull must count as discarded")
		}
	})
}

func TestDiscoveryShutdownTimerDrainIgnoresResultsAfterDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &listProbe{list: func(ctx context.Context, _ contract.UpstreamAccount) ([]contract.ListedModel, error) {
			<-ctx.Done()
			time.Sleep(discoveryStopWait)
			return []contract.ListedModel{{Name: "too-late"}}, nil
		}}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		d := f.eng.StartModelDiscovery(t.Context())
		synctest.Wait()
		d.Stop()
		synctest.Wait()
		if len(f.acct.ServedAccounts()[0].Auto) != 0 {
			t.Fatal("result after the 10s shutdown wait was applied")
		}
		if f.count(SlotEngine, "", EventModelDiscoveryStopTimeout) != 1 || f.count(SlotEngine, "", EventModelDiscoveryDiscarded) != 1 {
			t.Fatalf("counts stop_timeout=%d discarded=%d, want 1 and 1",
				f.count(SlotEngine, "", EventModelDiscoveryStopTimeout), f.count(SlotEngine, "", EventModelDiscoveryDiscarded))
		}
	})
}

func TestDiscoveryRefreshDiscardCodesAndCheckOrder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failPull bool
		toTmpl   bool
		wantCode string
	}{
		{"failed pull account removed", true, false, DiscoveryDiscardedAccountGone},
		{"failed pull account became template", true, true, DiscoveryDiscardedIdentityMoved},
		{"succeeded pull account became template", false, true, DiscoveryDiscardedIdentityMoved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hold, release := holdPulls()
				defer release()
				p := &listProbe{list: func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
					<-hold
					if tc.failPull {
						return nil, &contract.Failure{Category: contract.Transient, Status: 502, Message: "bad gateway"}
					}
					return []contract.ListedModel{{Name: "m2"}}, nil
				}}
				f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{plainAccount("a1", "up", "m")} })
				defer f.stop()
				d := f.eng.StartModelDiscovery(t.Context())
				defer d.Stop()
				synctest.Wait()
				type refreshRes struct {
					out RefreshOutcome
					err error
				}
				got := make(chan refreshRes, 1)
				go func() {
					out, err := d.Refresh(t.Context(), "a1")
					got <- refreshRes{out, err}
				}()
				synctest.Wait()
				var change Change
				if tc.toTmpl {
					change = PutAccount(account.Account{ID: "a1", Adapter: "up", Models: []string{"m"}, Template: true})
				} else {
					change = RemoveAccount("a1")
				}
				if err := f.eng.Reload(t.Context(), change); err != nil {
					t.Fatal(err)
				}
				release()
				res := <-got
				if res.err != nil || res.out.Discarded != tc.wantCode {
					t.Fatalf("refresh = %+v, %v; want discarded %q", res.out, res.err, tc.wantCode)
				}
			})
		})
	}

	synctest.Test(t, func(t *testing.T) {
		f := newListFx(t, &listProbe{}, func(f *fx) {
			f.ups = append(f.ups, &fakeUpstream{f: f, name: "plain", proto: protoIn})
			f.accounts = []account.Account{plainAccount("p1", "plain", "m")}
		})
		defer f.stop()
		d := f.eng.StartModelDiscovery(t.Context())
		d.Stop()
		if _, err := d.Refresh(t.Context(), "p1"); !errors.Is(err, ErrDiscoveryUnsupported) {
			t.Fatalf("refresh unsupported during shutdown = %v, want ErrDiscoveryUnsupported", err)
		}
	})
}

func TestDiscoveryRefreshReportsInProgressUntilTheAbandonedPullIsReleased(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold, release := holdPulls()
		defer release()
		p := &listProbe{}
		p.list = func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			if len(p.calls()) == 1 {
				<-hold
				return []contract.ListedModel{{Name: "late"}}, nil
			}
			return []contract.ListedModel{{Name: "fresh"}}, nil
		}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{plainAccount("a1", "up", "m")} })
		defer f.stop()
		d := f.eng.StartModelDiscovery(t.Context())
		defer d.Stop()
		synctest.Wait()
		time.Sleep(discoveryTimeout + discoveryTick)
		synctest.Wait()
		if f.count(SlotEngine, "", EventModelDiscoveryFailed) != 1 {
			t.Fatal("pull did not time out and become abandoned")
		}
		if _, err := d.Refresh(t.Context(), "a1"); !errors.Is(err, ErrDiscoveryInProgress) {
			t.Fatalf("refresh while the abandoned pull holds the account = %v, want ErrDiscoveryInProgress", err)
		}
		time.Sleep(discoveryAbandonHold)
		synctest.Wait()
		out, err := d.Refresh(t.Context(), "a1")
		if err != nil || out.Result != "succeeded" || len(p.calls()) != 2 {
			t.Fatalf("refresh while the abandoned pull still hangs = %+v, %v; pulls %v", out, err, p.ids())
		}
		if s := discoveryOf(t, f, "a1"); strings.Join(s.Models, "|") != "fresh" {
			t.Fatalf("the manual pull did not serve the fresh list: %+v", s)
		}
		release()
		synctest.Wait()
		if f.count(SlotEngine, "", EventModelDiscoveryDiscarded) != 1 {
			t.Fatal("the late result of the abandoned pull was not discarded")
		}
		if s := discoveryOf(t, f, "a1"); strings.Join(s.Models, "|") != "fresh" {
			t.Fatalf("the late result of the abandoned pull was kept: %+v", s)
		}
	})
}

func TestDiscoveryRefreshRejectsTemplateAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newListFx(t, &listProbe{}, func(f *fx) {
			f.accounts = []account.Account{{ID: "t1", Adapter: "up", Models: []string{"m"}, Template: true}}
		})
		defer f.stop()
		d := f.eng.StartModelDiscovery(t.Context())
		defer d.Stop()
		synctest.Wait()
		if _, err := d.Refresh(t.Context(), "t1"); !errors.Is(err, account.ErrTemplateAccount) {
			t.Fatalf("refresh of a template account = %v, want ErrTemplateAccount", err)
		}
	})
}

func TestDiscoveryRefreshAfterStopIsUnavailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newListFx(t, &listProbe{}, func(f *fx) { f.accounts = []account.Account{plainAccount("a1", "up", "m")} })
		defer f.stop()
		d := f.eng.StartModelDiscovery(t.Context())
		synctest.Wait()
		d.Stop()
		if _, err := d.Refresh(t.Context(), "a1"); !errors.Is(err, ErrDiscoveryUnavailable) {
			t.Fatalf("refresh after the dispatch stopped = %v, want ErrDiscoveryUnavailable", err)
		}
	})
}

func TestDiscoveryJoinedRefreshReportsTimeoutAtTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold, release := holdPulls()
		defer release()
		p := &listProbe{list: func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			<-hold
			return []contract.ListedModel{{Name: "late"}}, nil
		}}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{plainAccount("a1", "up", "m")} })
		defer f.stop()
		d := f.eng.StartModelDiscovery(t.Context())
		defer d.Stop()
		synctest.Wait()
		type refreshRes struct {
			out RefreshOutcome
			err error
		}
		got := make(chan refreshRes, 1)
		go func() {
			out, err := d.Refresh(t.Context(), "a1")
			got <- refreshRes{out, err}
		}()
		synctest.Wait()
		time.Sleep(discoveryTimeout + discoveryTick)
		synctest.Wait()
		res := <-got
		if res.err != nil || res.out.Result != "failed" {
			t.Fatalf("joined refresh at the deadline = %+v, %v", res.out, res.err)
		}
		if s := discoveryOf(t, f, "a1"); s.LastError != "timeout" {
			t.Fatalf("status = %+v, want a timeout", s)
		}
		release()
		synctest.Wait()
	})
}

func TestDiscoveryStatusStaysEmptyForAnAdapterThatCannotList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newListFx(t, &listProbe{}, func(f *fx) {
			f.ups = append(f.ups, &fakeUpstream{f: f, name: "plain", proto: protoIn})
			f.accounts = []account.Account{plainAccount("p1", "plain", "m")}
		})
		defer f.stop()
		d := f.eng.StartModelDiscovery(t.Context())
		defer d.Stop()
		synctest.Wait()
		if _, err := d.Refresh(t.Context(), "p1"); !errors.Is(err, ErrDiscoveryUnsupported) {
			t.Fatalf("refresh of an adapter that cannot list models = %v, want ErrDiscoveryUnsupported", err)
		}
		s := discoveryOf(t, f, "p1")
		if s == nil || len(s.Models) != 0 || !s.FetchedAt.IsZero() || !s.AttemptedAt.IsZero() || s.LastError != "" || s.LastErrorStatus != 0 {
			t.Fatalf("an adapter that cannot list models was discovered: %+v", s)
		}
		accounts := f.eng.AdminAccounts(time.Now())
		if len(accounts) != 1 || accounts[0].Discovery != nil {
			t.Fatalf("the view of an adapter that cannot list models shows a discovery status: %+v", accounts)
		}
	})
}
