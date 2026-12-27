package account

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestAccountChangeTransitionsAndReasons(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tb := newTable(t, acct("a", "m", "n"), tmpl("template", "m"))
		var order atomic.Uint64
		var records []contract.Record
		tb.SetReporter(func() uint64 { return order.Add(1) }, func(rs []contract.Record) { records = append(records, rs...) })
		now := time.Now()
		reason := strings.Repeat("界", 70)
		cooled, err := tb.FailChanges("a", 1, "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: now.Add(time.Hour), Reason: reason}}, false, now, nil)
		if err != nil || cooled == nil || cooled.Reason != strings.Repeat("界", 64)+"…" {
			t.Fatalf("cooldown %+v %v", cooled, err)
		}
		shorter := &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownAccount, Until: now.Add(time.Minute), Reason: "shorter"}}
		if err := tb.Fail("a", 1, "m", shorter, false, now); err != nil {
			t.Fatal(err)
		}
		if len(records) != 1 || tb.byID["a"].reason != cooled.Reason {
			t.Fatalf("shortened or changed reason: %+v", records)
		}
		if _, err := tb.ClearCooldowns("a", 1); err != nil {
			t.Fatal(err)
		}
		mustFail(t, tb, "a", "m", &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: now.Add(time.Hour), Reason: "model_unserved"}}, false, now)
		if _, err := tb.ClearCooldowns("a", 1); err != nil {
			t.Fatal(err)
		}
		mustFail(t, tb, "a", "m", rateLimit(0), false, now)
		if err := tb.ClearAccountCooldown("a", 1); err != nil {
			t.Fatal(err)
		}
		mustFail(t, tb, "a", "m", sourceDead, true, now)
		if _, err := tb.ClearCooldowns("a", 1); err != nil {
			t.Fatal(err)
		}
		mustFail(t, tb, "a", "m", sourceDead, false, now)
		if err := tb.ClearAccountCooldown("a", 1); err != nil {
			t.Fatal(err)
		}
		lock := &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange, Reason: "credential_rejected"}}
		lockCooldown, err := tb.FailChanges("a", 1, "m", lock, false, now, nil)
		if err != nil || lockCooldown == nil || lockCooldown.Reason != "credential_rejected" || records[len(records)-1].AccountChange.Reason != "" {
			t.Fatalf("lock cooldown %+v, error %v", lockCooldown, err)
		}
		mustFail(t, tb, "a", "m", lock, false, now)
		a := acct("a", "m", "n")
		a.Credential = contract.NewCredential([]byte("fake-new-credential"))
		plan, err := newPlan([]Account{a, tmpl("template", "m")}, nil)
		if err != nil {
			t.Fatal(err)
		}
		tb.Apply(plan)
		a.Credential = acct("a", "m", "n").Credential
		plan, err = newPlan([]Account{a, tmpl("template", "m")}, nil)
		if err != nil {
			t.Fatal(err)
		}
		tb.Apply(plan)
		want := []contract.Transition{contract.TransitionCooldown, contract.TransitionCooldownCleared, contract.TransitionModelCooldown, contract.TransitionModelCooldownCleared, contract.TransitionCooldown, contract.TransitionCooldownCleared, contract.TransitionModelCooldown, contract.TransitionModelCooldownCleared, contract.TransitionCooldown, contract.TransitionCooldownCleared, contract.TransitionCredentialLocked, contract.TransitionAccountChanged, contract.TransitionCredentialUnlocked, contract.TransitionAccountChanged, contract.TransitionCredentialLocked}
		var got []contract.Transition
		for i, r := range records {
			got = append(got, r.AccountChange.Transition)
			if r.AccountID != "a" || r.AccountChange.Order != uint64(i+1) || r.At != now || r.AccountChange.Generation == 0 {
				t.Fatalf("record: %+v", r)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("transitions %v, want %v", got, want)
		}
		for _, i := range []int{4, 5} {
			if records[i].AccountChange.Reason != "rate_limit" {
				t.Fatalf("rate: %+v", records[i])
			}
		}
		for _, i := range []int{6, 7} {
			if records[i].AccountChange.Reason != "translation" {
				t.Fatalf("translation: %+v", records[i])
			}
		}
		for _, i := range []int{8, 9} {
			if records[i].AccountChange.Reason != "source_dead" {
				t.Fatalf("source: %+v", records[i])
			}
		}
		data, err := json.Marshal(tb.Snapshot(now))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "Reason") || strings.Contains(string(data), "model_unserved") {
			t.Fatal("reason entered persisted state")
		}
	})
}

func TestAccountChangeReloadRestoreAndExpiredClear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tb := newTable(t, acct("a", "m", "n"))
		now := time.Now()
		state := contract.State{Cooldowns: []contract.CooldownRecord{
			{AccountID: "a", Until: now.Add(time.Minute), RateLimit: true},
			{AccountID: "a", Model: "m", UpstreamModel: "m", Until: now.Add(2 * time.Minute)},
			{AccountID: "a", UntilCredentialChange: true, CredentialVersion: credentialVersion(acct("a", "m").Credential)},
		}}
		if r := tb.Restore(state, now); r.Placed != 3 {
			t.Fatalf("restore %+v", r)
		}
		var rs []contract.Record
		tb.SetReporter(nil, func(records []contract.Record) { rs = append(rs, records...) })
		tb.ReportRestored()
		if len(rs) != 3 {
			t.Fatalf("restored: %+v", rs)
		}
		for _, r := range rs {
			if r.AccountChange.Cause != contract.CauseRestored || r.At != now || r.AccountChange.Order == 0 {
				t.Fatalf("restored record: %+v", r)
			}
		}
		if rs[0].AccountChange.Reason != "rate_limit" || rs[1].AccountChange.Reason != "" {
			t.Fatalf("restore reasons %+v", rs)
		}
		plan, err := newPlan([]Account{acct("a", "n"), acct("b", "m"), tmpl("t", "m")}, nil)
		if err != nil {
			t.Fatal(err)
		}
		tb.Apply(plan)
		transitions := map[contract.Transition]bool{}
		for _, r := range rs[3:] {
			transitions[r.AccountChange.Transition] = true
			if r.AccountID == "t" {
				t.Fatal("template change")
			}
		}
		if !transitions[contract.TransitionAccountChanged] || !transitions[contract.TransitionAccountAdded] || !transitions[contract.TransitionModelCooldownCleared] {
			t.Fatalf("reload %+v", rs)
		}
		plan, err = newPlan([]Account{acct("b", "m")}, nil)
		if err != nil {
			t.Fatal(err)
		}
		tb.Apply(plan)
		if rs[len(rs)-1].AccountChange.Transition != contract.TransitionAccountRemoved {
			t.Fatalf("remove %+v", rs)
		}
		mustFail(t, tb, "b", "m", sourceDead, false, now)
		count := len(rs)
		time.Sleep(time.Hour)
		if _, err := tb.ClearCooldowns("b", 1); err != nil {
			t.Fatal(err)
		}
		if len(rs) != count {
			t.Fatal("cleared expired cooldown emitted change")
		}
	})
}

func TestAccountChangeOrderSurvivesConcurrentDelivery(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	var order atomic.Uint64
	var mu sync.Mutex
	var records []contract.Record
	tb.SetReporter(func() uint64 {
		if tb.mu.TryLock() {
			tb.mu.Unlock()
			t.Error("order allocated outside account lock")
		}
		return order.Add(1)
	}, func(rs []contract.Record) {
		tb.Accounts()
		mu.Lock()
		records = append(records, rs...)
		mu.Unlock()
	})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 30 {
				if err := tb.Fail("a", 1, "m", sourceDead, false, time.Now()); err != nil {
					t.Error(err)
				}
				if _, err := tb.ClearCooldowns("a", 1); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	slices.SortFunc(records, func(a, b contract.Record) int { return cmp.Compare(a.AccountChange.Order, b.AccountChange.Order) })
	active := false
	for i, rec := range records {
		if rec.AccountChange.Order != uint64(i+1) {
			t.Fatalf("order: %+v", rec)
		}
		switch rec.AccountChange.Transition {
		case contract.TransitionCooldown:
			active = true
		case contract.TransitionCooldownCleared:
			if !active {
				t.Fatal("cleared before active")
			}
			active = false
		default:
			t.Fatalf("transition %s", rec.AccountChange.Transition)
		}
		if i > 0 && rec.At.Before(records[i-1].At) {
			t.Fatal("time did not follow lock order")
		}
	}
	if active {
		t.Fatal("final state not cleared")
	}
}
