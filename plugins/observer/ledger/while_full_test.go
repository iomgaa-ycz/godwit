package ledger

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func waited(id, project string, at time.Time, waits ...contract.WaitRecord) contract.Record {
	r := recordAt(id, at)
	r.Call.Project, r.Call.Waits = project, waits
	return r
}

func accountWait(stage contract.WaitStage, account string, ms int, full ...string) contract.WaitRecord {
	return contract.WaitRecord{Stage: stage, Account: account, Seq: 1, Duration: time.Duration(ms) * time.Millisecond, Full: full}
}

func whileFull(t *testing.T, s *store, project, dimension string) ledgerapi.Result {
	t.Helper()
	return query(t, s, ledgerapi.Request{Kind: "stats", Dimension: dimension, Filter: ledgerapi.Filter{WhileFull: project}})
}

func TestWhileFullCountsOnlyTheWaitsThatBeganWhileTheProjectWasFull(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	s := statsStore(t,
		waited("c1", "beta", now, accountWait(contract.WaitAdmission, "a", 2, "eval"), contract.WaitRecord{Stage: contract.WaitRound, Duration: time.Second}),
		waited("c2", "beta", now, accountWait(contract.WaitAdmission, "a", 4, "eval", "other")),
		waited("c3", "", now, accountWait(contract.WaitAdmission, "a", 6, "eval")),
		waited("c4", "beta", now, accountWait(contract.WaitRPM, "a", 8, "eval")),
		waited("c5", "beta", now, accountWait(contract.WaitAdmission, "a", 100)),
		waited("c6", "eval", now, accountWait(contract.WaitAdmission, "a", 50, "eval")),
		waited("c7", "beta", now, contract.WaitRecord{Stage: contract.WaitProject, Duration: time.Second, Full: []string{"eval"}}),
	)
	got := whileFull(t, s, "eval", "").Overall
	admission := got.Waits["admission"]
	if got.Calls != 4 || admission.Count != 3 || admission.Samples != 3 || admission.Median != 4*time.Millisecond || admission.P95 != 6*time.Millisecond || admission.Total != 12*time.Millisecond || admission.Max != 6*time.Millisecond {
		t.Fatalf("calls %d admission %+v", got.Calls, admission)
	}
	if rpm := got.Waits["rpm"]; rpm.Count != 1 || rpm.Max != 8*time.Millisecond || len(got.Waits) != 2 || got.WaitsPartial {
		t.Fatalf("waits %+v partial %v", got.Waits, got.WaitsPartial)
	}
	if plain := query(t, s, ledgerapi.Request{Kind: "stats"}).Overall; plain.Calls != 7 || plain.QueuedCalls != 7 || plain.Waits["admission"].Count != 5 || plain.Waits["project"].Count != 1 {
		t.Fatalf("the same store without while_full: calls %d queued %d waits %+v", plain.Calls, plain.QueuedCalls, plain.Waits)
	}
	if other := whileFull(t, s, "other", "").Overall; other.Calls != 1 || other.Waits["admission"].Count != 1 {
		t.Fatalf("while_full=other: %+v", other)
	}
}

func TestWhileFullMarksMissingEvidence(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	hit := waited("hit", "beta", now, accountWait(contract.WaitAdmission, "a", 2, "eval"))
	cut := func(full ...string) contract.Record {
		w := accountWait(contract.WaitAdmission, "b", 3, full...)
		w.FullTruncated = true
		return waited("cut", "gamma", now, w)
	}
	omitted := waited("omitted", "gamma", now)
	omitted.Call.OmittedWaits = 2
	bucketed := summaryRecord("bucketed", now)
	bucketed.Call.Project = "gamma"
	bucketed.Call.Summaries.Waits = waitBucket(false)
	overflowed := summaryRecord("overflowed", now)
	overflowed.Call.Project = "gamma"
	overflowed.Call.Summaries.Waits = waitOverflow()
	own := waited("own", "eval", now)
	own.Call.OmittedWaits = 2
	hitOmitted := waited("hit-omitted", "beta", now, accountWait(contract.WaitAdmission, "a", 2, "eval"))
	hitOmitted.Call.OmittedWaits = 1
	hitCut := accountWait(contract.WaitAdmission, "b", 3, "aaa")
	hitCut.FullTruncated = true
	hitWithCut := waited("hit-cut", "beta", now, accountWait(contract.WaitAdmission, "a", 2, "eval"), hitCut)
	for _, tc := range []struct {
		name    string
		records []contract.Record
		partial bool
		calls   int
	}{
		{"nothing missing", []contract.Record{hit}, false, 1},
		{"omitted waits of another project", []contract.Record{hit, omitted}, true, 1},
		{"wait buckets of another project", []contract.Record{hit, bucketed}, true, 1},
		{"a wait overflow of another project", []contract.Record{hit, overflowed}, true, 1},
		{"a cut list without the project", []contract.Record{hit, cut("aaa")}, true, 1},
		{"a cut list with the project", []contract.Record{hit, cut("eval")}, false, 2},
		{"omitted waits of the project itself", []contract.Record{hit, own}, false, 1},
		{"omitted waits of a call in the sample", []contract.Record{hitOmitted}, true, 1},
		{"a cut list without the project in a call in the sample", []contract.Record{hitWithCut}, true, 1},
		{"no sample but omitted waits", []contract.Record{omitted}, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := whileFull(t, statsStore(t, tc.records...), "eval", "").Overall
			if got.WaitsPartial != tc.partial || got.Calls != tc.calls {
				t.Fatalf("partial %v calls %d, want %v %d", got.WaitsPartial, got.Calls, tc.partial, tc.calls)
			}
			if tc.calls == 0 && (len(got.Waits) != 0 || !got.LastCallAt.IsZero() || len(got.Buckets) != 0) {
				t.Fatalf("empty answer %+v", got)
			}
			if tc.calls > 0 && (len(got.Waits) != 1 || got.Waits["admission"].Count != tc.calls) {
				t.Fatalf("waits %+v, want only the %d admission samples", got.Waits, tc.calls)
			}
		})
	}
}

func TestWhileFullGroupsKeepTheirOwnEvidence(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	two := waited("two", "beta", now, accountWait(contract.WaitAdmission, "a", 2, "eval"), accountWait(contract.WaitAdmission, "b", 5, "other"))
	two.Call.Attempts = append(two.Call.Attempts, contract.AttemptRecord{Account: "b", Model: "example", Adapter: "fake2", Start: now})
	cut := accountWait(contract.WaitAdmission, "b", 7, "zzz")
	cut.FullTruncated = true
	other := waited("other", "gamma", now, cut)
	other.Call.Attempts[0].Account = "b"
	s := statsStore(t, two, other)
	byKey := func(dimension string) (map[string]bool, map[string]int) {
		partial, samples := map[string]bool{}, map[string]int{}
		for _, g := range whileFull(t, s, "eval", dimension).Groups {
			partial[g.Key], samples[g.Key] = g.WaitsPartial, g.Waits["admission"].Count
		}
		return partial, samples
	}
	partial, samples := byKey("account")
	if !maps.Equal(partial, map[string]bool{"a": false, "b": true}) || !maps.Equal(samples, map[string]int{"a": 1, "b": 0}) {
		t.Fatalf("account groups: partial %v samples %v", partial, samples)
	}
	if partial, _ = byKey("project"); !maps.Equal(partial, map[string]bool{"beta": false}) {
		t.Fatalf("project groups: partial %v", partial)
	}
	partial, _ = byKey("adapter")
	if !maps.Equal(partial, map[string]bool{"fake": false, "fake2": false}) {
		t.Fatalf("adapter groups: partial %v", partial)
	}
	if got := whileFull(t, s, "eval", "").Overall; !got.WaitsPartial || got.Calls != 1 {
		t.Fatalf("total %+v", got)
	}
}

func TestALineWithFullListsAtTheWorstSizeIsKept(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	var names []string
	for i := 0; ; i++ {
		next := append(names, strings.Repeat("p", 14)+string(rune('a'+i/26))+string(rune('a'+i%26)))
		if text, _ := json.Marshal(next); len(text) > 512 {
			break
		}
		names = next
	}
	text, _ := json.Marshal(names)
	names[len(names)-1] += strings.Repeat("q", 512-len(text))
	if text, _ = json.Marshal(names); len(text) != 512 {
		t.Fatalf("the list is %d bytes", len(text))
	}
	r := recordAt("big", now)
	for i := range 64 {
		r.Call.Waits = append(r.Call.Waits, contract.WaitRecord{Stage: contract.WaitAdmission, Account: strings.Repeat("a", 256), Seq: i + 1, Start: now, Duration: time.Hour, Full: names})
	}
	text, _ = json.Marshal(envelope{Version: 1, Record: r})
	const worst = 12420*64 + 209920
	r.Call.Message = strings.Repeat("m", worst-len(text)+len(r.Call.Message))
	if text, _ = json.Marshal(envelope{Version: 1, Record: r}); len(text) != worst {
		t.Fatalf("line %d bytes, want %d", len(text), worst)
	}
	s := newStoreWith(t, t.TempDir(), 1000, 1)
	scanned(t, s)
	s.ObserveRecord(context.Background(), r)
	got := query(t, s, ledgerapi.Request{Kind: "calls"})
	if got.Total != 1 || len(got.Calls[0].Record.Call.Waits) != 64 || len(got.Calls[0].Record.Call.Waits[0].Full) != len(names) {
		t.Fatalf("total %d", got.Total)
	}
}

func TestWhileFullMatchesTheProjectNameByteForByte(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	s := statsStore(t,
		waited("upper", "A", now, accountWait(contract.WaitAdmission, "a", 2, "a")),
		waited("prefixed", "beta", now, accountWait(contract.WaitAdmission, "a", 4, "project/a")),
	)
	for project, want := range map[string]int{"a": 1, "A": 0, "project/a": 1, "project": 0} {
		if got := whileFull(t, s, project, "").Overall.Calls; got != want {
			t.Errorf("while_full=%s: %d calls, want %d", project, got, want)
		}
	}
}

func TestWhileFullWithAnEventTakesTheCallsThatMeetBoth(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	now := time.Now().Truncate(time.Second)
	proc := now.Add(-time.Hour)
	call := func(id, account string, full ...string) contract.Record {
		r := recordAt(id, now.Add(-5*time.Minute))
		r.ProcessStart, r.Call.Start, r.Call.Project = proc, now.Add(-25*time.Minute), "beta"
		r.Call.Attempts = []contract.AttemptRecord{{Seq: 1, Account: account, Model: "m1", Start: now.Add(-20 * time.Minute), End: contract.AttemptSuccess, FirstEvent: time.Second}}
		r.Call.Waits = []contract.WaitRecord{accountWait(contract.WaitAdmission, account, 2, full...)}
		return r
	}
	cool := contract.Record{Kind: contract.RecordAccountChange, At: now.Add(-30 * time.Minute), AccountID: "a1", ProcessStart: proc, AccountChange: &contract.AccountChange{Transition: contract.TransitionCooldown, Order: 1, Reason: "quota", Until: now.Add(-10 * time.Minute)}}
	for _, r := range []contract.Record{processAt(proc, proc, contract.ProcessStarted), cool, call("both", "a1", "eval"), call("event", "a1"), call("full", "a9", "eval")} {
		s.ObserveRecord(t.Context(), r)
	}
	ready(t, s)
	qctx := poolStoreContext(now)
	events, err := s.Query(t.Context(), qctx, ledgerapi.Request{Kind: ledgerapi.KindPoolEvents})
	if err != nil || len(events.PoolEvents) != 1 {
		t.Fatalf("events %v %+v", err, events.PoolEvents)
	}
	filter := ledgerapi.Filter{Event: events.PoolEvents[0].ID, WhileFull: "eval"}
	for _, f := range []ledgerapi.Filter{filter, {Event: filter.Event}, {WhileFull: "eval"}} {
		got, err := s.Query(t.Context(), qctx, ledgerapi.Request{Kind: "stats", Filter: f, WithEvents: f.Event != ""})
		if err != nil {
			t.Fatal(err)
		}
		want := map[bool]int{true: 1, false: 2}[f == filter]
		if got.Overall.Calls != want || f.WhileFull != "" && got.Overall.Waits["admission"].Count != want {
			t.Errorf("%+v: calls %d waits %+v, want %d", f, got.Overall.Calls, got.Overall.Waits, want)
		}
	}
}
