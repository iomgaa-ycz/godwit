package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func (f *fx) swapAccounts(ctx context.Context, accts ...account.Account) {
	f.t.Helper()
	for _, a := range accts {
		if err := f.eng.Reload(ctx, PutAccount(a)); err != nil {
			f.t.Errorf("put account %s: %v", a.ID, err)
		}
	}
	for _, id := range f.accountIDs() {
		if !slices.ContainsFunc(accts, func(a account.Account) bool { return a.ID == id }) {
			if err := f.eng.Reload(ctx, RemoveAccount(id)); err != nil {
				f.t.Errorf("remove account %s: %v", id, err)
			}
		}
	}
}

func (f *fx) logged(level string) []map[string]any {
	f.t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(f.logs.String(), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			f.t.Fatalf("log line %q: %v", l, err)
		}
		if level == "" || m["level"] == level {
			out = append(out, m)
		}
	}
	return out
}

func (f *fx) dropped(id string) []map[string]any {
	var out []map[string]any
	for _, m := range f.logged("INFO") {
		if msg, _ := m["msg"].(string); strings.Contains(msg, "a report of an attempt is dropped") && m["account"] == id {
			out = append(out, m)
		}
	}
	return out
}

func TestLateReportIsInfo(t *testing.T) {
	a1 := account.Account{ID: "a1", Adapter: "up", Models: []string{"m"}}
	a2 := account.Account{ID: "a2", Adapter: "up", Models: []string{"m"}}
	changed := a1
	changed.Credential = contract.NewCredential([]byte("ck-new"))
	races := []struct {
		name  string
		swap  []account.Account
		event string
	}{
		{"removed", []account.Account{a2}, EventAccountGone},
		{"changed", []account.Account{changed, a2}, EventAccountStale},
	}
	quota := func() *contract.QuotaSignal {
		return &contract.QuotaSignal{ObservedAt: time.Now(), Windows: []contract.QuotaWindow{{Name: "5h", Used: 10}}}
	}
	replies := []struct {
		name   string
		stream bool
		reply  func(f *fx) (contract.Reply, error)

		reports uint64
	}{
		{"failure", false, func(*fx) (contract.Reply, error) {
			return contract.Reply{}, &contract.Failure{Category: contract.SourceDead}
		}, 1},
		{"failure with quota", false, func(*fx) (contract.Reply, error) {
			return contract.Reply{}, &contract.Failure{Category: contract.Transient, Quota: quota()}
		}, 2},
		{"quota of the closed stream", true, func(f *fx) (contract.Reply, error) {
			s := f.stream(defaultEvents()...)
			s.quota = quota()
			return contract.Reply{Stream: s}, nil
		}, 1},
	}
	for _, race := range races {
		for _, rp := range replies {
			t.Run(race.name+"/"+rp.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newFx(t, func(f *fx) { f.accounts = []account.Account{a1, a2} })
					defer f.stop()
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						f.swapAccounts(ctx, race.swap...)
						return rp.reply(f)
					}
					f.serve(rp.stream)
					if n := f.count(SlotEngine, "", race.event); n != rp.reports {
						t.Errorf("%s counted %d times, want %d\ncounts %v", race.event, n, rp.reports, f.g.Counts())
					}
					for _, e := range []string{EventAccountFail, EventAccountQuota, EventAccountGone, EventAccountStale} {
						if e != race.event && f.count(SlotEngine, "", e) != 0 {
							t.Errorf("%s counted %d times, want none\ncounts %v", e, f.count(SlotEngine, "", e), f.g.Counts())
						}
					}
					if errs := f.logged("ERROR"); len(errs) != 0 {
						t.Errorf("error-level lines: %v", errs)
					}
					if lines := f.dropped("a1"); uint64(len(lines)) != rp.reports {
						t.Errorf("%d info lines about a1's dropped report, want %d\n%s", len(lines), rp.reports, f.logs.String())
					}
				})
			})
		}
	}
}

func TestKeyChangedBeforeLockAdvice(t *testing.T) {
	old := contract.NewCredential([]byte("ck-old"))
	for _, tc := range []struct {
		name   string
		newKey bool
	}{
		{"key changed in flight", true},
		{"key not changed", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a1 := account.Account{ID: "a1", Adapter: "up", Models: []string{"m"}, Credential: old}

				f := newFx(t, func(f *fx) { f.accounts = []account.Account{a1}; f.kind.retries = 0 })
				defer f.stop()
				f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
					if tc.newKey {
						a1.Credential = contract.NewCredential([]byte("ck-new"))
						f.swapAccounts(ctx, a1)
					}
					return contract.Reply{}, &contract.Failure{
						Category: contract.SourceDead,
						Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange},
					}
				}
				if rec := f.serve(false); rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("status %d, want 503", rec.Code)
				}
				cands, _ := f.acct.Candidates("m", time.Now(), nil, nil)
				locks := f.eng.AccountState(time.Now()).Cooldowns
				if !tc.newKey {
					if len(cands) != 0 || len(locks) != 1 || locks[0].AccountID != "a1" || !locks[0].UntilCredentialChange {
						t.Fatalf("not locked: candidates %v, cooldowns %+v", cands, locks)
					}
					if n := f.count(SlotEngine, "", EventAccountStale); n != 0 {
						t.Fatalf("%s counted %d times with no change of key", EventAccountStale, n)
					}
					return
				}
				if len(cands) != 1 || cands[0].Account.ID != "a1" || len(locks) != 0 {
					t.Fatalf("locked by the old key's advice: candidates %v, cooldowns %+v", cands, locks)
				}
				if n := f.count(SlotEngine, "", EventAccountStale); n != 1 {
					t.Fatalf("%s counted %d times, want 1\ncounts %v", EventAccountStale, n, f.g.Counts())
				}
				if f.count(SlotEngine, "", EventAccountFail) != 0 || len(f.logged("ERROR")) != 0 || len(f.dropped("a1")) != 1 {
					t.Fatalf("the dropped report was not one info line and one count\ncounts %v\n%s", f.g.Counts(), f.logs.String())
				}
			})
		})
	}
}
