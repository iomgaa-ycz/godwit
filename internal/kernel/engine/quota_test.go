package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

type queryProbe struct {
	mu       sync.Mutex
	seen     []contract.UpstreamAccount
	starts   []time.Time
	query    func(context.Context, contract.UpstreamAccount) (contract.QuotaSignal, error)
	interval func(contract.UpstreamAccount) time.Duration
}

type queryUpstream struct {
	contract.Upstream
	p *queryProbe
}

func (u *queryUpstream) QuotaInterval(a contract.UpstreamAccount) time.Duration {
	if u.p.interval != nil {
		return u.p.interval(a)
	}
	return time.Minute
}

func (u *queryUpstream) QueryQuota(ctx context.Context, a contract.UpstreamAccount) (contract.QuotaSignal, error) {
	u.p.mu.Lock()
	u.p.seen = append(u.p.seen, a)
	u.p.starts = append(u.p.starts, time.Now())
	u.p.mu.Unlock()
	if u.p.query != nil {
		return u.p.query(ctx, a)
	}
	return querySignal(95), nil
}

func querySignal(used float64) contract.QuotaSignal {
	return contract.QuotaSignal{ObservedAt: time.Now(), Complete: true, Windows: []contract.QuotaWindow{{Name: "window", Used: used, Span: 5 * time.Hour}}}
}

func (p *queryProbe) calls() []contract.UpstreamAccount {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]contract.UpstreamAccount(nil), p.seen...)
}

func newQuotaFx(t *testing.T, p *queryProbe, mods ...func(*fx)) *fx {
	t.Helper()
	mods = append(mods, func(f *fx) {
		f.upstreamWrap = func(up contract.Upstream) contract.Upstream { return &queryUpstream{Upstream: up, p: p} }
	})
	return newFx(t, mods...)
}

func wantQueries(t *testing.T, p *queryProbe, ids ...string) {
	t.Helper()
	var got []string
	for _, a := range p.calls() {
		got = append(got, a.ID)
	}
	if !reflect.DeepEqual(got, ids) {
		t.Fatalf("query order %v, want %v", got, ids)
	}
}

func quotaUsed(f *fx, id string) float64 {
	for _, q := range f.eng.AccountState(time.Now()).Quotas {
		if q.AccountID == id && len(q.Windows) > 0 {
			return q.Windows[0].Used
		}
	}
	return -1
}

func TestQuotaQueriesOnlyAfterSendAndInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &queryProbe{}
		f := newQuotaFx(t, p)
		defer f.stop()
		q := f.eng.StartQuotaQueries(t.Context())
		defer q.Stop()
		synctest.Wait()
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		wantQueries(t, p)
		f.serve(false)
		synctest.Wait()
		wantQueries(t, p, "a1")
		if quotaUsed(f, "a1") != 95 {
			t.Fatal("query was not applied")
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		wantQueries(t, p, "a1")
		f.serve(false)
		synctest.Wait()
		wantQueries(t, p, "a1", "a1")
		f.serve(false)
		synctest.Wait()
		time.Sleep(59 * time.Second)
		synctest.Wait()
		wantQueries(t, p, "a1", "a1")
		time.Sleep(time.Second)
		synctest.Wait()
		wantQueries(t, p, "a1", "a1", "a1")
	})
}

func TestQuotaIntervalStartsAtEndAndUsesAfterStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		n := 0
		p := &queryProbe{query: func(context.Context, contract.UpstreamAccount) (contract.QuotaSignal, error) {
			n++
			if n == 1 {
				<-hold
			}
			return querySignal(10), nil
		}}
		f := newQuotaFx(t, p)
		defer f.stop()
		q := f.eng.StartQuotaQueries(t.Context())
		defer q.Stop()
		f.serve(false)
		synctest.Wait()
		time.Sleep(5 * time.Second)
		f.serve(false)
		synctest.Wait()
		close(hold)
		synctest.Wait()
		time.Sleep(59 * time.Second)
		synctest.Wait()
		wantQueries(t, p, "a1")
		time.Sleep(time.Second)
		synctest.Wait()
		wantQueries(t, p, "a1", "a1")
	})
}

func TestQuotaFailurePreservesReadingAndEndTime(t *testing.T) {
	for _, mode := range []string{"error", "panic", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &queryProbe{query: func(context.Context, contract.UpstreamAccount) (contract.QuotaSignal, error) {
					time.Sleep(5 * time.Second)
					switch mode {
					case "error":
						return contract.QuotaSignal{}, errors.New("query rejected")
					case "panic":
						panic("query panic")
					default:
						q := querySignal(10)
						q.Windows = append(q.Windows, q.Windows[0])
						return q, nil
					}
				}}
				f := newQuotaFx(t, p)
				defer f.stop()
				v := f.acct.QuotaAccounts()[0]
				if err := f.acct.Quota("a1", v.Generation, querySignal(40)); err != nil {
					t.Fatal(err)
				}
				q := f.eng.StartQuotaQueries(t.Context())
				defer q.Stop()
				f.serve(false)
				synctest.Wait()
				time.Sleep(5 * time.Second)
				synctest.Wait()
				if quotaUsed(f, "a1") != 40 || f.count(SlotEngine, "", EventQuotaQueryFailed) != 1 || !strings.Contains(f.logs.String(), `"level":"WARN","msg":"quota query failed"`) {
					t.Fatalf("failure changed state or was not observable: %s", f.logs.String())
				}
				f.serve(false)
				synctest.Wait()
				time.Sleep(59 * time.Second)
				synctest.Wait()
				wantQueries(t, p, "a1")
				time.Sleep(time.Second)
				synctest.Wait()
				wantQueries(t, p, "a1", "a1")
				time.Sleep(5 * time.Second)
				synctest.Wait()
			})
		})
	}
}

func TestQuotaTimeoutKeepsSerialOrderAndDiscardsLateResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		n := 0
		p := &queryProbe{query: func(context.Context, contract.UpstreamAccount) (contract.QuotaSignal, error) {
			n++
			if n == 1 {
				<-hold
			}
			return querySignal(80), nil
		}}
		f := newQuotaFx(t, p, limitedAccounts(admission.Limits{}, admission.Limits{}), func(f *fx) { f.tracked = []string{"held-query-set"} })
		defer f.stop()
		for _, v := range f.acct.QuotaAccounts() {
			f.eng.noteQuotaSend(v.Account.ID, v.Generation)
		}
		q := f.eng.StartQuotaQueries(t.Context())
		defer q.Stop()
		synctest.Wait()
		wantQueries(t, p, "a1")
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if f.count(SlotEngine, "", EventQuotaQueryFailed) != 1 || quotaUsed(f, "a1") != -1 {
			t.Fatal("timeout not failed at thirty seconds")
		}
		v := f.acct.QuotaAccounts()[0]
		f.eng.noteQuotaSend("a1", v.Generation)
		entries := append([]pluginrt.Entry(nil), f.entries...)
		for i := range entries {
			if entries[i].ID == "held-query-set" {
				entries[i].Config = []byte(`"new"`)
			}
		}
		if err := f.eng.Reload(t.Context(), ReplaceConfig(entries, f.opts)); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if f.j.index("dispose:held-query-set:ok") >= 0 {
			t.Fatal("abandoned query released its plugin set too soon")
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		wantQueries(t, p, "a1")
		close(hold)
		synctest.Wait()
		wantQueries(t, p, "a1", "a2")
		if f.j.index("dispose:held-query-set:ok") < 0 {
			t.Fatal("returned query did not release its old set")
		}
		if quotaUsed(f, "a1") != -1 || quotaUsed(f, "a2") != 80 || f.count(SlotEngine, "", EventQuotaQueryDiscarded) != 1 {
			t.Fatal("late result applied or not counted")
		}
		time.Sleep(49 * time.Second)
		synctest.Wait()
		wantQueries(t, p, "a1", "a2")
		time.Sleep(time.Second)
		synctest.Wait()
		wantQueries(t, p, "a1", "a2", "a1")
	})
}

func TestQuotaAbandonedQueryAdvancesWaitingAccounts(t *testing.T) {
	for _, returnedAt := range []time.Duration{90 * time.Second, 2 * time.Minute} {
		t.Run(returnedAt.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				first, second := make(chan struct{}), make(chan struct{})
				releaseFirst := sync.OnceFunc(func() { close(first) })
				releaseSecond := sync.OnceFunc(func() { close(second) })
				n := 0
				p := &queryProbe{query: func(_ context.Context, a contract.UpstreamAccount) (contract.QuotaSignal, error) {
					n++
					if n == 1 {
						<-first
					} else if a.ID == "a2" {
						<-second
					}
					return querySignal(80), nil
				}}
				f := newQuotaFx(t, p, limitedAccounts(admission.Limits{}, admission.Limits{}))
				defer f.stop()
				views := f.acct.QuotaAccounts()
				for _, v := range views {
					f.eng.noteQuotaSend(v.Account.ID, v.Generation)
				}
				q := f.eng.StartQuotaQueries(t.Context())
				defer func() {
					releaseFirst()
					releaseSecond()
					q.Stop()
				}()
				synctest.Wait()
				wantQueries(t, p, "a1")
				time.Sleep(10 * time.Second)
				f.eng.noteQuotaSend("a1", views[0].Generation)
				synctest.Wait()
				time.Sleep(20 * time.Second)
				synctest.Wait()
				if f.count(SlotEngine, "", EventQuotaQueryFailed) != 1 {
					t.Fatal("query did not fail at its thirty-second deadline")
				}
				time.Sleep(returnedAt - 30*time.Second)
				synctest.Wait()
				wantQueries(t, p, "a1")
				releaseFirst()
				synctest.Wait()
				wantQueries(t, p, "a1", "a2")
				if quotaUsed(f, "a1") != -1 || f.count(SlotEngine, "", EventQuotaQueryDiscarded) != 1 {
					t.Fatal("abandoned reading was applied or not counted")
				}
				releaseSecond()
				synctest.Wait()
				wantQueries(t, p, "a1", "a2", "a1")
				if quotaUsed(f, "a1") != 80 || quotaUsed(f, "a2") != 80 {
					t.Fatal("waiting account or retry did not apply its fresh reading")
				}
			})
		})
	}
}

func TestQuotaWaitingAccountsUseReloadedView(t *testing.T) {
	for _, change := range []string{"update", "remove", "template"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hold := make(chan struct{})
				release := sync.OnceFunc(func() { close(hold) })
				n := 0
				p := &queryProbe{query: func(context.Context, contract.UpstreamAccount) (contract.QuotaSignal, error) {
					n++
					if n == 1 {
						<-hold
					}
					return querySignal(65), nil
				}}
				f := newQuotaFx(t, p, limitedAccounts(admission.Limits{}, admission.Limits{}))
				defer f.stop()
				for _, v := range f.acct.QuotaAccounts() {
					f.eng.noteQuotaSend(v.Account.ID, v.Generation)
				}
				q := f.eng.StartQuotaQueries(t.Context())
				defer func() { release(); q.Stop() }()
				synctest.Wait()
				wantQueries(t, p, "a1")
				views := f.acct.QuotaAccounts()
				f.eng.noteQuotaSend("a1", views[0].Generation)
				b := f.acct.Accounts()[1]
				op := RemoveAccount(b.ID)
				if change != "remove" {
					b.Template = change == "template"
					b.Settings = []byte(`{"revision":2}`)
					if !b.Template {
						b.Credential = contract.NewCredential([]byte("updated-query-key"))
					}
					op = PutAccount(b)
				}
				if err := f.eng.Reload(t.Context(), op); err != nil {
					t.Fatal(err)
				}
				opts := f.opts
				opts.Proxy = "http://reloaded-proxy.test:80"
				if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, opts)); err != nil {
					t.Fatal(err)
				}
				if change == "update" {
					for _, v := range f.acct.QuotaAccounts() {
						if v.Account.ID == "a2" {
							f.eng.noteQuotaSend(v.Account.ID, v.Generation)
						}
					}
				}
				time.Sleep(2 * time.Minute)
				synctest.Wait()
				wantQueries(t, p, "a1")
				release()
				synctest.Wait()
				if change == "update" {
					wantQueries(t, p, "a1", "a2", "a1")
					seen := p.calls()[1]
					if seen.Proxy != opts.Proxy || seen.Settings.(parsedSettings).raw != string(b.Settings) || string(seen.Credential.Reveal()) != "updated-query-key" {
						t.Fatal("waiting account used a stale view")
					}
				} else {
					wantQueries(t, p, "a1", "a1")
				}
			})
		})
	}
}

func TestQuotaDisabledOncePerGenerationAndBeforeSend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &queryProbe{interval: func(contract.UpstreamAccount) time.Duration { return 0 }}
		f := newQuotaFx(t, p)
		defer f.stop()
		q := f.eng.StartQuotaQueries(t.Context())
		defer q.Stop()
		synctest.Wait()
		f.serve(false)
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		wantQueries(t, p)
		if f.count(SlotEngine, "", EventQuotaQueryDisabled) != 1 {
			t.Fatal("disabled count repeated")
		}
		a := f.acct.Accounts()[0]
		a.Settings = []byte(`{"v":2}`)
		if err := f.eng.Reload(t.Context(), PutAccount(a)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if f.count(SlotEngine, "", EventQuotaQueryDisabled) != 2 {
			t.Fatal("new generation not counted")
		}
	})
	synctest.Test(t, func(t *testing.T) {
		p := &queryProbe{}
		f := newQuotaFx(t, p)
		defer f.stop()
		q := f.eng.StartQuotaQueries(t.Context())
		defer q.Stop()
		f.panicAt("up.Protocol")
		f.serve(false)
		synctest.Wait()
		wantQueries(t, p)
	})
}

func TestQuotaTemplateAndBYOKDoNotTrigger(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &queryProbe{}
		f := newQuotaFx(t, p, func(f *fx) {
			f.opts.AllowDirectKeys = true
			f.auth.caller = &contract.Caller{KeyID: "key-1", DirectKey: true}
			f.accounts[0].Template = true
		})
		defer f.stop()
		q := f.eng.StartQuotaQueries(t.Context())
		defer q.Stop()
		r := f.req(body("m", false))
		r.Header.Set(headerUpstreamKey, upKey)
		f.serveReq(r)
		synctest.Wait()
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		wantQueries(t, p)
		if f.j.count("up.Send") != 1 || f.count(SlotEngine, "", EventQuotaQueryDisabled) != 0 {
			t.Fatalf("BYOK not sent or template visited: %v", f.j.all())
		}
	})
}

func TestQuotaGenerationAndReloadedSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		n := 0
		p := &queryProbe{query: func(context.Context, contract.UpstreamAccount) (contract.QuotaSignal, error) {
			n++
			if n == 1 {
				<-hold
			}
			return querySignal(60), nil
		}}
		f := newQuotaFx(t, p, func(f *fx) { f.opts.Proxy = "http://old-proxy.test:80" })
		defer f.stop()
		q := f.eng.StartQuotaQueries(t.Context())
		defer q.Stop()
		f.serve(false)
		synctest.Wait()
		a := f.acct.Accounts()[0]
		a.Credential = contract.NewCredential([]byte("new-query-key"))
		a.Settings = []byte(`{"revision":2}`)
		if err := f.eng.Reload(t.Context(), PutAccount(a)); err != nil {
			t.Fatal(err)
		}
		close(hold)
		synctest.Wait()
		if quotaUsed(f, "a1") != -1 || f.count(SlotEngine, "", EventQuotaQueryDiscarded) != 1 {
			t.Fatal("old generation query applied")
		}
		opts := f.opts
		opts.Proxy = "http://new-proxy.test:80"
		entries := append([]pluginrt.Entry(nil), f.entries...)
		f.upVariants = map[string]*fakeUpstream{"v2": {f: f, name: "up", proto: protoIn, parse: func(raw json.RawMessage) (any, error) { return parsedSettings{raw: "new plugin:" + string(raw)}, nil }}}
		for i := range entries {
			if entries[i].ID == "up-up" {
				entries[i].Config = []byte(`"v2"`)
			}
		}
		if err := f.eng.Reload(t.Context(), ReplaceConfig(entries, opts)); err != nil {
			t.Fatal(err)
		}
		f.serve(false)
		synctest.Wait()
		wantQueries(t, p, "a1", "a1")
		seen := p.calls()
		if seen[0].Proxy != "http://old-proxy.test:80" || seen[1].Proxy != opts.Proxy || seen[1].Settings.(parsedSettings).raw != "new plugin:"+string(a.Settings) || string(seen[1].Credential.Reveal()) != "new-query-key" {
			t.Fatalf("wrong reloaded view: %+v", seen)
		}

		b := a
		b.ID = "a2"
		if err := f.eng.Reload(t.Context(), PutAccount(b)); err != nil {
			t.Fatal(err)
		}
		v := f.acct.QuotaAccounts()[0]
		f.eng.noteQuotaSend("a1", v.Generation)
		if err := f.eng.Reload(t.Context(), RemoveAccount("a1")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		wantQueries(t, p, "a1", "a1")
	})
}

func TestQuotaPruningProtectsNewAccountFirstSend(t *testing.T) {
	previous := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(previous)
	for _, template := range []bool{false, true} {
		t.Run(fmt.Sprintf("template=%t", template), func(t *testing.T) {
			p := &queryProbe{}
			f := newQuotaFx(t, p, func(f *fx) {
				if template {
					a := f.accounts[0]
					a.ID, a.Models, a.Template = "new-account", []string{"new-model"}, true
					f.accounts = append(f.accounts, a)
				}
			})
			defer f.stop()
			q := &QuotaQueries{e: f.eng, stop: make(chan struct{}), done: make(chan struct{}), states: make(map[string]*quotaQueryState)}
			f.eng.quotaUses.mu.Lock()
			scanned := make(chan *quotaQuery, 1)
			go func() { scanned <- q.next(t.Context()) }()

			until := time.Now().Add(2 * time.Second)
			stack := make([]byte, 64<<10)
			for {
				runtime.Gosched()
				n := runtime.Stack(stack, true)
				if strings.Contains(string(stack[:n]), "(*QuotaQueries).next(") {
					break
				}
				if time.Now().After(until) {
					f.eng.quotaUses.mu.Unlock()
					t.Fatal("scan did not reach the held usage lock")
				}
			}
			protected := !f.eng.publishMu.TryLock()
			if !protected {
				f.eng.publishMu.Unlock()
			}
			f.eng.quotaUses.mu.Unlock()
			if job := <-scanned; job != nil {
				job.cancel()
				job.timer.Stop()
				q.complete(job, <-job.result)
				t.Fatal("unused accounts were queried")
			}
			if !protected {
				t.Fatal("account publication can race old-view usage pruning")
			}

			a := f.acct.Accounts()[0]
			a.ID, a.Models, a.Template = "new-account", []string{"new-model"}, false
			if err := f.eng.Reload(t.Context(), PutAccount(a)); err != nil {
				t.Fatal(err)
			}
			if rec := f.serveReq(f.req(body("new-model", false))); rec.Code != 200 {
				t.Fatalf("new account call: %d %s", rec.Code, rec.Body.String())
			}
			job := q.next(t.Context())
			if job == nil || job.account.Account.ID != a.ID {
				t.Fatal("new account's first Send did not trigger a query")
			}
			job.timer.Stop()
			q.complete(job, <-job.result)
			job.cancel()
			wantQueries(t, p, a.ID)
			if err := f.eng.Reload(t.Context(), RemoveAccount(a.ID)); err != nil {
				t.Fatal(err)
			}
			if job := q.next(t.Context()); job != nil {
				t.Fatal("deleted account was queried")
			}
			f.eng.quotaUses.mu.Lock()
			_, kept := f.eng.quotaUses.used[a.ID]
			f.eng.quotaUses.mu.Unlock()
			if kept || q.states[a.ID] != nil {
				t.Fatal("deleted account's query records were not pruned")
			}
		})
	}
}

func TestQuotaQueriesBypassAdmissionHealthAndObservers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		p := &queryProbe{query: func(context.Context, contract.UpstreamAccount) (contract.QuotaSignal, error) {
			return contract.QuotaSignal{}, errors.New("query failure")
		}}
		f := newQuotaFx(t, p, limitedAccounts(admission.Limits{MaxConcurrency: 1, MaxRPM: 1}), func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				<-hold
				return contract.Reply{Result: defaultResult()}, nil
			}
		})
		defer f.stop()
		q := f.eng.StartQuotaQueries(t.Context())
		defer q.Stop()
		var wg sync.WaitGroup
		f.callFor(&wg, "m")
		synctest.Wait()
		wantQueries(t, p, "a1")
		if f.eng.admit.Busy("a1") != 1 || f.eng.admit.Waiting("a1") != 0 {
			t.Fatal("query changed admission")
		}
		if st, _ := f.brk("a1"); st.Samples != 0 || st.Failures != 0 {
			t.Fatalf("query affected health: %+v", st)
		}
		if c, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(c) != 1 {
			t.Fatal("query cooled account")
		}
		if len(f.obs.records()) != 0 {
			t.Fatal("query produced observer records")
		}
		f.obs.mu.Lock()
		events := len(f.obs.evs)
		f.obs.mu.Unlock()
		if events != 0 {
			t.Fatal("query produced observer events")
		}
		close(hold)
		wg.Wait()
		q.Stop()
		f.stop()
		if st, _ := f.brk("a1"); st.Samples != 1 || st.Failures != 0 {
			t.Fatalf("unexpected health after real request: %+v", st)
		}
		if got := len(recordsOf(f.obs.records(), contract.RecordAttempt)); got != 1 {
			t.Fatalf("attempt records %d", got)
		}
	})
}

func TestQuotaShutdownBoundAndLateResults(t *testing.T) {
	for _, mode := range []string{"success", "late before final", "late after final", "already abandoned"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hold := make(chan struct{})
				cancelled := make(chan struct{})
				p := &queryProbe{query: func(ctx context.Context, _ contract.UpstreamAccount) (contract.QuotaSignal, error) {
					<-ctx.Done()
					close(cancelled)
					if mode == "success" {
						time.Sleep(3 * time.Second)
					} else {
						<-hold
					}
					return querySignal(75), nil
				}}
				store := &fakeStore{}
				f := newQuotaFx(t, p, func(f *fx) {
					f.stores = map[string]*fakeStore{"v1": store}
					f.storeCfg = "v1"
					f.opts.AllowMemoryOnlyState = false
				})
				defer f.stop()
				q := f.eng.StartQuotaQueries(t.Context())
				f.serve(false)
				synctest.Wait()
				if mode == "already abandoned" {
					time.Sleep(30 * time.Second)
					synctest.Wait()
				}
				began := time.Now()
				q.Stop()
				elapsed := time.Since(began)
				want := 10 * time.Second
				if mode == "success" {
					want = 3 * time.Second
				}
				if mode == "already abandoned" {
					want = 0
				}
				if elapsed != want {
					t.Fatalf("stop waited %v, want %v", elapsed, want)
				}
				select {
				case <-cancelled:
				default:
					t.Fatal("query context was not cancelled")
				}
				if mode == "late before final" {
					close(hold)
					synctest.Wait()
				}
				if err := f.saver.Final(); err != nil {
					t.Fatal(err)
				}
				if mode == "late after final" || mode == "already abandoned" {
					close(hold)
					synctest.Wait()
				}
				if mode == "success" {
					if quotaUsed(f, "a1") != 75 || len(store.saved(store.saveCount()-1).Quotas) != 1 {
						t.Fatal("successful shutdown reading missing from final save")
					}
				} else {
					if quotaUsed(f, "a1") != -1 || len(store.saved(store.saveCount()-1).Quotas) != 0 || f.count(SlotEngine, "", EventQuotaQueryDiscarded) != 1 {
						t.Fatal("late query changed account or final save")
					}
				}
			})
		})
	}
}
