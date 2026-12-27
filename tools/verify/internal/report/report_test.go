package report

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/check"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

func allPass() []check.Result {
	var out []check.Result
	for _, n := range check.Judges {
		out = append(out, check.Result{Name: n, Status: check.Pass, Detail: "ok"})
	}
	for _, n := range check.Infos {
		out = append(out, check.Result{Name: n, Status: check.Info})
	}
	return out
}

func exercisedAll() map[string]bool {
	m := map[string]bool{}
	for _, n := range check.Judges {
		m[n] = true
	}
	return m
}

func set(rs []check.Result, name, status string) []check.Result {
	rs = slices.Clone(rs)
	for i := range rs {
		if rs[i].Name == name {
			rs[i].Status = status
		}
	}
	return rs
}

func verdict(vs []Verdict, name string) Verdict {
	for _, v := range vs {
		if v.Name == name {
			return v
		}
	}
	return Verdict{}
}

func TestValidateBindsExemptionsToTheirScene(t *testing.T) {
	stalled, shortExpected := map[string]string{"experiment_stalled": check.Fail}, map[string]string{"experiment_stalled": "stall-short"}
	bad := []struct {
		scene             string
		expect, reproduce map[string]string
		inapplicable      []string
		why               string
	}{
		{"stall-short", map[string]string{"failures_explained": "any"}, nil, nil, "may not expect \"any\" for failures_explained"},
		{"stall-short", map[string]string{"experiment_stalled": check.Skip}, nil, nil, "for experiment_stalled (allowed"},
		{"stall-short", map[string]string{"no_such_check": check.Pass}, nil, nil, "expectation for unknown check \"no_such_check\""},
		{"stall-short", stalled, nil, nil, "experiment_stalled in scene stall-short needs reproduction stall-short, got \"\""},
		{"stall-short", nil, shortExpected, nil, "reproduction \"stall-short\" for experiment_stalled without its expected failure"},
		{"stall", stalled, shortExpected, nil, "scene stall may not expect"},
		{"stall", stalled, nil, nil, "scene stall may not expect"},
		{"stall-short", map[string]string{"experiment_stalled": check.Fail, "no_outbound": check.Fail}, map[string]string{"experiment_stalled": "stall-short", "no_outbound": "stall-short"}, nil, "for no_outbound (allowed"},
		{"stall-short", map[string]string{"experiment_stalled": check.Fail}, map[string]string{"experiment_stalled": "rpm-continuation"}, nil, "needs reproduction stall-short, got \"rpm-continuation\""},
		{"smoke", nil, nil, []string{"shutdown_drain"}, "scene smoke may not declare shutdown_drain inapplicable"},
		{"rpm-continuation", nil, nil, []string{"healthy_success", "healthy_success"}, "scene rpm-continuation may not declare healthy_success inapplicable"},
	}
	for _, b := range bad {
		if err := Validate(b.scene, b.expect, b.reproduce, b.inapplicable); err == nil || !strings.Contains(err.Error(), b.why) {
			t.Errorf("Validate(%s, %v, %v, %v) = %v, want an error containing %q", b.scene, b.expect, b.reproduce, b.inapplicable, err, b.why)
		}
	}
	if err := Validate("stall-short", stalled, shortExpected, nil); err != nil {
		t.Fatal(err)
	}
	if err := Validate("rpm-continuation", map[string]string{"account_rpm_upstream": check.Fail}, map[string]string{"account_rpm_upstream": "rpm-continuation"}, []string{"healthy_success"}); err != nil {
		t.Fatal(err)
	}
}

func TestJudgeAcceptsOnlyTheExactRule(t *testing.T) {
	vs, ok := Judge(allPass(), nil, exercisedAll(), nil)
	if !ok || len(vs) != len(check.Judges)+len(check.Infos) {
		t.Fatalf("clean results: ok=%v rows=%d", ok, len(vs))
	}
	cases := []struct {
		name     string
		results  []check.Result
		inapplic string
		row      string
	}{
		{"skip on an applicable check", set(allPass(), "healthy_success", check.Skip), "", "healthy_success"},
		{"info status on a judge", set(allPass(), "account_scope", check.Info), "", "account_scope"},
		{"fail", set(allPass(), "deadline_bound", check.Fail), "", "deadline_bound"},
		{"pass on an information row", set(allPass(), "queue_waits_ms", check.Pass), "", "queue_waits_ms"},
		{"missing row", allPass()[1:], "", "no_outbound"},
		{"duplicate row", append(allPass(), check.Result{Name: "no_outbound", Status: check.Pass}), "", "no_outbound"},
		{"unknown row", append(allPass(), check.Result{Name: "mystery", Status: check.Pass}), "", "mystery"},
		{"unknown status", set(allPass(), "no_outbound", "maybe"), "", "no_outbound"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vs, ok := Judge(tc.results, nil, exercisedAll(), nil)
			if ok {
				t.Fatal("accepted")
			}
			var bad []string
			for _, v := range vs {
				if !v.Accepted || v.Status == "missing" {
					bad = append(bad, v.Name)
				}
			}
			if !slices.Contains(bad, tc.row) {
				t.Fatalf("rows not accepted %v, want %s among them", bad, tc.row)
			}
		})
	}
	ex := exercisedAll()
	ex["healthy_success"] = false
	if _, ok := Judge(set(allPass(), "healthy_success", check.Skip), nil, ex, nil); !ok {
		t.Fatal("skip on a declared inapplicable check was rejected")
	}
}

func TestExpectedFailureNeedsItsReproduction(t *testing.T) {
	expect := map[string]string{"experiment_stalled": check.Fail}
	failing := set(allPass(), "experiment_stalled", check.Fail)
	repro := map[string]check.Reproduction{"experiment_stalled": {ID: "stall-short", Held: true, Detail: "all three ended at once"}}
	vs, ok := Judge(failing, expect, exercisedAll(), repro)
	v := verdict(vs, "experiment_stalled")
	if !ok || !v.Accepted || v.Reproduced != "stall-short" || v.Status != check.Fail || !strings.Contains(v.Detail, check.ExpectedDeviation) {
		t.Fatalf("reproduced: ok=%v %+v", ok, v)
	}
	if h := Headline(vs, ok); !strings.Contains(h, "EXPECTED DEVIATION REPRODUCED (stall-short)") || !strings.Contains(h, "no credit") {
		t.Fatalf("headline %q", h)
	}
	for name, args := range map[string]struct {
		results []check.Result
		repro   map[string]check.Reproduction
		ex      bool
	}{
		"predicate does not hold": {failing, map[string]check.Reproduction{"experiment_stalled": {ID: "stall-short", Detail: "a call ended with stalled"}}, true},
		"no predicate":            {failing, nil, true},
		"raw pass":                {allPass(), repro, true},
		"raw skip":                {set(allPass(), "experiment_stalled", check.Skip), repro, true},
		"not exercised":           {failing, repro, false},
	} {
		t.Run(name, func(t *testing.T) {
			ex := exercisedAll()
			ex["experiment_stalled"] = args.ex
			vs, ok := Judge(args.results, expect, ex, args.repro)
			if v := verdict(vs, "experiment_stalled"); ok || v.Accepted || v.Reproduced != "" {
				t.Fatalf("accepted: %+v", v)
			}
		})
	}
}

func samples(n int, step, at time.Duration) []record.Sample {
	var out []record.Sample
	for i := range n {
		out = append(out, record.Sample{TNS: int64(at + time.Duration(i)*step), RSSKiB: 1024, UTimeTicks: int64(i)})
	}
	return out
}

func TestMeasurementsNeedUsableSamplesOverTheLoad(t *testing.T) {
	results := []check.Result{{Name: "gateway_overhead_ms", Status: check.Info, Values: map[string]any{"first_content/steady": map[string]any{"n": 12}}}}
	m := Meta{ClockTicks: 100, CutoffNS: int64(10 * time.Second)}
	if got := Measurements(nil, results, false, m); got != nil {
		t.Fatalf("unplanned measurement reported %v", got)
	}
	good := samples(11, time.Second, 0)
	if got := Measurements(good, results, true, m); len(got) != 0 {
		t.Fatalf("complete measurements reported %v", got)
	}
	reversed := slices.Clone(good)
	reversed[3].TNS = reversed[2].TNS
	noRSS := slices.Clone(good)
	noRSS[4].RSSKiB = 0
	cpuBack := slices.Clone(good)
	cpuBack[5].UTimeTicks = 0
	cases := map[string]struct {
		s    []record.Sample
		m    Meta
		want string
	}{
		"empty":            {nil, m, "0 process sample(s)"},
		"one":              {samples(1, time.Second, 0), m, "1 process sample(s)"},
		"short coverage":   {samples(3, time.Second, 0), m, "cover 20%"},
		"repeated time":    {reversed, m, "out of order"},
		"no rss":           {noRSS, m, "out of order"},
		"cpu backwards":    {cpuBack, m, "out of order"},
		"no clock ticks":   {good, Meta{CutoffNS: m.CutoffNS}, "clock tick rate 0"},
		"all after cutoff": {samples(5, time.Second, 11*time.Second), m, "0 process sample(s)"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := Measurements(tc.s, results, true, tc.m)
			if len(got) == 0 || !strings.Contains(strings.Join(got, "; "), tc.want) {
				t.Fatalf("got %v, want %q", got, tc.want)
			}
		})
	}
	results[0].Values["first_content/steady"] = map[string]any{"n": 0}
	if got := Measurements(good, results, true, m); len(got) != 1 || !strings.Contains(got[0], "overhead cohort") {
		t.Fatalf("empty cohort: %v", got)
	}
}

func TestTimelineBindsCutoffSignalCompletionAndExit(t *testing.T) {
	sec := int64(time.Second)
	m := Meta{PlannedLoad: 10 * time.Second, ActualLoad: 10*time.Second + time.Millisecond, CutoffNS: 10*sec + int64(time.Millisecond), LastCompletion: 11 * sec, ExitNS: 13 * sec}
	stop := check.Shutdown{SignalNS: 12 * sec, Drain: time.Second}
	intents := []record.Intent{{Marker: "x", AtNS: 9 * sec}}
	client := []record.Client{{EndNS: 11 * sec}, {EndNS: 5 * sec}}
	if got := Timeline(m, stop, intents, client, time.Second, false); len(got) != 0 {
		t.Fatalf("clean timeline reported %v", got)
	}
	cases := map[string]struct {
		mut       func(*Meta, *check.Shutdown, *[]record.Intent)
		underLoad bool
	}{
		"actual load 1ns":               {func(m *Meta, _ *check.Shutdown, _ *[]record.Intent) { m.ActualLoad = 1 }, false},
		"actual load beside the cutoff": {func(m *Meta, _ *check.Shutdown, _ *[]record.Intent) { m.ActualLoad = 10*time.Second + 5e8 }, false},
		"cutoff early": {func(m *Meta, _ *check.Shutdown, _ *[]record.Intent) {
			m.CutoffNS, m.ActualLoad = 9*sec+5e8, 9*time.Second+5e8
		}, false},
		"cutoff late": {func(m *Meta, _ *check.Shutdown, _ *[]record.Intent) {
			m.CutoffNS, m.ActualLoad = 12*sec, 12*time.Second
		}, false},
		"intent after cutoff": {func(_ *Meta, _ *check.Shutdown, i *[]record.Intent) {
			*i = append(*i, record.Intent{AtNS: 10*sec + 2e6})
		}, false},
		"last completion forged": {func(m *Meta, _ *check.Shutdown, _ *[]record.Intent) { m.LastCompletion = 10 * sec }, false},
		"signal before last end": {func(m *Meta, s *check.Shutdown, _ *[]record.Intent) {
			s.SignalNS, m.ExitNS = 10*sec+5e8, 11*sec+5e8
		}, false},
		"signal before cutoff":    {func(m *Meta, s *check.Shutdown, _ *[]record.Intent) { s.SignalNS, m.ExitNS = 9*sec, 10*sec }, true},
		"exit delayed past drain": {func(m *Meta, _ *check.Shutdown, _ *[]record.Intent) { m.ExitNS = 14 * sec }, false},
		"exit before signal":      {func(m *Meta, _ *check.Shutdown, _ *[]record.Intent) { m.ExitNS = 11 * sec }, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			mm, ss, ii := m, stop, slices.Clone(intents)
			tc.mut(&mm, &ss, &ii)
			if got := Timeline(mm, ss, ii, client, time.Second, tc.underLoad); len(got) != 1 {
				t.Fatalf("got %v, want exactly one complaint", got)
			}
		})
	}
	under := stop
	under.SignalNS = 10*sec + 2e8
	um := m
	um.ExitNS = under.SignalNS + int64(time.Second)
	if got := Timeline(um, under, intents, client, time.Second, true); len(got) != 0 {
		t.Fatalf("a stop under load before the last completion was rejected: %v", got)
	}
}

var day = time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)

func change(account, transition, reason string, order uint64, at, rest time.Duration) record.LedgerRecord {
	return record.LedgerRecord{Kind: "account_change", At: day.Add(at), AccountID: account, AccountChange: &record.LedgerChange{Transition: transition, Reason: reason, Order: order, Until: day.Add(at + rest)}}
}

func obs(account, fault string, status int, at time.Duration) record.Upstream {
	return record.Upstream{Account: account, Model: "m", Stream: true, Fault: fault, Status: status, ArriveNS: int64(at), LastNS: int64(at + time.Millisecond), EndNS: int64(at + time.Millisecond)}
}

func drew(u record.Upstream, ordinal uint64, m record.Mode) record.Upstream {
	u.Draw = &record.Draw{Ordinal: ordinal, Mode: m}
	return u
}

func behaviour(ids []string, up []record.Upstream, ledger []record.LedgerRecord, modes map[string][]check.ModeStep, gap time.Duration) map[string]AccountLine {
	in := check.Input{Upstream: up, Ledger: ledger, Modes: modes, StartWall: day, Params: check.DefaultParams()}
	in.Params.BurstGap = gap
	for _, id := range ids {
		in.Accounts = append(in.Accounts, check.AccountLimit{ID: id})
	}
	return Behaviour(in)
}

func TestBehaviourCollapsesOnlyOneEpisode(t *testing.T) {
	ledger := []record.LedgerRecord{
		change("a1", "cooldown", "rate_limit", 1, 10*time.Second, time.Minute),
		change("a1", "cooldown", "rate_limit", 2, 10*time.Second+5*time.Millisecond, time.Minute),
		change("a1", "recovered", "", 3, 70*time.Second, 0),
		change("a1", "cooldown", "rate_limit", 4, 80*time.Second, time.Minute),
	}
	up := []record.Upstream{obs("a1", "rate429", 429, 10*time.Second), obs("a1", "ok", 200, 9*time.Second)}
	ledger = append(ledger, change("a3", "cooldown", "source_dead", 5, time.Second, 30*time.Minute),
		change("a4", "cooldown", "source_dead", 6, time.Second, 30*time.Minute), change("a4", "cooldown", "source_dead", 7, 11*time.Second, 30*time.Minute))
	got := behaviour([]string{"a1", "a2", "a3", "a4"}, up, ledger, nil, 2*time.Second)
	if want := "no requests; faults none; episodes cooldown(source_dead,30m0s, account) → cooldown(source_dead,30m0s, account)"; got["a4"].Shape != want {
		t.Fatalf("a4 %q\nwant %q", got["a4"].Shape, want)
	}
	if want := "present; faults 429; episodes cooldown(rate_limit,1m0s, account) → recovered(,0s, account) → cooldown(rate_limit,1m0s, account)"; got["a1"].Shape != want {
		t.Fatalf("a1 %q\nwant %q", got["a1"].Shape, want)
	}
	scoped := change("a2", "model_cooldown", "rate_limit", 8, 20*time.Second, time.Minute)
	scoped.AccountChange.Model = "m"
	if s := behaviour([]string{"a2"}, nil, []record.LedgerRecord{scoped}, nil, time.Second)["a2"].Shape; !strings.Contains(s, "model_cooldown(rate_limit,1m0s, model m)") {
		t.Fatalf("model scope lost from the episode: %q", s)
	}
	if got["a2"].Shape != "absent" || !strings.HasPrefix(got["a3"].Shape, "no requests") {
		t.Fatalf("a2 %q a3 %q", got["a2"].Shape, got["a3"].Shape)
	}
}

func TestBehaviourComparesScriptedFaultsNotKillCuts(t *testing.T) {
	drop, mid := obs("a2", "drop_before", 200, time.Second), obs("a2", "drop_mid", 200, time.Second)
	drop.CutByUs, mid.CutByUs, mid.FirstNS, mid.ContentFrames, mid.ContentBytes = true, true, int64(time.Second), 2, 6
	dropped := []record.Upstream{drop, mid}
	after, hang := obs("a1", "ok", 200, time.Second), obs("a1", "hang", 0, time.Second)
	after.CutByUs, after.CutByKill, after.FirstNS, after.ContentFrames, after.ContentBytes = true, true, int64(time.Second), 1, 3
	hang.CutByUs, hang.CutByKill = true, true
	killed := append([]record.Upstream{after, hang, obs("a1", "dead", 401, time.Second)}, dropped...)
	quiet := append([]record.Upstream{obs("a1", "ok", 200, time.Second), obs("a1", "dead", 401, time.Second)}, dropped...)
	a := behaviour([]string{"a1", "a2"}, killed, nil, nil, time.Second)
	b := behaviour([]string{"a1", "a2"}, quiet, nil, nil, time.Second)
	if a["a1"].Shape != "present; faults 401; episodes none" || b["a1"].Shape != a["a1"].Shape {
		t.Fatalf("a stream cut by a kill changed the compared shape: %q vs %q", a["a1"].Shape, b["a1"].Shape)
	}
	if !strings.Contains(a["a1"].Detail, "0 cut, 2 cut by a kill") || !strings.Contains(b["a1"].Detail, "0 cut, 0 cut by a kill") {
		t.Fatalf("kill cuts not counted apart: %q / %q", a["a1"].Detail, b["a1"].Detail)
	}
	if a["a2"].Shape != "present; faults cut; episodes none" || !strings.Contains(a["a2"].Detail, "2 cut, 0 cut by a kill") {
		t.Fatalf("scripted drops not compared: %q / %q", a["a2"].Shape, a["a2"].Detail)
	}
	vs, ok := Judge(allPass(), nil, exercisedAll(), nil)
	if md := Markdown(Meta{}, nil, nil, killed, nil, nil, allPass(), vs, ok, nil); !strings.Contains(md, "| a1 | 3 | 0 | 0 | 0 | 0 | 2 | 1 | 0 |") || !strings.Contains(md, "| a2 | 2 | 0 | 0 | 0 | 2 | 0 | 0 | 0 |") {
		t.Fatalf("the upstream table does not split the cuts:\n%s", md)
	}
	forged := obs("a3", "ok", 503, time.Second)
	if md := Markdown(Meta{}, nil, nil, []record.Upstream{forged}, nil, nil, allPass(), vs, ok, nil); !strings.Contains(md, "| a3 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 1 |") {
		t.Fatalf("an ok label on a 503 was counted as an answer or a 5xx:\n%s", md)
	}
}

func TestBehaviourKeysSeededDrawsAndComparesEveryOtherEpisode(t *testing.T) {
	seeded := record.Mode{Chunks: 20, P429: 0.01, P5xx: 0.01}
	later := record.Mode{Chunks: 20, P429: 0.02}
	fixed := record.Mode{Kind: "rate429", Chunks: 20}
	modes := map[string][]check.ModeStep{"a1": {{Mode: seeded}, {At: 15 * time.Second, Mode: fixed}}, "a2": {{Mode: seeded}, {At: 85 * time.Second, Mode: later}}, "a3": {{Mode: seeded}}}
	ids := []string{"a1", "a2", "a3"}
	up := []record.Upstream{
		drew(obs("a1", "rate429", 429, 16*time.Second), 5, fixed),
		drew(obs("a2", "rate429", 429, 20*time.Second), 3, seeded),
		drew(obs("a2", "rate429", 429, 90*time.Second), 9, later),
		drew(obs("a3", "err5xx", 503, 30*time.Second), 7, seeded),
		drew(obs("a3", "ok", 200, 31*time.Second), 8, seeded),
	}
	ledger := []record.LedgerRecord{
		change("a1", "cooldown", "rate_limit", 1, 16*time.Second, time.Minute),
		change("a2", "cooldown", "rate_limit", 2, 20*time.Second, time.Minute),
		change("a3", "breaker_opened", "failure_rate", 3, 30*time.Second, time.Minute),
		change("a3", "cooldown", "rate_limit", 4, 40*time.Second, time.Minute),
		change("a2", "cooldown", "rate_limit", 5, 90*time.Second, 2*time.Minute),
	}
	got := behaviour(ids, up, ledger, modes, 2*time.Second)
	if want := "present; faults 429; episodes cooldown(rate_limit,1m0s, account)"; got["a1"].Shape != want || len(got["a1"].Draws) != 0 {
		t.Fatalf("a1: a fixed-mode 429 on an account that can draw lost its comparison: %q %v", got["a1"].Shape, got["a1"].Draws)
	}
	if want := "present; faults none; episodes none"; got["a2"].Shape != want || got["a2"].Draws["#3 mode 0 m step 1"] != "429 → cooldown(rate_limit,1m0s, account)" || got["a2"].Draws["#9 mode 1 m step 2"] != "429 → cooldown(rate_limit,2m0s, account)" {
		t.Fatalf("a2: the drawn 429s and their rests are not keyed by ordinal, mode, model and rate step: %q %v", got["a2"].Shape, got["a2"].Draws)
	}
	if !strings.Contains(got["a2"].Detail, "2×429") || !strings.Contains(got["a2"].Detail, "cooldown(rate_limit,1m0s, account) → cooldown(rate_limit,2m0s, account)") {
		t.Fatalf("a2: drawn faults and their episodes are not counted in the detail: %q", got["a2"].Detail)
	}
	if want := "present; faults none; episodes breaker_opened(failure_rate,1m0s, account) → cooldown(rate_limit,1m0s, account)"; got["a3"].Shape != want || got["a3"].Draws["#7 mode 0 m"] != "5xx" || len(got["a3"].Draws) != 1 {
		t.Fatalf("a3: a drawing account exempted an episode without a drawn trigger: %q %v", got["a3"].Shape, got["a3"].Draws)
	}
	short := slices.Clone(ledger)
	short[1] = change("a2", "cooldown", "rate_limit", 2, 20*time.Second, 5*time.Second)
	if v := behaviour(ids, up, short, modes, 2*time.Second)["a2"].Draws["#3 mode 0 m step 1"]; v != "429 → cooldown(rate_limit,5s, account)" {
		t.Fatalf("a 5 s rest is not part of the compared value: %q", v)
	}
	scoped := slices.Clone(ledger)
	scoped[1] = change("a2", "model_cooldown", "rate_limit", 2, 20*time.Second, time.Minute)
	scoped[1].AccountChange.Model = "m"
	if v := behaviour(ids, up, scoped, modes, 2*time.Second)["a2"].Draws["#3 mode 0 m step 1"]; v != "429 → model_cooldown(rate_limit,1m0s, model m)" {
		t.Fatalf("a model-only rest is not part of the compared value: %q", v)
	}
}

func TestParityComparesDrawsTheRunsShare(t *testing.T) {
	with := func(d map[string]string) func(*Run) {
		return func(r *Run) {
			r.Accounts["a2"] = AccountLine{Detail: "2 req", Shape: "present; faults none; episodes none", Draws: d}
		}
	}
	rest := "429 → cooldown(rate_limit,1m0s, account)"
	both := map[string]string{"#3 mode 0 m step 1": rest, "#115 mode 0 m": "5xx"}
	fewer := map[string]string{"#3 mode 0 m step 1": rest}
	if md, bad := Parity(nil, false); bad != 1 || !strings.Contains(md, "no runs") {
		t.Fatalf("parity of no runs: %d\n%s", bad, md)
	}
	md, bad := Parity([]Run{run("chat", with(both)), run("messages", with(fewer)), run("responses", with(fewer))}, false)
	if bad != 0 || !strings.Contains(md, "#115 mode 0 m: 5xx (reached by 1 of 3 runs)") {
		t.Fatalf("a draw only one run reached counted as a difference or vanished: %d\n%s", bad, md)
	}
	short := map[string]string{"#3 mode 0 m step 1": "429 → cooldown(rate_limit,5s, account)"}
	if _, bad := Parity([]Run{run("chat", with(both)), run("messages", with(short)), run("responses", with(fewer))}, false); bad != 1 {
		t.Fatalf("a shared draw with a different rest gave %d differing rows, want 1", bad)
	}
}

func run(ingress string, mut func(*Run)) Run {
	vs, _ := Judge(allPass(), nil, exercisedAll(), nil)
	r := Run{
		Meta:      Meta{Scene: "demo", Ingress: ingress, BinarySHA256: "abc", Seed: 1},
		Verdicts:  vs,
		Accepted:  true,
		Accounts:  map[string]AccountLine{"a1": {Detail: "3 req", Shape: "present; faults 429; episodes cooldown(rate_limit,1m0s)"}, "a2": {Detail: "2 req", Shape: "present; faults none; episodes none"}},
		Jobs:      map[string]Line{"eval": {Cell: "done/answered×10", Key: "done/answered"}},
		Witnesses: map[string]Line{"account_scope · full/control": {Cell: "held", Key: "held"}},
	}
	if mut != nil {
		mut(&r)
	}
	return r
}

func TestParityCountsEveryDifferenceAndUnacceptedRow(t *testing.T) {
	if md, bad := Parity([]Run{run("chat", nil), run("messages", nil), run("responses", nil)}, false); bad != 0 || !strings.Contains(md, "**0 differing") {
		t.Fatalf("identical runs differ: %d\n%s", bad, md)
	}
	cases := map[string]func(*Run){
		"lost account": func(r *Run) { delete(r.Accounts, "a2") },
		"missing episode": func(r *Run) {
			r.Accounts["a1"] = AccountLine{Detail: "3 req", Shape: "present; faults 429; episodes none"}
		},
		"wrong code": func(r *Run) {
			r.Jobs["eval"] = Line{Cell: "done×9 error:no_sources×1", Key: "done/answered, error:no_sources/final_failure"}
		},
		"failed witness":   func(r *Run) { r.Witnesses["account_scope · full/control"] = Line{Cell: "failed", Key: "failed"} },
		"unaccepted check": func(r *Run) { r.Verdicts[0].Accepted = false },
		"reproduced once":  func(r *Run) { r.Verdicts[0].Reproduced = "rpm-continuation" },
		"rejected run":     func(r *Run) { r.Accepted, r.Problems = false, []string{"timeline: timed load 1ns"} },
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			if _, bad := Parity([]Run{run("chat", nil), run("messages", mut), run("responses", nil)}, false); bad != 1 {
				t.Fatalf("%d differing rows, want 1", bad)
			}
		})
	}
	rejected := func(r *Run) { r.Accepted = false }
	if _, bad := Parity([]Run{run("chat", rejected), run("messages", rejected), run("responses", rejected)}, false); bad != 1 {
		t.Fatalf("three rejected runs counted %d differing rows, want 1", bad)
	}
	both := func(r *Run) { r.Verdicts[0].Accepted = false }
	if _, bad := Parity([]Run{run("chat", both), run("messages", both), run("responses", both)}, false); bad != 1 {
		t.Fatalf("an unaccepted verdict shared by every run counted %d", bad)
	}
	if md, _ := Parity([]Run{run("chat", nil), run("messages", nil)}, true); !strings.Contains(md, "EXPLORATORY COMPARISON") || !strings.Contains(md, "not release parity") {
		t.Fatalf("exploratory title missing:\n%s", md)
	}
}

func TestJobClassesKeepCodeAndStopAndWitnessesKeepFailures(t *testing.T) {
	ledger := []record.LedgerRecord{
		{Kind: "call_end", CallID: "c1", Call: &record.LedgerCall{Stop: "answered"}},
		{Kind: "call_end", CallID: "c2", Call: &record.LedgerCall{Stop: "final_failure"}},
	}
	client := []record.Client{{Job: "eval", CallID: "c1", Terminal: "done"}, {Job: "eval", CallID: "c2", Terminal: "error", ErrorCode: "no_sources"}, {Job: "eval", CallID: "c9", Terminal: "neterr"}}
	if got := Jobs(client, ledger, nil)["eval"].Key; got != "done/answered, error:no_sources/final_failure, neterr:-/-" {
		t.Fatalf("classes %q", got)
	}
	w := Witnesses([]check.Result{{Name: "account_scope", Values: map[string]any{"full/probe": map[string]any{"ok": false, "detail": "x"}, "violations": 0}}})
	if len(w) != 1 || w["account_scope · full/probe"].Key != "failed" {
		t.Fatalf("witnesses %v", w)
	}
	if Headline(nil, false) != "SOME ASSERTIONS DO NOT HOLD" || Headline(nil, true) != "ALL ASSERTIONS HOLD" {
		t.Fatal("headline")
	}
}

func TestKillCutCallsGetOneRowPerPhase(t *testing.T) {
	ledger := []record.LedgerRecord{
		{Kind: "call_end", CallID: "k1", Call: &record.LedgerCall{Stop: "final_failure"}},
		{Kind: "call_end", CallID: "k2", Call: &record.LedgerCall{Stop: "answered"}},
		{Kind: "call_end", CallID: "d1", Call: &record.LedgerCall{Stop: "final_failure"}},
	}
	client := []record.Client{{Job: "agents", CallID: "k1", Terminal: "error", ErrorCode: "no_sources"}, {Job: "agents", CallID: "k2", Terminal: "done"}, {Job: "eval", CallID: "d1", Terminal: "error", ErrorCode: "no_sources"}}
	after, before := KillRows[check.PhaseAfter], KillRows[check.PhaseBefore]
	got := Jobs(client, ledger, map[string]string{"k1": check.PhaseAfter, "k2": check.PhaseBefore})
	if got[before].Key != "done/answered" || got[after].Key != "error:no_sources/final_failure" || got["eval"].Key != "error:no_sources/final_failure" || len(got) != 3 {
		t.Fatalf("rows %v", got)
	}
	eval := Line{Cell: "done/answered×10", Key: "done/answered"}
	cut := Line{Cell: "error:no_sources/final_failure×1", Key: "error:no_sources/final_failure"}
	other := Line{Cell: "error:internal_error/final_failure×1", Key: "error:internal_error/final_failure"}
	jobs := func(in string, m map[string]Line) Run { return run(in, func(r *Run) { r.Jobs = m }) }
	with, without := map[string]Line{"eval": eval, after: cut}, map[string]Line{"eval": eval}
	if md, bad := Parity([]Run{jobs("chat", with), jobs("messages", without), jobs("responses", with)}, false); bad != 0 {
		t.Fatalf("a phase seen on two ingresses only counted as a difference: %d\n%s", bad, md)
	}
	if _, bad := Parity([]Run{jobs("chat", with), jobs("messages", map[string]Line{"eval": eval, after: other}), jobs("responses", without)}, false); bad != 1 {
		t.Fatalf("a different outcome after content gave %d differing rows, want 1", bad)
	}
	if _, bad := Parity([]Run{jobs("chat", with), jobs("messages", map[string]Line{"eval": eval, before: cut}), jobs("responses", with)}, false); bad != 0 {
		t.Fatalf("the phases are not separate rows: %d", bad)
	}
	if _, bad := Parity([]Run{jobs("chat", with), jobs("messages", with), jobs("responses", map[string]Line{after: cut})}, false); bad != 1 {
		t.Fatalf("a missing job gave %d differing rows, want 1", bad)
	}
	unaccepted := func(r *Run) { r.Jobs = with; r.Verdicts[0].Accepted = false }
	if _, bad := Parity([]Run{jobs("chat", with), run("messages", unaccepted), jobs("responses", with)}, false); bad != 1 {
		t.Fatalf("one unaccepted verdict gave %d differing rows, want 1", bad)
	}
}
