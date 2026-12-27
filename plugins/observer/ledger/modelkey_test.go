package ledger

import (
	"context"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func TestModelFiltersAndGroupsUseTheModelKey(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	now := time.Now()
	for _, c := range []struct{ id, model, candidate string }{
		{"one", "MiniMax-M3.1-Flash", "MiniMax-M3.1-Flash"},
		{"two", "minimax-m3.1-flash", "MINIMAX-M3.1-FLASH"},
		{"three", "other", "other"},
	} {
		r := recordAt(c.id, now)
		r.Call.Model = c.model
		r.Call.Attempts[0].Model = c.candidate
		s.ObserveRecord(context.Background(), r)
	}
	for _, c := range []struct {
		name   string
		filter ledgerapi.Filter
		want   int
	}{
		{"the model in another spelling", ledgerapi.Filter{Model: "MINIMAX-m3.1-FLASH"}, 2},
		{"the model with surrounding space", ledgerapi.Filter{Model: " minimax-m3.1-flash "}, 2},
		{"the candidate model in another spelling", ledgerapi.Filter{CandidateModel: "minimax-m3.1-flash"}, 2},
		{"another model", ledgerapi.Filter{Model: "other"}, 1},
		{"an unknown model", ledgerapi.Filter{Model: "absent"}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := query(t, s, ledgerapi.Request{Kind: "calls", Filter: c.filter}).Total; got != c.want {
				t.Fatalf("total %d, want %d", got, c.want)
			}
		})
	}
	stats := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: "model"})
	if len(stats.Groups) != 2 {
		t.Fatalf("groups %+v, want two", stats.Groups)
	}
	byKey := map[string]ledgerapi.Group{}
	for _, g := range stats.Groups {
		byKey[g.Key] = g
	}
	if g, ok := byKey["MiniMax-M3.1-Flash"]; !ok || g.Calls != 2 {
		t.Fatalf("groups %+v, want two calls shown as MiniMax-M3.1-Flash, the smallest spelling", stats.Groups)
	}
	if g, ok := byKey["other"]; !ok || g.Calls != 1 {
		t.Fatalf("groups %+v, want one call shown as other", stats.Groups)
	}
	candidates := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: "candidate_model"})
	if len(candidates.Groups) != 2 {
		t.Fatalf("candidate groups %+v, want two", candidates.Groups)
	}
	seen := map[string]int{}
	for _, g := range candidates.Groups {
		seen[g.Key] = g.Attempts
	}
	if seen["MINIMAX-M3.1-FLASH"] != 2 || seen["other"] != 1 {
		t.Fatalf("candidate groups %+v, want two attempts under the smallest spelling", candidates.Groups)
	}
	sorted := query(t, s, ledgerapi.Request{Kind: "calls", Sort: "model"})
	var order []string
	for _, c := range sorted.Calls {
		order = append(order, c.Record.Call.Model)
	}
	want := []string{"MiniMax-M3.1-Flash", "minimax-m3.1-flash", "other"}
	if len(order) != len(want) {
		t.Fatalf("sorted models %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("sorted models %v, want %v by the original text", order, want)
		}
	}
}
