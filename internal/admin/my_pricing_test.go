package admin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
)

const (
	myOpenMaps    = "usage segments outcomes codes blocked_by_category sent_headers waits"
	myNestedNames = "snapshot_at window from to requested_from period clipped total offset limit rows bucket_ms groups buckets key value unit source count total_ms median_ms p95_ms max_ms at recovered not_recovered " +
		"summary sources active queued until projects accounts source_tags all keys item tokens token prefix permissions result"
	myActualCosts = "cost_micros failed_cost_micros blocked_cost_micros unpriced_calls pricing_status price_source price_version"
)

var myAnswerKeys = slices.Sorted(slices.Values(strings.Fields(strings.Join([]string{
	myDetailNames, myAttemptNames, myMetricNames, mySourceNames, myProjectNames, myKeyNames, myNestedNames, myOwnBudgets, mySharedBudgets, myBudgetNames, myWeightNames,
}, " "))))

func strayKeys(value any, path string, names []string, stray map[string]bool) {
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			strayKeys(item, path, names, stray)
		}
	case map[string]any:
		open := slices.Contains(strings.Fields(myOpenMaps), path[strings.LastIndex(path, ".")+1:])
		for key, item := range value {
			_, listed := slices.BinarySearch(names, key)
			if slices.Contains(strings.Fields(myActualCosts), key) || !open && !listed {
				stray[path+"."+key] = true
			}
			strayKeys(item, path+"."+key, names, stray)
		}
	}
}

func TestEveryMemberAnswerHoldsOnlyListedKeys(t *testing.T) {
	doc := contractDocument(t)
	covered := map[string]bool{}
	for _, c := range sharedCases(t) {
		if !strings.HasPrefix(c.Request.Path, routePrefix+"my/") {
			continue
		}
		t.Run(c.ID, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, key := sharedFixture(t, c.Fixture)
				if h.pricing.Table == nil {
					pricedBy(&pricingtest.FakeTable{Snapshot: pricingapi.State{Display: configDisplay}}).apply(h)
				}
				w, _ := replayCase(t, h, key, c)
				var answer any
				if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil {
					t.Fatal(err)
				}
				names := []string{"code", "error", "message"}
				if w.Code == 200 {
					names, covered[c.Request.Method+" "+casePattern(t, doc, c.Request)] = myAnswerKeys, true
				}
				stray := map[string]bool{}
				if strayKeys(answer, "", names, stray); len(stray) != 0 {
					t.Fatalf("the answer has %v", slices.Sorted(maps.Keys(stray)))
				}
			})
		})
	}
	for _, r := range defaultRoutes() {
		if strings.HasPrefix(r.Pattern, routePrefix+"my/") && !slices.Contains(eventStreamRoutes, strings.ToLower(r.Method)+" "+r.Pattern) && !covered[r.Method+" "+r.Pattern] {
			t.Errorf("no successful answer of %s %s was checked", r.Method, r.Pattern)
		}
	}
}

func repriced(rows []ledgerapi.Summary, percent int64, overridden bool) []ledgerapi.Summary {
	for _, s := range rows {
		if s.Cost == nil {
			continue
		}
		for i := range s.Cost.Attempts {
			a := &s.Cost.Attempts[i]
			if overridden && a.CostMicros == nil {
				a.CostMicros = new(int64(7000))
			}
			if a.CostMicros != nil {
				*a.CostMicros = *a.CostMicros * percent / 100
			}
			if overridden {
				a.PriceSource = pricingapi.PriceAccountDefault
			}
		}
		for i := range s.Cost.Omitted {
			o := &s.Cost.Omitted[i]
			if overridden {
				o.CostMicros, o.Unpriced = o.CostMicros+7000*int64(o.Unpriced), 0
			}
			o.CostMicros = o.CostMicros * percent / 100
		}
		if overridden {
			s.Cost.PriceVersion = "00000000000c"
		}
	}
	return rows
}

func TestMemberAmountsIgnoreAccountPrices(t *testing.T) {
	world := func(percent int64, overridden bool) teamPerson {
		h, _ := teamFixture(t, "member_pricing")
		h.setCalls(CallsConfig{Location: time.UTC, Ledger: callsLedger(repriced(teamCostedCalls(t, h), percent, overridden))})
		return signedIn(t, h, "alice")
	}
	half, double, own := world(50, false), world(200, false), world(200, true)
	paths := []string{"my/projects"}
	for _, name := range []string{"shared", "eval", "~alice"} {
		paths = append(paths, "my/projects/"+name)
	}
	for _, query := range []string{
		"", "&sort_by=list_cost", "&sort_by=list_cost&order=asc", "&list_unpriced=true", "&list_unpriced=false", "&cost_missing=true", "&cost_missing=false", "&project=eval",
	} {
		paths = append(paths, "my/calls?period=all&limit=200"+query)
	}
	for _, dimension := range myDimensions {
		paths = append(paths, "my/calls/stats?period=all&dimension="+dimension)
	}
	for _, c := range costedCalls {
		paths = append(paths, "my/calls/"+c.id)
	}
	for _, path := range paths {
		want := half.send("GET", path, "")
		if want.Code != 200 || !strings.Contains(want.Body.String(), `"list_cost_micros":`) {
			t.Fatalf("%s: %d %s", path, want.Code, want.Body.String())
		}
		var answer any
		if err := json.Unmarshal(want.Body.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
		stray := map[string]bool{}
		if strayKeys(answer, "", myAnswerKeys, stray); len(stray) != 0 {
			t.Fatalf("%s has %v", path, slices.Sorted(maps.Keys(stray)))
		}
		for name, other := range map[string]teamPerson{"twice the rate": double, "own account prices": own} {
			if got := other.send("GET", path, ""); got.Code != 200 || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) {
				t.Errorf("%s with %s: %s, want %s", path, name, got.Body, want.Body)
			}
		}
	}
	if total := half.read("my/calls/stats?period=all")["total"].(map[string]any)["list_cost_micros"]; total == nil || total == float64(0) {
		t.Fatalf("the member sees no list cost: %v", total)
	}
	seen := map[string]bool{}
	for _, p := range []teamPerson{half, double, own} {
		total := signedIn(t, p.h, fixtureUsername).read("calls/stats?period=all")["total"].(map[string]any)
		seen[fmt.Sprint(total["cost_micros"], total["unpriced_calls"])] = true
	}
	if len(seen) != 3 {
		t.Fatalf("the administrator sees the same costs: %v", seen)
	}
}
