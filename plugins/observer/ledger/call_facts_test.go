package ledger

import (
	"bytes"
	"compress/flate"
	"encoding/json"
	"io"
	"maps"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

var diffBase = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

func pick[T any](r *rand.Rand, xs ...T) T { return xs[r.IntN(len(xs))] }

func diffUsage(r *rand.Rand) contract.Usage {
	if r.IntN(6) == 0 {
		return nil
	}
	u := contract.Usage{}
	for _, name := range []string{"input_tokens", "output_tokens", "cost", "seconds", "odd\xf4\x90\x80\x80"} {
		if r.IntN(3) == 0 {
			continue
		}
		v := float64(r.IntN(5000))
		if name == "cost" || name == "seconds" {
			v = r.Float64() * 3
		}
		u[name] = contract.Quantity{Value: v, Source: pick(r, contract.SourceMeasured, contract.SourceEstimated, contract.SourceUnavailable, "upstream", "src\xe2\x82")}
	}
	return u
}

func diffTime(r *rand.Rand, around time.Time) time.Time {
	switch r.IntN(40) {
	case 0:
		return time.Time{}
	case 1:
		return time.Unix(0, 0).UTC()
	case 2:
		return time.Date(1600, 1, 1, 0, 0, 0, 1, time.UTC)
	case 3:
		return time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return around.Add(-time.Duration(r.IntN(600_000)) * time.Millisecond).In(pick(r, time.UTC, time.FixedZone("x", 8*3600)))
}

var (
	diffProjects = []string{"", "none", "alpha", "beta", "a|b", "Alpha", "p\xff\xfeq", "cut\xe2\x82", "half\xed\xa0\x80", "long\xc0\x80", "far\xf4\x90\x80\x80"}
	diffAccounts = []string{"", "acct-a", "acct-b", "acct-c", "bad\xffacct", "cut\xe2\x82acct"}
	diffModels   = []string{"", "glm-5", "GLM-5", "qwen", "gpt-x", "m\xed\xa0\x80"}
	diffStages   = []contract.WaitStage{contract.WaitAdmission, contract.WaitRPM, contract.WaitRound, contract.WaitQuotaRestore, contract.WaitContinuation, contract.WaitProject}
	diffCats     = []contract.Category{"", "", "rate_limited", "transient", "quota"}
	diffMarks    = []contract.FailureMark{contract.MarkPushback, contract.MarkUnreached, contract.MarkSkipAdapter, contract.MarkEmptyReply, contract.MarkRefused, "retry_after", "odd\xc0\x80"}
	diffOutcomes = []contract.OutcomeKind{contract.OutcomeSuccess, contract.OutcomeSuccess, contract.OutcomeSuccess, contract.OutcomeExhausted, contract.OutcomeStalled, contract.OutcomeDeadline, contract.OutcomeRefused, contract.OutcomeCanceled, "result_invalid"}
)

func diffBrief(r *rand.Rand, at time.Time) *contract.CallSummaries {
	sm := &contract.CallSummaries{Version: pick(r, 1, 1, 1, 2)}
	for range r.IntN(3) {
		sm.Attempts.Buckets = append(sm.Attempts.Buckets, contract.AttemptBucket{Account: pick(r, diffAccounts...), Adapter: pick(r, "ad1", "ad2", ""), Model: pick(r, diffModels...), Category: pick(r, diffCats...), Admission: pick(r, contract.AdmissionMode("pooled"), "rpm", ""), Status: pick(r, 0, 429, 503), Marks: uint8(r.UintN(32)), Count: 1 + r.IntN(9), FirstAt: diffTime(r, at), LastAt: at, Truncated: r.IntN(4) == 0}) //nolint:gosec
	}
	for range r.IntN(2) {
		sm.Skips.Buckets = append(sm.Skips.Buckets, contract.SkipBucket{Account: pick(r, diffAccounts...), Reason: pick(r, contract.SkipReason("cooling"), "rpm", "quota"), Count: 1 + r.IntN(3)})
	}
	for range r.IntN(3) {
		sm.Waits.Buckets = append(sm.Waits.Buckets, contract.WaitBucket{Stage: pick(r, diffStages...), Account: pick(r, diffAccounts...), Count: 1 + r.IntN(5), TotalNS: int64(r.IntN(9e9)), MaxNS: int64(r.IntN(3e9)), Truncated: r.IntN(5) == 0})
	}
	if r.IntN(3) == 0 {
		sm.Waits.Overflow.Stages = append(sm.Waits.Overflow.Stages, contract.WaitStageTotal{Stage: pick(r, diffStages...), Count: 2, TotalNS: 7e8, MaxNS: 4e8})
	}
	return sm
}

func diffRecord(r *rand.Rand, i int, at time.Time) contract.Record {
	procs := []time.Time{diffBase.Add(-48 * time.Hour), diffBase.Add(-2 * time.Hour)}
	c := &contract.CallRecord{
		Start: diffTime(r, at), Project: pick(r, diffProjects...), DeclaredProject: pick(r, diffProjects...), KeyID: pick(r, "", "k1", "k2", "k\xff"), Session: pick(r, "", "s1", "s2", "s3", "s\xed\xa0\x80", "s"+strconv.Itoa(r.IntN(50))),
		Model: pick(r, diffModels...), CallKind: pick(r, "", "chat", "embeddings"), Protocol: pick(r, "", "openai"), Ingress: pick(r, "", "chat", "messages"), Stream: r.IntN(2) == 0, CacheHit: r.IntN(15) == 0,
		Policy: pick(r, "", "standard", "online"), PolicySource: pick(r, contract.PolicySource(""), "header", "model", "project"), DeadlineSource: pick(r, contract.DeadlineSource(""), "header", "kind"),
		Reason: pick(r, contract.ExhaustedReason(""), "no_sources", "retry_exhausted"), Code: pick(r, "", "", "no_sources", "stalled", "model_not_found", "c\xc0\x80"), Stop: pick(r, contract.CallStop(""), "answered", "client_gone"),
		Message: "m", OmittedAttempts: pick(r, 0, 0, 0, 3), OmittedWaits: pick(r, 0, 0, 0, 2), OmittedSkips: pick(r, 0, 0, 1),
	}
	for k := range r.IntN(5) {
		a := contract.AttemptRecord{Seq: k, Account: pick(r, diffAccounts...), Adapter: pick(r, "ad1", "ad2", ""), Model: pick(r, diffModels...), Admission: pick(r, contract.AdmissionMode("pooled"), "rpm", "immediate", ""), Start: diffTime(r, at), Status: pick(r, 0, 200, 429, 503), Category: pick(r, diffCats...), Usage: diffUsage(r), Error: "e", RequestID: "q"}
		for _, m := range diffMarks {
			if r.IntN(6) == 0 {
				a.Marks = append(a.Marks, m)
			}
		}
		c.Attempts = append(c.Attempts, a)
	}
	for range r.IntN(6) {
		w := contract.WaitRecord{Stage: pick(r, diffStages...), Account: pick(r, diffAccounts...), Start: diffTime(r, at), Duration: time.Duration(r.IntN(3_000_000_000)) + time.Duration(r.IntN(2))*time.Microsecond, FullTruncated: r.IntN(5) == 0}
		for _, p := range diffProjects {
			if r.IntN(4) == 0 {
				w.Full = append(w.Full, p)
			}
		}
		c.Waits = append(c.Waits, w)
	}
	for range r.IntN(4) {
		c.Skips = append(c.Skips, contract.SkipRecord{Account: pick(r, diffAccounts...), Reason: pick(r, contract.SkipReason("cooling"), "rpm", "quota", "why\xff")})
	}
	if r.IntN(4) != 0 {
		c.Stats = &contract.CallStats{Version: pick(r, 1, 1, 1, 2), FailedAttempts: r.IntN(3), BlockedFailures: r.IntN(2), Switches: r.IntN(3), QueuedNS: int64(r.IntN(3e6)), WaitedNS: int64(r.IntN(3e6))}
	}
	if r.IntN(5) == 0 {
		c.Summaries = diffBrief(r, at)
	}
	return contract.Record{Kind: contract.RecordCallEnd, At: at, CallID: strconv.Itoa(1000+r.IntN(i+1)) + pick(r, "", "", "", "", "\xff"), ProcessStart: pick(r, procs...), Status: pick(r, 0, 200, 429, 500), Outcome: pick(r, diffOutcomes...), DirectKey: r.IntN(12) == 0, Usage: diffUsage(r), Call: c}
}

func diffRows(seed uint64, n int) ([]ledgerapi.Summary, map[string]dayState) {
	r, prices := rand.New(rand.NewPCG(seed, 7)), rand.New(rand.NewPCG(seed, 11)) //nolint:gosec
	days := map[string]dayState{}
	var rows []ledgerapi.Summary
	for i := range n {
		at := diffBase.Add(time.Duration(i)*10*24*time.Hour/time.Duration(n) + time.Duration(r.IntN(7200)-3600)*time.Second)
		day := at.Local().Format(dayLayout)
		days[day] = dayState{generation: 1, bases: map[int]int64{0: 0}}
		rec := diffRecord(r, i, at)
		rows = append(rows, summarize(rec, ledgerapi.Summary{Day: day, Offset: int64(i) * 100, DayGeneration: 1, Cost: diffCost(prices, rec)}))
	}
	return rows, days
}

func diffSnap(t *testing.T, seed uint64, n int) snapshot {
	t.Helper()
	rows, days := diffRows(seed, n)
	v := snapshot{days: days, status: ledgerapi.Status{Ready: true}}
	for len(rows) >= 512 {
		b, err := pack(rows[:512])
		if err != nil {
			t.Fatal(err)
		}
		v.blocks, rows = append(v.blocks, b), rows[512:]
	}
	v.tail = rows
	return v
}

func TestCallFactsCoverEveryRowKind(t *testing.T) {
	t.Parallel()
	v := diffSnap(t, 9, 1200)
	n := 0
	for _, b := range v.blocks {
		n += len(b.calls.rows)
	}
	if n != 1024 || len(v.tail) != 1200-1024 || !slices.ContainsFunc(v.blocks, func(b *block) bool { return len(b.calls.briefs) > 0 }) {
		t.Fatalf("rows %d tail %d", n, len(v.tail))
	}
}

func TestPackedRowsAreTheSliceJSON(t *testing.T) {
	t.Parallel()
	v := diffSnap(t, 4, 1024)
	rows, err := v.summaries(ledgerapi.Window{})
	if err != nil {
		t.Fatal(err)
	}
	for k, b := range v.blocks {
		want, err := json.Marshal(rows[k*512 : (k+1)*512])
		if err != nil {
			t.Fatal(err)
		}
		r := flate.NewReader(bytes.NewReader(b.data))
		got, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) || len(b.ends) != 512 || int(b.ends[511]) != len(got)-1 {
			t.Fatalf("block %d: %d bytes, want %d", k, len(got), len(want))
		}
		ords := []int{0, 1, 255, 511}
		some, err := b.rowsAt(ords)
		if err != nil {
			t.Fatal(err)
		}
		for j, o := range ords {
			if !reflect.DeepEqual(some[j], rows[k*512+o]) {
				t.Fatalf("block %d row %d differs", k, o)
			}
		}
	}
}

func factUsage(v callView, list []callUsage) contract.Usage {
	if len(list) == 0 {
		return nil
	}
	u := contract.Usage{}
	for _, x := range list {
		u[v.s(x.name)] = contract.Quantity{Value: x.value, Source: contract.Source(v.s(x.source))}
	}
	return u
}

func orNil[M ~map[K]V, K comparable, V any](m M) M {
	if len(m) == 0 {
		return nil
	}
	return m
}

func factTexts(v callView, refs []uint32) []string {
	var out []string
	for _, i := range refs {
		out = append(out, v.s(i))
	}
	return out
}

func asTexts[T ~string](xs []T) []string {
	var out []string
	for _, x := range xs {
		out = append(out, string(x))
	}
	return out
}

func checkFacts(t *testing.T, where string, v callView, s ledgerapi.Summary, snap snapshot) {
	t.Helper()
	r, c := s.Record, s.Record.Call
	var brief *contract.CallSummaries
	if s.Exact {
		brief = c.Summaries
	}
	var skips []string
	for _, k := range c.Skips {
		skips = append(skips, string(k.Reason))
	}
	type pair struct {
		name      string
		got, want any
	}
	first, last := time.Unix(0, math.MinInt64+1), time.Unix(0, math.MaxInt64)
	held := func(got, want time.Time) bool {
		switch {
		case !want.IsZero() && want.Before(first):
			want = first
		case want.After(last):
			want = last
		}
		return got.Equal(want) && got.IsZero() == want.IsZero()
	}
	pairs := []pair{
		{"project", v.s(v.c.project), c.Project},
		{"declared", v.s(v.c.declared), c.DeclaredProject},
		{"key", v.s(v.c.key), c.KeyID},
		{"session", v.s(v.r.session), c.Session},
		{"model", v.s(v.c.model), c.Model},
		{"kind", v.s(v.c.kind), c.CallKind},
		{"protocol", v.s(v.c.protocol), c.Protocol},
		{"ingress", v.s(v.c.ingress), c.Ingress},
		{"policy", v.s(v.c.policy), c.Policy},
		{"policySource", v.s(v.c.policySource), string(c.PolicySource)},
		{"deadline", v.s(v.c.deadline), string(c.DeadlineSource)},
		{"outcome", v.s(v.c.outcome), string(r.Outcome)},
		{"reason", v.s(v.c.reason), string(c.Reason)},
		{"code", v.s(v.c.code), c.Code},
		{"stop", v.s(v.c.stop), string(c.Stop)},
		{"id", string(v.id()), r.CallID},
		{"status", v.c.status, int64(r.Status)},
		{"attempts", v.c.attempts, int64(s.Attempts)},
		{"failed", v.c.failed, int64(s.FailedAttempts)},
		{"blocked", v.c.blocked, int64(s.BlockedFailures)},
		{"switches", v.c.switches, int64(s.Switches)},
		{"omittedAttempts", v.c.omittedAttempts, int64(c.OmittedAttempts)},
		{"omittedWaits", v.c.omittedWaits, int64(c.OmittedWaits)},
		{"stream", v.flag(callStream), c.Stream},
		{"cacheHit", v.flag(callCacheHit), c.CacheHit},
		{"directKey", v.flag(callDirectKey), r.DirectKey},
		{"switched", v.flag(callSwitched), s.Switched},
		{"exact", v.flag(callExact), s.Exact},
		{"queued", v.r.queuedNS, s.QueuedNS},
		{"waited", v.r.waitedNS, s.WaitedNS},
		{"at", held(v.at(), r.At), true},
		{"start", held(v.start(), c.Start), true},
		{"process", held(v.process(), r.ProcessStart), true},
		{"segment", v.segment(), ledgerapi.SegmentOf(s)},
		{"buckets", v.buckets(), brief},
		{"usage", factUsage(v, v.usageList()), orNil(r.Usage)},
		{"skips", factTexts(v, v.skipReasons()), skips},
		{"visible", snap.viewVisible(v), snap.visible(s)},
		{"cost", cleanCost(v.callCost(c.Attempts)), cleanCost(s.Cost)},
	}
	attempts, waits := v.attemptList(), v.waitList()
	pairs = append(pairs, pair{"attempts listed", len(attempts), len(c.Attempts)}, pair{"waits listed", len(waits), len(c.Waits)})
	for k := range min(len(attempts), len(c.Attempts)) {
		a, want, tr := &attempts[k], c.Attempts[k], v.try(&attempts[k])
		pairs = append(pairs, pair{
			"attempt " + strconv.Itoa(k),
			[]any{v.s(tr.account), v.s(tr.adapter), v.s(tr.model), v.s(tr.category), v.s(tr.admission), tr.status, factUsage(v, v.attemptUsage(a)), factTexts(v, v.marks(a)), v.recovered(a)},
			[]any{want.Account, want.Adapter, want.Model, string(want.Category), string(want.Admission), int64(want.Status), orNil(want.Usage), asTexts(want.Marks), r.Outcome == contract.OutcomeSuccess && want.Category != ""},
		})
	}
	for k := range min(len(waits), len(c.Waits)) {
		w, want := &waits[k], c.Waits[k]
		pairs = append(pairs, pair{
			"wait " + strconv.Itoa(k),
			[]any{time.Duration(w.duration), v.s(w.stage), v.s(w.account), w.truncated, factTexts(v, v.full(w))},
			[]any{want.Duration, string(want.Stage), want.Account, want.FullTruncated, asTexts(want.Full)},
		})
	}
	for _, p := range pairs {
		if !reflect.DeepEqual(p.got, p.want) {
			t.Fatalf("%s %s: facts %#v, rows %#v", where, p.name, p.got, p.want)
		}
	}
}

func diffSnaps(t *testing.T) []snapshot {
	t.Helper()
	var out []snapshot
	for _, run := range []struct {
		seed uint64
		n    int
	}{{1, 1197}, {2, 1294}} {
		v := diffSnap(t, run.seed, run.n)
		if run.seed == 2 {
			v.floor = diffBase.Add(26 * time.Hour)
			day := diffBase.Add(5 * 24 * time.Hour).Local().Format(dayLayout)
			st := v.days[day]
			st.generation = 2
			v.days[day] = st
		}
		out = append(out, v)
	}
	return out
}

func TestCallFactsMatchTheDecodedRows(t *testing.T) {
	t.Parallel()
	for si, v := range diffSnaps(t) {
		source, _ := diffRows([]uint64{1, 2}[si], []int{1197, 1294}[si])
		for bi, b := range v.blocks {
			rows, err := b.rows()
			if err != nil {
				t.Fatal(err)
			}
			for i := range rows {
				if rows[i].Cost != nil {
					t.Fatalf("seed %d: the summary JSON of row %d carries a cost", si, i)
				}
				rows[i].Cost = source[bi*512+i].Cost
				checkFacts(t, "seed "+strconv.Itoa(si)+" sealed", b.calls.view(i, bi), rows[i], v)
			}
		}
		tail, err := projectCalls(v.tail, false)
		if err != nil {
			t.Fatal(err)
		}
		for i := range v.tail {
			checkFacts(t, "seed "+strconv.Itoa(si)+" tail", tail.view(i, -1), v.tail[i], v)
		}
	}
}

func TestCallListTiesFallBackToProcessThenID(t *testing.T) {
	t.Parallel()
	at := diffBase.Add(time.Hour)
	early, late := diffBase.Add(-2*time.Hour), diffBase.Add(-time.Hour)
	order := []struct {
		id   string
		proc time.Time
	}{{"2", late}, {"10", early}, {"1", late}, {"2", early}, {"10", late}, {"1", early}}
	var rows []ledgerapi.Summary
	for i := range 1200 {
		pick := order[i%len(order)]
		rec := contract.Record{
			Kind: contract.RecordCallEnd, At: at, CallID: pick.id, ProcessStart: pick.proc, Status: 200, Outcome: contract.OutcomeSuccess, Usage: contract.Usage{"tokens": {Value: 7}},
			Call: &contract.CallRecord{Start: at.Add(-time.Second), Project: "p", Model: "m", Attempts: []contract.AttemptRecord{{Account: "a"}}},
		}
		rows = append(rows, summarize(rec, ledgerapi.Summary{Day: at.Local().Format(dayLayout), Offset: int64(i), DayGeneration: 1}))
	}
	v := snapshot{days: map[string]dayState{at.Local().Format(dayLayout): {generation: 1, bases: map[int]int64{0: 0}}}, status: ledgerapi.Status{Ready: true}}
	for len(rows) >= 512 {
		b, err := pack(rows[:512])
		if err != nil {
			t.Fatal(err)
		}
		v.blocks, rows = append(v.blocks, b), rows[512:]
	}
	v.tail = rows
	for _, sort := range []string{"", "start", "duration", "attempts", "status", "project", "model", "usage"} {
		for _, desc := range []bool{false, true} {
			groups := []int{5, 1, 3, 2, 4, 0}
			if desc {
				slices.Reverse(groups)
			}
			var want []int64
			for _, g := range groups {
				for i := g; i < 1200; i += len(order) {
					want = append(want, int64(i))
				}
			}
			refs, err := v.callRefs(ledgerapi.Window{})
			if err != nil {
				t.Fatal(err)
			}
			q := ledgerapi.Request{Kind: "calls", Sort: sort, Measure: map[bool]string{true: "tokens"}[sort == "usage"], Desc: desc, Limit: 500}
			_, page := pageCalls(refs, q)
			got := make([]int64, len(page))
			for k := range page {
				got[k] = page[k].r.offset
			}
			if !slices.Equal(got, want[:500]) {
				t.Errorf("sort %q desc %v: offsets %v, want %v", sort, desc, got, want[:500])
			}
		}
	}
	v.blocks, v.tail = nil, nil
	for i, start := range []time.Time{at.Add(-time.Second), {}, time.Unix(0, 0).UTC()} {
		rec := contract.Record{Kind: contract.RecordCallEnd, At: at, CallID: strconv.Itoa(i + 1), ProcessStart: early, Outcome: contract.OutcomeSuccess, Call: &contract.CallRecord{Start: start}}
		v.tail = append(v.tail, summarize(rec, ledgerapi.Summary{Day: at.Local().Format(dayLayout), Offset: int64(i), DayGeneration: 1}))
	}
	refs, err := v.callRefs(ledgerapi.Window{})
	if err != nil {
		t.Fatal(err)
	}
	if _, page := pageCalls(refs, ledgerapi.Request{Kind: "calls", Sort: "duration", Desc: true}); len(page) != 3 || string(page[0].id())+string(page[1].id())+string(page[2].id()) != "231" {
		t.Errorf("longest first with a zero and a Unix-epoch start: %d rows, want the calls 2, 3, 1", len(page))
	}
}

func TestEverySessionCountsOnceInItsGroups(t *testing.T) {
	t.Parallel()
	rows, days := costRows(6*512+100, costEnd)
	for i := range rows {
		c := rows[i].Record.Call
		switch {
		case i%9 == 0:
			c.Session = ""
		case i%3 == 0:
			c.Session = "again-" + strconv.Itoa(i%40)
		}
	}
	v := costSnap(t, rows, days)
	for _, dimension := range []string{"", "project", "code", "session", pricingapi.ByAccount, pricingapi.ByCategory} {
		all, groups := map[string]bool{}, map[string]map[string]bool{}
		for i := range rows {
			c := rows[i].Record.Call
			keys := []string{map[string]string{"project": c.Project, "code": c.Code, "session": c.Session}[dimension]}
			if attemptLevel(dimension) {
				keys = nil
				for _, a := range c.Attempts {
					id, _ := attemptDimension(dimension, a.Account, a.Adapter, a.Model, a.Category)
					keys = append(keys, id)
				}
			}
			for _, key := range keys {
				if groups[key] == nil {
					groups[key] = map[string]bool{}
				}
				if c.Session != "" {
					all[c.Session], groups[key][c.Session] = true, true
				}
			}
		}
		got, err := new(store).compute(ledgerapi.Request{Kind: "stats", Dimension: dimension}, v)
		if err != nil {
			t.Fatal(err)
		}
		if got.Overall.Sessions != len(all) || dimension != "" && len(got.Groups) != len(groups) {
			t.Errorf("by %q: %d sessions in %d groups, want %d in %d", dimension, got.Overall.Sessions, len(got.Groups), len(all), len(groups))
		}
		for _, g := range got.Groups {
			if g.Sessions != len(groups[g.Key]) {
				t.Errorf("by %q: %q has %d sessions, want %d", dimension, g.Key, g.Sessions, len(groups[g.Key]))
			}
		}
	}
}

func TestStatisticsAgreeWithAndWithoutAGroupGoroutine(t *testing.T) {
	t.Parallel()
	for si, v := range diffSnaps(t) {
		for _, dim := range []string{"", "project", "account", "wait_account"} {
			var held atomic.Int32
			var answers [2][]byte
			for k, spare := range []func() (func(), bool){func() (func(), bool) { held.Add(1); return func() { held.Add(-1) }, true }, func() (func(), bool) { return nil, false }} {
				refs, err := v.callRefs(ledgerapi.Window{})
				if err != nil {
					t.Fatal(err)
				}
				n, sum, groups, span := statistics(refs, dim, ledgerapi.Window{}, "", "USD", spare)
				if answers[k], err = json.Marshal([]any{n, sum, groups, span}); err != nil {
					t.Fatal(err)
				}
			}
			if held.Load() != 0 || !bytes.Equal(answers[0], answers[1]) {
				t.Errorf("seed %d dimension %q: %d slots kept; with a group goroutine %.200s, without %.200s", si, dim, held.Load(), answers[0], answers[1])
			}
		}
	}
}

var callFieldUse = map[string]string{
	"Summary.Record": "projected", "Summary.Day": "projected", "Summary.Offset": "projected", "Summary.Segment": "projected", "Summary.DayGeneration": "projected",
	"Summary.Attempts": "projected", "Summary.BlockedFailures": "projected", "Summary.Switched": "projected", "Summary.Exact": "projected", "Summary.UnknownVersion": "unread",
	"Summary.FailedAttempts": "projected", "Summary.Switches": "projected", "Summary.QueuedNS": "projected", "Summary.WaitedNS": "projected",
	"Summary.Cost": "projected", "CallCost.Currency": "projected", "CallCost.PriceVersion": "projected", "CallCost.Attempts": "projected", "CallCost.Omitted": "projected",
	"AttemptCost.Seq": "joined", "AttemptCost.Account": "joined", "AttemptCost.Adapter": "joined", "AttemptCost.CostMicros": "projected", "AttemptCost.ListCostMicros": "projected", "AttemptCost.PriceSource": "projected",
	"OmittedCost.Account": "projected", "OmittedCost.Adapter": "projected", "OmittedCost.Attempts": "projected", "OmittedCost.CostMicros": "projected", "OmittedCost.ListCostMicros": "projected",
	"OmittedCost.Unpriced": "projected", "OmittedCost.ListUnpriced": "projected",
	"Record.Kind": "unread", "Record.At": "projected", "Record.CallID": "projected", "Record.Seq": "unread", "Record.AccountID": "unread", "Record.DirectKey": "projected",
	"Record.Category": "unread", "Record.Outcome": "projected", "Record.Status": "projected", "Record.FirstEvent": "unread", "Record.Generation": "unread",
	"Record.Usage": "projected", "Record.ProcessStart": "projected", "Record.Call": "projected", "Record.AccountChange": "unread", "Record.Process": "unread",
	"Quantity.Value": "projected", "Quantity.Source": "projected",
	"CallRecord.Start": "projected", "CallRecord.Project": "projected", "CallRecord.DeclaredProject": "projected", "CallRecord.KeyID": "projected", "CallRecord.Session": "projected",
	"CallRecord.Model": "projected", "CallRecord.CallKind": "projected", "CallRecord.Protocol": "projected", "CallRecord.Ingress": "projected", "CallRecord.Stream": "projected",
	"CallRecord.CacheHit": "projected", "CallRecord.Policy": "projected", "CallRecord.PolicySource": "projected", "CallRecord.Deadline": "unread", "CallRecord.DeadlineSource": "projected",
	"CallRecord.Reason": "projected", "CallRecord.Code": "projected", "CallRecord.Message": "unread", "CallRecord.RetryAfter": "unread", "CallRecord.UpstreamErrorBody": "unread",
	"CallRecord.SentHeaders": "unread", "CallRecord.Stop": "projected", "CallRecord.Released": "unread", "CallRecord.Keepalives": "unread", "CallRecord.Attempts": "projected",
	"CallRecord.Waits": "projected", "CallRecord.Skips": "projected", "CallRecord.OmittedAttempts": "projected", "CallRecord.OmittedWaits": "projected", "CallRecord.OmittedSkips": "unread",
	"CallRecord.Stats": "unread", "CallRecord.Summaries": "whole",
	"AttemptRecord.Seq": "joined", "AttemptRecord.Round": "unread", "AttemptRecord.Sub": "unread", "AttemptRecord.Continues": "unread", "AttemptRecord.Account": "projected",
	"AttemptRecord.Adapter": "projected", "AttemptRecord.Model": "projected", "AttemptRecord.UpstreamModel": "unread", "AttemptRecord.Admission": "projected", "AttemptRecord.AdmissionWait": "unread",
	"AttemptRecord.Start": "unread", "AttemptRecord.Sent": "unread", "AttemptRecord.FirstEvent": "unread", "AttemptRecord.Generation": "unread", "AttemptRecord.Reasks": "unread",
	"AttemptRecord.End": "unread", "AttemptRecord.StopReason": "unread", "AttemptRecord.Status": "projected", "AttemptRecord.Category": "projected", "AttemptRecord.Marks": "projected",
	"AttemptRecord.Cooled": "unread", "AttemptRecord.Probe": "unread", "AttemptRecord.Breaker": "unread", "AttemptRecord.Next": "unread", "AttemptRecord.Judge": "unread",
	"AttemptRecord.RequestID": "unread", "AttemptRecord.Usage": "projected", "AttemptRecord.Error": "unread",
	"WaitRecord.Stage": "projected", "WaitRecord.Account": "projected", "WaitRecord.Seq": "unread", "WaitRecord.Start": "unread", "WaitRecord.Duration": "projected",
	"WaitRecord.Full": "projected", "WaitRecord.FullTruncated": "projected",
	"SkipRecord.Round": "unread", "SkipRecord.Account": "unread", "SkipRecord.Model": "unread", "SkipRecord.Reason": "projected", "SkipRecord.Cause": "unread", "SkipRecord.Until": "unread",
}

var filterElsewhere = map[string]bool{"Event": true, "EventImpact": true, "WhileFull": true}

func narrowingFilters() []ledgerapi.Filter {
	yes, no := true, false
	return []ledgerapi.Filter{
		{Project: "alpha"},
		{ProjectNone: true},
		{DeclaredProject: "beta"},
		{DeclaredProjectNone: true},
		{KeyID: "k1"},
		{KeyIDs: &[]string{"k1", "k2"}},
		{Session: "s2"},
		{Model: "glm-5"},
		{Policy: "online"},
		{PolicySource: "project"},
		{DeadlineSource: "kind"},
		{CallKind: "chat"},
		{Protocol: "openai"},
		{Ingress: "messages"},
		{Outcome: "success"},
		{Reason: "no_sources"},
		{Code: "stalled"},
		{Stop: "answered"},
		{Account: "acct-a"},
		{Adapter: "ad1"},
		{CandidateModel: "GLM-5"},
		{Category: "rate_limited"},
		{Mark: "pushback"},
		{Admission: "rpm"},
		{SkipReason: "cooling"},
		{Status: 200},
		{UpstreamStatus: 429},
		{Stream: &yes},
		{CacheHit: &no},
		{DirectKey: &yes},
		{FailedAttempts: &yes},
		{Switched: &no},
		{CodeMissing: &yes},
		{Queued: &yes},
		{Waited: &no},
		{Segment: "recovered"},
		{CallID: "1003"},
		{PricingStatus: "priced"},
		{CostMissing: &yes},
		{ListUnpriced: &no},
	}
}

func walkFields(t *testing.T, typ reflect.Type, seen map[string]bool) {
	for i := range typ.NumField() {
		f := typ.Field(i)
		if !f.IsExported() {
			continue
		}
		key := typ.Name() + "." + f.Name
		seen[key] = true
		use, ok := callFieldUse[key]
		if !ok {
			t.Errorf("%s is not sorted: put it in the call facts if a query reads it, else mark it unread", key)
			continue
		}
		inner := f.Type
		for inner.Kind() == reflect.Pointer || inner.Kind() == reflect.Slice || inner.Kind() == reflect.Map {
			inner = inner.Elem()
		}
		if use == "projected" && inner.Kind() == reflect.Struct && inner != reflect.TypeFor[time.Time]() && !seen[inner.Name()] {
			seen[inner.Name()] = true
			walkFields(t, inner, seen)
		}
	}
}

func TestCallFactsKeepEveryFieldTheQueriesRead(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	walkFields(t, reflect.TypeFor[ledgerapi.Summary](), seen)
	for _, key := range slices.Sorted(maps.Keys(callFieldUse)) {
		if !seen[key] {
			t.Errorf("%s is sorted but no longer a field", key)
		}
	}
	nonZero := map[string]bool{}
	mark := func(x any) {
		rv := reflect.ValueOf(x)
		for i := range rv.NumField() {
			if !rv.Field(i).IsZero() {
				nonZero[rv.Type().Name()+"."+rv.Type().Field(i).Name] = true
			}
		}
	}
	var flags uint8
	for _, v := range diffSnaps(t) {
		facts := []*callFacts{}
		for _, b := range v.blocks {
			facts = append(facts, b.calls)
		}
		tail, err := projectCalls(v.tail, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range append(facts, tail) {
			for _, x := range f.rows {
				mark(x)
			}
			for _, x := range f.shapes {
				mark(x)
				flags |= x.flags
			}
			for _, x := range f.tries {
				mark(x)
			}
			for _, x := range f.attempts {
				mark(x)
			}
			for _, x := range f.waits {
				mark(x)
			}
			for _, x := range f.usage {
				mark(x)
			}
			for _, x := range f.costs.wide {
				mark(x)
			}
			for _, x := range f.costs.tags {
				mark(x)
			}
			for _, x := range f.costs.omitted {
				mark(x)
			}
		}
		all, err := v.callRefs(ledgerapi.Window{})
		if err != nil {
			t.Fatal(err)
		}
		whole := 0
		for range all {
			whole++
		}
		set := map[string]bool{}
		for _, f := range narrowingFilters() {
			rv := reflect.ValueOf(f)
			for i := range rv.NumField() {
				if !rv.Field(i).IsZero() {
					set[rv.Type().Field(i).Name] = true
				}
			}
			n := 0
			for range matchCalls(all, ledgerapi.Request{Filter: f, Currency: "USD"}) {
				n++
			}
			if n == 0 || n == whole {
				t.Errorf("filter %+v keeps %d of %d calls: it must narrow them", f, n, whole)
			}
		}
		ft := reflect.TypeFor[ledgerapi.Filter]()
		for i := range ft.NumField() {
			if name := ft.Field(i).Name; !set[name] && !filterElsewhere[name] {
				t.Errorf("Filter.%s is set by no narrowing case", name)
			}
		}
	}
	for _, typ := range []reflect.Type{reflect.TypeFor[callRow](), reflect.TypeFor[callShape](), reflect.TypeFor[tryShape](), reflect.TypeFor[callAttempt](), reflect.TypeFor[callWait](), reflect.TypeFor[callUsage](), reflect.TypeFor[wideCost](), reflect.TypeFor[costTag](), reflect.TypeFor[omittedCost]()} {
		for i := range typ.NumField() {
			if name := typ.Name() + "." + typ.Field(i).Name; !nonZero[name] {
				t.Errorf("%s is zero in every row: it is not filled", name)
			}
		}
	}
	for bit := uint8(1); bit <= callHasCost; bit <<= 1 {
		if flags&bit == 0 {
			t.Errorf("call flag %d is never set", bit)
		}
	}
}
