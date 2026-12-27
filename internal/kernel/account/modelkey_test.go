package account

import (
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

const served = "MegaModel-M3.1-Flash"

func TestUpstreamNameKeysMustBeTheAccountsOwnCallerSpellingByteForByte(t *testing.T) {
	_, err := New([]Account{withAliases(acct("a", "m"), map[string]string{"M": "up"})})
	if err == nil || !strings.Contains(err.Error(), `upstream name for model "M", which it does not serve`) {
		t.Fatalf("New: %v, want the alias key that is not the account's own spelling refused", err)
	}
	tb := newTable(t, withAliases(acct("a", "m1", "m2"), map[string]string{"m1": "Up", "m2": "up"}))
	for asked, want := range map[string]string{"M1": "Up", "M2": "up", "m1": "Up", " m2 ": "up"} {
		cands, _ := tb.Candidates(asked, t0, nil, nil)
		if len(cands) != 1 || cands[0].UpstreamModel != want {
			t.Errorf("%q: candidates %+v, want upstream name %q", asked, cands, want)
		}
	}
}

func TestCaseOnlyDuplicateCallerNameIsNotAppliedOnReload(t *testing.T) {
	tb := newTable(t, acct("a", served))
	_, err := NewPlan([]Account{acct("a", served, "megamodel-m3.1-flash")}, parseRaw)
	if err == nil || !strings.Contains(err.Error(), `duplicate model "megamodel-m3.1-flash"`) {
		t.Fatalf("NewPlan: %v, want the case-only duplicate refused", err)
	}
	if got := tb.Accounts(); len(got) != 1 || len(got[0].Models) != 1 || got[0].Models[0] != served {
		t.Fatalf("accounts %+v, want the account in force unchanged", got)
	}
	if cands, _ := tb.Candidates("megamodel-m3.1-flash", t0, nil, nil); len(cands) != 1 || cands[0].Own != served {
		t.Fatalf("candidates %+v, want the account in force still serving", cands)
	}
}

func TestNewRejectsCallerNamesEqualByModelKey(t *testing.T) {
	for _, c := range []struct {
		name   string
		models []string
		want   string
	}{
		{"case only", []string{served, "megamodel-m3.1-flash"}, `duplicate model "megamodel-m3.1-flash"`},
		{"surrounding space only", []string{"m", " m "}, `duplicate model " m "`},
		{"kelvin sign", []string{"k", "\u212a"}, "duplicate model \"\u212a\""},
		{"long s", []string{"s", "\u017f"}, "duplicate model \"\u017f\""},
		{"blank name", []string{"m", "  "}, "empty model name"},
		{"blank name only", []string{"\t\n"}, "empty model name"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := New([]Account{acct("a", c.models...)})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("New: %v, want an error with %q", err, c.want)
			}
		})
	}
	newTable(t, acct("a", served), acct("b", "megamodel-m3.1-flash"))
}

func TestCandidatesResolveEveryCallerSpellingToTheAccountsOwn(t *testing.T) {
	tb := newTable(t, acct("a", served), acct("b", "megamodel-m3.1-flash"))
	for _, asked := range []string{served, "megamodel-m3.1-flash", " MEGAMODEL-M3.1-FLASH ", "MEGAMODEL-m3.1-FLASH"} {
		cands, back := tb.Candidates(asked, t0, nil, nil)
		if len(cands) != 2 || !back.IsZero() {
			t.Fatalf("%q: candidates %v, back %v; want both accounts", asked, ids(cands), back)
		}
		for _, c := range cands {
			if c.Model != asked || c.Info.Model != asked {
				t.Errorf("%q: candidate model %q and info model %q, want the caller's text", asked, c.Model, c.Info.Model)
			}
		}
		if cands[0].Own != served || cands[0].UpstreamModel != served {
			t.Errorf("%q: account a has own %q and upstream %q, want %q twice", asked, cands[0].Own, cands[0].UpstreamModel, served)
		}
		if cands[1].Own != "megamodel-m3.1-flash" || cands[1].UpstreamModel != "megamodel-m3.1-flash" {
			t.Errorf("%q: account b has own %q and upstream %q, want %q twice", asked, cands[1].Own, cands[1].UpstreamModel, "megamodel-m3.1-flash")
		}
	}
	if ts := tb.Templates("MEGAMODEL-M3.1-FLASH"); len(ts) != 0 {
		t.Fatalf("templates %v, want none", ids(ts))
	}
	tmplTable := newTable(t, tmpl("t", served))
	ts := tmplTable.Templates("megamodel-m3.1-flash")
	if len(ts) != 1 || ts[0].Model != "megamodel-m3.1-flash" || ts[0].Own != served || ts[0].UpstreamModel != served {
		t.Fatalf("template candidate %+v, want the caller's text with the account's own spelling", ts)
	}
}

func TestModelCooldownIsSharedByEveryCallerSpelling(t *testing.T) {
	tb := newTable(t, acct("a", served))
	mustFail(t, tb, "a", "megamodel-m3.1-flash", &contract.Failure{Category: contract.SourceDead}, true, t0)
	for _, asked := range []string{served, "megamodel-m3.1-flash", " MEGAMODEL-M3.1-FLASH "} {
		if got := backAt(t, tb, asked, t0); !got.Equal(t0.Add(sourceDeadRest)) {
			t.Errorf("%q: back at %v, want %v", asked, got.Sub(t0), sourceDeadRest)
		}
		if why := tb.Unusable("a", gen1, asked, t0); why != "model cooling" {
			t.Errorf("%q: Unusable is %q, want model cooling", asked, why)
		}
	}
	recs := tb.Snapshot(t0).Cooldowns
	if len(recs) != 1 || recs[0].Model != served || recs[0].UpstreamModel != served {
		t.Fatalf("cooldowns %+v, want one under the account's own spelling", recs)
	}
	if cands, _ := tb.Candidates(served, t0.Add(sourceDeadRest), nil, nil); len(cands) != 1 {
		t.Fatalf("after the rest: %v, want the account back", ids(cands))
	}
}

func TestUnusableRefusesAModelTheAccountDoesNotServe(t *testing.T) {
	tb := newTable(t, acct("a", served))
	if why := tb.Unusable("a", gen1, "other", t0); why != "unserved" {
		t.Fatalf("Unusable of an unserved model is %q, want unserved", why)
	}
	if why := tb.Unusable("a", gen1, "MEGAMODEL-M3.1-FLASH", t0); why != "" {
		t.Fatalf("Unusable of a served model is %q, want none", why)
	}
}

func TestRestoreCooldownResolvesByModelKeyThenComparesTheUpstreamName(t *testing.T) {
	until := t0.Add(time.Hour)
	for _, c := range []struct {
		name    string
		record  contract.CooldownRecord
		skipped SkipReason
	}{
		{"another spelling of a served model", contract.CooldownRecord{AccountID: "a", Model: "megamodel-m3.1-flash", UpstreamModel: "up-fixed", Until: until}, ""},
		{"the account's own spelling", contract.CooldownRecord{AccountID: "a", Model: served, UpstreamModel: "up-fixed", Until: until}, ""},
		{"an upstream name that differs by case", contract.CooldownRecord{AccountID: "a", Model: served, UpstreamModel: "UP-FIXED", Until: until}, SkipCooldownUpstreamModel},
		{"a model the account no longer serves", contract.CooldownRecord{AccountID: "a", Model: "other", UpstreamModel: "up-fixed", Until: until}, SkipCooldownModel},
	} {
		t.Run(c.name, func(t *testing.T) {
			tb := newTable(t, withAliases(acct("a", served), map[string]string{served: "up-fixed"}))
			res := tb.Restore(contract.State{Cooldowns: []contract.CooldownRecord{c.record}}, t0)
			if c.skipped != "" {
				if res.Placed != 0 || res.Skipped[c.skipped] != 1 {
					t.Fatalf("restored %+v, want one %s", res, c.skipped)
				}
				if recs := tb.Snapshot(t0).Cooldowns; len(recs) != 0 {
					t.Fatalf("cooldowns %+v, want none", recs)
				}
				return
			}
			if res.Placed != 1 || len(res.Skipped) != 0 {
				t.Fatalf("restored %+v, want one placed", res)
			}
			recs := tb.Snapshot(t0).Cooldowns
			if len(recs) != 1 || recs[0].Model != served || recs[0].UpstreamModel != "up-fixed" {
				t.Fatalf("cooldowns %+v, want one under the account's own spelling", recs)
			}
		})
	}
}

func TestRestoreAffinityRewritesTheKeysOfRecordsTheRequestedModelAnswered(t *testing.T) {
	tb := newTable(t, acct("a", "m", "b"))
	older := t0
	res := tb.Restore(contract.State{Affinities: []contract.AffinityRecord{
		{Session: "m|S", AccountID: "a", Model: "m", At: older},
		{Session: modelkey.Key("m") + "|T", AccountID: "a", Model: "m", At: older},
		{Session: "m|U", AccountID: "a", Model: "b", At: older},
	}}, t0)
	if res.Placed != 3 || len(res.Skipped) != 0 {
		t.Fatalf("restored %+v, want three placed", res)
	}
	got := map[string]string{}
	for _, rec := range tb.Snapshot(t0).Affinities {
		got[rec.Session] = rec.Model
	}
	want := map[string]string{
		modelkey.Key("m") + "|S": "m",
		modelkey.Key("m") + "|T": "m",
		"m|U":                    "b",
	}
	if len(got) != len(want) {
		t.Fatalf("sessions %v, want %v", got, want)
	}
	for session, model := range want {
		if got[session] != model {
			t.Errorf("session %q holds model %q, want %q", session, got[session], model)
		}
	}
}

func TestRestoreAffinityKeepsTheNewerOfTwoRecordsThatBecomeOneKey(t *testing.T) {
	for _, c := range []struct {
		name  string
		first contract.AffinityRecord
		last  contract.AffinityRecord
	}{
		{"the old form first", contract.AffinityRecord{Session: "m|S", AccountID: "a", Model: "m", At: t0}, contract.AffinityRecord{Session: modelkey.Key("m") + "|S", AccountID: "a", Model: "m", At: t0.Add(time.Minute)}},
		{"the new form first", contract.AffinityRecord{Session: modelkey.Key("m") + "|S", AccountID: "a", Model: "m", At: t0.Add(time.Minute)}, contract.AffinityRecord{Session: "m|S", AccountID: "a", Model: "m", At: t0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tb := newTable(t, acct("a", "m"))
			if res := tb.Restore(contract.State{Affinities: []contract.AffinityRecord{c.first, c.last}}, t0); res.Placed != 2 {
				t.Fatalf("restored %+v, want both counted", res)
			}
			got := tb.Snapshot(t0).Affinities
			if len(got) != 1 || got[0].Session != modelkey.Key("m")+"|S" || !got[0].At.Equal(t0.Add(time.Minute)) {
				t.Fatalf("sessions %+v, want the newer one alone", got)
			}
		})
	}
}

func TestRenamingOnlyTheCallerSpellingKeepsOrClearsTheCooldownByUpstreamName(t *testing.T) {
	cool := func(t *testing.T, tb *Table) {
		t.Helper()
		mustFail(t, tb, "a", served, &contract.Failure{Category: contract.SourceDead}, true, t0)
	}
	t.Run("the upstream name is the same", func(t *testing.T) {
		tb := newTable(t, withAliases(acct("a", served), map[string]string{served: "up-fixed"}))
		cool(t, tb)
		applyList(t, tb, withAliases(acct("a", "megamodel-m3.1-flash"), map[string]string{"megamodel-m3.1-flash": "up-fixed"}))
		if got := genOf(tb, "a"); got != 2 {
			t.Fatalf("generation %d, want 2: the models changed", got)
		}
		recs := tb.Snapshot(t0).Cooldowns
		if len(recs) != 1 || recs[0].Model != "megamodel-m3.1-flash" || recs[0].UpstreamModel != "up-fixed" {
			t.Fatalf("cooldowns %+v, want the one kept under the new spelling", recs)
		}
		if got := backAt(t, tb, "MEGAMODEL-M3.1-FLASH", t0); !got.Equal(t0.Add(sourceDeadRest)) {
			t.Fatalf("back at %v, want the cooldown kept", got.Sub(t0))
		}
	})
	t.Run("the upstream name changed with it", func(t *testing.T) {
		tb := newTable(t, acct("a", served))
		cool(t, tb)
		applyList(t, tb, acct("a", "megamodel-m3.1-flash"))
		if got := genOf(tb, "a"); got != 2 {
			t.Fatalf("generation %d, want 2", got)
		}
		if recs := tb.Snapshot(t0).Cooldowns; len(recs) != 0 {
			t.Fatalf("cooldowns %+v, want none: the upstream name changed", recs)
		}
		if cands, _ := tb.Candidates(served, t0, nil, nil); len(cands) != 1 {
			t.Fatalf("candidates %v, want the account", ids(cands))
		}
	})
	t.Run("the model was removed", func(t *testing.T) {
		tb := newTable(t, withAliases(acct("a", served), map[string]string{served: "up-fixed"}))
		cool(t, tb)
		applyList(t, tb, withAliases(acct("a", "other"), map[string]string{"other": "up-fixed"}))
		if recs := tb.Snapshot(t0).Cooldowns; len(recs) != 0 {
			t.Fatalf("cooldowns %+v, want none: the model is gone", recs)
		}
	})
}

func TestServesAnyCountsOrdinaryAndTemplateAccountsByModelKey(t *testing.T) {
	tb := newTable(t, acct("a", served), tmpl("t", "only-template"))
	for _, c := range []struct {
		names []string
		want  bool
	}{
		{[]string{served}, true},
		{[]string{"megamodel-m3.1-flash"}, true},
		{[]string{" MEGAMODEL-M3.1-FLASH "}, true},
		{[]string{"only-template"}, true},
		{[]string{"ONLY-TEMPLATE"}, true},
		{[]string{"nope"}, false},
		{[]string{"nope", " MEGAMODEL-M3.1-FLASH "}, true},
		{nil, false},
	} {
		if got := tb.ServesOrUndetermined(c.names, nil, nil, t0); got != c.want {
			t.Errorf("ServesOrUndetermined(%q) is %t, want %t", c.names, got, c.want)
		}
	}
	if newTable(t).ServesOrUndetermined([]string{served}, nil, nil, t0) {
		t.Error("an empty table serves a model")
	}
}

func TestRestorationAccountsResolveCallerSpellingsByModelKey(t *testing.T) {
	tb := newTable(t, acct("a", served), acct("b", "megamodel-m3.1-flash"))
	mustFail(t, tb, "a", served, &contract.Failure{Category: contract.Transient, Pushback: true}, false, t0)
	mustFail(t, tb, "b", "megamodel-m3.1-flash", &contract.Failure{Category: contract.Transient, Pushback: true}, false, t0)
	got := tb.RestorationAccounts([]string{" MEGAMODEL-M3.1-FLASH "}, nil, nil, t0)
	if len(got) != 2 || got[0].Account.ID != "a" || got[1].Account.ID != "b" {
		t.Fatalf("restoration accounts %+v, want a and b", got)
	}
	excluded := map[CandidateKey]struct{}{ExcludedKey("a", served): {}}
	got = tb.RestorationAccounts([]string{"megamodel-m3.1-flash"}, excluded, nil, t0)
	if len(got) != 1 || got[0].Account.ID != "b" {
		t.Fatalf("restoration accounts %+v, want b alone", got)
	}
}
