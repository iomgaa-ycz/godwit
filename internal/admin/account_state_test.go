package admin

import (
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

var stateNow = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func stateAccount(mutate func(*engine.AdminAccount)) engine.AdminAccount {
	a := engine.AdminAccount{AdminStatus: account.AdminStatus{ID: "a", Adapter: "up", Servable: []string{"m"}}, Callable: true}
	if mutate != nil {
		mutate(&a)
	}
	return a
}

func quotaOf(windows ...contract.QuotaWindow) *contract.QuotaRecord {
	return &contract.QuotaRecord{AccountID: "a", Windows: windows}
}

func balanceOf(currency, total string) *contract.QuotaRecord {
	return &contract.QuotaRecord{AccountID: "a", Balances: []contract.QuotaBalance{{Currency: currency, Total: total}}}
}

func presetNamed(id string) *preset {
	for _, p := range presets() {
		if p.ID == id {
			return &p
		}
	}
	return nil
}

func reasonOf(s accountState) string {
	if s.Reason == nil {
		return ""
	}
	return *s.Reason
}

func TestDeriveStateTable(t *testing.T) {
	hour := stateNow.Add(time.Hour)
	later := stateNow.Add(3 * time.Hour)
	open := func(a *engine.AdminAccount) { a.Breaker = &breaker.Status{State: breaker.Open, Until: hour} }
	for _, tc := range []struct {
		name       string
		mutate     func(*engine.AdminAccount)
		matched    *preset
		state      string
		reason     string
		recovers   time.Time
		needPerson bool
	}{
		{name: "normal", state: "normal"},
		{name: "locked", mutate: func(a *engine.AdminAccount) { a.CredentialLocked = true }, state: "locked", reason: "credential_locked", needPerson: true},
		{name: "locked beats everything", mutate: func(a *engine.AdminAccount) {
			a.CredentialLocked, a.Quota = true, balanceOf("CNY", "0")
			a.CooldownUntil, a.CooldownReason = hour, "quota"
			open(a)
		}, state: "locked", reason: "credential_locked", needPerson: true},
		{name: "balance window full", mutate: func(a *engine.AdminAccount) {
			a.Quota = quotaOf(contract.QuotaWindow{Name: "balance", Used: 100})
		}, state: "balance_exhausted", reason: "balance_exhausted", needPerson: true},
		{name: "balance zero", mutate: func(a *engine.AdminAccount) { a.Quota = balanceOf("CNY", "0.00") }, state: "balance_exhausted", reason: "balance_exhausted", needPerson: true},
		{name: "balance negative", mutate: func(a *engine.AdminAccount) { a.Quota = balanceOf("CNY", "-3") }, state: "balance_exhausted", reason: "balance_exhausted", needPerson: true},
		{name: "balance beats quota", mutate: func(a *engine.AdminAccount) {
			a.Quota = &contract.QuotaRecord{Windows: []contract.QuotaWindow{{Name: "5h", Used: 100, Resets: hour}}, Balances: []contract.QuotaBalance{{Currency: "CNY", Total: "0"}}}
		}, state: "balance_exhausted", reason: "balance_exhausted", needPerson: true},
		{name: "quota cooling", mutate: func(a *engine.AdminAccount) { a.CooldownUntil, a.CooldownReason = hour, "quota" }, state: "quota_exhausted", reason: "quota", recovers: hour},
		{name: "quota cooling beats breaker", mutate: func(a *engine.AdminAccount) {
			a.CooldownUntil, a.CooldownReason = hour, "quota"
			open(a)
		}, state: "quota_exhausted", reason: "quota", recovers: hour},
		{name: "window full", mutate: func(a *engine.AdminAccount) {
			a.Quota = quotaOf(contract.QuotaWindow{Name: "5h", Used: 100, Resets: hour})
		}, state: "quota_exhausted", reason: "quota_window", recovers: hour},
		{name: "window full earliest reset", mutate: func(a *engine.AdminAccount) {
			a.Quota = quotaOf(contract.QuotaWindow{Name: "week", Used: 100, Resets: later}, contract.QuotaWindow{Name: "5h", Used: 120, Resets: hour}, contract.QuotaWindow{Name: "x", Used: 10, Resets: stateNow.Add(time.Minute)})
		}, state: "quota_exhausted", reason: "quota_window", recovers: hour},
		{name: "window full without reset", mutate: func(a *engine.AdminAccount) { a.Quota = quotaOf(contract.QuotaWindow{Name: "5h", Used: 100}) }, state: "quota_exhausted", reason: "quota_window"},
		{name: "window beats breaker", mutate: func(a *engine.AdminAccount) {
			a.Quota = quotaOf(contract.QuotaWindow{Name: "5h", Used: 100, Resets: later})
			open(a)
		}, state: "quota_exhausted", reason: "quota_window", recovers: later},
		{name: "window already reset", mutate: func(a *engine.AdminAccount) {
			a.Quota = quotaOf(contract.QuotaWindow{Name: "5h", Used: 100, Resets: stateNow})
		}, state: "normal"},
		{name: "window reset in the past is not tight", mutate: func(a *engine.AdminAccount) {
			a.Quota = quotaOf(contract.QuotaWindow{Name: "5h", Used: 90, Resets: stateNow.Add(-time.Second)})
		}, state: "normal"},
		{name: "breaker open", mutate: open, state: "breaker_open", reason: "breaker", recovers: hour},
		{name: "breaker open beats cooling", mutate: func(a *engine.AdminAccount) {
			open(a)
			a.CooldownUntil, a.CooldownReason = later, "rate_limit"
		}, state: "breaker_open", reason: "breaker", recovers: hour},
		{name: "breaker open expired is half open", mutate: func(a *engine.AdminAccount) {
			a.Breaker = &breaker.Status{State: breaker.Open, Until: stateNow.Add(-time.Second)}
		}, state: "half_open", reason: "breaker"},
		{name: "breaker open expiring now is half open", mutate: func(a *engine.AdminAccount) {
			a.Breaker = &breaker.Status{State: breaker.Open, Until: stateNow}
		}, state: "half_open", reason: "breaker"},
		{name: "breaker open expired beats cooling", mutate: func(a *engine.AdminAccount) {
			a.Breaker = &breaker.Status{State: breaker.Open, Until: stateNow.Add(-time.Second)}
			a.CooldownUntil, a.CooldownReason = later, "rate_limit"
		}, state: "half_open", reason: "breaker"},
		{name: "breaker open expired loses to quota window", mutate: func(a *engine.AdminAccount) {
			a.Breaker = &breaker.Status{State: breaker.Open, Until: stateNow.Add(-time.Second)}
			a.Quota = quotaOf(contract.QuotaWindow{Name: "5h", Used: 100, Resets: later})
		}, state: "quota_exhausted", reason: "quota_window", recovers: later},
		{name: "half open", mutate: func(a *engine.AdminAccount) { a.Breaker = &breaker.Status{State: breaker.HalfOpen} }, state: "half_open", reason: "breaker"},
		{name: "breaker closed", mutate: func(a *engine.AdminAccount) { a.Breaker = &breaker.Status{State: breaker.Closed} }, state: "normal"},
		{name: "cooling rate limit", mutate: func(a *engine.AdminAccount) { a.CooldownUntil, a.CooldownReason = hour, "rate_limit" }, state: "cooling", reason: "rate_limit", recovers: hour},
		{name: "cooling source dead", mutate: func(a *engine.AdminAccount) { a.CooldownUntil, a.CooldownReason = hour, "source_dead" }, state: "cooling", reason: "source_dead", recovers: hour},
		{name: "cooling translation", mutate: func(a *engine.AdminAccount) { a.CooldownUntil, a.CooldownReason = hour, "translation" }, state: "cooling", reason: "translation", recovers: hour},
		{name: "cooling model unserved", mutate: func(a *engine.AdminAccount) { a.CooldownUntil, a.CooldownReason = hour, "model_unserved" }, state: "cooling", reason: "model_unserved", recovers: hour},
		{name: "cooling unknown word", mutate: func(a *engine.AdminAccount) { a.CooldownUntil, a.CooldownReason = hour, "test-only-new-word" }, state: "cooling", reason: "other", recovers: hour},
		{name: "cooling empty word", mutate: func(a *engine.AdminAccount) { a.CooldownUntil = hour }, state: "cooling", reason: "other", recovers: hour},
		{name: "cooling beats low balance", mutate: func(a *engine.AdminAccount) {
			a.CooldownUntil, a.CooldownReason, a.Quota = hour, "rate_limit", balanceOf("CNY", "1")
		}, matched: presetNamed("deepseek"), state: "cooling", reason: "rate_limit", recovers: hour, needPerson: true},
		{name: "low balance", mutate: func(a *engine.AdminAccount) { a.Quota = balanceOf("CNY", "99.99") }, matched: presetNamed("deepseek"), state: "low_balance", reason: "balance_low", needPerson: true},
		{name: "balance at threshold", mutate: func(a *engine.AdminAccount) { a.Quota = balanceOf("CNY", "100") }, matched: presetNamed("deepseek"), state: "normal"},
		{name: "other currency", mutate: func(a *engine.AdminAccount) { a.Quota = balanceOf("USD", "1") }, matched: presetNamed("deepseek"), state: "normal"},
		{name: "no preset no low balance", mutate: func(a *engine.AdminAccount) { a.Quota = balanceOf("CNY", "1") }, state: "normal"},
		{name: "preset without threshold", mutate: func(a *engine.AdminAccount) { a.Quota = balanceOf("CNY", "1") }, matched: presetNamed("openai"), state: "normal"},
		{name: "tight at 80", mutate: func(a *engine.AdminAccount) { a.Quota = quotaOf(contract.QuotaWindow{Name: "5h", Used: 80}) }, state: "quota_tight", reason: "quota_tight"},
		{name: "not tight below 80", mutate: func(a *engine.AdminAccount) { a.Quota = quotaOf(contract.QuotaWindow{Name: "5h", Used: 79.99}) }, state: "normal"},
		{name: "tight below full", mutate: func(a *engine.AdminAccount) { a.Quota = quotaOf(contract.QuotaWindow{Name: "5h", Used: 99.99}) }, state: "quota_tight", reason: "quota_tight"},
		{name: "balance window is not a quota window", mutate: func(a *engine.AdminAccount) {
			a.Quota = quotaOf(contract.QuotaWindow{Name: "balance", Used: 90})
		}, state: "normal"},
		{name: "low balance beats tight", mutate: func(a *engine.AdminAccount) {
			a.Quota = &contract.QuotaRecord{Windows: []contract.QuotaWindow{{Name: "5h", Used: 90}}, Balances: []contract.QuotaBalance{{Currency: "CNY", Total: "1"}}}
		}, matched: presetNamed("deepseek"), state: "low_balance", reason: "balance_low", needPerson: true},
		{name: "expired cooldown", mutate: func(a *engine.AdminAccount) { a.CooldownReason = "rate_limit" }, state: "normal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := stateAccount(tc.mutate)
			got := deriveState(a, tc.matched, stateNow)
			if got.State != tc.state || reasonOf(got) != tc.reason {
				t.Fatalf("state %s reason %q, want %s %q", got.State, reasonOf(got), tc.state, tc.reason)
			}
			if (got.Reason == nil) != (tc.reason == "") {
				t.Fatal("reason presence")
			}
			switch {
			case tc.recovers.IsZero() && got.RecoversAt != nil:
				t.Fatalf("recovers_at %v, want none", got.RecoversAt)
			case !tc.recovers.IsZero() && (got.RecoversAt == nil || !got.RecoversAt.Equal(tc.recovers)):
				t.Fatalf("recovers_at %v, want %v", got.RecoversAt, tc.recovers)
			}
			if got.NeedsPerson != tc.needPerson {
				t.Fatalf("needs_person %v, want %v", got.NeedsPerson, tc.needPerson)
			}
		})
	}
}

func TestDeriveStateDoesNotChangeTheInput(t *testing.T) {
	q := quotaOf(contract.QuotaWindow{Name: "5h", Used: 100, Resets: stateNow.Add(-time.Hour)})
	a := stateAccount(func(a *engine.AdminAccount) { a.Quota = q })
	got := deriveState(a, nil, stateNow)
	if q.Windows[0].Used != 100 || q.Windows[0].Resets.IsZero() {
		t.Fatal("input quota normalized in place")
	}
	if got.Quota == nil || got.Quota.Windows[0].Used != 0 || !got.Quota.Windows[0].Resets.IsZero() {
		t.Fatal("answer quota not normalized at the read time")
	}
}

func TestDeriveStateIsIndependentOfCallable(t *testing.T) {
	for _, callable := range []bool{true, false} {
		a := stateAccount(func(a *engine.AdminAccount) { a.Callable = callable })
		if got := deriveState(a, nil, stateNow); got.State != "normal" {
			t.Fatalf("callable %v changed the state to %s", callable, got.State)
		}
	}
}

func TestBalanceThresholdsUseExactDecimals(t *testing.T) {
	p := presetNamed("deepseek")
	for total, low := range map[string]bool{"99.999999999999999999": true, "100.000000000000000001": false, "100.0": false, "0.0000001": true} {
		a := stateAccount(func(a *engine.AdminAccount) { a.Quota = balanceOf("CNY", total) })
		if got := deriveState(a, p, stateNow).State == "low_balance"; got != low {
			t.Fatalf("total %s: low %v", total, got)
		}
	}
	for _, text := range []string{"", "x", "1e2", "1,5", " 1"} {
		a := stateAccount(func(a *engine.AdminAccount) { a.Quota = balanceOf("CNY", text) })
		if got := deriveState(a, p, stateNow); got.State != "normal" || got.NeedsPerson {
			t.Fatalf("unparsable total %q gave %s", text, got.State)
		}
	}
}

func TestDecimalTextIsBounded(t *testing.T) {
	longest := strings.Repeat("9", maxNumberText)
	for text, ok := range map[string]bool{
		longest:                          true,
		longest + "9":                    false,
		"-" + longest[:maxNumberText-1]:  true,
		"-" + longest:                    false,
		"1." + strings.Repeat("0", 1022): true,
		"1." + strings.Repeat("0", 1023): false,
		strings.Repeat("9", 1<<20):       false,
	} {
		if got, parsed := decimal(text); parsed != ok || (got != nil) != ok {
			t.Fatalf("%d-byte decimal: parsed %v, want %v", len(text), parsed, ok)
		}
	}
	a := stateAccount(func(a *engine.AdminAccount) { a.Quota = balanceOf("CNY", strings.Repeat("9", 1<<20)) })
	if got := deriveState(a, presetNamed("deepseek"), stateNow); got.State != "normal" || got.NeedsPerson {
		t.Fatalf("oversized total gave %s", got.State)
	}
}
