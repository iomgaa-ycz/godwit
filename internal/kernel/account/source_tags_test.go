package account

import (
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func tagged(a Account, tags ...string) Account {
	a.SourceTags = tags
	return a
}

func TestApplySourceTagsAloneKeepsTheAccount(t *testing.T) {
	tb := newTable(t, tagged(acct("a", "m"), "standard"), acct("b", "m"))
	mustFail(t, tb, "a", "m", rateLimit(0), false, t0)
	win := []contract.QuotaWindow{{Name: "5h", Used: 10}}
	if err := tb.Quota("a", gen1, contract.QuotaSignal{Windows: win, ObservedAt: t0, Complete: true}); err != nil {
		t.Fatal(err)
	}
	pending(tb)
	var reported []contract.Record
	tb.SetReporter(nil, func(recs []contract.Record) { reported = append(reported, recs...) })

	for _, next := range [][]string{{"vip"}, {"vip", "standard"}, nil, {"standard"}} {
		applyList(t, tb, tagged(acct("a", "m"), next...), acct("b", "m"))
		wantGens(t, tb, map[string]uint64{"a": 1, "b": 1})
		if pending(tb) || len(reported) != 0 {
			t.Fatalf("tags %v told Changed or reported %+v", next, reported)
		}
		wantCooldowns(t, tb, t0, contract.CooldownRecord{AccountID: "a", Until: t0.Add(time.Minute), RateLimit: true, RateCount: 1})
		wantQuotas(t, tb, []contract.QuotaRecord{{AccountID: "a", Windows: win, ObservedAt: t0}})
		if got := tb.Accounts()[0].SourceTags; !reflect.DeepEqual(got, next) {
			t.Fatalf("Accounts()[0].SourceTags = %v, want %v (a reload starts from the list)", got, next)
		}
		if err := tb.Fail("a", gen1, "m", rateLimit(0), false, t0); err != nil {
			t.Fatalf("Fail with the generation from before the change of tags: %v", err)
		}
		applyList(t, tb, tagged(acct("a", "m"), next...), acct("b", "m"))
	}

	applyList(t, tb, tagged(withKey(acct("a", "m")), "vip"), acct("b", "m"))
	wantGens(t, tb, map[string]uint64{"a": 2, "b": 1})
	if got := tb.SourceTags().ByAccount["a"]; !reflect.DeepEqual(got, []string{"vip"}) {
		t.Fatalf("tags after a credential change %v", got)
	}
}

func TestSourceTagsSnapshotFollowsEveryApply(t *testing.T) {
	if got := (&Table{}).SourceTags(); got.Generation != 0 || got.ByAccount != nil {
		t.Fatalf("snapshot of a table that never had accounts %+v", got)
	}
	input := tagged(acct("a", "m"), "standard", "eu")
	tb := newTable(t, input, acct("b", "m"), tmpl("t", "m"))
	first := tb.SourceTags()
	want := map[string][]string{"a": {"standard", "eu"}, "b": nil}
	if first.Generation != 1 || !reflect.DeepEqual(first.ByAccount, want) {
		t.Fatalf("snapshot %+v, want %v without the template", first, want)
	}
	input.SourceTags[0] = "changed"
	tb.Accounts()[0].SourceTags[0] = "changed"

	applyList(t, tb, tagged(acct("a", "m"), "vip"), acct("c", "m"), tmpl("t", "m"))
	second := tb.SourceTags()
	if second.Generation != 2 || !reflect.DeepEqual(second.ByAccount, map[string][]string{"a": {"vip"}, "c": nil}) {
		t.Fatalf("second snapshot %+v", second)
	}
	if first.Generation != 1 || !reflect.DeepEqual(first.ByAccount, want) {
		t.Fatalf("the earlier snapshot changed to %+v", first)
	}
	applyList(t, tb)
	if last := tb.SourceTags(); last.Generation != 3 || len(last.ByAccount) != 0 {
		t.Fatalf("snapshot of an empty table %+v", last)
	}
}

func TestSourceTagsSnapshotIsReadWhileApplying(t *testing.T) {
	tb := newTable(t, tagged(acct("a", "m"), "one"))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			var last uint64
			for range 200 {
				s := tb.SourceTags()
				if s.Generation < last || len(s.ByAccount["a"]) != 1 {
					t.Errorf("snapshot %+v after generation %d", s, last)
					return
				}
				last = s.Generation
			}
		})
	}
	for i := range 100 {
		applyList(t, tb, tagged(acct("a", "m"), []string{"one", "two"}[i%2]))
	}
	wg.Wait()
}
