package account

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

var t0 = time.Date(2026, 10, 23, 10, 0, 0, 0, time.UTC)

const secret = "sk-secret-do-not-print"

func acct(id string, models ...string) Account {
	return Account{ID: id, Adapter: "fake-adapter", Models: models, Credential: contract.NewCredential([]byte(secret))}
}

func tmpl(id string, models ...string) Account {
	return Account{ID: id, Adapter: "fake-adapter", Models: models, Template: true}
}

func newTable(t *testing.T, accts ...Account) *Table {
	t.Helper()
	tb, err := New(accts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return tb
}

func ids(cands []Candidate) []string {
	out := make([]string, 0, len(cands))
	for _, c := range cands {
		out = append(out, c.Account.ID)
	}
	return out
}

const gen1 = 1

func genOf(tb *Table, id string) uint64 {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	return tb.gens[id]
}

func resolve(tb *Table, parse ParseFunc) error {
	p, err := NewPlan(tb.Accounts(), parse)
	if err != nil {
		return err
	}
	tb.Apply(p)
	return nil
}

func mustFail(t *testing.T, tb *Table, id, model string, f *contract.Failure, modelOnly bool, now time.Time) {
	t.Helper()
	if err := tb.Fail(id, genOf(tb, id), model, f, modelOnly, now); err != nil {
		t.Fatalf("Fail(%s, %s) at %v: %v", id, model, now.Sub(t0), err)
	}
}

func backAt(t *testing.T, tb *Table, model string, now time.Time) time.Time {
	t.Helper()
	cands, soonest := tb.Candidates(model, now, nil, nil)
	if len(cands) != 0 {
		t.Fatalf("at %v: want no candidates, got %v", now.Sub(t0), ids(cands))
	}
	return soonest
}

func wantCooledFor(t *testing.T, tb *Table, model string, now time.Time, d time.Duration) {
	t.Helper()
	if got := backAt(t, tb, model, now); !got.Equal(now.Add(d)) {
		t.Fatalf("at %v: back after %v, want %v", now.Sub(t0), got.Sub(now), d)
	}
}

func wantAvailable(t *testing.T, tb *Table, model string, now time.Time, want ...string) {
	t.Helper()
	cands, _ := tb.Candidates(model, now, nil, nil)
	if got := ids(cands); !slices.Equal(got, want) {
		t.Fatalf("at %v: candidates %v, want %v", now.Sub(t0), got, want)
	}
}

var (
	rateLimit = func(ra time.Duration) *contract.Failure {
		return &contract.Failure{Category: contract.Transient, Pushback: true, RetryAfter: ra}
	}
	sourceDead = &contract.Failure{Category: contract.SourceDead}
)

func TestNewRejectsBadAccounts(t *testing.T) {
	cases := []struct {
		name  string
		accts []Account
		want  string
	}{
		{"empty ID", []Account{acct("", "m")}, "empty ID"},
		{"duplicate ID", []Account{acct("a", "m"), acct("a", "n")}, `"a": duplicate ID`},
		{"empty adapter", []Account{{ID: "a", Models: []string{"m"}, Credential: contract.NewCredential([]byte(secret))}}, `"a": empty adapter`},
		{"no models", []Account{acct("a")}, `"a": models: required`},
		{"empty model", []Account{acct("a", "m", "")}, `"a": empty model`},
		{"duplicate model", []Account{acct("a", "m", "m")}, `"a": duplicate model "m"`},

		{"template with a credential", []Account{{ID: "t", Adapter: "fake-adapter", Models: []string{"m"}, Template: true, Credential: contract.NewCredential([]byte(secret))}}, `"t": a template account must not carry a credential`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tb, err := New(c.accts)
			if err == nil {
				t.Fatalf("New: got table %v, want error", tb)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not contain %q", err, c.want)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error %q prints the credential", err)
			}
		})
	}
}

func TestCandidatesInConfigOrder(t *testing.T) {
	tb := newTable(t, acct("c", "m1", "m2"), acct("a", "m2"), acct("b", "m1"))
	wantAvailable(t, tb, "m1", t0, "c", "b")
	wantAvailable(t, tb, "m2", t0, "c", "a")
	wantAvailable(t, tb, "m3", t0)

	cands, soonest := tb.Candidates("m1", t0, nil, nil)
	if !soonest.IsZero() {
		t.Errorf("soonest %v with nothing cooling, want zero", soonest)
	}
	got := cands[0]
	if got.Account.Adapter != "fake-adapter" || string(got.Account.Credential.Reveal()) != secret {
		t.Errorf("upstream account not filled: %+v", got.Account)
	}

	if got.Info.AccountID != "c" || got.Info.Weight != 1 || got.Info.Cooling {
		t.Errorf("candidate info %+v, want AccountID c, Weight 1, Cooling false", got.Info)
	}
}

func TestAccountAndModelCooldownScope(t *testing.T) {
	tb := newTable(t, acct("a", "m1", "m2"), acct("b", "m1", "m2"))

	mustFail(t, tb, "a", "m1", sourceDead, false, t0)
	wantAvailable(t, tb, "m1", t0, "b")
	wantAvailable(t, tb, "m2", t0, "b")

	mustFail(t, tb, "b", "m1", sourceDead, true, t0)
	wantAvailable(t, tb, "m1", t0)
	wantAvailable(t, tb, "m2", t0, "b")
}

func TestCooldownExpiresLazily(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	until := t0.Add(10 * time.Minute)
	mustFail(t, tb, "a", "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: until}}, false, t0)

	wantAvailable(t, tb, "m", until.Add(-time.Nanosecond))
	wantAvailable(t, tb, "m", until, "a")
	wantAvailable(t, tb, "m", until.Add(time.Hour), "a")

	tb = newTable(t, acct("a", "m"))
	mustFail(t, tb, "a", "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: until}}, false, t0)
	wantAvailable(t, tb, "m", until.Add(-time.Nanosecond))
	wantAvailable(t, tb, "m", until, "a")
}

func TestUntilCredentialChange(t *testing.T) {
	tb := newTable(t, acct("a", "m"), acct("b", "m"))
	mustFail(t, tb, "a", "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}}, false, t0)
	mustFail(t, tb, "b", "m", sourceDead, false, t0)

	cands, soonest := tb.Candidates("m", t0, nil, nil)
	if len(cands) != 0 {
		t.Fatalf("candidates %v, want none", ids(cands))
	}

	if want := t0.Add(30 * time.Minute); !soonest.Equal(want) {
		t.Errorf("soonest %v, want %v", soonest, want)
	}

	wantAvailable(t, tb, "m", t0.Add(24*time.Hour), "b")
	wantAvailable(t, tb, "m", t0.Add(365*24*time.Hour), "b")

	tb = newTable(t, acct("a", "m"))
	mustFail(t, tb, "a", "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}}, false, t0)
	if got := backAt(t, tb, "m", t0); !got.IsZero() {
		t.Errorf("soonest %v, want zero", got)
	}
}

func TestSoonest(t *testing.T) {
	tb := newTable(t, acct("a", "m"), acct("b", "m"), acct("c", "m"), acct("d", "other"))
	if _, s := tb.Candidates("m", t0, nil, nil); !s.IsZero() {
		t.Fatalf("soonest %v with nothing cooling, want zero", s)
	}
	adv := func(scope contract.CooldownScope, model string, d time.Duration) *contract.Failure {
		return &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: scope, Model: model, Until: t0.Add(d)}}
	}
	mustFail(t, tb, "a", "m", adv(contract.CooldownAccount, "", 20*time.Minute), false, t0)
	mustFail(t, tb, "b", "m", adv(contract.CooldownModel, "m", 7*time.Minute), false, t0)
	mustFail(t, tb, "c", "m", adv(contract.CooldownAccount, "", 12*time.Minute), false, t0)

	mustFail(t, tb, "d", "other", adv(contract.CooldownAccount, "", time.Minute), false, t0)

	if got := backAt(t, tb, "m", t0); !got.Equal(t0.Add(7 * time.Minute)) {
		t.Errorf("soonest %v, want t0+7m", got.Sub(t0))
	}

	cands, s := tb.Candidates("m", t0.Add(7*time.Minute), nil, nil)
	if !slices.Equal(ids(cands), []string{"b"}) || !s.Equal(t0.Add(12*time.Minute)) {
		t.Errorf("candidates %v soonest t0+%v, want [b] and t0+12m", ids(cands), s.Sub(t0))
	}

	tb = newTable(t, acct("a", "m"))
	mustFail(t, tb, "a", "m", adv(contract.CooldownAccount, "", 5*time.Minute), false, t0)
	mustFail(t, tb, "a", "m", adv(contract.CooldownModel, "m", 9*time.Minute), false, t0)
	if got := backAt(t, tb, "m", t0); !got.Equal(t0.Add(9 * time.Minute)) {
		t.Errorf("soonest t0+%v, want t0+9m", got.Sub(t0))
	}
}

func TestRateLimitBackoff(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	now := t0
	for i, want := range []time.Duration{1, 2, 4, 8, 16, 30, 30} {
		mustFail(t, tb, "a", "m", rateLimit(0), false, now)
		wantCooledFor(t, tb, "m", now, want*time.Minute)

		now = now.Add(want * time.Minute)
		if i == 5 {
			now = now.Add(29 * time.Minute)
		}
	}

	now = now.Add(30 * time.Minute)
	mustFail(t, tb, "a", "m", rateLimit(0), false, now)
	wantCooledFor(t, tb, "m", now, time.Minute)

	again := now.Add(40 * time.Second)
	mustFail(t, tb, "a", "m", rateLimit(0), false, again)
	wantCooledFor(t, tb, "m", again, time.Minute)

	next := again.Add(time.Minute)
	mustFail(t, tb, "a", "m", rateLimit(0), false, next)
	wantCooledFor(t, tb, "m", next, 2*time.Minute)
}

func TestRateLimitCountResetsAfterOtherCooldown(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	mustFail(t, tb, "a", "m", rateLimit(0), false, t0)
	mustFail(t, tb, "a", "m", sourceDead, false, t0.Add(time.Minute))
	at := t0.Add(31 * time.Minute)
	mustFail(t, tb, "a", "m", rateLimit(0), false, at)
	wantCooledFor(t, tb, "m", at, time.Minute)

	tb = newTable(t, acct("a", "m", "m2"))
	mustFail(t, tb, "a", "m", rateLimit(0), false, t0)
	mustFail(t, tb, "a", "m2", sourceDead, true, t0.Add(time.Minute))
	at = t0.Add(time.Minute)
	mustFail(t, tb, "a", "m", rateLimit(0), false, at)
	wantCooledFor(t, tb, "m", at, 2*time.Minute)
}

func TestRateLimitRetryAfter(t *testing.T) {
	cases := []struct {
		name string
		ra   time.Duration
		want time.Duration
	}{
		{"longer than computed", 5 * time.Minute, 5 * time.Minute},
		{"equal to computed", time.Minute, time.Minute},
		{"shorter than computed", 30 * time.Second, time.Minute},
		{"capped at an hour", 2 * time.Hour, time.Hour},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tb := newTable(t, acct("a", "m"))
			mustFail(t, tb, "a", "m", rateLimit(c.ra), false, t0)
			wantCooledFor(t, tb, "m", t0, c.want)
		})
	}

	t.Run("in cooldown: n stays, later end wins", func(t *testing.T) {
		tb := newTable(t, acct("a", "m"))
		mustFail(t, tb, "a", "m", rateLimit(0), false, t0)
		at := t0.Add(time.Minute)
		mustFail(t, tb, "a", "m", rateLimit(10*time.Minute), false, at)
		wantCooledFor(t, tb, "m", at, 10*time.Minute)

		mustFail(t, tb, "a", "m", rateLimit(0), false, t0.Add(2*time.Minute))
		if got := backAt(t, tb, "m", t0.Add(2*time.Minute)); !got.Equal(t0.Add(11 * time.Minute)) {
			t.Fatalf("back at t0+%v, want t0+11m", got.Sub(t0))
		}

		mustFail(t, tb, "a", "m", rateLimit(15*time.Minute), false, t0.Add(3*time.Minute))
		if got := backAt(t, tb, "m", t0.Add(3*time.Minute)); !got.Equal(t0.Add(18 * time.Minute)) {
			t.Fatalf("back at t0+%v, want t0+18m", got.Sub(t0))
		}

		at = t0.Add(18 * time.Minute)
		mustFail(t, tb, "a", "m", rateLimit(0), false, at)
		wantCooledFor(t, tb, "m", at, 4*time.Minute)
	})
}

func TestSourceDeadDefault(t *testing.T) {
	tb := newTable(t, acct("a", "m", "m2"))
	mustFail(t, tb, "a", "m", sourceDead, false, t0)
	wantCooledFor(t, tb, "m", t0, 30*time.Minute)
	wantCooledFor(t, tb, "m2", t0, 30*time.Minute)

	tb = newTable(t, acct("a", "m", "m2"))
	mustFail(t, tb, "a", "m", sourceDead, true, t0)
	wantCooledFor(t, tb, "m", t0, 30*time.Minute)
	wantAvailable(t, tb, "m2", t0, "a")
}

func TestNoCooldown(t *testing.T) {
	cases := map[string]*contract.Failure{
		"transient":        {Category: contract.Transient, RetryAfter: time.Minute},
		"request rejected": {Category: contract.RequestRejected, Status: 400},
		"result invalid":   {Category: contract.ResultInvalid},
		"skip adapter":     {Category: contract.Transient, Pushback: true, SkipAdapter: true, RetryAfter: time.Minute},

		"unreached": {Category: contract.Transient, Unreached: true, RetryAfter: time.Minute},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			tb := newTable(t, acct("a", "m"))
			for _, modelOnly := range []bool{false, true} {
				mustFail(t, tb, "a", "m", f, modelOnly, t0)
			}
			wantAvailable(t, tb, "m", t0, "a")
		})
	}
}

func TestCooldownAdvice(t *testing.T) {
	adv := func(c contract.Cooldown) *contract.Failure {
		return &contract.Failure{Category: contract.SourceDead, Cooldown: &c}
	}
	t.Run("account", func(t *testing.T) {
		tb := newTable(t, acct("a", "m", "m2"))

		mustFail(t, tb, "a", "m", adv(contract.Cooldown{Scope: contract.CooldownAccount, Until: t0.Add(2 * time.Hour)}), true, t0)
		wantCooledFor(t, tb, "m", t0, 2*time.Hour)
		wantCooledFor(t, tb, "m2", t0, 2*time.Hour)
	})
	t.Run("model", func(t *testing.T) {
		tb := newTable(t, acct("a", "m", "m2"))

		mustFail(t, tb, "a", "m", adv(contract.Cooldown{Scope: contract.CooldownModel, Model: "m2", Until: t0.Add(15 * time.Minute)}), false, t0)
		wantAvailable(t, tb, "m", t0, "a")
		wantCooledFor(t, tb, "m2", t0, 15*time.Minute)
	})
	t.Run("until credential change", func(t *testing.T) {
		tb := newTable(t, acct("a", "m", "m2"))
		mustFail(t, tb, "a", "m", adv(contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}), false, t0)
		wantAvailable(t, tb, "m", t0.Add(1000*time.Hour))
		wantAvailable(t, tb, "m2", t0.Add(1000*time.Hour))
	})
	t.Run("until already passed", func(t *testing.T) {
		tb := newTable(t, acct("a", "m"))
		mustFail(t, tb, "a", "m", adv(contract.Cooldown{Scope: contract.CooldownAccount, Until: t0.Add(-time.Second)}), false, t0)
		mustFail(t, tb, "a", "m", adv(contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: t0}), false, t0)
		wantAvailable(t, tb, "m", t0, "a")
	})
	t.Run("advice on a pushback", func(t *testing.T) {
		tb := newTable(t, acct("a", "m"))
		f := rateLimit(time.Hour)
		f.Cooldown = &contract.Cooldown{Scope: contract.CooldownAccount, Until: t0.Add(3 * time.Minute)}
		mustFail(t, tb, "a", "m", f, false, t0)
		wantCooledFor(t, tb, "m", t0, 3*time.Minute)
	})
}

func TestCooldownOnlyExtends(t *testing.T) {
	at1030 := time.Date(2026, 10, 23, 10, 30, 0, 0, time.UTC)
	at1010 := time.Date(2026, 10, 23, 10, 10, 0, 0, time.UTC)
	for _, scope := range []contract.CooldownScope{contract.CooldownAccount, contract.CooldownModel} {
		t.Run(string(scope), func(t *testing.T) {
			model := ""
			if scope == contract.CooldownModel {
				model = "m"
			}
			tb := newTable(t, acct("a", "m"))
			mustFail(t, tb, "a", "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: scope, Model: model, Until: at1030}}, false, t0)
			mustFail(t, tb, "a", "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: scope, Model: model, Until: at1010}}, false, t0.Add(time.Minute))
			if got := backAt(t, tb, "m", t0.Add(time.Minute)); !got.Equal(at1030) {
				t.Errorf("back at %v, want 10:30", got)
			}
		})
	}

	tb := newTable(t, acct("a", "m"))
	mustFail(t, tb, "a", "m", sourceDead, false, t0)
	mustFail(t, tb, "a", "m", rateLimit(0), false, t0.Add(time.Minute))
	if got := backAt(t, tb, "m", t0.Add(time.Minute)); !got.Equal(at1030) {
		t.Errorf("back at %v, want 10:30", got)
	}
}

func TestQuota(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	quotaOf := func() []contract.QuotaWindow {
		t.Helper()
		cands, _ := tb.Candidates("m", t0, nil, nil)
		if len(cands) != 1 {
			t.Fatalf("candidates %v, want [a]", ids(cands))
		}
		return cands[0].Info.Quota
	}
	five := contract.QuotaWindow{Name: "5h", Used: 10}
	week := contract.QuotaWindow{Name: "7d", Used: 20}
	if err := tb.Quota("a", gen1, contract.QuotaSignal{Windows: []contract.QuotaWindow{five, week}, ObservedAt: t0, Complete: true}); err != nil {
		t.Fatal(err)
	}
	if got := quotaOf(); !slices.Equal(got, []contract.QuotaWindow{five, week}) {
		t.Fatalf("quota %v", got)
	}

	five2 := contract.QuotaWindow{Name: "5h", Used: 55}
	if err := tb.Quota("a", gen1, contract.QuotaSignal{Windows: []contract.QuotaWindow{five2}, ObservedAt: t0.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if got := quotaOf(); !slices.Equal(got, []contract.QuotaWindow{five2, week}) {
		t.Fatalf("after partial: quota %v", got)
	}

	day := contract.QuotaWindow{Name: "1d", Used: 1}
	if err := tb.Quota("a", gen1, contract.QuotaSignal{Windows: []contract.QuotaWindow{day}, ObservedAt: t0.Add(2 * time.Minute), Complete: true}); err != nil {
		t.Fatal(err)
	}
	if got := quotaOf(); !slices.Equal(got, []contract.QuotaWindow{day}) {
		t.Fatalf("after complete: quota %v", got)
	}

	if err := tb.Quota("a", gen1, contract.QuotaSignal{Windows: []contract.QuotaWindow{five}, Complete: true}); err == nil {
		t.Fatal("Quota with zero ObservedAt: want error")
	}
	if got := quotaOf(); !slices.Equal(got, []contract.QuotaWindow{day}) {
		t.Fatalf("after rejected signal: quota %v", got)
	}

	quotaOf()[0].Used = 99
	if got := quotaOf(); got[0].Used != 1 {
		t.Fatalf("candidate quota shares memory with the table: %v", got)
	}
}

func TestUnknownAccount(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	err := tb.Fail("ghost", gen1, "m", sourceDead, false, t0)
	if !errors.Is(err, ErrUnknownAccount) {
		t.Errorf("Fail: error %v, want ErrUnknownAccount", err)
	}
	err = tb.Quota("ghost", gen1, contract.QuotaSignal{ObservedAt: t0, Complete: true})
	if !errors.Is(err, ErrUnknownAccount) {
		t.Errorf("Quota: error %v, want ErrUnknownAccount", err)
	}
	if len(tb.byID) != 1 || len(tb.entries) != 1 {
		t.Errorf("table grew: %d by ID, %d entries", len(tb.byID), len(tb.entries))
	}
	wantAvailable(t, tb, "m", t0, "a")
}

func TestFailRejectsBadFailure(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	if err := tb.Fail("a", gen1, "m", nil, false, t0); err == nil {
		t.Error("nil failure: want error")
	}
	bad := &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Until: t0.Add(time.Hour)}}
	if err := tb.Fail("a", gen1, "m", bad, false, t0); err == nil {
		t.Error("model cooldown without a model: want error")
	}
	wantAvailable(t, tb, "m", t0, "a")
}

func TestConcurrentUse(t *testing.T) {
	var accts []Account
	for i := range 8 {
		accts = append(accts, acct(fmt.Sprintf("a%d", i), "m", "m2"))
	}
	tb := newTable(t, accts...)
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Go(func() {
			id := fmt.Sprintf("a%d", g%8)
			for i := range 200 {
				now := t0.Add(time.Duration(i) * time.Second)
				var f *contract.Failure
				switch i % 3 {
				case 0:
					f = rateLimit(time.Duration(i) * time.Millisecond)
				case 1:
					f = sourceDead
				default:
					f = &contract.Failure{Category: contract.Transient}
				}
				if err := tb.Fail(id, gen1, "m", f, i%2 == 0, now); err != nil {
					t.Error(err)
					return
				}
				if err := tb.Quota(id, gen1, contract.QuotaSignal{Windows: []contract.QuotaWindow{{Name: "w", Used: float64(i)}}, ObservedAt: now}); err != nil {
					t.Error(err)
					return
				}
				for _, model := range []string{"m", "m2"} {
					cands, _ := tb.Candidates(model, now, nil, nil)
					for _, c := range cands {
						if len(c.Info.Quota) > 0 {
							c.Info.Quota[0].Used = -1
						}
					}
				}
			}
		})
	}
	wg.Wait()
}

func TestFailUnknownModel(t *testing.T) {
	cases := map[string]struct {
		f         *contract.Failure
		model     string
		modelOnly bool
	}{
		"advice names an unserved model": {
			f:     &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "nope", Until: t0.Add(time.Hour)}},
			model: "m",
		},
		"advice in the past names an unserved model": {
			f:     &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "nope", Until: t0.Add(-time.Hour)}},
			model: "m",
		},
		"source dead, model only, unserved model": {
			f: sourceDead, model: "nope", modelOnly: true,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tb := newTable(t, acct("a", "m"))
			err := tb.Fail("a", gen1, c.model, c.f, c.modelOnly, t0)
			if !errors.Is(err, ErrUnknownModel) {
				t.Fatalf("error %v, want ErrUnknownModel", err)
			}
			if !strings.Contains(err.Error(), `"a"`) || !strings.Contains(err.Error(), `"nope"`) {
				t.Errorf("error %q does not name the account and the model", err)
			}
			wantAvailable(t, tb, "m", t0, "a")
			if len(tb.byID["a"].models) != 0 {
				t.Errorf("model cooldowns recorded: %v", tb.byID["a"].models)
			}
		})
	}

	tb := newTable(t, acct("a", "m"))
	mustFail(t, tb, "a", "nope", sourceDead, false, t0)
	wantCooledFor(t, tb, "m", t0, 30*time.Minute)
}

func TestCandidatesLeaveOutTemplates(t *testing.T) {
	tb := newTable(t, tmpl("t0", "m"), acct("a", "m"), tmpl("t1", "m", "only-templates"), acct("b", "m"))
	wantAvailable(t, tb, "m", t0, "a", "b")

	cands, soonest := tb.Candidates("only-templates", t0, nil, nil)
	if len(cands) != 0 || !soonest.IsZero() {
		t.Errorf("candidates %v soonest %v for a model only a template serves, want none", ids(cands), soonest)
	}
}

func TestTemplates(t *testing.T) {
	tb := newTable(t,
		tmpl("t1", "m", "m2"), acct("a", "m"), tmpl("t2", "m"), acct("b", "m2", "m3"), tmpl("t3", "m3"),
	)
	for model, want := range map[string][]string{
		"m":  {"t1", "t2"},
		"m2": {"t1"},
		"m3": {"t3"},
		"m4": {},
	} {
		if got := ids(tb.Templates(model)); !slices.Equal(got, want) {
			t.Errorf("Templates(%q) = %v, want %v", model, got, want)
		}
	}

	got := tb.Templates("m3")[0]
	if !got.Account.Credential.IsZero() {
		t.Error("a template account's candidate carries a credential")
	}
	if got.Account.Adapter != "fake-adapter" || got.Info.AccountID != "t3" || got.Info.Weight != 1 || got.Info.Cooling || len(got.Info.Quota) != 0 {
		t.Errorf("candidate %+v, want adapter fake-adapter, info for t3 with the weight 1 of no weight, no cooling, no quota", got)
	}
}

func TestProxyHandedOn(t *testing.T) {
	a := acct("a", "m")
	a.Proxy = "direct"
	tp := tmpl("t", "m")
	tp.Proxy = "http://proxy.test:3128"
	tb := newTable(t, a, tp, acct("b", "m"))
	cands, _ := tb.Candidates("m", t0, nil, nil)
	if len(cands) != 2 || cands[0].Account.Proxy != "direct" || cands[1].Account.Proxy != "" {
		t.Errorf("candidate proxies %q %q, want direct and empty", cands[0].Account.Proxy, cands[1].Account.Proxy)
	}
	if got := tb.Templates("m")[0].Account.Proxy; got != "http://proxy.test:3128" {
		t.Errorf("template proxy %q, want the account's", got)
	}
}

type fakeSettings struct{ BaseURL string }

func parseFake(_ string, raw json.RawMessage) (any, error) {
	var s struct {
		BaseURL string `json:"base_url"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("decode settings: %w", err)
	}
	if s.BaseURL == "" {
		return nil, errors.New("base_url is required")
	}
	return fakeSettings{BaseURL: s.BaseURL}, nil
}

func withSettings(a Account, settings string) Account {
	a.Settings = json.RawMessage(settings)
	return a
}

func TestPlanSettingsAreTheParsedValue(t *testing.T) {
	tb := newTable(t,
		withSettings(acct("a", "m"), `{"base_url":"http://a.test"}`),
		withSettings(tmpl("t", "m"), `{"base_url":"http://t.test"}`),
	)

	if got := tb.Templates("m")[0].Account.Settings; got != nil {
		t.Errorf("settings before parsing = %#v, want nil", got)
	}
	if err := resolve(tb, parseFake); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	cands, _ := tb.Candidates("m", t0, nil, nil)
	if len(cands) != 1 || cands[0].Account.Settings != (fakeSettings{BaseURL: "http://a.test"}) {
		t.Errorf("candidate settings %#v, want the parsed fakeSettings of a", cands[0].Account.Settings)
	}
	if got := tb.Templates("m")[0].Account.Settings; got != (fakeSettings{BaseURL: "http://t.test"}) {
		t.Errorf("template settings %#v, want the parsed fakeSettings of t", got)
	}
}

func TestPlanCallsParseForEveryAccount(t *testing.T) {
	x, y := acct("a", "m"), tmpl("t", "m")
	x.Adapter, y.Adapter = "adapter-x", "adapter-y"
	tb := newTable(t, withSettings(x, `{"k":1}`), withSettings(y, `{"k":2}`))
	var seen []string
	parse := func(adapter string, raw json.RawMessage) (any, error) {
		seen = append(seen, adapter+" "+string(raw))
		raw[2] = 'X'
		return nil, nil
	}
	for range 2 {
		seen = nil
		if err := resolve(tb, parse); err != nil {
			t.Fatalf("resolve: %v", err)
		}
		if want := []string{`adapter-x {"k":1}`, `adapter-y {"k":2}`}; !slices.Equal(seen, want) {
			t.Fatalf("parse saw %q, want %q", seen, want)
		}
	}
}

func TestPlanFailure(t *testing.T) {
	good := `{"base_url":"http://a.test"}`
	tb := newTable(t,
		withSettings(acct("a", "m"), good),
		withSettings(acct("b", "m"), `{}`),
		withSettings(tmpl("c", "m"), `not json`),
	)
	err := resolve(tb, parseFake)
	if err == nil {
		t.Fatal("resolve: want an error")
	}
	for _, want := range []string{`account "b"`, `account "c"`, "base_url is required"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), `account "a"`) {
		t.Errorf("error %q names an account that parsed", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error %q prints a credential", err)
	}
	if got := tb.Templates("m")[0].Account.Settings; got != nil {
		t.Errorf("a failed parse stored %#v for c", got)
	}

	kept := newTable(t, withSettings(acct("a", "m"), good), withSettings(acct("b", "m"), `{}`))
	lenient := func(_ string, raw json.RawMessage) (any, error) { return fakeSettings{BaseURL: string(raw)}, nil }
	if err := resolve(kept, lenient); err != nil {
		t.Fatal(err)
	}
	if err := resolve(kept, parseFake); err == nil {
		t.Fatal("second resolve: want an error for b")
	}
	cands, _ := kept.Candidates("m", t0, nil, nil)
	if len(cands) != 2 || cands[0].Account.Settings != (fakeSettings{BaseURL: good}) || cands[1].Account.Settings != (fakeSettings{BaseURL: `{}`}) {
		t.Errorf("settings %#v %#v after a failed parse, want the earlier results", cands[0].Account.Settings, cands[1].Account.Settings)
	}

	if err := resolve(kept, nil); err == nil {
		t.Error("resolve(nil): want an error")
	}
}

func TestFailAndQuotaRefuseTemplate(t *testing.T) {
	tb := newTable(t, tmpl("t", "m"), acct("a", "m"))
	failures := map[string]*contract.Failure{
		"source dead": sourceDead,
		"rate limit":  rateLimit(time.Minute),
		"advice":      {Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}},
		"transient":   {Category: contract.Transient},
	}
	for name, f := range failures {
		for _, modelOnly := range []bool{false, true} {
			err := tb.Fail("t", gen1, "m", f, modelOnly, t0)
			if !errors.Is(err, ErrTemplateAccount) {
				t.Errorf("Fail(%s, modelOnly %v): error %v, want ErrTemplateAccount", name, modelOnly, err)
			}
		}
	}
	sig := contract.QuotaSignal{Windows: []contract.QuotaWindow{{Name: "5h", Used: 10}}, ObservedAt: t0, Complete: true}
	if err := tb.Quota("t", gen1, sig); !errors.Is(err, ErrTemplateAccount) {
		t.Errorf("Quota: error %v, want ErrTemplateAccount", err)
	}
	if err := tb.Quota("t", gen1, contract.QuotaSignal{}); !errors.Is(err, ErrTemplateAccount) {
		t.Errorf("Quota with an invalid signal: error %v, want ErrTemplateAccount, the first thing it is refused for", err)
	}
	for _, e := range []error{tb.Fail("t", gen1, "m", sourceDead, false, t0), tb.Quota("t", gen1, sig)} {
		if e == nil {
			t.Fatal("a template account was not refused: want an error naming the account")
		}
		if !strings.Contains(e.Error(), `"t"`) {
			t.Errorf("error %q does not name the account", e)
		}
	}

	e := tb.byID["t"]
	if !e.until.IsZero() || e.mark != (coolMark{}) || e.hasLock || len(e.models) != 0 || e.quota != nil || !e.quotaAt.IsZero() {
		t.Errorf("a refused call changed the template account: %+v", e)
	}
	if got := ids(tb.Templates("m")); !slices.Equal(got, []string{"t"}) {
		t.Errorf("Templates = %v, want [t]", got)
	}

	wantAvailable(t, tb, "m", t0, "a")
}

func TestFailUnreached(t *testing.T) {
	unreached := &contract.Failure{Category: contract.Transient, Unreached: true, RetryAfter: time.Hour}

	tb := newTable(t, acct("a", "m", "m2"))
	for _, modelOnly := range []bool{false, true} {
		mustFail(t, tb, "a", "m", unreached, modelOnly, t0)
	}
	wantAvailable(t, tb, "m", t0, "a")
	wantAvailable(t, tb, "m2", t0, "a")
	if e := tb.byID["a"]; !e.until.IsZero() || e.mark != (coolMark{}) || len(e.models) != 0 || e.hasLock {
		t.Errorf("an unreached failure left a mark: %+v", e)
	}

	mustFail(t, tb, "a", "m", rateLimit(0), false, t0)
	wantCooledFor(t, tb, "m", t0, time.Minute)

	mustFail(t, tb, "a", "m", unreached, false, t0.Add(30*time.Second))
	wantCooledFor(t, tb, "m", t0.Add(30*time.Second), 30*time.Second)
	end := t0.Add(time.Minute)
	mustFail(t, tb, "a", "m", rateLimit(0), false, end)
	wantCooledFor(t, tb, "m", end, 2*time.Minute)

	for name, f := range map[string]*contract.Failure{
		"source dead": {Category: contract.SourceDead, Unreached: true},
		"pushback":    {Category: contract.Transient, Unreached: true, Pushback: true},
		"cooldown": {
			Category: contract.Transient, Unreached: true,
			Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: t0.Add(time.Hour)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			tb := newTable(t, acct("a", "m"))
			if err := tb.Fail("a", gen1, "m", f, false, t0); err == nil {
				t.Fatal("Fail: want an error for an invalid failure")
			}
			wantAvailable(t, tb, "m", t0, "a")
		})
	}
}

func TestPlanConcurrentWithUse(t *testing.T) {
	good := `{"base_url":"http://a.test"}`
	tb := newTable(t, withSettings(acct("a", "m"), good), withSettings(tmpl("t", "m"), good))
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 100 {
			if err := resolve(tb, parseFake); err != nil {
				t.Error(err)
				return
			}
		}
	})
	wg.Go(func() {
		for i := range 100 {
			now := t0.Add(time.Duration(i) * time.Second)
			tb.Candidates("m", now, nil, nil)
			tb.Templates("m")
			if err := tb.Fail("a", gen1, "m", rateLimit(0), false, now); err != nil {
				t.Error(err)
				return
			}
		}
	})
	wg.Wait()
}

func TestScopeAdmits(t *testing.T) {
	var whole *Scope
	listed := &Scope{IDs: map[string]struct{}{"a": {}}}
	reach := &Scope{Unreached: map[string]struct{}{"far": {}}}
	both := &Scope{IDs: map[string]struct{}{"a": {}, "z": {}}, Unreached: map[string]struct{}{"far": {}}}
	for _, c := range []struct {
		s           *Scope
		id, adapter string
		want        bool
	}{
		{whole, "z", "far", true},
		{listed, "a", "up", true},
		{listed, "b", "up", false},
		{reach, "a", "up", true},
		{reach, "z", "far", false},
		{both, "a", "up", true},
		{both, "z", "far", false},
		{both, "b", "up", false},
		{&Scope{IDs: map[string]struct{}{}}, "a", "up", false},
	} {
		if got := c.s.Admits(c.id, c.adapter); got != c.want {
			t.Errorf("%+v admits %s on %s: %t, want %t", c.s, c.id, c.adapter, got, c.want)
		}
	}
}

func TestUndeterminedCountsOnlyReachedAccounts(t *testing.T) {
	far := autoAcct("u", "hand")
	far.Adapter = "far"
	tb := newTable(t, far, acct("s", "x"))
	for scope, want := range map[*Scope]bool{nil: true, {Unreached: map[string]struct{}{"far": {}}}: false} {
		if got := tb.ServesOrUndetermined([]string{"m"}, scope, func(string) bool { return true }, time.Now()); got != want {
			t.Errorf("with scope %+v: %t, want %t", scope, got, want)
		}
	}
}
