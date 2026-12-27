package persist_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
)

const verA contract.CredentialVersion = "8ac405f0a022b024fff67698184b6aa58506dff8044c29b276c2f268737245aa"

var now = time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)

func TestSelect(t *testing.T) {
	cases := []struct {
		name       string
		store      bool
		allow      bool
		memoryOnly bool
		wantErr    []string
	}{
		{name: "a store and no switch", store: true},
		{name: "no store and the switch", allow: true, memoryOnly: true},
		{name: "no store and no switch", wantErr: []string{"no store plugin", "allow_memory_only_state"}},
		{name: "a store and the switch", store: true, allow: true, wantErr: []string{`"` + storeID + `"`, "allow_memory_only_state", "contradict"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var st contract.Store
			if c.store {
				st = newFakeStore()
			}
			w := newWorld(t, st, accts(1))
			defer w.stop(t)
			set, release := w.rt.Acquire()
			defer release()

			got, err := persist.Select(set, c.allow)
			if len(c.wantErr) > 0 {
				if err == nil {
					t.Fatalf("Select = %+v, want an error", got)
				}
				for _, s := range c.wantErr {
					if !strings.Contains(err.Error(), s) {
						t.Errorf("error %q lacks %q", err, s)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.MemoryOnly != c.memoryOnly {
				t.Errorf("MemoryOnly = %v, want %v", got.MemoryOnly, c.memoryOnly)
			}
			wantWhere := storeID
			if c.memoryOnly {
				wantWhere = "memory only"
			}
			if got.Where() != wantWhere {
				t.Errorf("Where = %q, want %q", got.Where(), wantWhere)
			}
		})
	}
}

func TestRestore(t *testing.T) {
	t.Run("a Load that fails is a start that fails", func(t *testing.T) {
		st := newFakeStore()
		st.loadErr = errors.New("state file is corrupt")
		w := newWorld(t, st, accts(1))
		defer w.stop(t)

		where, err := w.saver.Restore(context.Background(), false, now)
		if err == nil {
			t.Fatalf("Restore = %q, nil; want an error", where)
		}
		for _, s := range []string{storeID, "state file is corrupt"} {
			if !strings.Contains(err.Error(), s) {
				t.Errorf("error %q lacks %q", err, s)
			}
		}
	})

	t.Run("the state is put back, what is left out is counted by reason", func(t *testing.T) {
		st := newFakeStore()

		st.state = contract.State{Cooldowns: []contract.CooldownRecord{
			{AccountID: "a0", UntilCredentialChange: true, CredentialVersion: verA},
			{AccountID: "a1", Until: now.Add(10 * time.Minute), RateLimit: true, RateCount: 3},
			{AccountID: "a2", Until: now.Add(-time.Minute)},
			{AccountID: "a2", Model: "m", UpstreamModel: "m", Until: now.Add(-time.Minute)},
			{AccountID: "a2", Model: "m", UpstreamModel: "up-old", Until: now.Add(time.Hour)},
			{AccountID: "a2", Model: "m", Until: now.Add(time.Hour)},
			{AccountID: "zz", Until: now.Add(time.Hour)},
		}}
		w := newWorld(t, st, accts(3))
		defer w.stop(t)

		where, err := w.saver.Restore(context.Background(), false, now)
		if err != nil {
			t.Fatal(err)
		}
		if where != storeID {
			t.Errorf("where = %q, want %q", where, storeID)
		}
		if n := st.loadCount(); n != 1 {
			t.Errorf("%d Loads, want 1", n)
		}
		cands, _ := w.acct.Candidates("m", now, nil, nil)
		if len(cands) != 1 || cands[0].Account.ID != "a2" {
			t.Errorf("candidates after Restore = %+v, want only a2 (a0 is locked, a1 cooling)", cands)
		}

		var infos []logRec
		for _, r := range w.logs.at(slog.LevelInfo) {
			if r.msg == "saved state read back" {
				infos = append(infos, r)
			}
		}
		if len(infos) != 1 {
			t.Fatalf("%d lines of the read-back, want 1", len(infos))
		}
		wantKeys := []string{"plugin", "placed", "skipped.cooldown_expired", "skipped.cooldown_unknown_account", "skipped.cooldown_upstream_model_changed", "skipped.cooldown_upstream_model_invalid"}
		if !slices.Equal(infos[0].keys, wantKeys) {
			t.Errorf("attributes %v, want %v (reasons in alphabetical order)", infos[0].keys, wantKeys)
		}
		for k, want := range map[string]int64{"placed": 2, "skipped.cooldown_expired": 2, "skipped.cooldown_unknown_account": 1, "skipped.cooldown_upstream_model_changed": 1, "skipped.cooldown_upstream_model_invalid": 1} {
			if infos[0].attrs[k] != want {
				t.Errorf("%s = %v, want %d", k, infos[0].attrs[k], want)
			}
		}
		if got := w.count(persist.EventRestoreSkippedPrefix + "cooldown_expired"); got != 2 {
			t.Errorf("count of expired = %d, want 2", got)
		}
		if got := w.count(persist.EventRestoreSkippedPrefix + "cooldown_unknown_account"); got != 1 {
			t.Errorf("count of unknown account = %d, want 1", got)
		}
		for _, reason := range []string{"cooldown_upstream_model_changed", "cooldown_upstream_model_invalid"} {
			if got := w.count(persist.EventRestoreSkippedPrefix + reason); got != 1 {
				t.Errorf("count of %s = %d, want 1", reason, got)
			}
		}

		for _, s := range []string{string(verA), "sk-secret-do-not-print"} {
			if strings.Contains(w.logs.text(), s) {
				t.Errorf("%q is in the log:\n%s", s, w.logs.text())
			}
		}
	})

	t.Run("memory only reads nothing and warns", func(t *testing.T) {
		w := newWorld(t, nil, accts(1))
		defer w.stop(t)

		where, err := w.saver.Restore(context.Background(), true, now)
		if err != nil {
			t.Fatal(err)
		}
		if where != "memory only" {
			t.Errorf("where = %q, want %q", where, "memory only")
		}
		warns := w.logs.at(slog.LevelWarn)
		if len(warns) != 1 || !strings.Contains(warns[0].msg, "memory only") {
			t.Errorf("warnings = %+v, want one that says memory only", warns)
		}
	})

	t.Run("no store and no switch is refused", func(t *testing.T) {
		w := newWorld(t, nil, accts(1))
		defer w.stop(t)

		if _, err := w.saver.Restore(context.Background(), false, now); err == nil || !strings.Contains(err.Error(), "allow_memory_only_state") {
			t.Errorf("Restore = %v, want the error that names allow_memory_only_state", err)
		}
	})
}
