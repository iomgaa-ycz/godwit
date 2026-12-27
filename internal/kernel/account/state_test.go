package account

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	verA contract.CredentialVersion = "8ac405f0a022b024fff67698184b6aa58506dff8044c29b276c2f268737245aa"
	verB contract.CredentialVersion = "1a6bd443c4b2817b0edbe9fa511f5217f2d956b2b1fe520d87d9742183aa2849"
)

func bare(id string, models ...string) Account {
	return Account{ID: id, Adapter: "fake-adapter", Models: models}
}

func adviceOf(c contract.Cooldown) *contract.Failure {
	return &contract.Failure{Category: contract.SourceDead, Cooldown: &c}
}

var lockAdvice = adviceOf(contract.Cooldown{Scope: contract.CooldownUntilCredentialChange})

func wantCooldowns(t *testing.T, tb *Table, now time.Time, want ...contract.CooldownRecord) {
	t.Helper()
	if got := tb.Snapshot(now).Cooldowns; !slices.Equal(got, want) {
		t.Fatalf("cooldowns at t0+%v:\n got %+v\nwant %+v", now.Sub(t0), got, want)
	}
}

func pending(tb *Table) bool {
	select {
	case <-tb.Changed():
		return true
	default:
		return false
	}
}

func TestCredentialVersion(t *testing.T) {
	tb := newTable(t, acct("a", "m"), tmpl("t", "m"), bare("z", "m"))
	if got := tb.byID["a"].version; got != verA {
		t.Errorf("version of a = %q, want %q", got, verA)
	}
	for _, id := range []string{"t", "z"} {
		if got := tb.byID[id].version; got != "" {
			t.Errorf("version of %s, which has no credential, = %q, want empty", id, got)
		}
	}

	if got := string(tb.byID["a"].acct.Credential.Reveal()); got != secret {
		t.Errorf("credential after New = %q, want it unchanged", got)
	}
}

func TestLockAndAuthCooldownInSnapshot(t *testing.T) {
	t.Run("lock", func(t *testing.T) {
		tb := newTable(t, acct("a", "m"))
		mustFail(t, tb, "a", "m", lockAdvice, false, t0)
		wantAvailable(t, tb, "m", t0.Add(1000*time.Hour))
		wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", UntilCredentialChange: true, CredentialVersion: verA})
	})

	t.Run("rate limit, then lock: two records", func(t *testing.T) {
		tb := newTable(t, acct("a", "m"))
		mustFail(t, tb, "a", "m", rateLimit(0), false, t0)
		mustFail(t, tb, "a", "m", lockAdvice, false, t0)

		wantCooldowns(t, tb, t0,
			contract.CooldownRecord{AccountID: "a", UntilCredentialChange: true, CredentialVersion: verA},
			contract.CooldownRecord{AccountID: "a", Until: t0.Add(time.Minute)})
	})

	t.Run("authentication cooldown, then a longer rate limit", func(t *testing.T) {
		tb := newTable(t, acct("a", "m"))
		mustFail(t, tb, "a", "m", sourceDead, false, t0)
		auth := contract.CooldownRecord{AccountID: "a", Until: t0.Add(30 * time.Minute), AuthFailure: true, CredentialVersion: verA}
		wantCooldowns(t, tb, t0, auth)

		mustFail(t, tb, "a", "m", rateLimit(0), false, t0.Add(time.Minute))
		wantCooldowns(t, tb, t0, auth)

		mustFail(t, tb, "a", "m", rateLimit(2700*time.Second), false, t0.Add(time.Minute))
		wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", Until: t0.Add(46 * time.Minute), RateLimit: true, RateCount: 1})
	})

	longer := adviceOf(contract.Cooldown{Scope: contract.CooldownAccount, Until: t0.Add(10 * time.Minute)})

	t.Run("authentication cooldown, then a longer advice", func(t *testing.T) {
		tb := newTable(t, acct("a", "m"))
		mustFail(t, tb, "a", "m", sourceDead, false, t0)
		mustFail(t, tb, "a", "m", adviceOf(contract.Cooldown{Scope: contract.CooldownAccount, Until: t0.Add(2 * time.Hour)}), false, t0.Add(time.Minute))
		wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", Until: t0.Add(2 * time.Hour)})
	})

	t.Run("rate limit, then a longer advice: the next rate limit counts from 1", func(t *testing.T) {
		tb := newTable(t, acct("a", "m"))
		mustFail(t, tb, "a", "m", rateLimit(0), false, t0)
		mustFail(t, tb, "a", "m", rateLimit(0), false, t0.Add(time.Minute))
		wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", Until: t0.Add(3 * time.Minute), RateLimit: true, RateCount: 2})

		mustFail(t, tb, "a", "m", longer, false, t0.Add(time.Minute))
		wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", Until: t0.Add(10 * time.Minute)})

		end := t0.Add(10 * time.Minute)
		mustFail(t, tb, "a", "m", rateLimit(0), false, end)
		wantCooledFor(t, tb, "m", end, time.Minute)
		wantCooldowns(t, tb, end, contract.CooldownRecord{AccountID: "a", Until: end.Add(time.Minute), RateLimit: true, RateCount: 1})
	})
}

func TestLockHoldsOnlyAtItsVersion(t *testing.T) {
	tb := newTable(t, acct("a", "m"), bare("y", "m"), bare("z", "m"))
	mustFail(t, tb, "z", "m", lockAdvice, false, t0)
	mustFail(t, tb, "a", "m", lockAdvice, false, t0)
	wantAvailable(t, tb, "m", t0.Add(1000*time.Hour), "y")
	tb.byID["a"].version = verB
	wantAvailable(t, tb, "m", t0.Add(1000*time.Hour), "a", "y")
}

func TestSnapshotContents(t *testing.T) {
	now := t0.Add(time.Hour)
	tb := newTable(t, acct("a", "m", "m2"), acct("b", "m"), bare("z", "m"), tmpl("t", "m"))
	mustFail(t, tb, "a", "m", adviceOf(contract.Cooldown{Scope: contract.CooldownModel, Model: "m", Until: t0.Add(10 * time.Minute)}), false, t0)
	mustFail(t, tb, "a", "m", adviceOf(contract.Cooldown{Scope: contract.CooldownModel, Model: "m2", Until: t0.Add(90 * time.Minute)}), false, t0)
	mustFail(t, tb, "b", "m", adviceOf(contract.Cooldown{Scope: contract.CooldownAccount, Until: t0.Add(10 * time.Minute)}), false, t0)
	mustFail(t, tb, "z", "m", lockAdvice, false, t0)
	wantAvailable(t, tb, "m", t0)

	win := []contract.QuotaWindow{{Name: "5h", Used: 10, Span: 5 * time.Hour}}
	if err := tb.Quota("a", gen1, contract.QuotaSignal{Windows: win, ObservedAt: t0, Complete: true}); err != nil {
		t.Fatal(err)
	}

	tpl := tb.byID["t"]
	tpl.until, tpl.version, tpl.hasLock, tpl.lockVer, tpl.quota, tpl.quotaAt = t0.Add(2*time.Hour), verA, true, verA, win, t0

	got := tb.Snapshot(now)
	want := contract.State{
		Cooldowns: []contract.CooldownRecord{{AccountID: "a", Model: "m2", UpstreamModel: "m2", Until: t0.Add(90 * time.Minute)}},

		Quotas: []contract.QuotaRecord{{AccountID: "a", Windows: win, ObservedAt: t0}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot:\n got %+v\nwant %+v", got, want)
	}
	got.Quotas[0].Windows[0].Used = 99
	if q := tb.Snapshot(now).Quotas[0].Windows[0].Used; q != 10 {
		t.Errorf("a snapshot shares its windows with the table: Used = %v", q)
	}
}

func affinity(session string, at time.Time) contract.AffinityRecord {
	return contract.AffinityRecord{Session: session, AccountID: "a", Model: "m", Turn: 2, CacheRead: 2048, At: at}
}

func TestSnapshotSessions(t *testing.T) {
	var s contract.State
	for i := range 600 {
		j := i * 7 % 600
		s.Affinities = append(s.Affinities, affinity(fmt.Sprintf("s%d", j), t0.Add(time.Duration(j)*time.Minute)))
	}
	tb := newTable(t, acct("a", "m"))
	if res := tb.Restore(s, t0.Add(10*time.Hour)); res.Placed != 600 || len(res.Skipped) != 0 {
		t.Fatalf("Restore = %+v, want 600 placed", res)
	}

	got := tb.Snapshot(t0.Add(24*time.Hour + 50*time.Minute)).Affinities
	if len(got) != 512 {
		t.Fatalf("%d sessions, want 512", len(got))
	}
	for i, a := range got {
		if want := t0.Add(time.Duration(599-i) * time.Minute); !a.At.Equal(want) {
			t.Fatalf("session %d is from t0+%v, want t0+%v", i, a.At.Sub(t0), want.Sub(t0))
		}
	}

	got = tb.Snapshot(t0.Add(24*time.Hour + 599*time.Minute)).Affinities
	if len(got) != 1 || !got[0].At.Equal(t0.Add(599*time.Minute)) {
		t.Errorf("sessions %v, want only the one exactly 24 hours old", got)
	}
}

func TestSnapshotAndRestoreEdges(t *testing.T) {
	t.Run("a cooldown that ends exactly now is over", func(t *testing.T) {
		tb := newTable(t, acct("a", "m", "m2"))
		end := t0.Add(10 * time.Minute)
		mustFail(t, tb, "a", "m", adviceOf(contract.Cooldown{Scope: contract.CooldownAccount, Until: end}), false, t0)
		mustFail(t, tb, "a", "m", adviceOf(contract.Cooldown{Scope: contract.CooldownModel, Model: "m2", Until: end}), false, t0)
		if got := tb.Snapshot(end.Add(-time.Nanosecond)).Cooldowns; len(got) != 2 {
			t.Errorf("a nanosecond before the end: %+v, want the account-level and the model-level cooldown", got)
		}
		if got := tb.Snapshot(end).Cooldowns; len(got) != 0 {
			t.Errorf("exactly at the end: %+v, want none", got)
		}
	})

	t.Run("a session exactly 24 hours old is kept, a nanosecond more is not", func(t *testing.T) {
		tb := newTable(t, acct("a", "m"))
		now := t0.Add(24 * time.Hour)
		res := tb.Restore(contract.State{Affinities: []contract.AffinityRecord{affinity("edge", t0), affinity("over", t0.Add(-time.Nanosecond))}}, now)
		if want := map[SkipReason]int{SkipAffinityExpired: 1}; res.Placed != 1 || !maps.Equal(res.Skipped, want) {
			t.Errorf("Restore = placed %d skipped %v, want placed 1 skipped %v", res.Placed, res.Skipped, want)
		}
		if got := tb.Snapshot(now).Affinities; len(got) != 1 || got[0].Session != "edge" {
			t.Errorf("Snapshot at 24 hours = %+v, want the one exactly 24 hours old", got)
		}
		if got := tb.Snapshot(now.Add(time.Nanosecond)).Affinities; len(got) != 0 {
			t.Errorf("Snapshot a nanosecond later = %+v, want none", got)
		}
	})

	t.Run("sessions of the same time keep their order", func(t *testing.T) {
		var s contract.State
		for i := range 600 {
			s.Affinities = append(s.Affinities, affinity(fmt.Sprintf("s%d", i), t0))
		}
		tb := newTable(t, acct("a", "m"))
		tb.Restore(s, t0.Add(time.Hour))
		got := tb.Snapshot(t0.Add(2 * time.Hour)).Affinities
		if len(got) != 512 {
			t.Fatalf("%d sessions, want 512", len(got))
		}
		for i, a := range got {
			if want := fmt.Sprintf("s%d", i); a.Session != want {
				t.Fatalf("session %d is %s, want %s", i, a.Session, want)
			}
		}
	})

	t.Run("sessions of three times, mixed, keep their order within each", func(t *testing.T) {
		var s contract.State
		for i := range 600 {
			s.Affinities = append(s.Affinities, affinity(fmt.Sprintf("s%d", i), t0.Add(time.Duration(i%3)*time.Minute)))
		}
		var want []string
		for _, minute := range []int{2, 1, 0} {
			for i := minute; i < 600; i += 3 {
				want = append(want, fmt.Sprintf("s%d", i))
			}
		}
		want = want[:512]
		tb := newTable(t, acct("a", "m"))
		tb.Restore(s, t0.Add(time.Hour))
		var got []string
		for _, a := range tb.Snapshot(t0.Add(2 * time.Hour)).Affinities {
			got = append(got, a.Session)
		}
		if !slices.Equal(got, want) {
			t.Errorf("sessions differ from the expected order; first 8 got %v want %v", got[:8], want[:8])
		}
	})
}

func TestRestoreCooldownAfterTheUpstreamNameChangedWhileStopped(t *testing.T) {
	before := newTable(t, withAliases(acct("a", "m"), map[string]string{"m": "up-wrong"}))
	advice := &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownModel, Model: "up-wrong", Until: t0.Add(12 * time.Hour)}}
	mustFail(t, before, "a", "m", advice, false, t0)
	wantAvailable(t, before, "m", t0)
	saved := before.Snapshot(t0)
	want := []contract.CooldownRecord{{AccountID: "a", Model: "m", UpstreamModel: "up-wrong", Until: t0.Add(12 * time.Hour)}}
	if !slices.Equal(saved.Cooldowns, want) {
		t.Fatalf("saved cooldowns = %+v, want %+v", saved.Cooldowns, want)
	}

	after := newTable(t, withAliases(acct("a", "m"), map[string]string{"m": "up-right"}))
	res := after.Restore(saved, t0)
	if res.Placed != 0 || !maps.Equal(res.Skipped, map[SkipReason]int{SkipCooldownUpstreamModel: 1}) {
		t.Errorf("Restore = %+v, want the changed upstream model's cooldown skipped", res)
	}
	wantAvailable(t, after, "m", t0, "a")
}

func TestRestoreCooldownMatchesTheCurrentUpstreamMapping(t *testing.T) {
	cases := []struct {
		name          string
		before, after Account
		model         string
		wantUpstream  string
		wantSkip      SkipReason
	}{
		{name: "ordinary model", before: acct("a", "m"), after: acct("a", "m"), model: "m", wantUpstream: "m"},
		{name: "alias unchanged", before: withAliases(acct("a", "m"), map[string]string{"m": "up-1"}), after: withAliases(acct("a", "m"), map[string]string{"m": "up-1"}), model: "m", wantUpstream: "up-1"},
		{name: "alias changed", before: withAliases(acct("a", "m"), map[string]string{"m": "up-1"}), after: withAliases(acct("a", "m"), map[string]string{"m": "up-2"}), model: "m", wantUpstream: "up-1", wantSkip: SkipCooldownUpstreamModel},
		{name: "ordinary becomes alias", before: acct("a", "m"), after: withAliases(acct("a", "m"), map[string]string{"m": "up-1"}), model: "m", wantUpstream: "m", wantSkip: SkipCooldownUpstreamModel},
		{name: "alias becomes ordinary", before: withAliases(acct("a", "m"), map[string]string{"m": "up-1"}), after: acct("a", "m"), model: "m", wantUpstream: "up-1", wantSkip: SkipCooldownUpstreamModel},
		{name: "crossed mappings x", before: withAliases(acct("a", "x", "y"), map[string]string{"x": "up-1", "y": "up-2"}), after: withAliases(acct("a", "x", "y"), map[string]string{"x": "up-2", "y": "up-1"}), model: "x", wantUpstream: "up-1", wantSkip: SkipCooldownUpstreamModel},
		{name: "crossed mappings y", before: withAliases(acct("a", "x", "y"), map[string]string{"x": "up-1", "y": "up-2"}), after: withAliases(acct("a", "x", "y"), map[string]string{"x": "up-2", "y": "up-1"}), model: "y", wantUpstream: "up-2", wantSkip: SkipCooldownUpstreamModel},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := newTable(t, c.before)
			mustFail(t, before, "a", c.model, sourceDead, true, t0)
			saved := before.Snapshot(t0)
			if len(saved.Cooldowns) != 1 || saved.Cooldowns[0].UpstreamModel != c.wantUpstream {
				t.Fatalf("saved cooldown = %+v, want the current upstream identity", saved.Cooldowns)
			}

			after := newTable(t, c.after)
			res := after.Restore(saved, t0)
			if c.wantSkip != "" {
				if res.Placed != 0 || !maps.Equal(res.Skipped, map[SkipReason]int{c.wantSkip: 1}) {
					t.Fatalf("Restore = %+v, want one %s", res, c.wantSkip)
				}
				wantAvailable(t, after, c.model, t0, "a")
				return
			}
			if res.Placed != 1 || len(res.Skipped) != 0 {
				t.Fatalf("Restore = %+v, want the unchanged cooldown restored", res)
			}
			wantCooledFor(t, after, c.model, t0, 30*time.Minute)
			if got := after.Snapshot(t0); !reflect.DeepEqual(got, saved) {
				t.Errorf("Snapshot after Restore = %+v, want %+v", got, saved)
			}
		})
	}

	t.Run("another model stays while this one's mapping changed", func(t *testing.T) {
		before := newTable(t, withAliases(acct("a", "m", "other"), map[string]string{"m": "up-1"}))
		mustFail(t, before, "a", "m", sourceDead, true, t0)
		mustFail(t, before, "a", "other", sourceDead, true, t0)
		saved := before.Snapshot(t0)
		after := newTable(t, withAliases(acct("a", "m", "other"), map[string]string{"m": "up-2"}))
		res := after.Restore(saved, t0)
		if res.Placed != 1 || !maps.Equal(res.Skipped, map[SkipReason]int{SkipCooldownUpstreamModel: 1}) {
			t.Fatalf("Restore = %+v, want only other placed", res)
		}
		wantAvailable(t, after, "m", t0, "a")
		wantCooledFor(t, after, "other", t0, 30*time.Minute)
	})

	t.Run("caller name removed but upstream still served under a new alias", func(t *testing.T) {
		before := newTable(t, withAliases(acct("a", "old"), map[string]string{"old": "up-1"}))
		mustFail(t, before, "a", "old", sourceDead, true, t0)
		after := newTable(t, withAliases(acct("a", "new"), map[string]string{"new": "up-1"}))
		res := after.Restore(before.Snapshot(t0), t0)
		if res.Placed != 0 || !maps.Equal(res.Skipped, map[SkipReason]int{SkipCooldownModel: 1}) {
			t.Fatalf("Restore = %+v, want the removed caller name skipped before comparing mappings", res)
		}
		wantAvailable(t, after, "new", t0, "a")
	})
}

func TestRestoreAliasChangeKeepsAccountCooldownState(t *testing.T) {
	cases := []struct {
		name    string
		failure *contract.Failure
		want    contract.CooldownRecord
	}{
		{"account", adviceOf(contract.Cooldown{Scope: contract.CooldownAccount, Until: t0.Add(10 * time.Minute)}), contract.CooldownRecord{AccountID: "a", Until: t0.Add(10 * time.Minute)}},
		{"authentication", sourceDead, contract.CooldownRecord{AccountID: "a", Until: t0.Add(30 * time.Minute), AuthFailure: true, CredentialVersion: verA}},
		{"rate", rateLimit(0), contract.CooldownRecord{AccountID: "a", Until: t0.Add(3 * time.Minute), RateLimit: true, RateCount: 2}},
		{"credential lock", lockAdvice, contract.CooldownRecord{AccountID: "a", UntilCredentialChange: true, CredentialVersion: verA}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := newTable(t, withAliases(acct("a", "m", "other"), map[string]string{"m": "up-old"}))
			mustFail(t, before, "a", "m", adviceOf(contract.Cooldown{Scope: contract.CooldownModel, Model: "up-old", Until: t0.Add(time.Hour)}), false, t0)
			mustFail(t, before, "a", "other", adviceOf(contract.Cooldown{Scope: contract.CooldownModel, Model: "other", Until: t0.Add(2 * time.Hour)}), false, t0)
			mustFail(t, before, "a", "m", c.failure, false, t0)
			if c.want.RateLimit {
				mustFail(t, before, "a", "m", c.failure, false, t0.Add(time.Minute))
			}
			now := t0.Add(time.Minute)
			after := newTable(t, withAliases(acct("a", "m", "other"), map[string]string{"m": "up-new"}))
			res := after.Restore(before.Snapshot(now), now)
			if res.Placed != 2 || !maps.Equal(res.Skipped, map[SkipReason]int{SkipCooldownUpstreamModel: 1}) {
				t.Fatalf("Restore = %+v, want account and other model restored, changed mapping skipped", res)
			}
			wantCooldowns(t, after, now, c.want, contract.CooldownRecord{AccountID: "a", Model: "other", UpstreamModel: "other", Until: t0.Add(2 * time.Hour)})
			wantAvailable(t, after, "m", now)
			if c.want.UntilCredentialChange {
				wantAvailable(t, after, "m", t0.Add(24*time.Hour))
				return
			}
			wantAvailable(t, after, "m", c.want.Until, "a")
			wantCooledFor(t, after, "other", c.want.Until, t0.Add(2*time.Hour).Sub(c.want.Until))
			if c.want.RateLimit {

				mustFail(t, after, "a", "m", rateLimit(0), false, c.want.Until)
				wantCooledFor(t, after, "m", c.want.Until, 4*time.Minute)
			}
		})
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	now := t0.Add(time.Minute)
	mk := func() *Table {
		return newTable(t, acct("a", "m", "m2"), acct("b", "m"), acct("c", "m"), bare("d", "m"))
	}
	from := mk()
	mustFail(t, from, "a", "m", rateLimit(0), false, t0)
	mustFail(t, from, "a", "m", rateLimit(0), false, t0.Add(time.Minute))
	mustFail(t, from, "a", "m2", sourceDead, true, t0)
	mustFail(t, from, "b", "m", lockAdvice, false, t0)
	mustFail(t, from, "c", "m", sourceDead, false, t0)
	mustFail(t, from, "d", "m", sourceDead, false, t0)
	if err := from.Quota("a", gen1, contract.QuotaSignal{Windows: []contract.QuotaWindow{{Name: "7d", Used: 3, Resets: t0.Add(time.Hour)}}, ObservedAt: t0}); err != nil {
		t.Fatal(err)
	}
	from.Restore(contract.State{Affinities: []contract.AffinityRecord{affinity("s", t0)}}, now)
	saved := from.Snapshot(now)
	if len(saved.Cooldowns) != 5 {
		t.Fatalf("setup: %d cooldown records, want 5: %+v", len(saved.Cooldowns), saved.Cooldowns)
	}

	to := mk()
	if res := to.Restore(saved, now); res.Placed != 7 || len(res.Skipped) != 0 {
		t.Fatalf("Restore = %+v, want 7 placed and nothing skipped", res)
	}
	if got := to.Snapshot(now); !reflect.DeepEqual(got, saved) {
		t.Errorf("after the round trip:\n got %+v\nwant %+v", got, saved)
	}

	wantAvailable(t, to, "m", t0.Add(40*time.Minute), "a", "c", "d")
}

func TestRestoreCooldownRules(t *testing.T) {
	now := t0.Add(time.Hour)
	in := now.Add(time.Hour)
	cases := []struct {
		name    string
		recs    []contract.CooldownRecord
		placed  int
		skipped map[SkipReason]int

		avail []string
	}{
		{"no account ID", []contract.CooldownRecord{{Until: in}}, 0, map[SkipReason]int{SkipCooldownNoAccountID: 1}, []string{"a", "z"}},
		{"unknown account", []contract.CooldownRecord{{AccountID: "ghost", Until: in}}, 0, map[SkipReason]int{SkipCooldownUnknownAccount: 1}, []string{"a", "z"}},
		{"template account", []contract.CooldownRecord{{AccountID: "t", Until: in}}, 0, map[SkipReason]int{SkipCooldownTemplate: 1}, []string{"a", "z"}},
		{"expired, account and model", []contract.CooldownRecord{{AccountID: "a", Until: now}, {AccountID: "a", Model: "m", Until: now.Add(-time.Second)}}, 0, map[SkipReason]int{SkipCooldownExpired: 2}, []string{"a", "z"}},
		{"lock of a zero credential", []contract.CooldownRecord{{AccountID: "z", UntilCredentialChange: true}}, 0, map[SkipReason]int{SkipCooldownCredential: 1}, []string{"a", "z"}},
		{"lock at another credential", []contract.CooldownRecord{{AccountID: "a", UntilCredentialChange: true, CredentialVersion: verB}}, 0, map[SkipReason]int{SkipCooldownCredential: 1}, []string{"a", "z"}},
		{"authentication cooldown at another credential", []contract.CooldownRecord{{AccountID: "a", Until: in, AuthFailure: true, CredentialVersion: verB}}, 0, map[SkipReason]int{SkipCooldownCredential: 1}, []string{"a", "z"}},
		{"model not served", []contract.CooldownRecord{{AccountID: "a", Model: "nope", Until: in}}, 0, map[SkipReason]int{SkipCooldownModel: 1}, []string{"a", "z"}},
		{"model no longer served still uses the existing reason", []contract.CooldownRecord{{AccountID: "a", Model: "nope", UpstreamModel: "up-nope", Until: in}}, 0, map[SkipReason]int{SkipCooldownModel: 1}, []string{"a", "z"}},
		{"model without its upstream name", []contract.CooldownRecord{{AccountID: "a", Model: "m", Until: in}}, 0, map[SkipReason]int{SkipCooldownInvalid: 1}, []string{"a", "z"}},
		{"account with an upstream name", []contract.CooldownRecord{{AccountID: "a", UpstreamModel: "m", Until: in}}, 0, map[SkipReason]int{SkipCooldownInvalid: 1}, []string{"a", "z"}},
		{"another upstream model", []contract.CooldownRecord{{AccountID: "a", Model: "m", UpstreamModel: "up-old", Until: in}}, 0, map[SkipReason]int{SkipCooldownUpstreamModel: 1}, []string{"a", "z"}},
		{
			"three reasons at once",
			[]contract.CooldownRecord{{Until: in}, {AccountID: "t", Until: in}, {AccountID: "ghost", Until: in}, {AccountID: "t", Until: in}},
			0,
			map[SkipReason]int{SkipCooldownNoAccountID: 1, SkipCooldownTemplate: 2, SkipCooldownUnknownAccount: 1},
			[]string{"a", "z"},
		},

		{"lock at this credential", []contract.CooldownRecord{{AccountID: "a", UntilCredentialChange: true, CredentialVersion: verA}}, 1, map[SkipReason]int{}, []string{"z"}},
		{"authentication cooldown at this credential", []contract.CooldownRecord{{AccountID: "a", Until: in, AuthFailure: true, CredentialVersion: verA}}, 1, map[SkipReason]int{}, []string{"z"}},
		{"authentication cooldown of a zero credential", []contract.CooldownRecord{{AccountID: "z", Until: in, AuthFailure: true}}, 1, map[SkipReason]int{}, []string{"a"}},
		{"account level and model level", []contract.CooldownRecord{{AccountID: "z", Until: in}, {AccountID: "a", Model: "m", UpstreamModel: "m", Until: in}}, 2, map[SkipReason]int{}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tb := newTable(t, acct("a", "m", "m2"), bare("z", "m"), tmpl("t", "m"))
			res := tb.Restore(contract.State{Cooldowns: c.recs}, now)
			if res.Placed != c.placed || !maps.Equal(res.Skipped, c.skipped) {
				t.Errorf("Restore = placed %d skipped %v, want placed %d skipped %v", res.Placed, res.Skipped, c.placed, c.skipped)
			}
			wantAvailable(t, tb, "m", now, c.avail...)
		})
	}

	t.Run("a model-level record cools only its model", func(t *testing.T) {
		tb := newTable(t, acct("a", "m", "m2"))
		tb.Restore(contract.State{Cooldowns: []contract.CooldownRecord{{AccountID: "a", Model: "m", UpstreamModel: "m", Until: in}}}, now)
		wantCooledFor(t, tb, "m", now, time.Hour)
		wantAvailable(t, tb, "m2", now, "a")
	})

	t.Run("a restored cooldown does not shorten a longer one", func(t *testing.T) {
		tb := newTable(t, acct("a", "m"))
		mustFail(t, tb, "a", "m", adviceOf(contract.Cooldown{Scope: contract.CooldownAccount, Until: now.Add(3 * time.Hour)}), false, now)
		res := tb.Restore(contract.State{Cooldowns: []contract.CooldownRecord{{AccountID: "a", Until: in}}}, now)
		if res.Placed != 1 {
			t.Errorf("Placed = %d, want 1", res.Placed)
		}
		wantCooledFor(t, tb, "m", now, 3*time.Hour)
	})
}

func TestRestoreRateCount(t *testing.T) {
	now := t0.Add(time.Hour)
	tb := newTable(t, acct("a", "m"))
	res := tb.Restore(contract.State{Cooldowns: []contract.CooldownRecord{{AccountID: "a", Until: now.Add(time.Minute), RateLimit: true, RateCount: 3}}}, now)
	if res.Placed != 1 {
		t.Fatalf("Placed = %d, want 1", res.Placed)
	}
	mustFail(t, tb, "a", "m", rateLimit(0), false, now)
	wantCooledFor(t, tb, "m", now, 4*time.Minute)
	end := now.Add(4 * time.Minute)
	mustFail(t, tb, "a", "m", rateLimit(0), false, end)
	wantCooledFor(t, tb, "m", end, 8*time.Minute)
}

func TestRestoreQuotaAndSessions(t *testing.T) {
	now := t0.Add(48 * time.Hour)
	tb := newTable(t, acct("a", "m"), tmpl("t", "m"))
	good := contract.QuotaRecord{AccountID: "a", Windows: []contract.QuotaWindow{{Name: "5h", Used: 40}}, ObservedAt: t0}
	res := tb.Restore(contract.State{
		Quotas: []contract.QuotaRecord{
			good,
			{AccountID: "a", Windows: []contract.QuotaWindow{{Name: "7d", Used: -1}}, ObservedAt: now},
			{AccountID: "a", Windows: good.Windows},
			{AccountID: "ghost", Windows: good.Windows, ObservedAt: t0},
			{AccountID: "t", Windows: good.Windows, ObservedAt: t0},
		},
		Affinities: []contract.AffinityRecord{
			affinity("fresh", now.Add(-time.Hour)),
			affinity("old", now.Add(-24*time.Hour-time.Nanosecond)),
			{Session: "no-account", At: now},
			{AccountID: "a", At: now},
			{Session: "gone", AccountID: "removed", At: now.Add(-time.Minute)},
		},
	}, now)
	want := map[SkipReason]int{SkipQuotaInvalid: 1, SkipQuotaNotObserved: 1, SkipQuotaUnknownAccount: 1, SkipQuotaTemplate: 1, SkipAffinityExpired: 1, SkipAffinityIncomplete: 2}
	if res.Placed != 3 || !maps.Equal(res.Skipped, want) {
		t.Errorf("Restore = placed %d skipped %v, want placed 3 skipped %v", res.Placed, res.Skipped, want)
	}
	cands, _ := tb.Candidates("m", now, nil, nil)
	if len(cands) != 1 || !slices.Equal(cands[0].Info.Quota, good.Windows) {
		t.Errorf("candidates %+v, want a with the restored window", cands)
	}
	var sessions []string
	for _, a := range tb.Snapshot(now).Affinities {
		sessions = append(sessions, a.Session)
	}
	if want := []string{"gone", "fresh"}; !slices.Equal(sessions, want) {
		t.Errorf("sessions %v, want %v: the one for the removed account stays, newest first", sessions, want)
	}
}

func restoreOneCooldown(tb *Table, c contract.CooldownRecord) {
	tb.Restore(contract.State{Cooldowns: []contract.CooldownRecord{c}}, t0)
}

func restoreOneQuota(tb *Table, at time.Time, used float64) {
	tb.Restore(contract.State{Quotas: []contract.QuotaRecord{{AccountID: "a", Windows: []contract.QuotaWindow{{Name: "5h", Used: used}}, ObservedAt: at}}}, t0)
}

func TestChangeNotice(t *testing.T) {
	tb := newTable(t, acct("a", "m", "m2"), acct("b", "m"))
	sig := func(at time.Time, used float64) contract.QuotaSignal {
		return contract.QuotaSignal{Windows: []contract.QuotaWindow{{Name: "5h", Used: used}}, ObservedAt: at, Complete: true}
	}
	steps := []struct {
		name string
		do   func()
		want bool
	}{
		{"a rate limit", func() { mustFail(t, tb, "a", "m", rateLimit(0), false, t0) }, true},
		{"the same rate limit again", func() { mustFail(t, tb, "a", "m", rateLimit(0), false, t0) }, false},
		{"unreached", func() {
			mustFail(t, tb, "a", "m", &contract.Failure{Category: contract.Transient, Unreached: true}, false, t0)
		}, false},
		{"skip adapter", func() {
			mustFail(t, tb, "a", "m", &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true}, false, t0)
		}, false},
		{"no cooldown at all", func() { mustFail(t, tb, "a", "m", &contract.Failure{Category: contract.Transient}, false, t0) }, false},
		{"advice that is over", func() {
			mustFail(t, tb, "a", "m", adviceOf(contract.Cooldown{Scope: contract.CooldownAccount, Until: t0.Add(-time.Second)}), false, t0)
		}, false},
		{"a model-level cooldown", func() { mustFail(t, tb, "a", "m", sourceDead, true, t0) }, true},
		{"the same again", func() { mustFail(t, tb, "a", "m", sourceDead, true, t0) }, false},
		{"a lock", func() { mustFail(t, tb, "a", "m", lockAdvice, false, t0) }, true},
		{"the same lock again", func() { mustFail(t, tb, "a", "m", lockAdvice, false, t0) }, false},
		{"a quota", func() {
			if err := tb.Quota("a", gen1, sig(t0, 1)); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"an older quota, which changes nothing", func() {
			if err := tb.Quota("a", gen1, sig(t0.Add(-time.Second), 2)); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"a quota that is refused", func() {
			if err := tb.Quota("a", gen1, sig(time.Time{}, 3)); err == nil {
				t.Fatal("Quota with no ObservedAt: want an error")
			}
		}, false},
		{"restoring nothing new", func() {
			tb.Restore(contract.State{Cooldowns: []contract.CooldownRecord{{AccountID: "a", Until: t0.Add(time.Second)}, {AccountID: "ghost"}}}, t0)
		}, false},
		{"restoring a session", func() { tb.Restore(contract.State{Affinities: []contract.AffinityRecord{affinity("s", t0)}}, t0) }, true},
		{"restoring a model-level cooldown", func() {
			restoreOneCooldown(tb, contract.CooldownRecord{AccountID: "a", Model: "m2", UpstreamModel: "m2", Until: t0.Add(time.Hour)})
		}, true},
		{"the same one again", func() {
			restoreOneCooldown(tb, contract.CooldownRecord{AccountID: "a", Model: "m2", UpstreamModel: "m2", Until: t0.Add(time.Hour)})
		}, false},
		{"restoring an account-level cooldown", func() { restoreOneCooldown(tb, contract.CooldownRecord{AccountID: "a", Until: t0.Add(2 * time.Hour)}) }, true},
		{"the same one again, account level", func() { restoreOneCooldown(tb, contract.CooldownRecord{AccountID: "a", Until: t0.Add(2 * time.Hour)}) }, false},
		{"restoring a lock", func() {
			restoreOneCooldown(tb, contract.CooldownRecord{AccountID: "b", UntilCredentialChange: true, CredentialVersion: verA})
		}, true},
		{"the same lock again", func() {
			restoreOneCooldown(tb, contract.CooldownRecord{AccountID: "b", UntilCredentialChange: true, CredentialVersion: verA})
		}, false},
		{"restoring a quota", func() { restoreOneQuota(tb, t0.Add(time.Minute), 5) }, true},
		{"the same quota again", func() { restoreOneQuota(tb, t0.Add(time.Minute), 5) }, false},
	}
	for _, s := range steps {
		pending(tb)
		s.do()
		if got := pending(tb); got != s.want {
			t.Errorf("%s: notice = %v, want %v", s.name, got, s.want)
		}
	}

	pending(tb)
	for i := range 3 {
		mustFail(t, tb, "a", "m2", rateLimit(0), false, t0.Add(time.Duration(i+10)*time.Hour))
	}
	if !pending(tb) || pending(tb) {
		t.Error("three changes in a row: want exactly one notice waiting")
	}
}

func TestStateConcurrentUse(t *testing.T) {
	tb := newTable(t, acct("a", "m"), acct("b", "m"))
	var wg sync.WaitGroup
	for _, id := range []string{"a", "b"} {
		wg.Go(func() {
			for i := range 100 {
				now := t0.Add(time.Duration(i) * time.Minute)
				if err := tb.Fail(id, gen1, "m", rateLimit(0), false, now); err != nil {
					t.Error(err)
					return
				}
				tb.Restore(tb.Snapshot(now), now)
				pending(tb)
			}
		})
	}
	wg.Wait()
}
