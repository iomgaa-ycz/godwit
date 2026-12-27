package account

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestAdminStatusProxySetIsTheAccountsOwnField(t *testing.T) {
	for proxy, want := range map[string]bool{"": false, "direct": true, "http://proxy.test:3128": true} {
		a := acct("a", "m")
		a.Proxy = proxy
		got, err := newTable(t, a).AdminStatusAt("a", t0)
		if err != nil || got.ProxySet != want {
			t.Fatalf("proxy %q: set %v err %v", proxy, got.ProxySet, err)
		}
	}
}

func TestAdminStatusAtRefusesUnknownAndTemplate(t *testing.T) {
	tb := newTable(t, acct("a", "m"), tmpl("template", "m"))
	if _, err := tb.AdminStatusAt("missing", t0); !errors.Is(err, ErrUnknownAccount) {
		t.Fatal(err)
	}
	if _, err := tb.AdminStatusAt("template", t0); !errors.Is(err, ErrTemplateAccount) {
		t.Fatal(err)
	}
	if _, err := tb.AdminStatusAt("a", t0); err != nil {
		t.Fatal(err)
	}
}

func TestAdminSettingsFields(t *testing.T) {
	a := withSettings(acct("a", "m"), `{"k":1}`)
	a.Weight, a.Priority = 0, -2
	a.Limits.MaxConcurrency, a.Limits.MaxRPM = 3, 7
	got, err := newTable(t, a).AdminStatusAt("a", t0)
	if err != nil {
		t.Fatal(err)
	}
	if got.Weight != 1 || got.Priority != -2 || got.Limits.MaxConcurrency != 3 || got.Limits.MaxRPM != 7 || string(got.Settings) != `{"k":1}` {
		t.Fatalf("%+v", got)
	}
	got.Settings[0] = 'x'
	again, _ := newTable(t, a).AdminStatusAt("a", t0)
	if string(again.Settings) != `{"k":1}` {
		t.Fatal("settings aliased")
	}
}

func TestServableAgreesWithCandidates(t *testing.T) {
	now := t0
	later := now.Add(time.Hour)
	setups := map[string]func(e *entry){
		"free":            func(*entry) {},
		"locked":          func(e *entry) { e.lockCredential() },
		"account cooling": func(e *entry) { e.until, e.reason = later, "rate_limit" },
		"account expired": func(e *entry) { e.until = now.Add(-time.Second) },
		"model cooling":   func(e *entry) { e.models["m1"], e.modelReasons["m1"] = later, "model_unserved" },
		"model expired":   func(e *entry) { e.models["m1"] = now.Add(-time.Second) },
		"window full":     func(e *entry) { e.quota = []contract.QuotaWindow{{Name: "5h", Used: 100}} },
		"balance full":    func(e *entry) { e.quota = []contract.QuotaWindow{{Name: "balance", Used: 100}} },
		"both":            func(e *entry) { e.until = later; e.models["m2"] = later.Add(time.Hour) },
	}
	for name, setup := range setups {
		tb := newTable(t, acct("a", "m1", "m2"))
		setup(tb.byID["a"])
		status, err := tb.AdminStatusAt("a", now)
		if err != nil {
			t.Fatal(err)
		}
		var viaCandidates []string
		for _, model := range []string{"m1", "m2"} {
			cands, _ := tb.Candidates(model, now, nil, nil)
			if len(cands) == 1 {
				viaCandidates = append(viaCandidates, model)
			}
		}
		servable := slices.Clone(status.Servable)
		slices.Sort(servable)
		if !slices.Equal(servable, viaCandidates) {
			t.Fatalf("%s: servable %v candidates %v", name, servable, viaCandidates)
		}
		if status.Servable == nil {
			t.Fatalf("%s: servable is nil", name)
		}
	}
}

func TestAdminCooldownReasonOnlyForAccountCooling(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	e := tb.byID["a"]
	e.until, e.reason = t0.Add(time.Hour), "quota"
	e.models["m"], e.modelReasons["m"] = t0.Add(time.Hour), "model_unserved"
	if got, _ := tb.AdminStatusAt("a", t0); got.CooldownReason != "quota" {
		t.Fatal(got.CooldownReason)
	}
	e.until = time.Time{}
	if got, _ := tb.AdminStatusAt("a", t0); got.CooldownReason != "" {
		t.Fatal(got.CooldownReason)
	}
	e.until = t0.Add(time.Hour)
	if got, _ := tb.AdminStatusAt("a", t0.Add(2*time.Hour)); got.CooldownReason != "" {
		t.Fatal("expired cooling reason reported")
	}
}

func TestAdminReadsDoNotMutateAndRunConcurrently(t *testing.T) {
	tb := newTable(t, acct("a", "m"), acct("b", "m"))
	e := tb.byID["a"]
	e.until, e.reason = t0.Add(time.Hour), "rate_limit"
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				if _, err := tb.AdminStatusAt("a", t0); err != nil {
					t.Error(err)
				}
				if len(tb.AdminStatusesAt(t0)) != 2 {
					t.Error("wrong count")
				}
				tb.Candidates("m", t0, nil, nil)
			}
		})
	}
	wg.Wait()
	if !e.until.Equal(t0.Add(time.Hour)) || e.reason != "rate_limit" {
		t.Fatal("reads changed account state")
	}
}
