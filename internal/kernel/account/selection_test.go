package account

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func withAliases(a Account, upstream map[string]string) Account {
	a.UpstreamNames = upstream
	return a
}

func TestNewRejectsBadUpstreamNames(t *testing.T) {
	for _, c := range []struct {
		name string
		a    Account
		want string
	}{
		{"for a model not served", withAliases(acct("a", "m"), map[string]string{"n": "up-n"}), `"a": upstream name for model "n", which it does not serve`},
		{"empty", withAliases(acct("a", "m"), map[string]string{"m": ""}), `"a": empty upstream name for model "m"`},
		{"two aliases of one upstream model", withAliases(acct("a", "m1", "m2"), map[string]string{"m1": "up", "m2": "up"}), `"a": models "m1" and "m2" are both "up" at the upstream`},
		{"an alias of another model's own name", withAliases(acct("a", "m1", "m2"), map[string]string{"m2": "m1"}), `"a": models "m1" and "m2" are both "m1" at the upstream`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := New([]Account{c.a})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("New: %v, want an error with %q", err, c.want)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error %q prints the credential", err)
			}
		})
	}

	newTable(t, withAliases(acct("a", "x", "y"), map[string]string{"x": "y", "y": "x"}))
}

func TestCandidateWeightAndPriority(t *testing.T) {
	a, b, c := acct("a", "m"), acct("b", "m"), acct("c", "m")
	b.Weight, b.Priority = 5, 2
	c.Weight, c.Priority = 1000, -3
	cands, _ := newTable(t, a, b, c).Candidates("m", t0, nil, nil)
	for i, want := range []struct{ weight, priority int }{{1, 0}, {5, 2}, {1000, -3}} {
		if got := cands[i]; got.Info.Weight != want.weight || got.Priority != want.priority {
			t.Errorf("candidate %s: weight %d, priority %d; want %d, %d", got.Account.ID, got.Info.Weight, got.Priority, want.weight, want.priority)
		}
	}
}

func TestApplyWeightAndPriorityAloneKeepTheAccount(t *testing.T) {
	for _, c := range []struct {
		name             string
		weight, priority int
	}{{"weight", 7, 0}, {"priority", 0, 4}, {"both", 3, -1}} {
		t.Run(c.name, func(t *testing.T) {
			tb := newTable(t, acct("a", "m"), acct("b", "m"))
			mustFail(t, tb, "a", "m", rateLimit(0), false, t0)
			pending(tb)

			next := acct("a", "m")
			next.Weight, next.Priority = c.weight, c.priority
			applyList(t, tb, next, acct("b", "m"))

			wantGens(t, tb, map[string]uint64{"a": 1, "b": 1})
			if pending(tb) {
				t.Error("a change of weight or priority told Changed")
			}
			wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", Until: t0.Add(time.Minute), RateLimit: true, RateCount: 1})
			cands, _ := tb.Candidates("m", t0.Add(time.Minute), nil, nil)
			if len(cands) != 2 || cands[0].Account.ID != "a" || cands[0].Info.Weight != max(c.weight, 1) || cands[0].Priority != c.priority || cands[0].Generation != 1 {
				t.Errorf("candidates %+v, want a with weight %d and priority %d at generation 1", cands, max(c.weight, 1), c.priority)
			}
			if got := tb.Accounts()[0]; got.Weight != c.weight || got.Priority != c.priority {
				t.Errorf("Accounts()[0] has weight %d, priority %d; want %d, %d (a reload starts from the list)", got.Weight, got.Priority, c.weight, c.priority)
			}
			if err := tb.Fail("a", gen1, "m", rateLimit(0), false, t0); err != nil {
				t.Errorf("Fail with the generation from before the change: %v", err)
			}
		})
	}
}

func TestApplyAliasChangeIsAChange(t *testing.T) {
	tb := newTable(t, withAliases(acct("a", "old", "moved", "same"), map[string]string{"old": "up-1", "moved": "up-2"}))
	mustFail(t, tb, "a", "old", sourceDead, true, t0)
	mustFail(t, tb, "a", "moved", sourceDead, true, t0)
	mustFail(t, tb, "a", "same", sourceDead, true, t0)
	pending(tb)

	applyList(t, tb, withAliases(acct("a", "new", "moved", "same"), map[string]string{"new": "up-1", "moved": "up-3"}))

	wantGens(t, tb, map[string]uint64{"a": 2})
	if !pending(tb) {
		t.Error("a change of alias did not tell Changed")
	}
	wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", Model: "same", UpstreamModel: "same", Until: t0.Add(30 * time.Minute)})
	wantAvailable(t, tb, "new", t0, "a")
	wantAvailable(t, tb, "moved", t0, "a")

	advise := func(upstream string) *contract.Failure {
		return &contract.Failure{Category: contract.Transient, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: upstream, Until: t0.Add(time.Hour)}}
	}
	if err := tb.Fail("a", genOf(tb, "a"), "moved", advise("up-2"), false, t0); !errors.Is(err, ErrUnknownModel) {
		t.Errorf("advice by the old upstream name: %v, want ErrUnknownModel", err)
	}
	wantAvailable(t, tb, "moved", t0, "a")
	mustFail(t, tb, "a", "moved", advise("up-3"), false, t0)
	wantAvailable(t, tb, "moved", t0)
	wantAvailable(t, tb, "new", t0, "a")

	applyList(t, tb, withAliases(acct("a", "new", "moved", "same"), map[string]string{"new": "up-9", "moved": "up-3"}))
	wantGens(t, tb, map[string]uint64{"a": 3})
	wantAvailable(t, tb, "moved", t0)

	applyList(t, tb, withAliases(acct("a", "new", "moved", "same"), map[string]string{"moved": "up-3"}))
	wantGens(t, tb, map[string]uint64{"a": 4})
}

func TestFixedUpstreamNameLiftsItsCooldown(t *testing.T) {
	tb := newTable(t, withAliases(acct("a", "m"), map[string]string{"m": "up-wrong"}))
	unserved := &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "up-wrong", Until: t0.Add(12 * time.Hour)}}
	mustFail(t, tb, "a", "m", unserved, false, t0)
	wantAvailable(t, tb, "m", t0)
	pending(tb)

	applyList(t, tb, withAliases(acct("a", "m"), map[string]string{"m": "up-right"}))

	wantAvailable(t, tb, "m", t0, "a")
	wantCooldowns(t, tb, t0)
	if !pending(tb) {
		t.Error("the change did not tell Changed, so the saved cooldown would stay")
	}
}

func TestUpstreamNamesAreCopied(t *testing.T) {
	in := withAliases(acct("a", "m"), map[string]string{"m": "up-1"})
	tb := newTable(t, in)
	in.UpstreamNames["m"] = "changed-by-the-caller"
	tb.Accounts()[0].UpstreamNames["m"] = "changed-by-a-reader"
	if got := tb.Accounts()[0].UpstreamNames["m"]; got != "up-1" {
		t.Fatalf("upstream name of m is %q, want up-1", got)
	}
	next := withAliases(acct("a", "m"), map[string]string{"m": "up-2"})
	applyList(t, tb, next)
	next.UpstreamNames["m"] = "changed-after-the-plan"
	if got := tb.Accounts()[0].UpstreamNames["m"]; got != "up-2" {
		t.Fatalf("upstream name of m is %q after the reload, want up-2", got)
	}
}

func TestAliasModelCooldown(t *testing.T) {
	tb := newTable(t,
		withAliases(acct("a", "fast", "other"), map[string]string{"fast": "vendor/fast-2"}),
		acct("b", "fast"))
	advice := &contract.Failure{Category: contract.Transient, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "vendor/fast-2", Until: t0.Add(time.Hour)}}
	mustFail(t, tb, "a", "fast", advice, false, t0)
	wantAvailable(t, tb, "fast", t0, "b")
	wantAvailable(t, tb, "other", t0, "a")
	wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", Model: "fast", UpstreamModel: "vendor/fast-2", Until: t0.Add(time.Hour)})

	tb = newTable(t, withAliases(acct("s", "x", "y"), map[string]string{"x": "y", "y": "x"}))
	mustFail(t, tb, "s", "x", &contract.Failure{Category: contract.Transient, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "x", Until: t0.Add(time.Hour)}}, false, t0)
	wantAvailable(t, tb, "x", t0, "s")
	wantAvailable(t, tb, "y", t0)
	tb = newTable(t, withAliases(acct("s", "x", "y"), map[string]string{"x": "y", "y": "x"}))
	mustFail(t, tb, "s", "x", sourceDead, true, t0)
	wantAvailable(t, tb, "x", t0)
	wantAvailable(t, tb, "y", t0, "s")

	tb = newTable(t, withAliases(acct("a", "fast"), map[string]string{"fast": "vendor/fast-2"}))
	err := tb.Fail("a", gen1, "fast", &contract.Failure{Category: contract.Transient, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "fast", Until: t0.Add(time.Hour)}}, false, t0)
	if !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("advice for the caller's name of an aliased model: %v, want ErrUnknownModel", err)
	}
	wantAvailable(t, tb, "fast", t0, "a")
}
