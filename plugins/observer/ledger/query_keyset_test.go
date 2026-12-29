package ledger

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func keySetStore(t *testing.T) (*store, ledgerapi.Window) {
	t.Helper()
	s := newStore(t, t.TempDir(), 2000)
	scanned(t, s)
	now := time.Now().Truncate(time.Second)
	for i, key := range []string{"k1", "k2", "k3", "", "k1", "k2", "k1"} {
		r := recordAt(strconv.Itoa(i), now.Add(time.Duration(i)*time.Second))
		r.ProcessStart = now.Add(-time.Hour)
		r.Call.KeyID = key
		s.ObserveRecord(context.Background(), r)
	}
	return s, ledgerapi.Window{From: now.Add(-time.Hour), Until: now.Add(time.Hour)}
}

func TestKeySetScopesListAndStats(t *testing.T) {
	s, window := keySetStore(t)
	for _, tc := range []struct {
		name string
		ids  *[]string
		id   string
		want int
	}{
		{"unrestricted", nil, "", 7},
		{"one key", &[]string{"k1"}, "", 3},
		{"two keys", &[]string{"k1", "k2"}, "", 5},
		{"empty set", &[]string{}, "", 0},
		{"nil slice behind a pointer", new([]string), "", 0},
		{"empty set with a single key", &[]string{}, "k1", 0},
		{"single key inside the set", &[]string{"k1", "k2"}, "k2", 2},
		{"single key outside the set", &[]string{"k1", "k2"}, "k3", 0},
		{"unknown key", &[]string{"kx"}, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filter := ledgerapi.Filter{KeyIDs: tc.ids, KeyID: tc.id}
			for range 2 {
				if got := query(t, s, ledgerapi.Request{Kind: "calls", Window: window, UntilGiven: true, Filter: filter}); got.Total != tc.want || len(got.Calls) != tc.want {
					t.Fatalf("list total %d rows %d want %d", got.Total, len(got.Calls), tc.want)
				}
				stats := query(t, s, ledgerapi.Request{Kind: "stats", Window: window, UntilGiven: true, Filter: filter, Dimension: "key_id"})
				if stats.Overall.Calls != tc.want {
					t.Fatalf("stats calls %d want %d", stats.Overall.Calls, tc.want)
				}
				for _, g := range stats.Groups {
					if tc.ids != nil && !inKeySet(tc.ids, g.Key) {
						t.Fatalf("group %q outside the set", g.Key)
					}
				}
				derived, err := s.Query(context.Background(), poolStoreContext(time.Now()), ledgerapi.Request{Kind: "calls", Window: window, UntilGiven: true, Filter: filter, WithEvents: true})
				if err != nil {
					t.Fatal(err)
				}
				if derived.Total != tc.want {
					t.Fatalf("derived total %d want %d", derived.Total, tc.want)
				}
			}
		})
	}
}

func TestKeySetRejectsWhatItCannotScope(t *testing.T) {
	s, _ := keySetStore(t)
	for name, req := range map[string]ledgerapi.Request{
		"unsorted": {Kind: "calls", Filter: ledgerapi.Filter{KeyIDs: &[]string{"k2", "k1"}}},
		"one call": {Kind: "call", CallID: "1", Filter: ledgerapi.Filter{KeyIDs: &[]string{"k1"}}},
		"events":   {Kind: "events", Filter: ledgerapi.Filter{KeyIDs: &[]string{"k1"}}},
		"derived":  {Kind: "call", CallID: "1", WithEvents: true, Filter: ledgerapi.Filter{KeyIDs: &[]string{}}},
	} {
		if _, err := s.Query(context.Background(), ledgerapi.QueryContext{}, req); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
