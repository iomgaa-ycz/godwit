package account

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func autoAcct(id string, models ...string) Account {
	a := acct(id, models...)
	a.AutoModels, a.AutoModelsSet = true, true
	return a
}

func identityOf(t *testing.T, tb *Table, id string) string {
	t.Helper()
	for _, v := range tb.DiscoveryAccounts() {
		if v.Account.ID == id {
			return v.Identity
		}
	}
	t.Fatalf("no discovery view for account %q", id)
	return ""
}

func TestValidateNamesDropsWhatTheHostRefuses(t *testing.T) {
	long := strings.Repeat("x", MaxListedNameLen)
	tooLong := strings.Repeat("x", MaxListedNameLen+1)
	kept, dropped := ValidateNames([]string{
		"good", "", " padded", "trailing ", long, tooLong, "ctrl\x01x", "good", "GOOD",
	})
	if strings.Join(kept, "|") != "good|"+long+"|GOOD" {
		t.Fatalf("kept %q, want good, the 256-character name and GOOD", kept)
	}
	if dropped != 6 {
		t.Fatalf("dropped %d, want 6", dropped)
	}
}

func TestListIdentityIgnoresFormattingAndModels(t *testing.T) {
	a := withSettings(acct("a", "m"), `{"b":1,"a":2}`)
	b := withSettings(acct("a", "m"), `{"a": 2 , "b" : 1}`)
	if ListIdentity(a.Adapter, "v", a.Settings) != ListIdentity(b.Adapter, "v", b.Settings) {
		t.Error("key order and white space must not change the list identity")
	}
	esc := withSettings(acct("a", "m"), `{"a":"é"}`)
	raw := withSettings(acct("a", "m"), `{"a":"\u00e9"}`)
	if ListIdentity(esc.Adapter, "v", esc.Settings) != ListIdentity(raw.Adapter, "v", raw.Settings) {
		t.Error("escapes of the same content must not change the list identity")
	}
	big1 := withSettings(acct("a", "m"), `{"n":12345678901234567890}`)
	big2 := withSettings(acct("a", "m"), `{"n":12345678901234567891}`)
	if ListIdentity(big1.Adapter, "v", big1.Settings) == ListIdentity(big2.Adapter, "v", big2.Settings) {
		t.Error("different big integers must not give the same list identity")
	}
	if ListIdentity("x", "v", nil) == ListIdentity("x", "v", json.RawMessage(`{}`)) {
		t.Error("an absent settings must differ from an empty object")
	}
	if ListIdentity("x", "v", json.RawMessage("null")) == ListIdentity("x", "v", nil) {
		t.Error("a written null must differ from an absent settings")
	}
	bad := json.RawMessage(append([]byte(`{"a":"`), 0xff, 0xfe))
	bad = append(bad, []byte(`"}`)...)
	if ListIdentity("x", "v", bad) == "" {
		t.Error("invalid UTF-8 must not make the identity computation fail")
	}
	if ListIdentity("x", "v", nil) == ListIdentity("y", "v", nil) {
		t.Error("the adapter is part of the identity")
	}
	if ListIdentity("x", "v1", nil) == ListIdentity("x", "v2", nil) {
		t.Error("the credential version is part of the identity")
	}
	if ListIdentity("X", "v", nil) == ListIdentity("x", "v", nil) {
		t.Error("the adapter ID is compared byte for byte, not case-insensitively")
	}
}

func TestExcluderGlobsAndRegexps(t *testing.T) {
	x, err := CompileExcludes([]string{"gpt-4*", "vendor/*/chat", "re:model-(a|b)", "exact"})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"gpt-4", "gpt-4o", "gpt-45x", "GPT-4O", "vendor/a/chat", "vendor/a/b/chat", "model-a", "MODEL-B", "EXACT"} {
		if !x.Match(n) {
			t.Errorf("%q is not excluded, want excluded", n)
		}
	}
	for _, n := range []string{"gpt-3", "xgpt-4", "vendor/chat", "model-c", "exactness"} {
		if x.Match(n) {
			t.Errorf("%q is excluded, want kept", n)
		}
	}
	for _, bad := range [][]string{{"re:"}, {"re:("}, {""}, {" pad"}, {"a", "a"}} {
		if _, err := CompileExcludes(bad); !errors.Is(err, ErrExcludeInvalid) {
			t.Errorf("CompileExcludes(%q) = %v, want ErrExcludeInvalid", bad, err)
		}
	}
}

func TestAccountCheckEnforcesTheFiveRules(t *testing.T) {
	listing := func(string) bool { return true }
	noListing := func(string) bool { return false }
	for _, c := range []struct {
		name string
		a    Account
		want error
	}{
		{"models required", acct("a"), ErrModelsRequired},
		{"exclude needs auto", func() Account {
			a := acct("a", "m")
			a.ExcludeModels, a.ExcludeModelsSet = []string{"x"}, true
			return a
		}(), ErrExcludeNeedsAuto},
		{"auto on template", func() Account {
			a := tmpl("t", "m")
			a.AutoModels, a.AutoModelsSet = true, true
			return a
		}(), ErrAutoOnTemplate},
		{"auto false on template still refused", func() Account {
			a := tmpl("t", "m")
			a.AutoModels, a.AutoModelsSet = false, true
			return a
		}(), ErrAutoOnTemplate},
		{"exclude empty array on template refused", func() Account {
			a := tmpl("t", "m")
			a.ExcludeModels, a.ExcludeModelsSet = []string{}, true
			return a
		}(), ErrExcludeOnTemplate},
		{"exclude invalid", func() Account {
			a := autoAcct("a")
			a.ExcludeModels, a.ExcludeModelsSet = []string{"re:("}, true
			return a
		}(), ErrExcludeInvalid},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := New([]Account{c.a}, listing); !errors.Is(err, c.want) {
				t.Fatalf("New = %v, want %v", err, c.want)
			}
		})
	}
	if _, err := New([]Account{autoAcct("a")}, listing); err != nil {
		t.Fatalf("auto_models may leave models empty: %v", err)
	}
	if _, err := New([]Account{autoAcct("a")}, noListing); !errors.Is(err, ErrAutoUnsupported) {
		t.Fatalf("New with an adapter that cannot list = %v, want ErrAutoUnsupported", err)
	}
	if _, err := New([]Account{autoAcct("a")}); err != nil {
		t.Fatalf("without a lister the rule is not applied: %v", err)
	}
}

func TestServedSetAppliesTheFourRules(t *testing.T) {
	a := autoAcct("a", "hand")
	a.UpstreamNames = map[string]string{"hand": "up-name"}
	a.ExcludeModels, a.ExcludeModelsSet = []string{"skip-*"}, true
	tb := newTable(t, a)
	id := identityOf(t, tb, "a")
	change, err := tb.SetGoodList("a", id, []string{
		"skip-me", "HAND", "up-name", "one", "ONE", "two",
	}, t0, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := tb.ServedAccounts()[0]
	if strings.Join(got.Configured, "|") != "hand" || strings.Join(got.Auto, "|") != "one|two" {
		t.Fatalf("configured %q auto %q, want hand and one|two", got.Configured, got.Auto)
	}
	if change.Dropped != 1 {
		t.Errorf("dropped %d, want 1 (ONE equals the earlier one)", change.Dropped)
	}
	if len(change.Shadows) != 1 || change.Shadows[0].Written != "hand" || change.Shadows[0].Listed != "HAND" {
		t.Errorf("shadows %+v, want hand/HAND", change.Shadows)
	}
	if cands, _ := tb.Candidates("one", t0, nil, nil); len(cands) != 1 || cands[0].UpstreamModel != "one" {
		t.Fatalf("an auto name is served as a string entry: %+v", cands)
	}
	if cands, _ := tb.Candidates("HAND", t0, nil, nil); len(cands) != 1 || cands[0].UpstreamModel != "up-name" {
		t.Fatalf("the written entry serves the case-insensitive request: %+v", cands)
	}
	if tb.ServesOrUndetermined([]string{"two"}, nil, nil, t0) != true || tb.ServesOrUndetermined([]string{"skip-me"}, nil, nil, t0) != false {
		t.Error("the served set must cover the auto names and not the excluded ones")
	}
}

func TestAutoNamesOffKeepTheListForDisplayOnly(t *testing.T) {
	tb := newTable(t, acct("a", "hand"))
	id := identityOf(t, tb, "a")
	if _, err := tb.SetGoodList("a", id, []string{"x", "y"}, t0, nil); err != nil {
		t.Fatal(err)
	}
	got := tb.ServedAccounts()[0]
	if len(got.Auto) != 0 || strings.Join(got.Configured, "|") != "hand" {
		t.Fatalf("auto %q configured %q, want no auto names", got.Auto, got.Configured)
	}
	if tb.ServesOrUndetermined([]string{"x"}, nil, nil, t0) {
		t.Error("without auto_models the good list must not serve anything")
	}
}

func TestGoodListChangeClearsCooldownsWithTheDiscoveryCause(t *testing.T) {
	var records []contract.Record
	tb := newTable(t, autoAcct("a", "hand"))
	tb.SetReporter(func() uint64 { return 1 }, nil, func() ReportTarget {
		return ReportTarget{Receive: func(rs []contract.Record) {
			records = append(records, rs...)
		}}
	})
	id := identityOf(t, tb, "a")
	if _, err := tb.SetGoodList("a", id, []string{"one", "two"}, t0, nil); err != nil {
		t.Fatal(err)
	}
	gen := genOf(tb, "a")
	cool := &contract.Failure{
		Category: contract.SourceDead,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "one", Until: time.Now().Add(time.Hour), Reason: "why"},
	}
	if err := tb.Fail("a", gen, "one", cool, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	records = nil
	if _, err := tb.SetGoodList("a", id, []string{"two"}, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if genOf(tb, "a") != gen {
		t.Error("a good list change must not bump the generation")
	}
	if why := tb.Unusable("a", gen, "one", time.Now()); why != "unserved" {
		t.Fatalf("Unusable = %q, want unserved", why)
	}
	var cleared []contract.Record
	for _, r := range records {
		if r.AccountChange != nil && r.AccountChange.Transition == contract.TransitionModelCooldownCleared {
			cleared = append(cleared, r)
		}
	}
	if len(cleared) != 1 {
		t.Fatalf("%d model_cooldown_cleared records, want 1: %+v", len(cleared), records)
	}
	c := cleared[0].AccountChange
	if c.Model != "one" || c.Reason != "why" || c.Cause != contract.CauseDiscovery || c.Generation != gen {
		t.Fatalf("record %+v, want model one, reason why, cause discovery, generation %d", c, gen)
	}
	if c.Until.IsZero() {
		t.Error("the cleared end time must be recorded")
	}
	if cleared[0].CallID != "" || cleared[0].Seq != 0 {
		t.Errorf("CallID %q seq %d, want an empty call ID and seq 0", cleared[0].CallID, cleared[0].Seq)
	}
}

func TestUndeterminedNeedsAllFive(t *testing.T) {
	lists := func(string) bool { return true }
	now := time.Now()
	undetermined := func(tb *Table) bool { return tb.ServesOrUndetermined(nil, nil, lists, now) }
	tb := newTable(t, autoAcct("a", "hand"))
	if !undetermined(tb) {
		t.Fatal("a fresh auto account with no list is undetermined")
	}
	if tb.ServesOrUndetermined(nil, nil, func(string) bool { return false }, now) {
		t.Error("an adapter that cannot list is never undetermined")
	}
	if err := tb.RecordDiscoveryEnd("a", identityOf(t, tb, "a"), now, "timeout", 0); err != nil {
		t.Fatal(err)
	}
	if !undetermined(tb) {
		t.Error("one finished discovery is still under the three")
	}
	for range 2 {
		if err := tb.RecordDiscoveryEnd("a", identityOf(t, tb, "a"), now, "timeout", 0); err != nil {
			t.Fatal(err)
		}
	}
	if undetermined(tb) {
		t.Error("three finished discoveries end the undetermined time")
	}
	fresh := newTable(t, autoAcct("b", "hand"))
	if fresh.ServesOrUndetermined(nil, nil, lists, now.Add(undeterminedWindow+time.Minute)) {
		t.Error("five minutes after the identity started it is determined")
	}
	tb2 := newTable(t, autoAcct("c", "hand"))
	if _, err := tb2.SetGoodList("c", identityOf(t, tb2, "c"), []string{"x"}, now, nil); err != nil {
		t.Fatal(err)
	}
	if tb2.ServesOrUndetermined(nil, nil, lists, now) {
		t.Error("an account with a good list is determined")
	}
	manual := newTable(t, acct("d", "hand"))
	if manual.ServesOrUndetermined(nil, nil, lists, now) {
		t.Error("an account without auto_models is never undetermined")
	}
	locked := newTable(t, autoAcct("e", "hand"))
	mustFail(t, locked, "e", "hand", &contract.Failure{
		Category: contract.SourceDead,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange},
	}, false, now)
	if locked.ServesOrUndetermined(nil, nil, lists, now) {
		t.Error("a credential-locked account is never undetermined")
	}
}

func TestSetGoodListRefusesAStaleIdentityOrMissingAccount(t *testing.T) {
	tb := newTable(t, autoAcct("a", "hand"))
	if _, err := tb.SetGoodList("a", "other", []string{"x"}, t0, nil); !errors.Is(err, ErrStaleListIdentity) {
		t.Fatalf("err %v, want ErrStaleListIdentity", err)
	}
	if _, err := tb.SetGoodList("ghost", "x", []string{"x"}, t0, nil); !errors.Is(err, ErrUnknownAccount) {
		t.Fatalf("err %v, want ErrUnknownAccount", err)
	}
	state, ok := tb.ListState("a")
	if !ok || state.Identity != identityOf(t, tb, "a") || len(state.Names) != 0 {
		t.Error("the stale list must not have taken effect")
	}
}

func TestLoadModelListRefusesUnusableFiles(t *testing.T) {
	tb := newTable(t, autoAcct("a", "hand"))
	id := identityOf(t, tb, "a")
	for _, c := range []struct {
		name  string
		names []string
	}{
		{"empty", nil},
		{"too many", make([]string, MaxListedNames+1)},
		{"invalid name", []string{" pad"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := tb.LoadModelList("a", id, c.names, t0); err == nil {
				t.Fatal("LoadModelList accepted an unusable list")
			}
		})
	}
	if err := tb.LoadModelList("a", id, []string{"x"}, t0); err != nil {
		t.Fatal(err)
	}
	if !tb.ServesOrUndetermined([]string{"x"}, nil, nil, t0) {
		t.Error("a loaded list serves its auto names before the state is restored")
	}
}

func TestUndeterminedCountsOnlyListedAccounts(t *testing.T) {
	tb := newTable(t, autoAcct("u", "hand"), acct("s", "x"))
	for listed, want := range map[string]bool{"u": true, "s": false} {
		if got := tb.ServesOrUndetermined([]string{"m"}, &Scope{IDs: map[string]struct{}{listed: {}}}, func(string) bool { return true }, time.Now()); got != want {
			t.Errorf("with only %s listed: %t, want %t", listed, got, want)
		}
	}
}
