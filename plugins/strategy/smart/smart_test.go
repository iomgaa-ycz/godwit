package smart

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type fakeCtx struct {
	contract.Ctx
	cfg      json.RawMessage
	reg      *fakeRegistry
	disposed int
}

func (c *fakeCtx) ID() string                  { return ID }
func (c *fakeCtx) Config() json.RawMessage     { return c.cfg }
func (c *fakeCtx) Registry() contract.Registry { return c.reg }
func (c *fakeCtx) OnDispose(func())            { c.disposed++ }

type fakeRegistry struct {
	contract.Registry
	name     string
	strategy contract.Strategy
}

func (r *fakeRegistry) Strategy(name string, s contract.Strategy) (contract.Undo, error) {
	r.name, r.strategy = name, s
	return func() {}, nil
}

const (
	five = 5 * time.Hour
	week = 7 * 24 * time.Hour
)

func at(month time.Month, day, hour, minute int) time.Time {
	return time.Date(2026, month, day, hour, minute, 0, 0, time.UTC)
}

func win(span time.Duration, used float64, resets time.Time) contract.QuotaWindow {
	return contract.QuotaWindow{Name: span.String(), Span: span, Used: used, Resets: resets}
}

func cand(id string, windows ...contract.QuotaWindow) contract.Candidate {
	return contract.Candidate{AccountID: id, Quota: windows}
}

func ordered(t *testing.T, cands []contract.Candidate) []int {
	t.Helper()
	got, err := strategy{}.Order(context.Background(), &contract.Call{Model: "m"}, cands)
	if err != nil {
		t.Fatalf("Order: %v", err)
	}
	if err := contract.ValidatePermutation(len(cands), got); err != nil {
		t.Fatalf("Order = %v, not a permutation: %v", got, err)
	}
	return got
}

func TestOrder(t *testing.T) {
	oct31 := func(h, m int) time.Time { return at(time.October, 31, h, m) }
	ist := time.FixedZone("+05:30", 5*3600+30*60)
	tests := []struct {
		name  string
		cands []contract.Candidate
		want  []int
	}{
		{
			name:  "three tiers",
			cands: []contract.Candidate{cand("spent", win(five, 99, time.Time{})), cand("low", win(five, 95, time.Time{})), cand("room", win(five, 50, time.Time{}))},
			want:  []int{2, 1, 0},
		},
		{
			name:  "low tier by share used, the smaller first",
			cands: []contract.Candidate{cand("95", win(five, 95, time.Time{})), cand("92", win(five, 92, time.Time{}))},
			want:  []int{1, 0},
		},
		{
			name:  "spent tier by share used, the smaller first",
			cands: []contract.Candidate{cand("130", win(five, 130, time.Time{})), cand("99", win(five, 99, time.Time{}))},
			want:  []int{1, 0},
		},
		{
			name:  "89.9 is still room",
			cands: []contract.Candidate{cand("89.9", win(five, 89.9, time.Time{})), cand("0", win(five, 0, time.Time{}))},
			want:  []int{0, 1},
		},
		{
			name:  "90 is low",
			cands: []contract.Candidate{cand("90", win(five, 90, time.Time{})), cand("0", win(five, 0, time.Time{}))},
			want:  []int{1, 0},
		},
		{
			name:  "same hour keeps the order, later minute first",
			cands: []contract.Candidate{cand("10:50", win(five, 10, oct31(10, 50))), cand("10:20", win(five, 10, oct31(10, 20)))},
			want:  []int{0, 1},
		},
		{
			name:  "same hour keeps the order, earlier minute first",
			cands: []contract.Candidate{cand("10:20", win(five, 10, oct31(10, 20))), cand("10:50", win(five, 10, oct31(10, 50)))},
			want:  []int{0, 1},
		},
		{
			name: "same hour in another zone",
			cands: []contract.Candidate{
				cand("10:50", win(five, 10, oct31(10, 50).In(ist))),
				cand("10:20", win(five, 10, oct31(10, 20).In(ist))),
			},
			want: []int{0, 1},
		},
		{
			name:  "next hour is later",
			cands: []contract.Candidate{cand("11:10", win(five, 10, oct31(11, 10))), cand("10:50", win(five, 10, oct31(10, 50)))},
			want:  []int{1, 0},
		},
		{
			name:  "unknown renewal last",
			cands: []contract.Candidate{cand("window without reset", win(0, 10, time.Time{})), cand("known", win(five, 10, oct31(10, 0))), cand("no window")},
			want:  []int{1, 0, 2},
		},
		{
			name:  "no quota information at all keeps the order",
			cands: []contract.Candidate{cand("a"), cand("b"), cand("c")},
			want:  []int{0, 1, 2},
		},
		{
			name: "the longest window decides",
			cands: []contract.Candidate{
				cand("B", win(five, 10, oct31(1, 0)), win(week, 10, at(time.November, 5, 12, 0))),
				cand("A", win(five, 10, oct31(3, 0)), win(week, 10, at(time.November, 3, 12, 0))),
			},
			want: []int{1, 0},
		},
		{
			name: "equal weeks fall to the five hours",
			cands: []contract.Candidate{
				cand("A", win(week, 10, at(time.November, 3, 12, 20)), win(five, 10, oct31(3, 0))),
				cand("B", win(five, 10, oct31(1, 0)), win(week, 10, at(time.November, 3, 12, 50))),
			},
			want: []int{1, 0},
		},
		{
			name: "five hours alone against a week",
			cands: []contract.Candidate{
				cand("week", win(week, 10, at(time.November, 3, 12, 0)), win(five, 10, oct31(1, 0))),
				cand("five", win(five, 10, oct31(3, 0))),
			},
			want: []int{1, 0},
		},
		{
			name: "a window the other account lacks counts as unknown",
			cands: []contract.Candidate{
				cand("A", win(week, 10, at(time.November, 3, 12, 0))),
				cand("B", win(week, 10, at(time.November, 3, 12, 30)), win(five, 10, oct31(3, 0))),
			},
			want: []int{1, 0},
		},
		{
			name: "the largest share of the windows counts",
			cands: []contract.Candidate{
				cand("A", win(five, 95, time.Time{}), win(week, 10, time.Time{})),
				cand("B", win(five, 20, time.Time{}), win(week, 30, time.Time{})),
			},
			want: []int{1, 0},
		},
		{
			name: "the largest share is on the longest window",
			cands: []contract.Candidate{
				cand("A", win(five, 10, time.Time{}), win(week, 95, time.Time{})),
				cand("B", win(five, 20, time.Time{}), win(week, 30, time.Time{})),
			},
			want: []int{1, 0},
		},
		{
			name: "shares are not summed",
			cands: []contract.Candidate{
				cand("A", win(0, 50, time.Time{}), win(0, 50, time.Time{})),
				cand("B", win(0, 60, time.Time{})),
			},
			want: []int{0, 1},
		},
		{
			name: "windows of one length by the later reset first",
			cands: []contract.Candidate{
				cand("A", win(five, 10, oct31(3, 0)), win(five, 10, oct31(9, 0))),
				cand("B", win(five, 10, oct31(5, 0)), win(five, 10, oct31(6, 0))),
			},
			want: []int{1, 0},
		},
		{
			name: "tiers joined, room by renewal and the rest by share",
			cands: []contract.Candidate{
				cand("B", win(five, 10, oct31(12, 0))),
				cand("L1", win(five, 95, oct31(1, 0))),
				cand("A", win(five, 10, oct31(9, 0))),
				cand("L2", win(five, 91, oct31(20, 0))),
			},
			want: []int{2, 0, 3, 1},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				time.Sleep(time.Until(at(time.October, 31, 0, 0)))
				if got := ordered(t, tc.cands); !slices.Equal(got, tc.want) {
					t.Errorf("Order = %v, want %v", got, tc.want)
				}
			})
		})
	}
}

func TestOrderKeepsEqualCandidatesInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(at(time.October, 31, 0, 0)))
		for _, n := range []int{13, 30, 100} {
			cands := make([]contract.Candidate, n)
			for i := range cands {
				minute := i % 60
				switch i % 8 {
				case 0:
					cands[i] = cand("c", win(five, 10, at(time.October, 31, 10, minute)))
				case 1:
					cands[i] = cand("c", win(five, 10, at(time.October, 31, 8, minute)))
				case 2:
					cands[i] = cand("c", win(0, 10, time.Time{}))
				case 3:
					cands[i] = cand("c")
				case 4:
					cands[i] = cand("c", win(five, 92, time.Time{}))
				case 5:
					cands[i] = cand("c", win(five, 95, time.Time{}))
				case 6:
					cands[i] = cand("c", win(five, 99, time.Time{}))
				case 7:
					cands[i] = cand("c", win(five, 10, at(time.October, 31, 9, minute)))
				}
			}
			var want []int
			for _, group := range [][]int{{1}, {7}, {0}, {2, 3}, {4}, {5}, {6}} {
				for i := range cands {
					if slices.Contains(group, i%8) {
						want = append(want, i)
					}
				}
			}
			if got := ordered(t, cands); !slices.Equal(got, want) {
				t.Errorf("%d candidates: Order = %v, want %v", n, got, want)
			}
		}
	})
}

func TestOrderLeavesCandidatesAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(at(time.October, 31, 0, 0)))
		cands := []contract.Candidate{
			cand("A", win(five, 10, at(time.October, 31, 3, 0)), win(week, 10, at(time.November, 3, 12, 0))),
			cand("B", win(five, 99, at(time.October, 31, 1, 0)), win(week, 10, at(time.November, 5, 12, 0))),
		}
		before := slices.Clone(cands)
		for i := range before {
			before[i].Quota = slices.Clone(cands[i].Quota)
		}
		ordered(t, cands)
		if !reflect.DeepEqual(cands, before) {
			t.Errorf("candidates changed: %v, was %v", cands, before)
		}
		if got := ordered(t, nil); len(got) != 0 {
			t.Errorf("Order of no candidates = %v, want none", got)
		}
	})
}

func TestApplyRegistersTheStrategy(t *testing.T) {
	c := &fakeCtx{reg: &fakeRegistry{}}
	if err := apply(c); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if c.reg.name != "smart" || c.reg.strategy == nil || c.disposed != 1 {
		t.Errorf("registered %q (%v), disposed %d; want the strategy smart, undone once on dispose", c.reg.name, c.reg.strategy, c.disposed)
	}
}

func TestApplyRejectsConfiguration(t *testing.T) {
	for _, ok := range []string{"", "  ", "null", "{}", " {} "} {
		c := &fakeCtx{cfg: json.RawMessage(ok), reg: &fakeRegistry{}}
		if err := apply(c); err != nil {
			t.Errorf("apply with %q = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{`{"low_share":80}`, `[]`, `1`, `{} {}`, `{`} {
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
		if m.ID == "smart" {
			return
		}
	}
	t.Fatal("plugin smart is not registered")
}

func TestRenewalOfUnstartedAndExpiredWindows(t *testing.T) {
	now := at(time.November, 1, 12, 0)
	for _, tc := range []struct {
		name  string
		cands []contract.Candidate
		want  []int
	}{
		{
			"unstarted five hours before a week",
			[]contract.Candidate{cand("Y", win(week, 0, now.Add(6*24*time.Hour))), cand("X", win(five, 0, time.Time{}))},
			[]int{1, 0},
		},
		{
			"no span stays unknown",
			[]contract.Candidate{cand("X", win(0, 0, time.Time{})), cand("Y", win(week, 0, now.Add(6*24*time.Hour)))},
			[]int{1, 0},
		},
		{
			"expired five hours tie",
			[]contract.Candidate{cand("X", win(five, 0, now.Add(-time.Minute))), cand("Y", win(five, 0, now.Add(-2*time.Minute)))},
			[]int{0, 1},
		},
		{
			"convert before sorting equal spans",
			[]contract.Candidate{cand("X", win(five, 0, time.Time{}), win(five, 0, now.Add(time.Hour))), cand("Y", win(five, 0, now.Add(4*time.Hour)))},
			[]int{1, 0},
		},
		{
			"reset exactly now",
			[]contract.Candidate{cand("X", win(five, 0, now)), cand("Y", win(five, 0, now.Add(4*time.Hour)))},
			[]int{1, 0},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				time.Sleep(time.Until(now))
				if got := ordered(t, tc.cands); !slices.Equal(got, tc.want) {
					t.Errorf("Order = %v, want %v", got, tc.want)
				}
			})
		})
	}
}
