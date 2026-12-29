package weighted

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

type fakeCtx struct {
	contract.Ctx
	cfg      json.RawMessage
	reg      *fakeRegistry
	disposed int
	tasks    map[string]func(context.Context) error
}

func (c *fakeCtx) ID() string                  { return ID }
func (c *fakeCtx) Config() json.RawMessage     { return c.cfg }
func (c *fakeCtx) Registry() contract.Registry { return c.reg }
func (c *fakeCtx) OnDispose(func())            { c.disposed++ }

func (c *fakeCtx) Go(name string, run func(context.Context) error) error {
	if c.tasks == nil {
		c.tasks = map[string]func(context.Context) error{}
	}
	c.tasks[name] = run
	return nil
}

type fakeRegistry struct {
	contract.Registry
	name     string
	strategy contract.Strategy
}

func (r *fakeRegistry) Strategy(name string, s contract.Strategy) (contract.Undo, error) {
	r.name, r.strategy = name, s
	return func() {}, nil
}

func cands(weights ...int) []contract.Candidate {
	out := make([]contract.Candidate, len(weights))
	for i, w := range weights {
		out[i] = contract.Candidate{Model: "m", AccountID: string(rune('a' + i)), Weight: w}
	}
	return out
}

func order(t *testing.T, s contract.Strategy, model string, cs []contract.Candidate) []int {
	t.Helper()
	cs = slices.Clone(cs)
	for i := range cs {
		cs[i].Model = model
	}
	got, err := s.Order(context.Background(), &contract.Call{Model: "requested"}, cs)
	if err != nil {
		t.Fatalf("Order: %v", err)
	}
	if err := contract.ValidatePermutation(len(cs), got); err != nil {
		t.Fatalf("Order = %v, not a permutation: %v", got, err)
	}
	for i := 1; i < len(got)-1; i++ {
		if got[i] > got[i+1] {
			t.Fatalf("Order = %v, the others after the first should keep their order", got)
		}
	}
	return got
}

func picks(t *testing.T, s contract.Strategy, model string, calls ...[]contract.Candidate) string {
	t.Helper()
	var b strings.Builder
	for _, cs := range calls {
		b.WriteString(cs[order(t, s, model, cs)[0]].AccountID)
	}
	return b.String()
}

func repeat(n int, cs []contract.Candidate) [][]contract.Candidate {
	out := make([][]contract.Candidate, n)
	for i := range out {
		out[i] = cs
	}
	return out
}

func TestSmoothWeightedRoundRobin(t *testing.T) {
	s := newStrategy()
	got := picks(t, s, "m", repeat(14, cands(5, 1, 1))...)
	if want := "aabacaa" + "aabacaa"; got != want {
		t.Errorf("14 picks = %s, want %s", got, want)
	}
}

func TestWeightBelowOneCountsAsOne(t *testing.T) {
	for name, weights := range map[string][]int{"zeros": {0, 0, 0}, "mixed": {0, -3, 1}, "ones": {1, 1, 1}} {
		got := picks(t, newStrategy(), "m", repeat(6, cands(weights...))...)
		if want := "abcabc"; got != want {
			t.Errorf("%s: 6 picks = %s, want %s", name, got, want)
		}
	}
}

func TestAccountOutOfACallKeepsItsState(t *testing.T) {
	s := newStrategy()
	all, rest := cands(1, 1, 1), cands(1, 1, 1)[1:]
	if got, want := picks(t, s, "m", all, rest, all, all), "abcb"; got != want {
		t.Errorf("picks = %s, want %s", got, want)
	}
}

func TestChangedWeightStartsTheRoundAgain(t *testing.T) {
	s := newStrategy()
	first := picks(t, s, "m", cands(1, 1, 1))
	later := picks(t, s, "m", repeat(4, cands(2, 1, 1))...)
	if first != "a" || later != "abca" {
		t.Errorf("picks = %s then %s, want a then abca", first, later)
	}
}

func TestChangedWeightOfALaterAccountStartsTheRoundAgain(t *testing.T) {
	s := newStrategy()
	first := picks(t, s, "m", cands(1, 1, 1))
	later := picks(t, s, "m", repeat(4, cands(1, 1, 2))...)
	if first != "a" || later != "cabc" {
		t.Errorf("picks = %s then %s, want a then cabc", first, later)
	}
}

func TestRoundsAreKeptPerModel(t *testing.T) {
	s := newStrategy()
	got := map[string]string{}
	for _, model := range []string{"m1", "m2", "m2", "m1", "m2", "m1"} {
		got[model] += picks(t, s, model, cands(1, 1, 1))
	}
	if got["m1"] != "abc" || got["m2"] != "abc" {
		t.Errorf("picks = %v, want abc for each model", got)
	}
}

func TestPoolIsPrunedOnlyPastTheBound(t *testing.T) {
	s := newStrategy()
	many := make([]contract.Candidate, 1023)
	for i := range many {
		many[i] = contract.Candidate{AccountID: fmt.Sprintf("x%04d", i), Weight: 1}
	}
	order(t, s, "m", many)
	seats := s.pools[modelkey.Key("m")].seats
	seats["x0000"].expiresAt = time.Now().Add(-time.Hour)
	order(t, s, "m", many[1:2])
	if len(seats) != 1023 || seats["x0000"] == nil {
		t.Fatal("expired absent account was pruned below the threshold")
	}
	order(t, s, "m", []contract.Candidate{{AccountID: "y1", Weight: 1}})
	if len(seats) != 1024 || seats["x0000"] == nil {
		t.Fatal("expired absent account was pruned at the threshold")
	}

	if got := seats["x0000"].current; got != -1022 {
		t.Errorf("absent x0000 current = %d, want -1022", got)
	}
	order(t, s, "m", []contract.Candidate{{AccountID: "y2", Weight: 1}})
	if len(seats) != 1024 || seats["y2"] == nil {
		t.Errorf("after the 1025th account the pool holds %d accounts; want 1024 and y2 kept", len(seats))
	}
	if seats["x0000"] != nil {
		t.Error("expired absent account was not pruned above the threshold")
	}
}

func TestPoolIsSharedByCallerSpelling(t *testing.T) {
	s := newStrategy()
	cands := []contract.Candidate{{AccountID: "a", Weight: 1}, {AccountID: "b", Weight: 1}}
	for _, model := range []string{"m", "M", " m "} {
		order(t, s, model, cands)
	}
	if len(s.pools) != 1 {
		t.Fatalf("%d pools, want one shared by every spelling", len(s.pools))
	}
	if _, ok := s.pools[modelkey.Key("m")]; !ok {
		t.Fatalf("pools %v, want the pool under the model key", s.pools)
	}
	order(t, s, "other", cands)
	if len(s.pools) != 2 {
		t.Fatalf("%d pools, want two", len(s.pools))
	}
}

func pooled(t *testing.T, s contract.Strategy, pool, model string, cs []contract.Candidate) string {
	t.Helper()
	cs = slices.Clone(cs)
	for i := range cs {
		cs[i].Model = model
	}
	got, err := s.Order(context.Background(), &contract.Call{Model: "requested", Pool: pool}, cs)
	if err != nil {
		t.Fatalf("Order: %v", err)
	}
	return cs[got[0]].AccountID
}

func TestRoundsAreKeptPerModelAndCallPool(t *testing.T) {
	streams := []struct {
		pool, model string
		cs          []contract.Candidate
	}{
		{"", "m", cands(2, 1, 1)},
		{"project/eval", "m", cands(2, 1, 1)[1:]},
		{"project/ops", "m", cands(2, 1, 1)[:2]},
		{"project/eval", "b", cands(1, 1)},
	}
	s, got, want := newStrategy(), make([]string, len(streams)), make([]string, len(streams))
	alone := make([]*strategy, len(streams))
	for range 8 {
		for i, st := range streams {
			if alone[i] == nil {
				alone[i] = newStrategy()
			}
			got[i] += pooled(t, s, st.pool, st.model, st.cs)
			want[i] += pooled(t, alone[i], st.pool, st.model, st.cs)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("picks %v, want %v as if each pool were alone", got, want)
	}
	if _, ok := s.pools[modelkey.Key("m")]; !ok || len(s.pools) != len(streams) {
		t.Errorf("pools %v, want %d with the shared one under the model key", s.pools, len(streams))
	}
}

func TestCandidateExpiryBeforeRefresh(t *testing.T) {
	for _, tc := range []struct {
		name       string
		expired    bool
		weight     int
		want       string
		currents   [3]int
		absentWant int
	}{
		{"live", false, 1, "b", [3]int{-1, -1, 2}, 7},
		{"expired", true, 1, "b", [3]int{1, -1, 2}, 7},
		{"expired_weight_change", true, 2, "a", [3]int{-2, 2, 2}, 7},
		{"live_weight_change", false, 2, "a", [3]int{-2, 1, 1}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStrategy()
			future := time.Now().Add(time.Hour)
			aExpiry := future
			if tc.expired {
				aExpiry = time.Now().Add(-time.Hour)
			}
			p := &pool{seats: map[string]*seat{
				"a": {weight: 1, current: -2, expiresAt: aExpiry},
				"b": {weight: 1, current: 1, expiresAt: future},
				"c": {weight: 1, current: 1, expiresAt: future},
				"d": {weight: 1, current: 7, expiresAt: future},
			}}
			s.pools[modelkey.Key("m")] = p
			before := time.Now()
			if got := picks(t, s, "m", cands(tc.weight, 1, 1)); got != tc.want {
				t.Errorf("pick = %s, want %s", got, tc.want)
			}
			after := time.Now()
			for i, id := range []string{"a", "b", "c"} {
				st := p.seats[id]
				if st.current != tc.currents[i] {
					t.Errorf("%s current = %d, want %d", id, st.current, tc.currents[i])
				}
				if st.expiresAt.Before(before.Add(seatKeep)) || st.expiresAt.After(after.Add(seatKeep)) {
					t.Errorf("%s was not renewed for the retention period: %v", id, st.expiresAt)
				}
				if !st.expiresAt.Equal(p.seats["a"].expiresAt) {
					t.Errorf("%s was not renewed using the same instant as a", id)
				}
			}
			if st := p.seats["d"]; st.current != tc.absentWant || !st.expiresAt.Equal(future) {
				t.Errorf("absent d = %+v, want current %d and unchanged expiry", st, tc.absentWant)
			}
		})
	}
}

func TestPruneDeletesOnlyExpiredSeats(t *testing.T) {
	now := time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC)
	p := &pool{seats: map[string]*seat{
		"past":   {expiresAt: now.Add(-time.Nanosecond)},
		"at":     {expiresAt: now},
		"future": {weight: 2, current: 7, expiresAt: now.Add(time.Nanosecond)},
	}}
	for i := range 1025 {
		p.seats[fmt.Sprintf("x%04d", i)] = &seat{weight: 1, current: 1, expiresAt: now.Add(time.Hour)}
	}
	p.prune(now)
	if p.seats["past"] != nil || p.seats["at"] != nil {
		t.Error("cleanup retained expired entries")
	}
	if len(p.seats) != 1026 {
		t.Fatalf("cleanup left %d seats, want all 1026 active seats", len(p.seats))
	}
	if st := p.seats["future"]; st == nil || st.weight != 2 || st.current != 7 || !st.expiresAt.Equal(now.Add(time.Nanosecond)) {
		t.Errorf("cleanup changed the unexpired seat: %+v", st)
	}
	p.prune(now)
	if len(p.seats) != 1026 {
		t.Errorf("repeated cleanup left %d seats, want 1026", len(p.seats))
	}
}

func TestPruningKeepsOtherPriorityBucketsRound(t *testing.T) {
	s := newStrategy()
	high, low := make([]contract.Candidate, 600), make([]contract.Candidate, 600)
	for i := range high {
		high[i] = contract.Candidate{AccountID: fmt.Sprintf("h%04d", i), Weight: 1}
		low[i] = contract.Candidate{AccountID: fmt.Sprintf("l%04d", i), Weight: 1}
	}
	for _, call := range [][]contract.Candidate{high, low} {
		order(t, s, "m", call)
	}
	if st := s.pools[modelkey.Key("m")].seats["l0001"]; st == nil || st.current != 1 {
		t.Fatalf("l0001 before the 1201st account = %+v, want current 1", st)
	}
	high = append(high, contract.Candidate{AccountID: "h-new", Weight: 1})
	order(t, s, "m", high)
	got := picks(t, s, "m", low, low)
	if want := "l0001l0002"; got != want {
		t.Errorf("picks after another bucket triggered pruning = %s, want %s; its recent round was reset", got, want)
	}
	if got := len(s.pools[modelkey.Key("m")].seats); got != 1201 {
		t.Errorf("pool holds %d accounts, want 1201", got)
	}
}

func TestLargeAlternatingBucketsKeepProgress(t *testing.T) {
	s := newStrategy()
	high, low := make([]contract.Candidate, 600), make([]contract.Candidate, 600)
	for i := range high {
		high[i] = contract.Candidate{AccountID: fmt.Sprintf("h%04d", i), Weight: 1}
		low[i] = contract.Candidate{AccountID: fmt.Sprintf("l%04d", i), Weight: 1}
	}
	got := picks(t, s, "m", high, low, high, low, high, low)
	if want := "h0000l0000h0001l0001h0002l0002"; got != want {
		t.Errorf("alternating picks = %s, want %s", got, want)
	}
	if got := len(s.pools[modelkey.Key("m")].seats); got != 1200 {
		t.Errorf("pool holds %d accounts, want 1200", got)
	}
}

func TestSingleBucketAbovePruneThreshold(t *testing.T) {
	s := newStrategy()
	many := make([]contract.Candidate, 1025)
	for i := range many {
		many[i] = contract.Candidate{AccountID: fmt.Sprintf("x%04d", i), Weight: 1}
	}
	if got, want := picks(t, s, "m", many, many), "x0000x0001"; got != want {
		t.Errorf("picks = %s, want %s", got, want)
	}
	if got := len(s.pools[modelkey.Key("m")].seats); got != 1025 {
		t.Errorf("pool holds %d accounts, want 1025", got)
	}
}

func TestOrderLeavesCandidatesAlone(t *testing.T) {
	s := newStrategy()
	cs := cands(5, 1, 1)
	for i := range cs {
		cs[i].Quota = []contract.QuotaWindow{{Name: "5h", Used: float64(50 + i)}}
	}

	before := make([]contract.Candidate, len(cs))
	for i, c := range cs {
		before[i] = c
		before[i].Quota = slices.Clone(c.Quota)
	}
	for range 3 {
		order(t, s, "m", cs)
	}
	if !reflect.DeepEqual(cs, before) {
		t.Errorf("candidates changed: %v, was %v", cs, before)
	}
	if got := order(t, s, "none", nil); len(got) != 0 {
		t.Errorf("Order of no candidates = %v, want none", got)
	}
	if _, ok := s.pools[modelkey.Key("none")]; ok {
		t.Error("a call with no candidates made a round")
	}
}

func TestConcurrentCalls(t *testing.T) {
	s := newStrategy()
	cs := cands(5, 1, 1)
	var counts [3]atomic.Int64
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 70 {
				got, err := s.Order(context.Background(), &contract.Call{Model: "m"}, cs)
				if err != nil {
					t.Errorf("Order: %v", err)
					return
				}
				counts[got[0]].Add(1)
			}
		}()
	}
	wg.Wait()
	if got := [3]int64{counts[0].Load(), counts[1].Load(), counts[2].Load()}; got != [3]int64{400, 80, 80} {
		t.Errorf("picks per account = %v, want [400 80 80]", got)
	}
	for id, st := range s.pools[modelkey.Key("m")].seats {
		if st.current != 0 {
			t.Errorf("account %s holds %d after whole rounds, want 0", id, st.current)
		}
	}
}

func TestApplyStartsAFreshRound(t *testing.T) {
	first, second := &fakeCtx{reg: &fakeRegistry{}}, &fakeCtx{reg: &fakeRegistry{}}
	for _, c := range []*fakeCtx{first, second} {
		if err := apply(c); err != nil {
			t.Fatalf("apply: %v", err)
		}
		if c.reg.name != "weighted" || c.disposed != 1 {
			t.Fatalf("registered %q, disposed %d; want the strategy weighted, undone once on dispose", c.reg.name, c.disposed)
		}
	}

	a := picks(t, first.reg.strategy, "m", cands(1, 1))
	b := picks(t, second.reg.strategy, "m", cands(1, 1))
	if a != "a" || b != "a" {
		t.Errorf("first picks of two instances = %s, %s, want a and a", a, b)
	}
}

func TestApplyRejectsConfiguration(t *testing.T) {
	for _, ok := range []string{"", "  ", "null", "{}", " {} "} {
		c := &fakeCtx{cfg: json.RawMessage(ok), reg: &fakeRegistry{}}
		if err := apply(c); err != nil {
			t.Errorf("apply with %q = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{`{"weights":{"a":2}}`, `[]`, `1`, `{} {}`, `{`} {
		c := &fakeCtx{cfg: json.RawMessage(bad), reg: &fakeRegistry{}}
		if err := apply(c); err == nil {
			t.Errorf("apply with %q = nil, want an error", bad)
		}
		if c.reg.strategy != nil {
			t.Errorf("apply with %q registered a strategy and then failed", bad)
		}
	}
}

func TestRegistered(t *testing.T) {
	for _, m := range contract.Registered() {
		if m.ID == "weighted" {
			return
		}
	}
	t.Fatal("plugin weighted is not registered")
}
