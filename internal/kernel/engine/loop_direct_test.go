package engine

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func twoTemplates(first, proto string) func(*fx) {
	return func(f *fx) {
		withDirect(f)
		if first != "up" {
			f.ups = append(f.ups, &fakeUpstream{f: f, name: first, proto: proto})
		}
		f.ups = append(f.ups, &fakeUpstream{f: f, name: "up2", proto: protoIn})
		f.accounts = []account.Account{
			{ID: "a1", Adapter: "up", Models: []string{"m"}, Credential: contract.NewCredential([]byte(poolKey))},
			{ID: "t1", Adapter: first, Models: []string{"m"}, Template: true},
			{ID: "t2", Adapter: "up2", Models: []string{"m"}, Template: true},
		}
	}
}

func (f *fx) sends() []string {
	var out []string
	for _, e := range f.j.all() {
		if strings.HasSuffix(e, ".Send") {
			out = append(out, e)
		}
	}
	return out
}

func TestDirectKeyEndsWhenItsFirstTemplateAccountCannotTakeTheCall(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first string
		proto string

		after func(*fx)
		event string
	}{
		{"its adapter is not in the plugin set", "ghost", protoIn, func(f *fx) { f.dropPlugin("up-ghost") }, EventAdapterMissing},
		{"no translator serves its protocol", "far", protoUp, func(*fx) {}, EventTranslatorMissing},
		{"its adapter's Protocol panics", "bad", protoIn, func(f *fx) { f.panicAt("bad.Protocol") }, EventAdapterProtocolFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, twoTemplates(tc.first, tc.proto))
				defer f.stop()
				tc.after(f)
				start := time.Now()
				rec := f.serveReq(f.directReq("m", false))
				want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}
				if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || !reflect.DeepEqual(o, want) {
					t.Fatalf("status %d, outcome %+v, want 503, %+v", rec.Code, o, want)
				}
				if s := f.sends(); len(s) != 0 {
					t.Fatalf("sent %v, want nothing", s)
				}
				if n := f.count(SlotEngine, "", tc.event); n != 1 {
					t.Fatalf("%s counted %d times, want 1", tc.event, n)
				}
				if d := time.Since(start); d != 0 {
					t.Fatalf("the call waited %v", d)
				}
			})
		})
	}
}

func TestDirectKeyEndsWhenItsTemplateAccountIsGoneOrChanged(t *testing.T) {
	a1 := account.Account{ID: "a1", Adapter: "up", Models: []string{"m"}, Credential: contract.NewCredential([]byte(poolKey))}
	t1 := account.Account{ID: "t1", Adapter: "up", Models: []string{"m"}, Template: true}
	t2 := account.Account{ID: "t2", Adapter: "up2", Models: []string{"m"}, Template: true}
	t1Changed := t1
	t1Changed.Settings = []byte(`{"changed":true}`)
	for _, tc := range []struct {
		name string
		swap []account.Account
	}{
		{"removed", []account.Account{a1, t2}},
		{"changed", []account.Account{a1, t1Changed, t2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, twoTemplates("up", protoIn))
				defer f.stop()
				f.ups[0].send = func(ctx context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					l.add(try.Target.AccountID)
					f.swapAccounts(ctx, tc.swap...)
					return contract.Reply{}, &contract.Failure{Category: contract.Transient, RetryAfter: 3 * time.Second}
				}
				start := time.Now()
				rec := f.serveReq(f.directReq("m", false))
				l.want(t, "t1")
				want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: 3 * time.Second}
				if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || !reflect.DeepEqual(o, want) {
					t.Fatalf("status %d, outcome %+v, want 503, %+v", rec.Code, o, want)
				}
				if f.j.count("up2.Send") != 0 {
					t.Fatalf("the second template account was asked: %v", f.j.all())
				}
				if d := time.Since(start); d != 0 {
					t.Fatalf("the call waited %v", d)
				}
			})
		})
	}
}

func TestDirectKeySourceDeadEndsAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, twoTemplates("up", protoIn), scripted(&l, func(int, string) error { return rejectedFailure(http.StatusUnauthorized) }))
		defer f.stop()
		start := time.Now()
		rec := f.serveReq(f.directReq("m", false))
		l.want(t, "t1")
		if o := f.outcomeWritten(); rec.Code != http.StatusUnauthorized || o.Kind != contract.OutcomeRequestRejected || o.Code != "t-code" {
			t.Fatalf("status %d, outcome %+v, want the upstream's 401", rec.Code, o)
		}
		if d := time.Since(start); d != 0 {
			t.Fatalf("the call waited %v", d)
		}
	})
}
