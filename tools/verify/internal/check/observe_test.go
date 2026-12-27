package check

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/fakeup"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

var seeded = record.Mode{Chunks: 4, P5xx: 0.3}

func clean(fault string, status int, m *record.Mode) record.Upstream {
	u := record.Upstream{RequestID: "up-x", Account: "a1", Protocol: "chat", Model: "m", Stream: true, Fault: fault, Status: status, ArriveNS: int64(time.Second), LastNS: int64(2 * time.Second), EndNS: int64(2 * time.Second)}
	if m != nil {
		u.Draw = &record.Draw{Mode: *m}
	}
	return u
}

func sent(u record.Upstream, frames int) record.Upstream {
	u.ContentFrames, u.ContentBytes = frames, fakeup.Bytes(frames)
	if frames > 0 {
		u.FirstNS = int64(1500 * ms)
	}
	return u
}

func TestObservationJudgesEachRowAsOneObservation(t *testing.T) {
	slow := record.Mode{Kind: fakeup.KindErr5xx, Status: 529, Chunks: 4}
	cut := func(u record.Upstream, kill bool) record.Upstream {
		u.CutByUs, u.CutByKill = true, kill
		return u
	}
	gone := func(u record.Upstream) record.Upstream {
		u.GoneEarly, u.LastNS = true, 0
		return u
	}
	quiet := func(u record.Upstream) record.Upstream { u.Status = 0; return u }
	flat := sent(clean("ok", 200, &seeded), 4)
	flat.Stream = false
	nonStreamDrop := sent(clean("drop_mid", 200, &seeded), 4)
	nonStreamDrop.Stream = false
	lostBytes := sent(clean("ok", 200, &seeded), 4)
	lostBytes.ContentBytes--
	unset := clean("ok", 200, &seeded)
	unset.LastNS = 0
	good := []record.Upstream{
		sent(clean("ok", 200, &seeded), 4), flat, nonStreamDrop,
		clean("rate429", 429, &seeded), clean("dead", 401, nil), clean("err5xx", 503, &seeded), clean("err5xx", 529, &slow), clean("err5xx", 502, nil),
		cut(clean("drop_before", 200, &seeded), false), cut(sent(clean("drop_mid", 200, &seeded), 2), false), cut(sent(clean("drop_mid", 200, nil), 1), false),
		cut(quiet(clean("ok", 0, &seeded)), true), cut(sent(clean("ok", 200, &seeded), 1), true), cut(quiet(clean("hang", 0, &seeded)), true),
		gone(quiet(clean("ok", 0, &seeded))), gone(sent(clean("ok", 200, &seeded), 2)), gone(quiet(clean("hang", 0, nil))),
		clean("empty", 200, &seeded),
	}
	for i, u := range good {
		if why := Observation(&u); why != "" {
			t.Errorf("consistent row %d (%s %d) rejected: %s", i, u.Fault, u.Status, why)
		}
	}
	bad := []struct {
		u    record.Upstream
		want string
	}{
		{clean("ok", 503, &seeded), "ok with HTTP 503, the fixture streams it with 200"},
		{sent(clean("err5xx", 200, &seeded), 4), "err5xx with HTTP 200, the fixture answers it with 503"},
		{clean("err5xx", 503, &slow), "err5xx with HTTP 503, the fixture answers it with 529"},
		{clean("err5xx", 200, nil), "err5xx with HTTP 200, the fixture answers it with a 5xx status"},
		{clean("rate429", 200, &seeded), "rate429 with HTTP 200, the fixture answers it with 429"},
		{clean("dead", 503, nil), "dead with HTTP 503, the fixture answers it with 401"},
		{sent(clean("rate429", 429, nil), 1), "rate429 with HTTP 429 also carries a cut"},
		{cut(clean("dead", 401, nil), false), "dead with HTTP 401 also carries a cut"},
		{clean("teapot", 200, nil), `unknown fault kind "teapot"`},
		{sent(clean("ok", 200, &seeded), 3), "ok: finished after 3 frames, its mode sends 4"},
		{lostBytes, "ok: 11 content bytes in 4 frames, the fixture's tokens make 12"},
		{sent(clean("ok", 200, &seeded), 5), "ok: 5 frames, its mode sends at most 4"},
		{func() record.Upstream { u := clean("ok", 200, &seeded); u.ContentFrames = 2000000; return u }(), "ok: 2000000 frames, more than the 1048576 any answer of this fixture has"},
		{func() record.Upstream { u := clean("ok", 200, &seeded); u.ContentFrames = -1; return u }(), "ok: -1 frames, more than the 1048576 any answer of this fixture has"},
		{func() record.Upstream { u := clean("ok", 200, nil); u.ContentFrames = -1; return u }(), "ok: -1 frames, more than the 1048576 any answer of this fixture has"},
		{clean("drop_before", 200, &seeded), "drop_before: a dropped stream finished uncut"},
		{cut(sent(clean("drop_mid", 200, &seeded), 1), false), "drop_mid: cut after 1 frames, its mode cuts after 2"},
		{cut(sent(clean("drop_before", 200, nil), 1), false), "drop_before: cut with content true"},
		{cut(sent(clean("ok", 200, &seeded), 2), false), "ok: cut by the fixture, which cuts only dropped streams"},
		{clean("hang", 200, &seeded), "hang: ended without a kill or the gateway going away"},
		{func() record.Upstream { u := clean("ok", 200, &seeded); u.CutByKill = true; return u }(), "ok: cut by a kill but not cut"},
		{func() record.Upstream { u := gone(clean("ok", 200, &seeded)); u.LastNS = 1; return u }(), "ok: the gateway went away from a cut or finished answer"},
		{quiet(clean("ok", 0, &seeded)), "ok with HTTP 0: neither finished"},
		{unset, "ok with HTTP 200: neither finished"},
		{sent(quiet(clean("ok", 0, &seeded)), 2), "ok: content without a status"},
		{cut(quiet(clean("ok", 0, &seeded)), true), ""},
	}
	for _, tc := range bad {
		why := Observation(&tc.u)
		if tc.want == "" {
			why = Observation(&record.Upstream{Fault: tc.u.Fault, Status: tc.u.Status, CutByUs: tc.u.CutByUs, CutByKill: tc.u.CutByKill, Stream: true})
			tc.want = "a kill cut without a cut time"
		}
		if !strings.Contains(why, tc.want) {
			t.Errorf("%s %d: %q, want %q", tc.u.Fault, tc.u.Status, why, tc.want)
		}
	}
}

func TestInconsistentRowsRefuseTheRunAndAreNotCounted(t *testing.T) {
	f, r := base()
	f.up(r[3]).Status = 503
	res := run(t, f.in, "no_lost_calls", Fail, "upstream_row_inconsistent: up-4 on a3: ok with HTTP 503")
	if res.Values["join_problems"].(map[string]int)["upstream_row_inconsistent"] != 1 {
		t.Fatalf("problems %v", res.Values["join_problems"])
	}
	expect(t, find(Run(f.in), "healthy_success"), Fail, "refused:")
	u := record.Upstream{Fault: "ok", Status: 503, LastNS: 1}
	if Class(&u) != "inconsistent" || inventoryKind(&u) != "" {
		t.Fatalf("class %s inventory %q", Class(&u), inventoryKind(&u))
	}
	u = record.Upstream{Fault: "err5xx", Status: 200, LastNS: 1}
	if inventoryKind(&u) != "" {
		t.Fatal("an err5xx label on a 200 counted as a 5xx observation")
	}
	u = record.Upstream{Fault: "err5xx", Status: 503, LastNS: 1}
	if inventoryKind(&u) != "5xx" || Class(&u) != "5xx" {
		t.Fatal("a consistent 5xx is not counted")
	}
	u = record.Upstream{Fault: "err5xx", Status: 500, LastNS: 1, Draw: &record.Draw{Mode: seeded}}
	if inventoryKind(&u) != "" || Class(&u) != "inconsistent" {
		t.Fatalf("an err5xx on 500 under a mode answering 503: class %s inventory %q", Class(&u), inventoryKind(&u))
	}
	u = record.Upstream{Fault: "rate429", Status: 429, LastNS: 1, ContentFrames: 2}
	if inventoryKind(&u) != "" {
		t.Fatal("a 429 carrying content counted as a 429 observation")
	}
	u = record.Upstream{Fault: "unknown_key", Status: 401, LastNS: 1}
	if Class(&u) != "inconsistent" {
		t.Fatalf("an unlisted label classed %s", Class(&u))
	}
	u = record.Upstream{Fault: "empty", Status: 200, LastNS: 1}
	if Class(&u) != "other" {
		t.Fatalf("an empty answer classed %s", Class(&u))
	}
}

func TestStatusMustAgreeWithTheLedgerAttempt(t *testing.T) {
	cases := []struct {
		u    record.Upstream
		a    record.LedgerAttempt
		want bool
	}{
		{record.Upstream{Fault: "err5xx", Status: 200, LastNS: 1}, record.LedgerAttempt{Status: 503, End: "failure"}, false},
		{record.Upstream{Fault: "err5xx", Status: 503, LastNS: 1}, record.LedgerAttempt{Status: 503, End: "failure"}, true},
		{record.Upstream{Fault: "ok", Status: 200, LastNS: 1}, record.LedgerAttempt{Status: 0, End: "success"}, true},
		{record.Upstream{Fault: "ok", Status: 200, LastNS: 1}, record.LedgerAttempt{Status: 0, End: "failure"}, false},
		{record.Upstream{Fault: "ok", Status: 200, GoneEarly: true}, record.LedgerAttempt{Status: 0, End: "stopped"}, true},
		{record.Upstream{Fault: "ok", Status: 200, GoneEarly: true}, record.LedgerAttempt{Status: 502, End: "failure"}, false},
		{record.Upstream{Fault: "ok", Status: 200}, record.LedgerAttempt{Status: 0, End: "success"}, false},
		{record.Upstream{Fault: "drop_before", Status: 200, CutByUs: true, LastNS: 1}, record.LedgerAttempt{Status: 502, End: "failure"}, true},
	}
	for i, tc := range cases {
		if got := statusAgrees(&tc.a, &tc.u); got != tc.want {
			t.Errorf("case %d: %+v against %+v = %v", i, tc.u, tc.a, got)
		}
	}
	f, _ := multiAttempt(clean("err5xx", 503, nil), 503)
	only(t, f.in, (*world).noLostCalls, Pass, "")
	f.in.Upstream[len(f.in.Upstream)-1].Status = 200
	res := only(t, f.in, (*world).noLostCalls, Fail, "status_differs: up-90 upstream 200 (err5xx), attempt 503 failure")
	if p := res.Values["join_problems"].(map[string]int); p["status_differs"] != 1 || p["upstream_row_inconsistent"] != 1 {
		t.Fatalf("problems %v", p)
	}
}

func multiAttempt(earlier record.Upstream, status int) (*fx, []ref) {
	f, r := base()
	lc, c := f.lc(r[1]), f.cl(r[1])
	lc.Attempts[0].Seq, lc.Attempts[0].Start = 2, at(4*time.Second+5*ms)
	lc.Attempts = append([]record.LedgerAttempt{{Seq: 1, Account: "a1", Adapter: "openai-compat", Admission: "immediate", Start: at(4*time.Second + ms), Sent: true, End: "failure", Status: status, RequestID: "up-90"}}, lc.Attempts...)
	earlier.RequestID, earlier.Marker, earlier.Account, earlier.ArriveNS, earlier.EndNS = "up-90", c.Marker, "a1", int64(4*time.Second+2*ms), int64(4*time.Second+4*ms)
	earlier.LastNS = earlier.EndNS
	f.in.Upstream = append(f.in.Upstream, earlier)
	return f, r
}

func TestPassthroughContentIsComparedWithTheFinalAnswer(t *testing.T) {
	fiveOhThree := func() (*fx, []ref) { return multiAttempt(clean("err5xx", 503, nil), 503) }
	dropped := func() (*fx, []ref) {
		u := clean("drop_before", 200, nil)
		u.CutByUs = true
		return multiAttempt(u, 502)
	}
	for name, mk := range map[string]func() (*fx, []ref){"after 503": fiveOhThree, "after drop_before": dropped} {
		f, r := mk()
		only(t, f.in, (*world).noLostCalls, Pass, "")
		f.cl(r[1]).ContentBytes, f.cl(r[1]).ContentFrames = 1, 1
		only(t, f.in, (*world).noLostCalls, Fail, "call-2 delivered 1 content bytes in 1 frames, its final upstream answer up-2 sent 10 in 5")
		f, r = mk()
		f.cl(r[1]).ContentFrames = 4
		res := only(t, f.in, (*world).noLostCalls, Fail, "call-2 delivered 10 content bytes in 4 frames")
		if res.Values["content_mismatch"] != 1 {
			t.Fatalf("%s: values %v", name, res.Values)
		}
	}
	early := clean("drop_mid", 200, nil)
	early.CutByUs, early.FirstNS, early.ContentFrames, early.ContentBytes = true, int64(4*time.Second+3*ms), 2, 6
	f, _ := multiAttempt(early, 502)
	only(t, f.in, (*world).noLostCalls, Fail, "call-2 succeeded on attempt 2 after up-90 on a1 had already sent 6 content bytes in 2 frames")
	f, r := fiveOhThree()
	f.in.Accounts[1].Adapter, f.att(r[1], 1).Adapter, f.up(r[1]).Protocol = "anthropic", "anthropic", "messages"
	f.cl(r[1]).ContentBytes = 7
	only(t, f.in, (*world).noLostCalls, Pass, "")
}

func drawRow(acct string, n uint64, m record.Mode, arrive time.Duration) record.Upstream {
	fault := fakeup.Pick(7, acct, n, m)
	u := record.Upstream{RequestID: acct + "-" + strconv.FormatUint(n, 10), Account: acct, Protocol: "chat", Model: "m", Stream: true, Fault: fault, ArriveNS: int64(arrive), LastNS: int64(arrive + ms), EndNS: int64(arrive + ms), Draw: &record.Draw{Ordinal: n, Mode: m}}
	switch fault {
	case fakeup.KindOK:
		u = sent(u, m.Chunks)
		u.FirstNS, u.Status = int64(arrive), 200
	case fakeup.KindErr5xx:
		u.Status = fakeup.ErrorStatus(m)
	case fakeup.KindRate429:
		u.Status = 429
	}
	return u
}

func drawFixture() *fx {
	f := newFx(AccountLimit{ID: "a1"}, AccountLimit{ID: "a2"})
	fixed := record.Mode{Kind: fakeup.KindRate429, Chunks: 4}
	f.in.Seed, f.in.Modes = 7, map[string][]ModeStep{"a1": {{Mode: seeded}, {At: 10 * time.Second, Mode: fixed}}, "a2": {{Mode: seeded}}}
	for n := range uint64(6) {
		f.in.Upstream = append(f.in.Upstream, drawRow("a1", n, seeded, time.Duration(n+1)*time.Second))
	}
	f.in.Upstream = append(f.in.Upstream, drawRow("a1", 6, fixed, 11*time.Second), drawRow("a1", 7, fixed, 12*time.Second))
	for n := range uint64(3) {
		f.in.Upstream = append(f.in.Upstream, drawRow("a2", n, seeded, time.Duration(n+1)*time.Second))
	}
	return f
}

var drawNotes = []string{"upstream_row_without_draw", "draw_on_unscripted_account", "draw_ordinal_out_of_sequence", "draw_mode_not_scripted", "fault_differs_from_draw", "upstream_row_inconsistent"}

func drawProblems(in Input) map[string]int {
	out := map[string]int{}
	for k, v := range build(in).join.problems {
		if slices.Contains(drawNotes, k) {
			out[k] = v
		}
	}
	return out
}

func TestSeededDrawsReplayFromTheTrustedSeedAndModes(t *testing.T) {
	f := drawFixture()
	faults := map[string]int{}
	for _, u := range f.in.Upstream {
		faults[u.Fault]++
	}
	if got := drawProblems(f.in); len(got) != 0 || faults["err5xx"] == 0 || faults["ok"] == 0 || faults["rate429"] != 2 {
		t.Fatalf("the honest fixture: problems %v, faults %v", got, faults)
	}
	shuffled := drawFixture()
	slices.Reverse(shuffled.in.Upstream)
	if got := drawProblems(shuffled.in); len(got) != 0 {
		t.Fatalf("rows written out of ordinal order: %v", got)
	}
	firstOK := slices.IndexFunc(f.in.Upstream, func(u record.Upstream) bool { return u.Fault == "ok" })
	firstErr := slices.IndexFunc(f.in.Upstream, func(u record.Upstream) bool { return u.Fault == "err5xx" })
	cases := map[string]struct {
		want string
		mut  func(f *fx)
	}{
		"relabelled answer": {"fault_differs_from_draw", func(f *fx) {
			u := &f.in.Upstream[firstOK]
			u.Fault, u.FirstNS, u.ContentFrames, u.ContentBytes = "empty", 0, 0, 0
		}},
		"relabelled 503":            {"fault_differs_from_draw", func(f *fx) { f.in.Upstream[firstErr].Fault = "ok" }},
		"request missing":           {"draw_ordinal_out_of_sequence", func(f *fx) { f.in.Upstream = slices.Delete(f.in.Upstream, 2, 3) }},
		"ordinal repeated":          {"draw_ordinal_out_of_sequence", func(f *fx) { f.in.Upstream[3].Draw.Ordinal = 2 }},
		"mode the scene never sets": {"draw_mode_not_scripted", func(f *fx) { f.in.Upstream[1].Draw.Mode.P5xx = 0 }},
		"step mode before its step": {"draw_mode_not_scripted", func(f *fx) {
			f.in.Upstream[6].ArriveNS, f.in.Upstream[6].LastNS, f.in.Upstream[6].EndNS = int64(8*time.Second), int64(8*time.Second+ms), int64(8*time.Second+ms)
		}},
		"base mode long after the step": {"draw_mode_not_scripted", func(f *fx) {
			u := &f.in.Upstream[5]
			u.ArriveNS, u.LastNS, u.EndNS = int64(11*time.Second+500*ms), int64(11*time.Second+501*ms), int64(11*time.Second+501*ms)
		}},
		"mode walks back":       {"draw_mode_not_scripted", func(f *fx) { f.in.Upstream[7] = drawRow("a1", 7, seeded, 10500*ms) }},
		"another seed":          {"fault_differs_from_draw", func(f *fx) { f.in.Seed = 8 }},
		"row without draw":      {"upstream_row_without_draw", func(f *fx) { f.in.Upstream[0].Draw = nil }},
		"account without modes": {"draw_on_unscripted_account", func(f *fx) { delete(f.in.Modes, "a2") }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := drawFixture()
			tc.mut(f)
			if got := drawProblems(f.in); got[tc.want] == 0 {
				t.Fatalf("problems %v, want %s", got, tc.want)
			}
		})
	}
	f = drawFixture()
	f.in.Upstream[0].Draw = nil
	f.in.Legacy = true
	if got := drawProblems(f.in); got["upstream_row_without_draw"] != 0 {
		t.Fatalf("a legacy run was held to the draw record: %v", got)
	}
	f = drawFixture()
	f.in.Upstream[firstErr].Fault = "ok"
	res := find(Run(f.in), "no_lost_calls")
	if p := res.Values["join_problems"].(map[string]int); res.Status != Fail || p["fault_differs_from_draw"] != 1 || p["upstream_row_inconsistent"] != 1 {
		t.Fatalf("a relabelled 503 left %s with problems %v", res.Status, p)
	}
}

func rateFixture(rest time.Duration) *fx {
	f := newFx(AccountLimit{ID: "a1"})
	f.row("a1", 429, 29260*ms, 29261*ms).LastNS = int64(29261 * ms)
	f.change("a1", "cooldown", "rate_limit", 29262*ms, rest)
	return f
}

func TestRateRestsFollowGodwitRateSteps(t *testing.T) {
	only(t, rateFixture(time.Minute).in, (*world).cooldownOncePerBatch, Pass, "1 batch(es)")
	only(t, rateFixture(5*time.Second).in, (*world).cooldownOncePerBatch, Fail, "a1 rested 5s at 29.26s, rate step 1 after its history gives 1m0s (Retry-After 5s)")
	f := rateFixture(time.Minute)
	f.in.Ledger[2].AccountChange.Transition, f.in.Ledger[2].AccountChange.Model = "model_cooldown", "m"
	only(t, f.in, (*world).cooldownOncePerBatch, Fail, "a1 model_cooldown(rate_limit) at 29.26s with scope \"m\"")
	f.in.Ledger[2].AccountChange.Model = ""
	only(t, f.in, (*world).cooldownOncePerBatch, Fail, "a1 model_cooldown(rate_limit) at 29.26s with scope \"\"")
	f.in.Ledger[2].AccountChange.Transition, f.in.Ledger[2].AccountChange.Model = "cooldown", "m"
	only(t, f.in, (*world).cooldownOncePerBatch, Fail, "a1 cooldown(rate_limit) at 29.26s with scope \"m\"")

	two := func(second time.Duration, rest time.Duration) *fx {
		f := rateFixture(time.Minute)
		f.row("a1", 429, second, second+ms)
		f.change("a1", "cooldown", "rate_limit", second+2*ms, rest)
		return f
	}
	only(t, two(95*time.Second, 2*time.Minute).in, (*world).cooldownOncePerBatch, Pass, "2 batch(es)")
	only(t, two(95*time.Second, time.Minute).in, (*world).cooldownOncePerBatch, Fail, "rate step 2 after its history gives 2m0s")
	only(t, two(90*time.Second+31*time.Minute, time.Minute).in, (*world).cooldownOncePerBatch, Pass, "2 batch(es)")
	if r := only(t, two(95*time.Second, 2*time.Minute).in, (*world).cooldownOncePerBatch, Pass, ""); !slices.Equal(r.Values["rate_steps"].(map[string][]int)["a1"], []int{1, 2}) {
		t.Fatalf("steps %v", r.Values["rate_steps"])
	}

	three := two(95*time.Second, 2*time.Minute)
	three.row("a1", 429, 220*time.Second, 220*time.Second+ms)
	three.change("a1", "cooldown", "rate_limit", 220*time.Second+2*ms, 4*time.Minute)
	only(t, three.in, (*world).cooldownOncePerBatch, Pass, "3 batch(es)")

	for _, between := range []string{"source_dead", "credential"} {
		reset := two(150*time.Second, time.Minute)
		if between == "credential" {
			reset.change("a1", "credential_locked", "", 80*time.Second, 0)
			reset.in.Ledger[len(reset.in.Ledger)-1].AccountChange.Until = time.Time{}
		} else {
			reset.change("a1", "cooldown", "source_dead", 80*time.Second, time.Minute)
		}
		sortChanges(reset)
		only(t, reset.in, (*world).cooldownOncePerBatch, Pass, "2 batch(es)")
	}

	edge := rateFixture(time.Minute)
	edge.row("a1", 429, 89240*ms, 89241*ms)
	edge.change("a1", "cooldown", "rate_limit", 89282*ms, time.Minute)
	only(t, edge.in, (*world).cooldownOncePerBatch, Pass, "")

	hinted := rateFixture(90 * time.Second)
	hinted.in.Upstream[0].Draw = &record.Draw{Mode: record.Mode{Kind: fakeup.KindRate429, RetryAfter: 90}}
	only(t, hinted.in, (*world).cooldownOncePerBatch, Pass, "1 batch(es)")
	hinted.in.Ledger[2].AccountChange.Until = hinted.in.Ledger[2].At.Add(time.Minute)
	only(t, hinted.in, (*world).cooldownOncePerBatch, Fail, "gives 1m30s (Retry-After 90s)")

	if RateRest(1, 5) != time.Minute || RateRest(3, 0) != 4*time.Minute || RateRest(6, 0) != 30*time.Minute || RateRest(11, 0) != 30*time.Minute || RateRest(1, 7200) != time.Hour {
		t.Fatal("rate rest table")
	}
}

func TestBatchesKnowWhetherEveryRowWasDrawn(t *testing.T) {
	f := newFx(AccountLimit{ID: "a1"}, AccountLimit{ID: "a2"}, AccountLimit{ID: "a3"})
	f.row("a1", 429, time.Second, time.Second+ms).Draw = &record.Draw{Mode: record.Mode{P429: 0.1}}
	f.row("a2", 429, time.Second, time.Second+ms).Draw = &record.Draw{Mode: record.Mode{Kind: fakeup.KindRate429}}
	f.row("a3", 429, time.Second, time.Second+ms)
	drawn := map[string]bool{}
	for _, b := range RateBatches(f.in) {
		drawn[b.Account] = b.Drawn()
	}
	if !drawn["a1"] || drawn["a2"] || drawn["a3"] || len(drawn) != 3 {
		t.Fatalf("drawn %v", drawn)
	}
}

func sortChanges(f *fx) {
	var changes []int
	for i, r := range f.in.Ledger {
		if r.Kind == "account_change" {
			changes = append(changes, i)
		}
	}
	slices.SortFunc(changes, func(a, b int) int { return f.in.Ledger[a].At.Compare(f.in.Ledger[b].At) })
	for k, i := range changes {
		f.in.Ledger[i].AccountChange.Order = uint64(k + 1)
	}
}
