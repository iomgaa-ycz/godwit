package account

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func parseRaw(_ string, raw json.RawMessage) (any, error) {
	return fakeSettings{BaseURL: string(raw)}, nil
}

func applyList(t *testing.T, tb *Table, accts ...Account) {
	t.Helper()
	p, err := NewPlan(accts, parseRaw)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	tb.Apply(p)
}

func withKey(a Account) Account {
	a.Credential = contract.NewCredential([]byte("sk-another-fake-key"))
	return a
}

func wantGens(t *testing.T, tb *Table, want map[string]uint64) {
	t.Helper()
	for id, w := range want {
		if got := genOf(tb, id); got != w {
			t.Errorf("generation of %s = %d, want %d", id, got, w)
		}
	}
}

func wantQuotas(t *testing.T, tb *Table, want []contract.QuotaRecord) {
	t.Helper()
	if got := tb.Snapshot(t0).Quotas; !reflect.DeepEqual(got, want) {
		t.Fatalf("quotas:\n got %+v\nwant %+v", got, want)
	}
}

func TestGeneration(t *testing.T) {
	base := withSettings(acct("a", "m", "m2"), `{"v":1}`)
	cases := []struct {
		name   string
		from   Account
		change func(*Account)
	}{
		{"adapter", base, func(a *Account) { a.Adapter = "other-adapter" }},
		{"models", base, func(a *Account) { a.Models = []string{"m"} }},
		{"credential", base, func(a *Account) { *a = withKey(*a) }},
		{"template", withSettings(bare("a", "m"), `{"v":1}`), func(a *Account) { a.Template = true }},
		{"settings", base, func(a *Account) { a.Settings = json.RawMessage(`{"v":2}`) }},

		{"proxy", base, func(a *Account) { a.Proxy = "direct" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tb := newTable(t, c.from, acct("b", "m"))

			wantGens(t, tb, map[string]uint64{"a": 1, "b": 1})
			if cands, _ := tb.Candidates("m", t0, nil, nil); len(cands) != 2 || cands[0].Generation != 1 || cands[1].Generation != 1 {
				t.Errorf("candidate generations %+v, want 1 and 1", cands)
			}

			pending(tb)
			applyList(t, tb, c.from, acct("b", "m"))
			wantGens(t, tb, map[string]uint64{"a": 1, "b": 1})
			if pending(tb) {
				t.Error("an unchanged list told Changed")
			}

			changed := c.from
			c.change(&changed)
			applyList(t, tb, changed, acct("b", "m"))
			wantGens(t, tb, map[string]uint64{"a": 2, "b": 1})
		})
	}
}

func TestGenerationAcrossRemoval(t *testing.T) {
	tb := newTable(t, acct("a", "m"), acct("b", "m"))
	pending(tb)

	applyList(t, tb, acct("b", "m"))

	if got := tb.gens["a"]; got != 2 {
		t.Errorf("generation of the removed a = %d, want 2", got)
	}
	if err := tb.Fail("a", 1, "m", sourceDead, false, t0); !errors.Is(err, ErrUnknownAccount) {
		t.Errorf("Fail for the removed account: %v, want ErrUnknownAccount", err)
	}

	applyList(t, tb, acct("a", "m"), acct("b", "m"))
	cands, _ := tb.Candidates("m", t0, nil, nil)
	if len(cands) != 2 || cands[0].Account.ID != "a" || cands[0].Generation != 3 || cands[1].Generation != 1 {
		t.Fatalf("candidates after a is added again %+v, want a at 3 and b at 1", cands)
	}

	pending(tb)
	err := tb.Fail("a", 1, "m", sourceDead, false, t0)
	if !errors.Is(err, ErrStaleAccount) || errors.Is(err, ErrUnknownAccount) {
		t.Errorf("Fail with the generation from before the removal: %v, want ErrStaleAccount only", err)
	}
	sig := contract.QuotaSignal{Windows: []contract.QuotaWindow{{Name: "5h", Used: 1}}, ObservedAt: t0, Complete: true}
	if err := tb.Quota("a", 2, sig); !errors.Is(err, ErrStaleAccount) {
		t.Errorf("Quota with the generation of the removal: %v, want ErrStaleAccount", err)
	}
	if err := tb.Quota("a", 0, sig); !errors.Is(err, ErrStaleAccount) {
		t.Errorf("Quota with no generation: %v, want ErrStaleAccount", err)
	}
	if !strings.Contains(err.Error(), `"a"`) {
		t.Errorf("error %q does not name the account", err)
	}
	wantAvailable(t, tb, "m", t0, "a", "b")
	wantCooldowns(t, tb, t0)
	wantQuotas(t, tb, nil)
	if pending(tb) {
		t.Error("a refused report told Changed")
	}

	mustFail(t, tb, "a", "m", sourceDead, false, t0)
	wantAvailable(t, tb, "m", t0, "b")
}

func TestGenerationOfTemplates(t *testing.T) {
	tb := newTable(t, withSettings(tmpl("t", "m"), `{"v":1}`))
	if g := tb.Templates("m")[0].Generation; g != 1 {
		t.Fatalf("template generation %d, want 1", g)
	}
	applyList(t, tb, withSettings(tmpl("t", "m"), `{"v":2}`))
	if g := tb.Templates("m")[0].Generation; g != 2 {
		t.Errorf("template generation %d after its settings changed, want 2", g)
	}
}

func TestApplyReparsesUnchanged(t *testing.T) {
	tb := newTable(t, withSettings(acct("a", "m"), `{"v":1}`))
	parseTagged := func(tag string) ParseFunc {
		return func(_ string, raw json.RawMessage) (any, error) {
			return fakeSettings{BaseURL: tag + string(raw)}, nil
		}
	}
	for i, tag := range []string{"first:", "second:"} {
		p, err := NewPlan(tb.Accounts(), parseTagged(tag))
		if err != nil {
			t.Fatal(err)
		}
		tb.Apply(p)
		cands, _ := tb.Candidates("m", t0, nil, nil)
		if want := (fakeSettings{BaseURL: tag + `{"v":1}`}); len(cands) != 1 || cands[0].Account.Settings != want || cands[0].Generation != 1 {
			t.Errorf("round %d: candidates %+v, want settings %v at generation 1", i, cands, want)
		}
	}
}

func TestApplyKeepsState(t *testing.T) {
	tb := newTable(t, acct("a", "m1", "m2"), acct("b", "m1"), acct("gone", "m1"))
	until := func(d time.Duration) contract.Cooldown {
		return contract.Cooldown{Scope: contract.CooldownModel, Until: t0.Add(d)}
	}
	cool := func(model string, d time.Duration) *contract.Failure {
		c := until(d)
		c.Model = model
		return adviceOf(c)
	}
	win := []contract.QuotaWindow{{Name: "5h", Used: 10}}
	for _, id := range []string{"a", "gone"} {
		mustFail(t, tb, id, "m1", rateLimit(0), false, t0)
		mustFail(t, tb, id, "m1", cool("m1", 2*time.Hour), false, t0)
		if err := tb.Quota(id, gen1, contract.QuotaSignal{Windows: win, ObservedAt: t0, Complete: true}); err != nil {
			t.Fatal(err)
		}
	}
	mustFail(t, tb, "a", "m2", cool("m2", 3*time.Hour), false, t0)

	aRate := contract.CooldownRecord{AccountID: "a", Until: t0.Add(time.Minute), RateLimit: true, RateCount: 1}
	aM1 := contract.CooldownRecord{AccountID: "a", Model: "m1", UpstreamModel: "m1", Until: t0.Add(2 * time.Hour)}
	aQuota := contract.QuotaRecord{AccountID: "a", Windows: win, ObservedAt: t0}

	applyList(t, tb, acct("a", "m1", "m3"), acct("b", "m1"))
	wantCooldowns(t, tb, t0, aRate, aM1)
	wantQuotas(t, tb, []contract.QuotaRecord{aQuota})

	applyList(t, tb, acct("a", "m1", "m2"), acct("b", "m1"), acct("gone", "m1"))
	wantCooldowns(t, tb, t0, aRate, aM1)
	wantQuotas(t, tb, []contract.QuotaRecord{aQuota})
	wantAvailable(t, tb, "m1", t0, "b", "gone")
	wantAvailable(t, tb, "m2", t0.Add(time.Minute), "a")
}

func TestApplyChangesServedModels(t *testing.T) {
	tb := newTable(t, acct("a", "m1", "m2"))
	applyList(t, tb, acct("a", "m1", "m3"))
	wantAvailable(t, tb, "m1", t0, "a")
	wantAvailable(t, tb, "m2", t0)
	wantAvailable(t, tb, "m3", t0, "a")
}

func TestApplyCredentialChange(t *testing.T) {
	rate := contract.CooldownRecord{AccountID: "a", Until: t0.Add(time.Minute), RateLimit: true, RateCount: 1}
	cases := []struct {
		name      string
		fail      *contract.Failure
		modelOnly bool
		newKey    bool
		want      []contract.CooldownRecord
		candidate bool
	}{
		{"lock, new key", lockAdvice, false, true, nil, true},
		{"lock, same key", lockAdvice, false, false, []contract.CooldownRecord{{AccountID: "a", UntilCredentialChange: true, CredentialVersion: verA}}, false},
		{"authentication cooldown, new key", sourceDead, false, true, nil, true},
		{"authentication cooldown, same key", sourceDead, false, false, []contract.CooldownRecord{{AccountID: "a", Until: t0.Add(30 * time.Minute), AuthFailure: true, CredentialVersion: verA}}, false},
		{"rate limit, new key", rateLimit(0), false, true, []contract.CooldownRecord{rate}, false},
		{
			"advised account cooldown, new key", adviceOf(contract.Cooldown{Scope: contract.CooldownAccount, Until: t0.Add(2 * time.Hour)}), false, true,
			[]contract.CooldownRecord{{AccountID: "a", Until: t0.Add(2 * time.Hour)}},
			false,
		},

		{"model-level cooldown, new key", sourceDead, true, true, []contract.CooldownRecord{{AccountID: "a", Model: "m", UpstreamModel: "m", Until: t0.Add(30 * time.Minute)}}, false},
	}
	win := []contract.QuotaWindow{{Name: "5h", Used: 10}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tb := newTable(t, acct("a", "m"))
			mustFail(t, tb, "a", "m", c.fail, c.modelOnly, t0)
			if err := tb.Quota("a", gen1, contract.QuotaSignal{Windows: win, ObservedAt: t0, Complete: true}); err != nil {
				t.Fatal(err)
			}

			next := withSettings(acct("a", "m"), `{"v":2}`)
			if c.newKey {
				next = withKey(acct("a", "m"))
			}
			applyList(t, tb, next)

			wantCooldowns(t, tb, t0, c.want...)
			wantQuotas(t, tb, []contract.QuotaRecord{{AccountID: "a", Windows: win, ObservedAt: t0}})
			cands, _ := tb.Candidates("m", t0, nil, nil)
			if (len(cands) == 1) != c.candidate {
				t.Errorf("candidates %v at t0, want a candidate = %v", ids(cands), c.candidate)
			}
		})
	}
}

func TestLockHoldsAgainWhenTheKeyIsPutBack(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	mustFail(t, tb, "a", "m", lockAdvice, false, t0)
	wantAvailable(t, tb, "m", t0)

	applyList(t, tb, withKey(acct("a", "m")))
	wantAvailable(t, tb, "m", t0, "a")

	applyList(t, tb, acct("a", "m"))
	wantAvailable(t, tb, "m", t0)
	wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", UntilCredentialChange: true, CredentialVersion: verA})
}

func TestNewPlanRejects(t *testing.T) {
	failFor := func(adapter string) ParseFunc {
		return func(a string, _ json.RawMessage) (any, error) {
			if a == adapter {
				return nil, errors.New("settings are no good")
			}
			return a, nil
		}
	}
	tpl := tmpl("t", "m")
	tpl.Credential = contract.NewCredential([]byte(secret))
	other := func(id string) Account { a := acct(id, "m"); a.Adapter = "bad-adapter"; return a }
	cases := []struct {
		name  string
		accts []Account
		parse ParseFunc
		want  []string
		not   []string
		rule  bool
	}{
		{"duplicate ID", []Account{acct("a", "m"), acct("a", "n")}, parseRaw, []string{`account "a": duplicate ID`}, nil, true},
		{"template with a credential", []Account{tpl}, parseRaw, []string{`account "t": a template account must not carry a credential`}, nil, true},
		{
			"every bad account of the rules",
			[]Account{acct("a"), acct("ok", "m"), tpl, {ID: "z", Models: []string{"m"}}},
			parseRaw,
			[]string{`account "a": models: required`, `account "t": a template`, `account "z": empty adapter`},
			[]string{`"ok"`},
			true,
		},
		{"ParseAccount fails", []Account{other("a"), acct("b", "m")}, failFor("bad-adapter"), []string{`account "a"`, "settings are no good"}, []string{`"b"`}, false},
		{
			"every account that fails ParseAccount",
			[]Account{other("a"), acct("b", "m"), other("c")},
			failFor("bad-adapter"),
			[]string{`account "a"`, `account "c"`},
			[]string{`"b"`},
			false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tb := newTable(t, acct("keep", "m"))
			before, _ := tb.Candidates("m", t0, nil, nil)

			p, err := NewPlan(c.accts, c.parse)
			if err == nil || p != nil {
				t.Fatalf("NewPlan = %v, %v, want no plan and an error", p, err)
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not contain %q", err, w)
				}
			}
			for _, n := range c.not {
				if strings.Contains(err.Error(), n) {
					t.Errorf("error %q names %s, which is fine", err, n)
				}
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error %q prints a credential", err)
			}
			if after, _ := tb.Candidates("m", t0, nil, nil); !reflect.DeepEqual(after, before) {
				t.Errorf("the table changed: %+v, was %+v", after, before)
			}
			if c.rule {
				if _, nerr := New(c.accts); nerr == nil || nerr.Error() != err.Error() {
					t.Errorf("New says %v, NewPlan says %v", nerr, err)
				}
			}
		})
	}
}

func TestStartupAndPlanGiveTheSameCandidates(t *testing.T) {
	good := `{"base_url":"http://a.test"}`
	accts := []Account{
		withSettings(acct("a", "m", "m2"), good), withSettings(tmpl("t", "m"), good),
		withSettings(bare("c", "m"), good), withSettings(acct("d", "m2"), good),
	}
	started := newTable(t, accts...)
	if err := resolve(started, parseFake); err != nil {
		t.Fatal(err)
	}

	planned := newTable(t, acct("x", "m"), acct("y", "m2"))
	p, err := NewPlan(accts, parseFake)
	if err != nil {
		t.Fatal(err)
	}
	planned.Apply(p)

	for _, model := range []string{"m", "m2"} {
		sc, ss := started.Candidates(model, t0, nil, nil)
		pc, ps := planned.Candidates(model, t0, nil, nil)
		if !reflect.DeepEqual(sc, pc) || ss != ps || len(sc) == 0 {
			t.Errorf("candidates for %s: started %+v, planned %+v", model, sc, pc)
		}
		if st, pt := started.Templates(model), planned.Templates(model); !reflect.DeepEqual(st, pt) {
			t.Errorf("templates for %s: started %+v, planned %+v", model, st, pt)
		}
	}
	if !reflect.DeepEqual(started.Accounts(), planned.Accounts()) {
		t.Error("the two tables hold different accounts")
	}
}

func TestApplyCarriesStateWrittenAfterPlan(t *testing.T) {
	tb := newTable(t, acct("a", "m"), acct("b", "m"))
	p, err := NewPlan([]Account{withSettings(acct("a", "m"), `{"v":2}`), acct("b", "m")}, parseRaw)
	if err != nil {
		t.Fatal(err)
	}

	mustFail(t, tb, "a", "m", rateLimit(0), false, t0)
	win := []contract.QuotaWindow{{Name: "5h", Used: 3}}
	if err := tb.Quota("b", gen1, contract.QuotaSignal{Windows: win, ObservedAt: t0, Complete: true}); err != nil {
		t.Fatal(err)
	}

	tb.Apply(p)
	wantAvailable(t, tb, "m", t0, "b")
	wantAvailable(t, tb, "m", t0.Add(time.Minute), "a", "b")
	wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", Until: t0.Add(time.Minute), RateLimit: true, RateCount: 1})
	wantQuotas(t, tb, []contract.QuotaRecord{{AccountID: "b", Windows: win, ObservedAt: t0}})
}

func TestInputIsCopied(t *testing.T) {
	scribble := func(a []Account) { a[0].Models[0], a[0].Settings[2] = "zzz", 'X' }
	fresh := func() []Account { return []Account{withSettings(acct("a", "m"), `{"v":1}`)} }

	accts := fresh()
	tb, err := New(accts)
	if err != nil {
		t.Fatal(err)
	}
	scribble(accts)
	wantAvailable(t, tb, "m", t0, "a")

	accts = fresh()
	p, err := NewPlan(accts, parseRaw)
	if err != nil {
		t.Fatal(err)
	}
	scribble(accts)
	tb.Apply(p)
	wantAvailable(t, tb, "m", t0, "a")
	if got := tb.Accounts()[0]; !slices.Equal(got.Models, []string{"m"}) || string(got.Settings) != `{"v":1}` {
		t.Errorf("account after the input was changed: %+v", got)
	}
}

func TestAccounts(t *testing.T) {
	tb := newTable(t, withSettings(acct("b", "m", "m2"), `{"v":1}`), tmpl("t", "m"))
	got := tb.Accounts()
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "t" || !got[1].Template || string(got[0].Credential.Reveal()) != secret {
		t.Fatalf("Accounts = %+v, want b and the template t, with b's credential", got)
	}
	got[0].Models[0], got[0].Settings[2] = "zzz", 'X'
	if again := tb.Accounts()[0]; !slices.Equal(again.Models, []string{"m", "m2"}) || string(again.Settings) != `{"v":1}` {
		t.Errorf("changing the result changed the table: %+v", again)
	}
	wantAvailable(t, tb, "m", t0, "b")

	applyList(t, tb, tmpl("t", "m"), acct("b", "m"))
	if got := tb.Accounts(); len(got) != 2 || got[0].ID != "t" || got[1].ID != "b" {
		t.Errorf("Accounts after a plan = %+v, want the plan's order", got)
	}
}

func TestApplyNotice(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	if pending(tb) {
		t.Fatal("a new table has a notice waiting")
	}
	steps := []struct {
		name  string
		accts []Account
		want  bool
	}{
		{"an account added", []Account{acct("a", "m"), acct("b", "m")}, false},
		{"the same list", []Account{acct("a", "m"), acct("b", "m")}, false},
		{"an account changed", []Account{acct("a", "m", "m2"), acct("b", "m")}, true},
		{"an account removed", []Account{acct("a", "m", "m2")}, true},
	}
	for _, s := range steps {
		applyList(t, tb, s.accts...)
		if got := pending(tb); got != s.want {
			t.Errorf("%s: notice = %v, want %v", s.name, got, s.want)
		}
	}
}

func TestApplyConcurrentWithUse(t *testing.T) {
	tb := newTable(t, acct("a", "m"), acct("b", "m"))
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 200 {
			list := []Account{withSettings(acct("a", "m"), fmt.Sprintf(`{"v":%d}`, i%3)), acct("b", "m")}
			if i%2 == 0 {
				list = list[:1]
			}
			p, err := NewPlan(list, parseRaw)
			if err != nil {
				t.Error(err)
				return
			}
			tb.Apply(p)
		}
	})
	for range 2 {
		wg.Go(func() {
			for i := range 200 {
				now := t0.Add(time.Duration(i) * time.Second)
				cands, _ := tb.Candidates("m", now, nil, nil)
				for _, c := range cands {

					err := tb.Fail(c.Account.ID, c.Generation, "m", rateLimit(0), false, now)
					if err != nil && !errors.Is(err, ErrStaleAccount) && !errors.Is(err, ErrUnknownAccount) {
						t.Error(err)
						return
					}
				}
				tb.Snapshot(now)
				tb.Accounts()
			}
		})
	}
	wg.Wait()
}

func TestApplyLimitsAloneKeepsTheAccount(t *testing.T) {
	old := admission.Limits{MaxConcurrency: 2}
	next := admission.Limits{MaxConcurrency: 5, QueueLimit: 3, QueueWait: 10 * time.Second, MaxRPM: 7}
	withLimits := func(a Account, l admission.Limits) Account { a.Limits = l; return a }

	tb := newTable(t, withLimits(acct("a", "m"), old), acct("b", "m"))
	cands, _ := tb.Candidates("m", t0, nil, nil)
	if len(cands) != 2 || cands[0].Limits != old || cands[1].Limits != (admission.Limits{}) {
		t.Fatalf("candidate limits %+v, want a's as configured and b's zero", cands)
	}
	mustFail(t, tb, "a", "m", rateLimit(0), false, t0)
	win := []contract.QuotaWindow{{Name: "5h", Used: 10}}
	if err := tb.Quota("a", gen1, contract.QuotaSignal{Windows: win, ObservedAt: t0, Complete: true}); err != nil {
		t.Fatal(err)
	}
	pending(tb)

	applyList(t, tb, withLimits(acct("a", "m"), next), acct("b", "m"))

	wantGens(t, tb, map[string]uint64{"a": 1, "b": 1})
	if pending(tb) {
		t.Error("a change of limits told Changed")
	}
	wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", Until: t0.Add(time.Minute), RateLimit: true, RateCount: 1})
	wantQuotas(t, tb, []contract.QuotaRecord{{AccountID: "a", Windows: win, ObservedAt: t0}})
	if cands, _ := tb.Candidates("m", t0.Add(time.Minute), nil, nil); len(cands) != 2 || cands[0].Limits != next || cands[0].Generation != 1 {
		t.Errorf("candidates %+v, want a with the new limits at generation 1", cands)
	}
	if got := tb.Accounts()[0].Limits; got != next {
		t.Errorf("Accounts()[0].Limits = %+v, want %+v (a reload starts from the list)", got, next)
	}

	if err := tb.Fail("a", gen1, "m", rateLimit(0), false, t0); err != nil {
		t.Errorf("Fail with the generation from before the change of limits: %v", err)
	}

	applyList(t, tb, acct("a", "m"), acct("b", "m"))
	if cands, _ := tb.Candidates("m", t0.Add(time.Hour), nil, nil); cands[0].Account.ID != "a" || cands[0].Limits != (admission.Limits{}) {
		t.Errorf("candidates %+v after the limits were taken off, want a with none", cands)
	}
	wantGens(t, tb, map[string]uint64{"a": 1})
}

func TestApplyLimitsWithAChangedAccount(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	a := withSettings(acct("a", "m"), `{"v":2}`)
	a.Limits = admission.Limits{MaxRPM: 9}
	applyList(t, tb, a)
	wantGens(t, tb, map[string]uint64{"a": 2})
	if cands, _ := tb.Candidates("m", t0, nil, nil); len(cands) != 1 || cands[0].Limits.MaxRPM != 9 {
		t.Errorf("candidates %+v, want the new limits", cands)
	}
}

func TestZeroAccounts(t *testing.T) {
	for _, list := range [][]Account{nil, {}} {
		tb, err := New(list)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := tb.Candidates("m", t0, nil, nil); len(got) != 0 {
			t.Fatalf("empty table has candidates: %+v", got)
		}
		applyList(t, tb, acct("a", "m"))
		if got, _ := tb.Candidates("m", t0, nil, nil); len(got) != 1 || got[0].Account.ID != "a" {
			t.Fatal("added account is not a candidate")
		}
		applyList(t, tb)
		if len(tb.Accounts()) != 0 {
			t.Fatal("empty plan did not remove the last account")
		}
		if _, ok := tb.SnapshotForSave(t0); ok {
			t.Fatal("empty table is eligible for saving")
		}
		applyList(t, tb, tmpl("t", "m"))
		if _, ok := tb.SnapshotForSave(t0); !ok {
			t.Fatal("template-only table is nonempty and must be eligible for saving")
		}
	}
}
