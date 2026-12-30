package account

import (
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func routedTable(t *testing.T) *Table {
	t.Helper()
	template := tmpl("t", "Big", "only-direct")
	template.UpstreamNames = map[string]string{"Big": "direct-big"}
	written := acct("b", "BIG", "alias")
	written.UpstreamNames = map[string]string{"BIG": "big-1", "alias": "big-2"}
	other := acct("c", "bIg")
	other.UpstreamNames = map[string]string{"bIg": "big-2"}
	tb := newTable(t, template, other, written, autoAcct("a", "small"), autoAcct("d"))
	for id, names := range map[string][]string{"a": {"big", "Zed", "SMALL"}, "d": {"zed", "big"}} {
		if _, err := tb.SetGoodList(id, identityOf(t, tb, id), names, time.Now(), nil); err != nil {
			t.Fatal(err)
		}
	}
	return tb
}

func TestModelRoutesListTheAccountsThatServeAModelEvenWhenTheyCool(t *testing.T) {
	tb := routedTable(t)
	want := []ModelRoute{{"c", "big-2"}, {"b", "big-1"}, {"a", "big"}, {"d", "big"}}
	mustFail(t, tb, "b", "big", &contract.Failure{Category: contract.SourceDead}, false, time.Now())
	if got := tb.ModelRoutes(" bIG "); !slices.Equal(got, want) {
		t.Errorf("routes = %v, want %v", got, want)
	}
	for _, name := range []string{"only-direct", "direct-big", "big-1", ""} {
		if got := tb.ModelRoutes(name); len(got) != 0 {
			t.Errorf("routes of %q = %v, want none", name, got)
		}
	}
}

func TestServedModelFindsTheCallersNameOfAnUpstreamName(t *testing.T) {
	tb := routedTable(t)
	for _, tc := range []struct{ account, upstream, want string }{
		{"b", "big-2", "alias"},
		{"c", "big-2", "bIg"},
		{"t", "direct-big", "Big"},
		{"t", "only-direct", "only-direct"},
		{"a", "Zed", "Zed"},
		{"b", "BIG", ""},
		{"b", "zed", ""},
		{"gone", "big-1", ""},
	} {
		if got, ok := tb.ServedModel(tc.account, tc.upstream); got != tc.want || ok != (tc.want != "") {
			t.Errorf("ServedModel(%q, %q) = %q, %v, want %q", tc.account, tc.upstream, got, ok, tc.want)
		}
	}
}

func TestModelPairsAreDistinctOrderedAndSpelledByTheFirstAccount(t *testing.T) {
	want := []ModelPair{{"alias", "big-2"}, {"BIG", "big"}, {"BIG", "big-1"}, {"BIG", "big-2"}, {"small", "small"}, {"Zed", "Zed"}, {"Zed", "zed"}}
	if got := routedTable(t).ModelPairs(); !slices.Equal(got, want) {
		t.Errorf("pairs = %v, want %v", got, want)
	}
	if got := newTable(t, tmpl("t", "m")).ModelPairs(); len(got) != 0 {
		t.Errorf("pairs of a template account = %v, want none", got)
	}
}
