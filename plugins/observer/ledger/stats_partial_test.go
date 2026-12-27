package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func partials(t *testing.T, s *store, dimension string) map[string]bool {
	t.Helper()
	stats := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: dimension})
	if dimension == "" {
		return map[string]bool{"": stats.Overall.WaitsPartial}
	}
	out := map[string]bool{}
	for _, g := range stats.Groups {
		key := g.Key
		if g.KeyNull {
			key = "<null>"
		}
		out[key] = g.WaitsPartial
	}
	return out
}

func waitBucket(truncated bool) contract.WaitSummary {
	return contract.WaitSummary{Buckets: []contract.WaitBucket{{Stage: contract.WaitRound, Account: "b", Count: 2, TotalNS: int64(2 * time.Second), MaxNS: int64(time.Second), Truncated: truncated}}}
}

func waitOverflow() contract.WaitSummary {
	return contract.WaitSummary{Overflow: contract.WaitOverflow{Stages: []contract.WaitStageTotal{{Stage: contract.WaitContinuation, Count: 3, TotalNS: int64(3 * time.Second), MaxNS: int64(2 * time.Second)}}}}
}

func TestStatsWaitsPartialFollowsTheDimensionRules(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	summarised := func(waits contract.WaitSummary, edit func(*contract.Record)) contract.Record {
		r := summaryRecord("s", now)
		r.Call.Summaries.Waits = waits
		if edit != nil {
			edit(&r)
		}
		return r
	}
	historic := func(omitted int, waits ...contract.WaitRecord) contract.Record {
		r := recordAt("h", now)
		r.Call.OmittedWaits, r.Call.Waits = omitted, waits
		return r
	}
	for _, tc := range []struct {
		name   string
		record contract.Record
		want   map[string]map[string]bool
	}{
		{"only omitted attempts", summarised(contract.WaitSummary{}, nil), map[string]map[string]bool{
			"": {"": false}, "project": {"alpha": false}, "account": {"a": false, "b": false}, "adapter": {"up": false, "up2": false},
		}},
		{"a bucket that was not truncated", summarised(waitBucket(false), nil), map[string]map[string]bool{
			"": {"": false}, "project": {"alpha": false}, "account": {"a": false, "b": true}, "wait_account": {"b": true},
			"adapter": {"up": false, "up2": false}, "category": {"<null>": false, "transient": false}, "candidate_model": {"m": false, "Other": false},
		}},
		{"a truncated bucket", summarised(waitBucket(true), nil), map[string]map[string]bool{
			"": {"": true}, "project": {"alpha": true}, "account": {"a": true, "b": true}, "adapter": {"up": false, "up2": false},
			"category": {"<null>": false, "transient": false}, "candidate_model": {"m": true, "Other": true},
		}},
		{"overflowed waits", summarised(waitOverflow(), nil), map[string]map[string]bool{
			"": {"": false}, "account": {"a": true, "b": true}, "adapter": {"up": false, "up2": false}, "candidate_model": {"m": false, "Other": false},
		}},
		{"overflowed waits next to an attempt without an account", summarised(waitOverflow(), func(r *contract.Record) { r.Call.Attempts[0].Account = "" }), map[string]map[string]bool{
			"account": {"<null>": false, "b": true},
		}},
		{"waits omitted from an old record", historic(2), map[string]map[string]bool{
			"": {"": true}, "project": {"alpha": true}, "account": {"a": true}, "adapter": {"fake": false},
		}},
		{"waits kept on an old record", historic(0, contract.WaitRecord{Stage: contract.WaitRound, Account: "a", Duration: time.Second}), map[string]map[string]bool{
			"": {"": false}, "project": {"alpha": false}, "account": {"a": false}, "wait_account": {"a": false}, "adapter": {"fake": false},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := statsStore(t, tc.record)
			for dimension, want := range tc.want {
				if got := partials(t, s, dimension); !maps.Equal(got, want) {
					t.Errorf("dimension %q: waits_partial %v want %v", dimension, got, want)
				}
			}
		})
	}
}

func TestStatsAdapterAndCategoryGroupsNeverCarryWaits(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	r := summaryRecord("s", now)
	r.Call.Waits = []contract.WaitRecord{{Stage: contract.WaitRound, Account: "a", Duration: time.Second}}
	s := statsStore(t, r)
	for _, dimension := range []string{"adapter", "category"} {
		for _, g := range query(t, s, ledgerapi.Request{Kind: "stats", Dimension: dimension}).Groups {
			if len(g.Waits) != 0 || g.WaitsPartial {
				t.Errorf("%s group %q carries waits: %+v", dimension, g.Key, g)
			}
		}
	}
	if got := query(t, s, ledgerapi.Request{Kind: "stats"}).Overall.Waits["round"]; got.Count != 3 {
		t.Fatalf("overall waits %+v", got)
	}
}

func TestStatsKeysSortByBytesAndKeepMissingApartFromNone(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	legacy := recordAt("1", now)
	legacy.Call.Model, legacy.Call.Policy, legacy.Call.Project, legacy.Call.DeclaredProject = "", "", "~legacy", "~legacy"
	literal := recordAt("2", now)
	literal.Call.Model, literal.Call.Policy, literal.Call.KeyID, literal.Call.Code, literal.Call.Project = "none", "none", "none", "none", "none"
	bare := recordAt("3", now)
	bare.Call.Project = ""
	s := statsStore(t, legacy, literal, bare)
	for dimension, want := range map[string][]string{
		"model":            {"<null>", "example", "none"},
		"policy":           {"<null>", "none", "standard"},
		"key_id":           {"<null>", "none"},
		"code":             {"<null>", "none"},
		"project":          {"none", "~legacy"},
		"declared_project": {"none", "~legacy"},
	} {
		got := groupKeys(query(t, s, ledgerapi.Request{Kind: "stats", Dimension: dimension}).Groups)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v want %v", dimension, got, want)
		}
	}
	missing := true
	for filter, want := range map[string]ledgerapi.Filter{"missing": {CodeMissing: &missing}, "none": {Code: "none"}, "absent": {Code: "absent"}} {
		list := query(t, s, ledgerapi.Request{Kind: "calls", Offset: 100, Filter: want})
		stats := query(t, s, ledgerapi.Request{Kind: "stats", Filter: want})
		if len(list.Calls) != 0 || list.Total != stats.Overall.Calls {
			t.Errorf("%s: list total %d, stats calls %d", filter, list.Total, stats.Overall.Calls)
		}
	}
}

func TestStatsCacheMissHitAndBypassAgreeOnNullKeysAndPartialWaits(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	r := summaryRecord("1", now)
	r.Call.OmittedWaits = 5
	s := statsStore(t, r)
	req := ledgerapi.Request{Kind: "stats", Dimension: "code"}
	miss, hit := query(t, s, req), query(t, s, req)
	bypass, err := s.Query(context.Background(), ledgerapi.QueryContext{Inflight: &ledgerapi.InflightSnapshot{}}, req)
	if err != nil {
		t.Fatal(err)
	}
	encoded := func(out ledgerapi.Result) string {
		data, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for name, out := range map[string]ledgerapi.Result{"miss": miss, "hit": hit, "bypass": bypass} {
		g := out.Groups[0]
		if wait := g.Waits["continuation"]; !g.KeyNull || wait.Samples != 0 || wait.Count != 3 || !g.WaitsPartial || g.Segments["recovered"] != 1 {
			t.Errorf("%s: %+v", name, g)
		}
		if encoded(out) != encoded(miss) {
			t.Errorf("%s differs from the miss", name)
		}
	}
}

func TestStatsResultsCarryNoRecordedTexts(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Minute)
	records := make([]contract.Record, 513)
	for i := range records {
		r := recordAt(strconv.Itoa(i+1), at.In(time.FixedZone("custom", 3600)))
		r.Call.Message = "FAKE-MARKER-message"
		r.Call.SentHeaders = map[string]string{"X-Godwit-Test": "FAKE-MARKER-header"}
		r.Call.Attempts[0].RequestID, r.Call.Attempts[0].Error = "FAKE-MARKER-id", "FAKE-MARKER-error"
		records[i] = r
	}
	s := statsStore(t, records...)
	for _, dimension := range []string{"", "project", "account", "category"} {
		out := query(t, s, ledgerapi.Request{Kind: "stats", Dimension: dimension})
		data, err := json.Marshal(out)
		if err != nil || bytes.Contains(data, []byte("FAKE-MARKER")) || bytes.Contains(data, []byte("X-Godwit")) {
			t.Fatalf("%q: encoding %v or a recorded text in the result", dimension, err)
		}
		if out.Overall.Calls != 513 || len(out.Overall.Buckets) != 1 || out.Overall.Buckets[0].Calls != 513 {
			t.Fatalf("%q: overall %+v", dimension, out.Overall.Buckets)
		}
	}
}
