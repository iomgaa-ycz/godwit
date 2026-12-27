package account

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCandidatesEmptyAWindowPastItsReset(t *testing.T) {
	tb := newTable(t, acct("a", "m"))
	past := contract.QuotaWindow{Name: "5h", Used: 97, Resets: t0.Add(time.Hour), Span: 5 * time.Hour}
	ahead := contract.QuotaWindow{Name: "7d", Used: 40, Resets: t0.Add(48 * time.Hour), Span: 7 * 24 * time.Hour}
	unknown := contract.QuotaWindow{Name: "1d", Used: 60}
	sig := contract.QuotaSignal{Windows: []contract.QuotaWindow{past, ahead, unknown}, ObservedAt: t0, Complete: true}
	if err := tb.Quota("a", gen1, sig); err != nil {
		t.Fatal(err)
	}
	quotaAt := func(now time.Time) []contract.QuotaWindow {
		t.Helper()
		cands, _ := tb.Candidates("m", now, nil, nil)
		if len(cands) != 1 {
			t.Fatalf("candidates %v, want [a]", ids(cands))
		}
		return cands[0].Info.Quota
	}

	emptied := contract.QuotaWindow{Name: "5h", Used: 0, Span: 5 * time.Hour}
	for _, now := range []time.Time{t0.Add(time.Hour), t0.Add(3 * time.Hour)} {
		if got := quotaAt(now); !slices.Equal(got, []contract.QuotaWindow{emptied, ahead, unknown}) {
			t.Errorf("quota at %v: %+v, want the 5h window emptied and the others as they came", now.Sub(t0), got)
		}
	}

	if got := quotaAt(t0.Add(59 * time.Minute)); !slices.Equal(got, sig.Windows) {
		t.Errorf("quota before the reset: %+v, want %+v (the table must keep the reading)", got, sig.Windows)
	}
}

func TestUnusable(t *testing.T) {
	tb := newTable(t, acct("a", "m", "n"), acct("b", "m"), acct("c", "m"), acct("d", "m"), acct("e", "m"), acct("f", "m"))
	pushback := &contract.Failure{Category: contract.Transient, Pushback: true, Status: http.StatusTooManyRequests}

	mustFail(t, tb, "a", "m", pushback, false, t0)

	modelOnly := &contract.Failure{
		Category: contract.SourceDead,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: t0.Add(time.Minute)},
	}
	mustFail(t, tb, "b", "m", modelOnly, false, t0)

	mustFail(t, tb, "c", "m", &contract.Failure{
		Category: contract.SourceDead, Status: http.StatusUnauthorized,
		Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange},
	}, false, t0)

	applyList(t, tb, acct("a", "m", "n"), acct("b", "m"), acct("c", "m"), acct("d", "m"), withKey(acct("e", "m")))

	for _, c := range []struct {
		id, model string
		gen       uint64
		at        time.Duration
		want      string
	}{
		{"a", "m", gen1, 0, "cooling"},
		{"a", "n", gen1, 30 * time.Second, "cooling"},
		{"a", "m", gen1, time.Minute, ""},
		{"b", "m", gen1, 59 * time.Second, "model cooling"},
		{"b", "x", gen1, 0, "unserved"},
		{"b", "m", gen1, time.Minute, ""},
		{"c", "m", gen1, 24 * time.Hour, "locked"},
		{"d", "m", gen1, 0, ""},
		{"e", "m", gen1, 0, "changed"},
		{"e", "m", 2, 0, ""},
		{"f", "m", gen1, 0, "removed"},
	} {
		if got := tb.Unusable(c.id, c.gen, c.model, t0.Add(c.at)); got != c.want {
			t.Errorf("Unusable(%s, %d, %s) at %v: %q, want %q", c.id, c.gen, c.model, c.at, got, c.want)
		}
	}
}
