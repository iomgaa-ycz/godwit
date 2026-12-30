package account

import (
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestClearAccountCooldownPreservesOtherStateAndNotifies(t *testing.T) {
	for _, kind := range []markKind{0, markRate, markAuth} {
		t.Run(string(rune('0'+kind)), func(t *testing.T) {
			tb := newTable(t, acct("a", "m"))
			e := tb.byID["a"]
			e.until, e.mark = t0.Add(time.Hour), coolMark{kind: kind, rateN: 4, version: e.version}
			e.models["m"] = t0.Add(2 * time.Hour)
			e.lockCredential()
			if err := tb.ClearAccountCooldown("a", gen1); err != nil {
				t.Fatal(err)
			}
			if !e.until.IsZero() || e.mark != (coolMark{}) || !e.models["m"].Equal(t0.Add(2*time.Hour)) || !e.locked() {
				t.Fatalf("restoration changed wrong cooldowns: %+v", e)
			}
			select {
			case <-tb.Changed():
			default:
				t.Fatal("cooldown removal did not notify persistence")
			}
			if err := tb.ClearAccountCooldown("a", gen1); err != nil {
				t.Fatal(err)
			}
			select {
			case <-tb.Changed():
				t.Fatal("no-op clear notified")
			default:
			}

			if err := tb.Fail("a", gen1, "m", &contract.Failure{Category: contract.Transient, Pushback: true}, false, t0); err != nil {
				t.Fatal(err)
			}
			if e.mark.rateN != 1 || !e.until.Equal(t0.Add(time.Minute)) {
				t.Fatalf("rate escalation did not restart: %+v", e.mark)
			}
		})
	}
}

func TestClearAccountCooldownRejectsWrongGenerationAndTemplate(t *testing.T) {
	tb := newTable(t, acct("a", "m"), tmpl("template", "m"))
	tb.byID["a"].coolAccount(t0.Add(time.Hour), coolMark{kind: markAuth})
	before := tb.Snapshot(t0)
	for _, tc := range []struct {
		id  string
		gen uint64
		err error
	}{{"a", 0, ErrStaleAccount}, {"missing", gen1, ErrUnknownAccount}, {"template", gen1, ErrTemplateAccount}} {
		if err := tb.ClearAccountCooldown(tc.id, tc.gen); !errors.Is(err, tc.err) {
			t.Fatalf("clear %q: %v, want %v", tc.id, err, tc.err)
		}
	}
	if !reflect.DeepEqual(before, tb.Snapshot(t0)) {
		t.Fatal("rejected clear changed state")
	}
}

func TestRestorationAccountsUsesCallModelsAndExclusionsInTableOrder(t *testing.T) {
	tb := newTable(t, acct("first", "fallback"), acct("second", "m", "fallback"), acct("model", "m"), acct("lock", "m"), acct("other", "other"), tmpl("template", "m"))
	for _, id := range []string{"first", "second", "other", "template"} {
		tb.byID[id].until = t0.Add(time.Hour)
	}
	tb.byID["model"].models["m"] = t0.Add(time.Hour)
	tb.byID["lock"].lockCredential()
	idsOf := func(vs []RestorationAccount) []string {
		var ids []string
		for _, v := range vs {
			if v.AccountCooling {
				ids = append(ids, v.Account.ID)
			}
		}
		return ids
	}
	models := []string{"m", "fallback", "m"}
	if got := idsOf(tb.RestorationAccounts(models, nil, nil, t0)); !reflect.DeepEqual(got, []string{"first", "second"}) {
		t.Fatalf("cooling accounts %v", got)
	}
	excluded := map[CandidateKey]struct{}{ExcludedKey("first", "fallback"): {}, ExcludedKey("second", "m"): {}}
	if got := idsOf(tb.RestorationAccounts(models, excluded, nil, t0)); !reflect.DeepEqual(got, []string{"second"}) {
		t.Fatalf("excluded pairs leaked or fallback was lost: %v", got)
	}
	if got := idsOf(tb.RestorationAccounts(models, nil, nil, t0.Add(time.Hour))); len(got) != 0 {
		t.Fatal("expired cooldown selected")
	}
}

func TestQuotaAccountGenerationStartedOnlyChangesWithIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tb := newTable(t, acct("a", "m"))
		first := tb.QuotaAccounts()[0]
		time.Sleep(time.Minute)
		a := tb.Accounts()[0]
		a.Weight = 4
		p, err := newPlan([]Account{a}, nil)
		if err != nil {
			t.Fatal(err)
		}
		tb.Apply(p)
		if got := tb.QuotaAccounts()[0]; got.Generation != first.Generation || !got.GenerationStarted.Equal(first.GenerationStarted) {
			t.Fatal("policy update reset generation start")
		}
		a.Settings = []byte(`{"revision":2}`)
		p, err = newPlan([]Account{a}, nil)
		if err != nil {
			t.Fatal(err)
		}
		tb.Apply(p)
		got := tb.QuotaAccounts()[0]
		if got.Generation != first.Generation+1 || !got.GenerationStarted.Equal(time.Now()) {
			t.Fatal("identity update did not record generation start")
		}
	})
}

func TestAdminStatusShowsUpstreamNamesAsACopy(t *testing.T) {
	a := acct("a", "m", "n")
	a.UpstreamNames = map[string]string{"m": "up-m"}
	tb := newTable(t, a, acct("b", "m"))
	shown := tb.AdminStatusesAt(t0)
	if !reflect.DeepEqual(shown[0].UpstreamNames, map[string]string{"m": "up-m"}) || len(shown[1].UpstreamNames) != 0 {
		t.Fatalf("upstream names %v and %v", shown[0].UpstreamNames, shown[1].UpstreamNames)
	}
	shown[0].UpstreamNames["m"] = "changed-by-a-reader"
	if got := tb.AdminStatusesAt(t0)[0].UpstreamNames["m"]; got != "up-m" {
		t.Fatalf("a reader changed the table: %q", got)
	}
}
