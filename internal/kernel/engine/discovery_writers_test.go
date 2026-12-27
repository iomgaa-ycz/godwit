package engine

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type listFiles struct {
	mu   sync.Mutex
	gate chan struct{}
	slow bool
	file map[string]account.ListState
}

func newListFiles(slow bool) *listFiles {
	return &listFiles{gate: make(chan struct{}), slow: slow, file: map[string]account.ListState{}}
}

func (l *listFiles) apply(id, identity string, names []string, at time.Time) {
	l.mu.Lock()
	block := l.slow
	l.slow = false
	l.mu.Unlock()
	if block {
		<-l.gate
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if names == nil {
		delete(l.file, id)
		return
	}
	l.file[id] = account.ListState{Identity: identity, Names: names, FetchedAt: at}
}

func (l *listFiles) read(id string) account.ListState {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.file[id]
}

func reloadCredential(t *testing.T, f *fx, credential []byte) {
	t.Helper()
	changed := autoAccount("a1")
	if credential != nil {
		changed.Credential = contract.NewCredential(credential)
	}
	plan, err := account.NewPlan([]account.Account{changed},
		func(string, json.RawMessage) (any, error) { return struct{}{}, nil },
		func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	f.acct.Apply(plan)
}

func pinNotification() (chan struct{}, func(), account.ReportTarget) {
	held, unpin := make(chan struct{}), make(chan struct{})
	pin, free := sync.OnceFunc(func() { close(held) }), sync.OnceFunc(func() { close(unpin) })
	return held, free, account.ReportTarget{Release: func() { pin(); <-unpin }}
}

func TestRefreshAnswersWhileTheListWriteBlocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		p := &listProbe{list: func(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
			<-hold
			return []contract.ListedModel{{Name: "listed"}}, nil
		}}
		f := newListFx(t, p, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		files := newListFiles(true)
		f.acct.SetListSink(files.apply)
		d := f.eng.StartModelDiscovery(t.Context())
		synctest.Wait()
		answered := make(chan RefreshOutcome, 1)
		go func() {
			outcome, err := d.Refresh(context.Background(), "a1")
			if err != nil {
				t.Error(err)
			}
			answered <- outcome
		}()
		synctest.Wait()
		close(hold)
		synctest.Wait()
		select {
		case outcome := <-answered:
			if outcome.Result != "succeeded" || outcome.Discovery == nil || !slices.Equal(outcome.Discovery.Models, []string{"listed"}) {
				t.Fatalf("the joined refresh answered %+v", outcome)
			}
		default:
			t.Fatal("the refresh did not answer while the list write was blocked")
		}
		if got := f.acct.ServedAccounts()[0].Auto; !slices.Equal(got, []string{"listed"}) {
			t.Fatalf("the in-memory list %v did not take effect", got)
		}
		close(files.gate)
		d.Stop()
		if got := files.read("a1"); !slices.Equal(got.Names, []string{"listed"}) {
			t.Fatalf("the file was not aligned: %v", got)
		}
	})
}

func TestLateNotificationAfterAnIdentityRoundTripLeavesNoFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newListFx(t, &listProbe{}, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		files := newListFiles(false)
		f.acct.SetListSink(files.apply)
		d := f.eng.StartModelDiscovery(t.Context())
		synctest.Wait()
		id := identityOf(t, f, "a1")
		pinned, release, target := pinNotification()
		go func() {
			if _, err := f.acct.SetGoodList("a1", id, []string{"second"}, time.Now(), &target); err != nil {
				t.Error(err)
			}
		}()
		<-pinned
		reloadCredential(t, f, []byte("other"))
		reloadCredential(t, f, nil)
		state, ok := f.acct.ListState("a1")
		if !ok || len(state.Names) != 0 {
			t.Fatalf("the identity round trip did not invalidate the list: %+v %v", state, ok)
		}
		release()
		d.Stop()
		if got := files.read("a1"); got.Names != nil {
			t.Fatalf("a late notification left a file for an invalidated list: %v", got)
		}
	})
}

func TestNewListDuringASlowWriteIsAlignedBeforeItsNotification(t *testing.T) {
	for _, tc := range []struct {
		name       string
		invalidate bool
	}{
		{"same identity and fetch time", false},
		{"new identity after an invalidation", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newListFx(t, &listProbe{}, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
				defer f.stop()
				files := newListFiles(true)
				f.acct.SetListSink(files.apply)
				d := f.eng.StartModelDiscovery(t.Context())
				synctest.Wait()
				if tc.invalidate {
					reloadCredential(t, f, []byte("B"))
				}
				id := identityOf(t, f, "a1")
				before, ok := f.acct.ListState("a1")
				if !ok {
					t.Fatal("the account has no list state")
				}
				pinned, release, target := pinNotification()
				go func() {
					if _, err := f.acct.SetGoodList("a1", id, []string{"second", "newer"}, before.FetchedAt, &target); err != nil {
						t.Error(err)
					}
				}()
				<-pinned
				close(files.gate)
				synctest.Wait()
				got := files.read("a1")
				release()
				d.Stop()
				if !slices.Equal(got.Names, []string{"second", "newer"}) || got.Identity != id || !got.FetchedAt.Equal(before.FetchedAt) {
					t.Fatalf("the file was not aligned to the current list before its notification: %+v", got)
				}
			})
		})
	}
}

func TestShutdownAlignsDirtyAccountsBeforeAndAfterTheFinalDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newListFx(t, &listProbe{}, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		files := newListFiles(false)
		f.acct.SetListSink(files.apply)
		d := f.eng.StartModelDiscovery(t.Context())
		defer d.Stop()
		synctest.Wait()
		id := identityOf(t, f, "a1")
		if _, err := f.acct.SetGoodList("a1", id, []string{"dirty"}, time.Now(), nil); err != nil {
			t.Fatal(err)
		}
		d.DrainListWrites()
		if got := files.read("a1"); !slices.Equal(got.Names, []string{"dirty"}) {
			t.Fatalf("the dirty account was not aligned by the final drain: %v", got)
		}
		if _, err := f.acct.SetGoodList("a1", id, []string{"late"}, time.Now(), nil); err != nil {
			t.Fatal(err)
		}
		if got := files.read("a1"); !slices.Equal(got.Names, []string{"late"}) {
			t.Fatalf("a notification after the final drain was not aligned before its producer returned: %v", got)
		}
	})
}

func TestStopWaitsForAListWriteThatIsStillBlocked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newListFx(t, &listProbe{}, func(f *fx) { f.accounts = []account.Account{autoAccount("a1")} })
		defer f.stop()
		files := newListFiles(true)
		f.acct.SetListSink(files.apply)
		d := f.eng.StartModelDiscovery(t.Context())
		synctest.Wait()
		stopped := make(chan struct{})
		go func() {
			d.Stop()
			close(stopped)
		}()
		synctest.Wait()
		select {
		case <-stopped:
			close(files.gate)
			synctest.Wait()
			t.Fatal("Stop returned while the list write was still blocked")
		default:
		}
		close(files.gate)
		<-stopped
		if got := files.read("a1"); !slices.Equal(got.Names, []string{"listed"}) {
			t.Fatalf("the list was not aligned when Stop returned: %+v", got)
		}
	})
}

func TestSlowListWriteDoesNotBlockAnotherAccountSettlement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		f := newListFx(t, &listProbe{}, func(f *fx) {
			f.accounts = []account.Account{autoAccount("a1"), autoAccount("a2")}
		})
		defer f.stop()
		files := newListFiles(false)
		f.acct.SetListSink(func(id, identity string, names []string, at time.Time) {
			if id == "a1" {
				<-release
			}
			files.apply(id, identity, names, at)
		})
		d := f.eng.StartModelDiscovery(t.Context())
		synctest.Wait()
		if got := files.read("a2"); !slices.Equal(got.Names, []string{"listed"}) {
			t.Fatalf("the slow list write of the first account blocked the settlement of the second: %v", got)
		}
		close(release)
		d.Stop()
	})
}
