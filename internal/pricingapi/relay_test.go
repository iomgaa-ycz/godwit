package pricingapi_test

import (
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

func micros(v int64) *int64 { return &v }

func attemptCost(seq int, account string, cost, list *int64) pricingapi.AttemptCost {
	return pricingapi.AttemptCost{Seq: seq, Account: account, Adapter: "chat", CostMicros: cost, ListCostMicros: list, PriceSource: pricingapi.PriceCatalog}
}

func TestRelayServesOnlySealedCallsAndKeepsThemReadable(t *testing.T) {
	r := pricingtest.Relay()
	type setter interface{ SetProcessStart(time.Time) }
	_, rWrite := any(r.Reader()).(pricingapi.CostsWriter)
	_, wRead := any(r.Writer()).(pricingapi.Costs)
	if _, rSet := any(r.Reader()).(setter); rWrite || wRead || rSet {
		t.Fatalf("narrow views leaked: %v %v %v", rWrite, wRead, rSet)
	}
	if _, wSet := any(r.Writer()).(setter); wSet {
		t.Fatal("writer exposes SetProcessStart")
	}
	written := int64(3)
	r.Put("c1", "USD", "v1", attemptCost(1, "a", &written, nil))
	written = 5
	if _, ok := r.Lookup("c1"); ok {
		t.Fatal("an open call is served")
	}
	r.Seal("c1")
	first, ok := r.Lookup("c1")
	if !ok || first.Currency != "USD" || first.PriceVersion != "v1" || len(first.Attempts) != 1 || *first.Attempts[0].CostMicros != 3 || first.Attempts[0].ListCostMicros != nil {
		t.Fatalf("sealed call = %+v, %v", first, ok)
	}
	r.Put("c1", "USD", "v2", attemptCost(2, "a", micros(9), micros(9)))
	r.Seal("c1")
	*first.Attempts[0].CostMicros = 999
	first.Attempts[0] = pricingapi.AttemptCost{}
	again, ok := r.Lookup("c1")
	if !ok || again.PriceVersion != "v1" || len(again.Attempts) != 1 || *again.Attempts[0].CostMicros != 3 {
		t.Fatalf("second read = %+v, %v", again, ok)
	}
	r.Seal("no-usage")
	if _, ok := r.Lookup("no-usage"); ok {
		t.Fatal("a call without a cost is served")
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	r.SetProcessStart(at)
	if !r.ProcessStart().Equal(at) {
		t.Fatalf("process start = %v", r.ProcessStart())
	}
}

func TestRelayDropsTheOldestSealedCallOverItsLimit(t *testing.T) {
	r := pricingtest.Relay()
	r.Put("open", "USD", "v", attemptCost(1, "a", micros(1), micros(1)))
	const extra = 3
	for i := range pricingapi.RelayCalls + extra {
		id := fmt.Sprint(i)
		r.Put(id, "USD", "v", attemptCost(1, "a", micros(1), micros(1)))
		r.Seal(id)
	}
	for i := range pricingapi.RelayCalls + extra {
		if _, ok := r.Lookup(fmt.Sprint(i)); ok != (i >= extra) {
			t.Fatalf("call %d served = %v", i, ok)
		}
	}
	if r.Evicted() != extra {
		t.Fatalf("evicted = %d", r.Evicted())
	}
	r.Seal("open")
	if _, ok := r.Lookup("open"); !ok {
		t.Fatal("the limit dropped an open call")
	}
}

func TestRelayKeepsBothEndsOfALongCall(t *testing.T) {
	const attempts = 200
	r := pricingtest.Relay()
	for seq := 1; seq <= attempts; seq++ {
		account, cost, list := "even", micros(int64(seq)), micros(2*int64(seq))
		if seq%2 == 1 {
			account = "odd"
		}
		if seq == 60 {
			cost = nil
		}
		if seq == 61 {
			list = nil
		}
		r.Put("c", "USD", "v", attemptCost(seq, account, cost, list))
	}
	r.Seal("c")
	got, _ := r.Lookup("c")
	seqs := make([]int, len(got.Attempts))
	for i, a := range got.Attempts {
		seqs[i] = a.Seq
	}
	want := []int{}
	for seq := 1; seq <= attempts; seq++ {
		if seq <= 48 || seq > attempts-48 {
			want = append(want, seq)
		}
	}
	if !slices.Equal(seqs, want) {
		t.Fatalf("kept %v", seqs)
	}
	omitted := []pricingapi.OmittedCost{{Account: "odd", Adapter: "chat", Attempts: 52, CostMicros: 5200, ListCostMicros: 10278, ListUnpriced: 1}, {Account: "even", Adapter: "chat", Attempts: 52, CostMicros: 5192, ListCostMicros: 10504, Unpriced: 1}}
	if !reflect.DeepEqual(got.Omitted, omitted) {
		t.Fatalf("omitted = %+v", got.Omitted)
	}
	got.Omitted[0].CostMicros = 0
	again, _ := r.Lookup("c")
	folded := again.Fold(func(seq int) bool { return seq == 1 })
	folded.Omitted[0].CostMicros, *folded.Attempts[0].CostMicros = 0, 0
	if !reflect.DeepEqual(again.Omitted, omitted) || *again.Attempts[0].CostMicros != 1 {
		t.Fatalf("sealed or source aliased: %+v", again)
	}
}

func TestRelayReadsOneAttemptOfAnOpenOrSealedCall(t *testing.T) {
	r := pricingtest.Relay()
	read := r.Reader()
	for seq := 1; seq <= pricingapi.RelayAttempts+1; seq++ {
		r.Put("c", "CNY", "v", attemptCost(seq, "a", micros(int64(seq)), micros(2*int64(seq))))
	}
	r.Put("c", "CNY", "v", attemptCost(200, "b", micros(1), nil))
	for _, state := range []string{"open", "sealed"} {
		got, currency, ok := read.Attempt("c", 1)
		if !ok || currency != "CNY" || got.Seq != 1 || got.Account != "a" || *got.CostMicros != 1 || *got.ListCostMicros != 2 {
			t.Fatalf("%s: attempt 1 = %+v, %q, %v", state, got, currency, ok)
		}
		*got.ListCostMicros = 999
		if again, _, _ := read.Attempt("c", 1); *again.ListCostMicros != 2 {
			t.Fatalf("%s: the reader changed the kept cost to %d", state, *again.ListCostMicros)
		}
		if got, currency, ok = read.Attempt("c", 200); !ok || currency != "CNY" || got.ListCostMicros != nil {
			t.Fatalf("%s: unpriced attempt = %+v, %q, %v", state, got, currency, ok)
		}
		for _, missing := range []struct {
			id  string
			seq int
		}{{"c", 49}, {"c", 50}, {"c", 201}, {"other", 1}} {
			if got, currency, ok := read.Attempt(missing.id, missing.seq); ok || currency != "" || got != (pricingapi.AttemptCost{}) {
				t.Fatalf("%s: %+v = %+v, %q, %v", state, missing, got, currency, ok)
			}
		}
		r.Seal("c")
	}
}

func TestRelayIsSafeForConcurrentCalls(t *testing.T) {
	r := pricingtest.Relay()
	var wg sync.WaitGroup
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for i := range 64 {
		wg.Go(func() {
			r.SetProcessStart(base.Add(time.Duration(i) * time.Second))
			_ = r.ProcessStart()
			id := fmt.Sprint(i)
			for seq := 1; seq <= 120; seq++ {
				r.Put(id, "USD", "v", attemptCost(seq, "a", micros(1), micros(1)))
				r.Lookup(id)
				if got, currency, ok := r.Reader().Attempt(id, seq); !ok || got.Seq != seq || currency != "USD" {
					t.Errorf("attempt %d of call %s = %+v, %q, %v", seq, id, got, currency, ok)
				}
			}
			r.Seal(id)
			for range 3 {
				got, ok := r.Lookup(id)
				if !ok || len(got.Attempts) != 96 || len(got.Omitted) != 1 || got.Omitted[0].Attempts != 24 {
					t.Errorf("call %s = %d attempts, %+v, %v", id, len(got.Attempts), got.Omitted, ok)
				}
			}
		})
	}
	wg.Wait()
}
