package engine

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestProxyPriorityAndCallSnapshot(t *testing.T) {
	for _, tc := range []struct{ global, own, want string }{
		{"", "", ""},
		{"http://global.test:3128", "", "http://global.test:3128"},
		{"http://global.test:3128", "direct", "direct"},
		{"direct", "https://own.test:443", "https://own.test:443"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, func(f *fx) { f.opts.Proxy = tc.global; f.accounts[0].Proxy = tc.own })
				defer f.stop()
				if res := f.serve(false); res.Code != 200 {
					t.Fatalf("status %d", res.Code)
				}
				if got := f.ups[0].accts[0].Proxy; got != tc.want {
					t.Fatalf("effective %q", got)
				}
			})
		})
	}
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) { f.opts.Proxy = "http://old.test:3128" })
		defer f.stop()
		before, _ := f.acct.Candidates("m", time.Now(), nil, nil)
		f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
			if len(f.ups[0].accts) == 1 {
				opts := f.opts
				opts.Proxy = "direct"
				if err := f.eng.Reload(ctx, ReplaceConfig(f.entries, opts)); err != nil {
					t.Fatal(err)
				}

				return contract.Reply{}, &contract.Failure{Category: contract.Transient, Unreached: true, Message: "local proxy unavailable"}
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
		if res := f.serve(false); res.Code != 200 {
			t.Fatalf("first status %d", res.Code)
		}
		firstCount := len(f.ups[0].accts)
		for _, a := range f.ups[0].accts {
			if a.Proxy != "http://old.test:3128" {
				t.Fatal("in-flight call changed route")
			}
		}
		if res := f.serve(false); res.Code != 200 {
			t.Fatalf("second status %d", res.Code)
		}
		if f.ups[0].accts[firstCount].Proxy != "direct" {
			t.Fatal("new call kept old route")
		}
		after, _ := f.acct.Candidates("m", time.Now(), nil, nil)
		if after[0].Generation != before[0].Generation {
			t.Fatal("global proxy bumped account generation")
		}
		bad := f.acct.Accounts()[0]
		bad.Proxy = "https://missing-port.test"
		if err := f.eng.Reload(context.Background(), PutAccount(bad)); err == nil {
			t.Fatal("invalid reload accepted")
		}
		after, _ = f.acct.Candidates("m", time.Now(), nil, nil)
		if after[0].Generation != before[0].Generation || after[0].Account.Proxy != "" {
			t.Fatal("invalid reload changed account")
		}
	})
}

func TestCurrentProxyTracksAcceptedReloads(t *testing.T) {
	f := newFx(t, func(f *fx) { f.opts.Proxy = "http://old.test:3128" })
	defer f.stop()
	if f.eng.CurrentProxy() != f.opts.Proxy {
		t.Fatal("missing initial proxy")
	}
	opts := f.opts
	opts.Proxy = "direct"
	if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, opts)); err != nil {
		t.Fatal(err)
	}
	if f.eng.CurrentProxy() != "direct" {
		t.Fatal("accepted reload did not replace proxy")
	}
	opts.Proxy = "http://refused.test:3128"
	opts.Models = map[string]ModelPolicy{"m": {Strategy: "not-registered"}}
	if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, opts)); err == nil {
		t.Fatal("invalid reload accepted")
	}
	if f.eng.CurrentProxy() != "direct" {
		t.Fatal("rejected reload changed proxy")
	}
}
