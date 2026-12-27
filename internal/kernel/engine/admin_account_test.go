package engine

import (
	"errors"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
)

func TestAdminAccountCallableFollowsBreaker(t *testing.T) {
	f := newFx(t)
	now := time.Now()
	view, err := f.eng.AdminAccount("a1", now)
	if err != nil || !view.Callable || len(view.Servable) != 2 {
		t.Fatalf("free account: %+v %v", view, err)
	}
	f.openBreaker("a1")
	for _, shut := range []time.Time{now, now.Add(time.Second)} {
		if view, _ = f.eng.AdminAccount("a1", shut); view.Callable || len(view.Servable) != 2 {
			t.Fatalf("open breaker at %v: %+v", shut, view)
		}
	}
	later := now.Add(24 * time.Hour)
	tk, _ := f.eng.breakers.Enter("a1", 1, later, "probe/1")
	if tk == nil {
		t.Fatal("no probe granted after the open interval")
	}
	if view, _ = f.eng.AdminAccount("a1", later); view.Callable {
		t.Fatal("occupied half-open probe counted as callable")
	}
	if view, _ = f.eng.AdminAccount("a1", later.Add(24*time.Hour)); !view.Callable {
		t.Fatal("expired probe lease still blocks")
	}
}

func TestAdminAccountCallableIgnoresFullQuotaWindows(t *testing.T) {
	f := newFx(t)
	if err := f.acct.Quota("a1", 1, querySignal(100)); err != nil {
		t.Fatal(err)
	}
	view, err := f.eng.AdminAccount("a1", time.Now())
	if err != nil || !view.Callable || len(view.Servable) != 2 {
		t.Fatalf("a full window changed callable: %+v %v", view, err)
	}
	if view.Quota == nil || view.Quota.Windows[0].Used != 100 {
		t.Fatalf("quota not reported: %+v", view.Quota)
	}
}

func TestAdminAccountErrorsAndAgreement(t *testing.T) {
	f := newFx(t, func(f *fx) {
		f.accounts = append(f.accounts, account.Account{ID: "tpl", Adapter: "up", Models: []string{"m"}, Template: true})
	})
	now := time.Now()
	if _, err := f.eng.AdminAccount("missing", now); !errors.Is(err, account.ErrUnknownAccount) {
		t.Fatal(err)
	}
	if _, err := f.eng.AdminAccount("tpl", now); !errors.Is(err, account.ErrTemplateAccount) {
		t.Fatal(err)
	}
	one, err := f.eng.AdminAccount("a1", now)
	if err != nil {
		t.Fatal(err)
	}
	list := f.eng.AdminAccounts(now)
	if len(list) != 1 || list[0].ID != one.ID || list[0].Callable != one.Callable || list[0].CanRestoreQuota != one.CanRestoreQuota {
		t.Fatalf("list %+v single %+v", list, one)
	}
}

func TestAdminAccountCanRestoreQuotaFollowsAdapter(t *testing.T) {
	if view, _ := newFx(t).eng.AdminAccount("a1", time.Now()); view.CanRestoreQuota {
		t.Fatal("plain adapter reported restorable")
	}
	f := newRestoreFx(t, &restoreProbe{})
	if view, _ := f.eng.AdminAccount("a1", time.Now()); !view.CanRestoreQuota {
		t.Fatal("restorable adapter not reported")
	}
}

func TestAdminAccountProxySetIgnoresGlobalProxy(t *testing.T) {
	for _, global := range []string{"", "http://global.test:3128"} {
		for proxy, want := range map[string]bool{"": false, "direct": true, "http://proxy.test:3128": true} {
			f := newFx(t, func(f *fx) {
				f.opts.Proxy = global
				f.accounts[0].Proxy = proxy
			})
			if view, err := f.eng.AdminAccount("a1", time.Now()); err != nil || view.ProxySet != want {
				t.Fatalf("account proxy %q with global proxy %q: set %v %v", proxy, global, view.ProxySet, err)
			}
		}
	}
}
