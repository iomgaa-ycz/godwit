package ledger

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func statsStore(t *testing.T, records ...contract.Record) *store {
	t.Helper()
	s := newStore(t, t.TempDir(), 1000)
	scanned(t, s)
	for _, r := range records {
		s.ObserveRecord(context.Background(), r)
	}
	return s
}

func shaped(id string, at time.Time, edit func(*contract.Record)) contract.Record {
	r := recordAt(id, at)
	if edit != nil {
		edit(&r)
	}
	return r
}

func groupKeys(groups []ledgerapi.Group) []string {
	out := make([]string, len(groups))
	for i, g := range groups {
		out[i] = g.Key
		if g.KeyNull {
			out[i] = "<null>"
		}
	}
	return out
}

func TestStatsMissingValuesFollowTheDimensionRules(t *testing.T) {
	now := time.Now()
	s := statsStore(t,
		shaped("a", now, func(r *contract.Record) { r.Call.Project, r.Call.Code, r.Call.Model = "", "", "Model-A" }),
		shaped("b", now, func(r *contract.Record) { r.Call.Project, r.Call.Code, r.Call.Model = "beta", "none", "model-a" }),
		shaped("c", now, func(r *contract.Record) { r.Call.Project, r.Call.Code, r.Call.Model = "alpha", "x", "" }),
	)
	for _, tc := range []struct {
		dimension string
		want      []string
	}{
		{"project", []string{"alpha", "beta", "none"}},
		{"declared_project", []string{"none"}},
		{"code", []string{"<null>", "none", "x"}},
		{"key_id", []string{"<null>"}},
		{"policy_source", []string{"<null>"}},
		{"model", []string{"<null>", "Model-A"}},
	} {
		stats := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: tc.dimension})
		if got := groupKeys(stats.Groups); !slices.Equal(got, tc.want) {
			t.Fatalf("%s: groups %v want %v", tc.dimension, got, tc.want)
		}
		calls := 0
		for _, g := range stats.Groups {
			calls += g.Calls
			sum := 0
			for _, n := range g.Segments {
				sum += n
			}
			if sum != g.Calls {
				t.Fatalf("%s/%s: segments %v do not sum to %d", tc.dimension, g.Key, g.Segments, g.Calls)
			}
		}
		if calls != 3 || stats.Overall.Calls != 3 {
			t.Fatalf("%s: groups hold %d calls, overall %d", tc.dimension, calls, stats.Overall.Calls)
		}
	}
}

func TestStatsAttemptLevelDimensionsGroupOnlyMatchingAttempts(t *testing.T) {
	now := time.Now()
	failed := contract.Category("transient")
	s := statsStore(t,
		shaped("two", now, func(r *contract.Record) {
			r.Call.Attempts = []contract.AttemptRecord{
				{Account: "a", Adapter: "x", Model: "m", Category: failed, End: contract.AttemptFailure, Next: contract.NextCandidate},
				{Account: "b", Adapter: "y", Model: "m", End: contract.AttemptSuccess, Next: contract.NextAnswered},
			}
		}),
		shaped("none", now, func(r *contract.Record) { r.Call.Attempts = nil }),
	)
	for _, dimension := range []string{"account", "adapter"} {
		stats := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: dimension})
		if len(stats.Groups) != 2 || stats.Groups[0].Calls != 1 || stats.Groups[1].Calls != 1 || stats.Overall.Calls != 2 {
			t.Fatalf("%s: %+v", dimension, groupKeys(stats.Groups))
		}
		if stats.Groups[0].Attempts != 1 || stats.Groups[0].FailedAttempts != 1 || stats.Groups[1].FailedAttempts != 0 {
			t.Fatalf("%s: attempts %+v", dimension, stats.Groups)
		}
	}
	stats := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: "category"})
	if got := groupKeys(stats.Groups); !slices.Equal(got, []string{"<null>", "transient"}) || stats.Groups[0].Calls != 1 || stats.Groups[1].Calls != 1 {
		t.Fatalf("category groups %v", got)
	}
}

func TestStatsWaitsFollowTheDimensionScope(t *testing.T) {
	now := time.Now()
	s := statsStore(t, shaped("w", now, func(r *contract.Record) {
		r.Call.Waits = []contract.WaitRecord{
			{Stage: contract.WaitRound, Account: "a", Seq: 1, Duration: time.Second},
			{Stage: contract.WaitRound, Account: "b", Seq: 2, Duration: 3 * time.Second},
		}
		r.Call.Attempts = []contract.AttemptRecord{
			{Account: "a", Adapter: "x", Model: "m", End: contract.AttemptSuccess, Next: contract.NextAnswered},
			{Account: "b", Adapter: "x", Model: "m", End: contract.AttemptSuccess, Next: contract.NextAnswered},
		}
	}))
	overall := query(t, s, ledgerapi.Request{Kind: "stats"}).Overall.Waits["round"]
	if overall.Count != 2 || overall.Total != 4*time.Second || overall.Max != 3*time.Second || overall.Samples != 2 {
		t.Fatalf("overall waits %+v", overall)
	}
	for _, dimension := range []string{"account", "wait_account"} {
		stats := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: dimension})
		if len(stats.Groups) != 2 {
			t.Fatalf("%s: groups %v", dimension, groupKeys(stats.Groups))
		}
		if a, b := stats.Groups[0].Waits["round"], stats.Groups[1].Waits["round"]; a.Count != 1 || a.Total != time.Second || b.Count != 1 || b.Total != 3*time.Second {
			t.Fatalf("%s: waits %+v %+v", dimension, a, b)
		}
	}
	stats := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: "adapter"})
	if len(stats.Groups) != 1 || len(stats.Groups[0].Waits) != 0 || stats.Groups[0].WaitsPartial {
		t.Fatalf("adapter waits %+v", stats.Groups)
	}
}

func TestStatsWaitQuantilesFollowTheRetainedSamples(t *testing.T) {
	for _, tc := range []struct {
		samples          int
		median, p95, max time.Duration
	}{{1, 1, 1, 1}, {2, 1, 2, 2}, {20, 10, 19, 20}} {
		values := make([]time.Duration, tc.samples)
		for i := range values {
			values[i] = time.Duration(i + 1)
		}
		got := waitStats(values)
		if got.Median != tc.median || got.P95 != tc.p95 || got.Max != tc.max || got.Samples != tc.samples {
			t.Fatalf("n=%d: %+v", tc.samples, got)
		}
	}
	if got := waitStats(nil); got.Samples != 0 || got.Median != 0 || got.P95 != 0 {
		t.Fatalf("empty: %+v", got)
	}
}

func TestStatsBucketsAlignToTheWidthAndSumToTheCalls(t *testing.T) {
	end := time.Now().Truncate(time.Hour)
	var records []contract.Record
	for i := range 5 {
		records = append(records, shaped(string(rune('a'+i)), end.Add(-time.Duration(i)*7*time.Hour-time.Minute), nil))
	}
	s := statsStore(t, records...)
	stats := query(t, s, ledgerapi.Request{Kind: "stats", Window: ledgerapi.Window{From: end.Add(-30 * time.Hour), Until: end}, UntilGiven: true})
	if stats.BucketWidth != time.Hour {
		t.Fatalf("width %s", stats.BucketWidth)
	}
	total := 0
	for i, b := range stats.Overall.Buckets {
		if !b.At.Equal(b.At.Truncate(stats.BucketWidth)) {
			t.Fatalf("bucket %s not aligned", b.At)
		}
		if i > 0 && !b.At.After(stats.Overall.Buckets[i-1].At) {
			t.Fatalf("buckets out of order: %v", stats.Overall.Buckets)
		}
		total += b.Calls
	}
	if total != 5 || len(stats.Overall.Buckets) != 5 {
		t.Fatalf("buckets %+v", stats.Overall.Buckets)
	}
}

func TestStatsAnswersAreEqualAcrossMissHitAndBypass(t *testing.T) {
	now := time.Now()
	s := statsStore(t,
		shaped("a", now, func(r *contract.Record) {
			r.Call.Waits = []contract.WaitRecord{{Stage: contract.WaitRound, Account: "a", Duration: time.Second}}
		}),
		shaped("b", now, func(r *contract.Record) { r.Call.Project = "" }),
	)
	req := ledgerapi.Request{Kind: "stats", Dimension: "project", Window: ledgerapi.Window{From: now.Add(-48 * time.Hour)}}
	encode := func(out ledgerapi.Result) string {
		data, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	miss := encode(query(t, s, req))
	hit := encode(query(t, s, req))
	out, err := s.Query(context.Background(), ledgerapi.QueryContext{Inflight: &ledgerapi.InflightSnapshot{}}, req)
	if err != nil {
		t.Fatal(err)
	}
	if miss != hit || miss != encode(out) {
		t.Fatalf("miss %s\nhit %s\nbypass %s", miss, hit, encode(out))
	}
}

func TestStatsBucketsMergeAcrossTimeZoneRepresentations(t *testing.T) {
	at := time.Now().Truncate(time.Minute)
	zone := time.FixedZone("offset", 3600)
	s := statsStore(t, shaped("utc", at.UTC(), nil), shaped("zoned", at.In(zone), nil))
	stats := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: "project"})
	if len(stats.Overall.Buckets) != 1 || stats.Overall.Buckets[0].Calls != 2 {
		t.Fatalf("overall buckets %+v", stats.Overall.Buckets)
	}
	if len(stats.Groups) != 1 || len(stats.Groups[0].Buckets) != 1 || stats.Groups[0].Buckets[0].Calls != 2 {
		t.Fatalf("group buckets %+v", stats.Groups)
	}
}

func TestStatsUsageKindsListTheContributingCallKinds(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	chat := shaped("chat", now, func(r *contract.Record) { r.Call.CallKind = "chat" })
	other := shaped("other", now, func(r *contract.Record) { r.Call.CallKind, r.Call.Project = "other", "beta" })
	silent := shaped("silent", now, func(r *contract.Record) { r.Call.CallKind, r.Call.Project, r.Usage = "silent", "gamma", nil })
	s := statsStore(t, chat, other, silent)
	for range 2 {
		out := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: "project"})
		if got := out.Overall.UsageKinds["tokens"]; !slices.Equal(got, []string{"chat", "other"}) {
			t.Fatalf("overall kinds %v", got)
		}
		want := map[string][]string{"alpha": {"chat"}, "beta": {"other"}, "gamma": nil}
		for _, g := range out.Groups {
			if got := g.UsageKinds["tokens"]; !slices.Equal(got, want[g.Key]) {
				t.Fatalf("group %s kinds %v want %v", g.Key, got, want[g.Key])
			}
		}
	}
}
