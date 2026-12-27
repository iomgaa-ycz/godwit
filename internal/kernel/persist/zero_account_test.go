package persist_test

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func replaceAccounts(t *testing.T, w *world, as []account.Account) {
	t.Helper()
	p, err := account.NewPlan(as, func(string, json.RawMessage) (any, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	w.acct.Apply(p)
}

func TestZeroAccountsSkipEverySaveAndResume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cur, next := newFakeStore(), newFakeStore()
		cur.state = contract.State{Cooldowns: []contract.CooldownRecord{{AccountID: "a0", Until: time.Now().Add(time.Hour)}}}
		w := newSwapWorld(t, map[string]*fakeStore{"cur": cur, "next": next}, "cur", nil)
		defer w.stop(t)
		if _, err := w.saver.Restore(context.Background(), false, time.Now()); err != nil {
			t.Fatal(err)
		}
		if cur.loadCount() != 1 || w.count("restore_skipped_cooldown_unknown_account") != 1 {
			t.Fatal("empty table did not load and skip the unknown account")
		}
		w.saver.Start()
		w.saver.RequestSave()
		time.Sleep(3 * time.Second)
		wantSaves(t, cur, "empty startup", 0)

		pr, part := w.prepareStore(t, "next")
		settled, err := w.saver.SaveTo(context.Background(), part)
		if err != nil {
			t.Fatal(err)
		}
		wantSettled(t, settled, "empty SaveTo", true)
		wantSaves(t, next, "empty SaveTo", 0)
		w.discard(t, pr)

		replaceAccounts(t, w, accts(1))
		w.rateLimit(t, "a0")
		time.Sleep(3 * time.Second)
		wantSaves(t, cur, "nonempty again", 1)
		if len(cur.firstSaved().Cooldowns) != 1 {
			t.Fatal("resumed save lost the cooldown")
		}
		w.acct.PutAffinity(contract.AffinityRecord{Session: "session", AccountID: "a0", At: time.Now()}, time.Now())
		replaceAccounts(t, w, nil)
		time.Sleep(3 * time.Second)
		wantSaves(t, cur, "removed last account with affinity remaining", 1)
		if err := w.saver.Final(); err != nil {
			t.Fatal(err)
		}
		wantSaves(t, cur, "empty final save", 1)
	})
}

func TestZeroAccountsWhileSaveToWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cur, next := newFakeStore(outcomeBlock), newFakeStore()
		w, part := saveToWorld(t, cur, next)
		w.saver.Start()
		w.rateLimit(t, "a0")
		time.Sleep(3 * time.Second)
		wantSaves(t, cur, "blocked current save", 1)
		done := make(chan error, 1)
		go func() {
			settled, err := w.saver.SaveTo(context.Background(), part)
			<-settled
			done <- err
		}()
		synctest.Wait()
		replaceAccounts(t, w, nil)
		cur.openGate()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		wantSaves(t, next, "queued SaveTo after deletion", 0)
		time.Sleep(3 * time.Second)
		wantSaves(t, cur, "queued periodic save after deletion", 1)
	})
}
