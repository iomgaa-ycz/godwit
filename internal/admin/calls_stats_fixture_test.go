package admin

import (
	"context"
	"slices"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

func segments(first, recovered, notRecovered, other, undetermined int) map[string]int {
	return map[string]int{"first_try": first, "recovered": recovered, "not_recovered": notRecovered, "other": other, "undetermined": undetermined}
}

func quiet() ledgerapi.Group {
	return ledgerapi.Group{
		Segments: segments(0, 0, 0, 0, 0), Outcomes: map[string]int{}, Codes: map[string]int{}, BlockedByCategory: map[string]int{},
		Usage: contract.Usage{}, UsageKinds: map[string][]string{}, Waits: map[string]ledgerapi.WaitStats{}, Buckets: []ledgerapi.Bucket{},
	}
}

func literalNoneSummary() ledgerapi.Summary {
	s := firstTrySummary()
	call := *s.Record.Call
	call.Project, call.KeyID, call.Model, call.Policy, call.Code = "gamma", "none", "none", "none", "none"
	s.Record.CallID, s.Record.Call = "20", &call
	return s
}

func bareSummary() ledgerapi.Summary {
	s := firstTrySummary()
	call := *s.Record.Call
	call.Model = ""
	s.Record.CallID, s.Record.Call = "21", &call
	call.Start = call.Start.Add(time.Minute)
	s.Record.At = s.Record.At.Add(time.Minute)
	return s
}

func codePair() []ledgerapi.Summary {
	return []ledgerapi.Summary{recoveredSummary(), literalNoneSummary()}
}

func statsSummaries() []ledgerapi.Summary {
	return []ledgerapi.Summary{recoveredSummary(), firstTrySummary(), exhaustedSummary(), literalNoneSummary(), bareSummary()}
}

func fixtureMatch(s ledgerapi.Summary, f ledgerapi.Filter) bool {
	c := s.Record.Call
	switch {
	case f.CallID != "" && s.Record.CallID != f.CallID, !wantKeySet(f.KeyIDs, c.KeyID):
		return false
	case f.ProjectNone && c.Project != "", f.Project != "" && c.Project != f.Project, f.Outcome != "" && string(s.Record.Outcome) != f.Outcome:
		return false
	case f.KeyID != "" && c.KeyID != f.KeyID, f.Model != "" && c.Model != f.Model, f.Policy != "" && c.Policy != f.Policy:
		return false
	case f.Code != "" && c.Code != f.Code, f.CodeMissing != nil && *f.CodeMissing != (c.Code == ""):
		return false
	}
	return true
}

type fixtureMember struct {
	key      string
	null     bool
	attempts []contract.AttemptRecord
	whole    bool
	cost     pricingapi.Subset
}

func fixtureMembers(s ledgerapi.Summary, dimension string) []fixtureMember {
	c := s.Record.Call
	text := func(value string, none bool) []fixtureMember {
		if value == "" {
			if none {
				return []fixtureMember{{key: "none", whole: true}}
			}
			return []fixtureMember{{null: true, whole: true}}
		}
		return []fixtureMember{{key: value, whole: true}}
	}
	switch dimension {
	case "project":
		return text(c.Project, true)
	case "key_id":
		return text(c.KeyID, false)
	case "model":
		return text(c.Model, false)
	case "policy":
		return text(c.Policy, false)
	case "code":
		return text(c.Code, false)
	case "outcome":
		return text(string(s.Record.Outcome), false)
	}
	attempts := slices.Clone(c.Attempts)
	if c.Summaries != nil {
		for _, b := range c.Summaries.Attempts.Buckets {
			attempts = append(attempts, slices.Repeat([]contract.AttemptRecord{{Account: b.Account, Adapter: b.Adapter, Category: b.Category}}, int(b.Count))...)
		}
	}
	var out []fixtureMember
	for _, a := range attempts {
		key := map[string]string{"account": a.Account, "adapter": a.Adapter, "category": string(a.Category)}[dimension]
		i := slices.IndexFunc(out, func(m fixtureMember) bool { return m.key == key })
		if i < 0 {
			out = append(out, fixtureMember{key: key, null: key == "", cost: pricingapi.Subset{By: dimension, Key: key}})
			i = len(out) - 1
		}
		out[i].attempts = append(out[i].attempts, a)
	}
	return out
}

func fixtureGroup(rows []ledgerapi.Summary, members []fixtureMember, whole bool, currency string) ledgerapi.Group {
	g := quiet()
	g.Cost = &pricingapi.Totals{}
	sessions := map[string]bool{}
	samples := map[string][]time.Duration{}
	kinds := map[string]map[string]bool{}
	slots := map[time.Time]*ledgerapi.Bucket{}
	for i, s := range rows {
		rec, c := s.Record, s.Record.Call
		segment := ledgerapi.SegmentOf(s)
		g.Calls++
		g.Segments[segment]++
		g.Outcomes[string(rec.Outcome)]++
		if c.Code != "" {
			g.Codes[c.Code]++
		}
		g.Switches += s.Switches
		if s.Switched || s.Switches > 0 {
			g.SwitchedCalls++
		}
		if s.QueuedNS >= int64(time.Millisecond) {
			g.QueuedCalls++
		}
		if s.WaitedNS >= int64(time.Millisecond) {
			g.WaitedCalls++
		}
		if c.Session != "" {
			sessions[c.Session] = true
		}
		g.CallHours += rec.At.Sub(c.Start).Hours()
		for name, q := range rec.Usage {
			sum := g.Usage[name]
			sum.Value, sum.Source = sum.Value+q.Value, q.Source
			g.Usage[name] = sum
			if kinds[name] == nil {
				kinds[name] = map[string]bool{}
			}
			kinds[name][c.CallKind] = true
		}
		g.LastCallAt = laterOf(g.LastCallAt, rec.At)
		day := rec.At.Truncate(24 * time.Hour)
		if slots[day] == nil {
			slots[day] = &ledgerapi.Bucket{At: day, Segments: segments(0, 0, 0, 0, 0)}
		}
		slots[day].Calls++
		slots[day].Segments[segment]++
		cost := fixtureEvaluation(s, currency, members[i].cost)
		g.Cost.Add(cost)
		slots[day].Cost, _ = slots[day].Cost.Plus(cost.Cost)
		slots[day].ListCost, _ = slots[day].ListCost.Plus(cost.ListCost)
		if whole {
			g.Attempts += s.Attempts
			g.FailedAttempts += s.FailedAttempts
			g.BlockedFailures += s.BlockedFailures
			for _, a := range c.Attempts {
				if a.Category != "" && rec.Outcome == contract.OutcomeSuccess {
					g.BlockedByCategory[string(a.Category)]++
				}
			}
			for _, w := range c.Waits {
				samples[string(w.Stage)] = append(samples[string(w.Stage)], w.Duration)
			}
			continue
		}
		for _, a := range members[i].attempts {
			g.Attempts++
			if a.Category != "" {
				g.FailedAttempts++
				if rec.Outcome == contract.OutcomeSuccess {
					g.BlockedFailures++
					g.BlockedByCategory[string(a.Category)]++
				}
			}
		}
	}
	g.Sessions = len(sessions)
	for name, set := range kinds {
		g.UsageKinds[name] = slices.Sorted(mapKeys(set))
	}
	for stage, values := range samples {
		g.Waits[stage] = fixtureWait(values)
	}
	for _, slot := range slots {
		g.Buckets = append(g.Buckets, *slot)
	}
	slices.SortFunc(g.Buckets, func(a, b ledgerapi.Bucket) int { return a.At.Compare(b.At) })
	return g
}

func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func mapKeys(set map[string]bool) func(func(string) bool) {
	return func(yield func(string) bool) {
		for key := range set {
			if !yield(key) {
				return
			}
		}
	}
}

func fixtureWait(values []time.Duration) ledgerapi.WaitStats {
	slices.Sort(values)
	n := len(values)
	out := ledgerapi.WaitStats{Count: n, Samples: n, Max: values[n-1], P95: values[(95*n+99)/100-1], Median: values[n/2]}
	if n%2 == 0 {
		out.Median = values[n/2-1] + (values[n/2]-values[n/2-1])/2
	}
	for _, v := range values {
		out.Total += v
	}
	return out
}

func statsFromSummaries(rows []ledgerapi.Summary, req ledgerapi.Request) ledgerapi.Result {
	var matched []ledgerapi.Summary
	for _, s := range rows {
		if fixtureMatch(s, req.Filter) {
			matched = append(matched, s)
		}
	}
	out := ledgerapi.Result{Window: ledgerapi.Window{From: req.Window.From, Until: req.Window.Until}, BucketWidth: 24 * time.Hour, Total: len(matched)}
	out.Overall = fixtureGroup(matched, make([]fixtureMember, len(matched)), true, req.Currency)
	if req.Dimension == "" {
		return out
	}
	byKey := map[string]*struct {
		rows    []ledgerapi.Summary
		members []fixtureMember
		member  fixtureMember
	}{}
	var order []string
	for _, s := range matched {
		for _, m := range fixtureMembers(s, req.Dimension) {
			id := m.key
			if m.null {
				id = "\x00"
			}
			entry := byKey[id]
			if entry == nil {
				entry = &struct {
					rows    []ledgerapi.Summary
					members []fixtureMember
					member  fixtureMember
				}{member: m}
				byKey[id] = entry
				order = append(order, id)
			}
			entry.rows, entry.members = append(entry.rows, s), append(entry.members, m)
		}
	}
	slices.Sort(order)
	out.Groups = []ledgerapi.Group{}
	for _, id := range order {
		entry := byKey[id]
		g := fixtureGroup(entry.rows, entry.members, entry.member.whole, req.Currency)
		g.Key, g.KeyNull = entry.member.key, entry.member.null
		out.Groups = append(out.Groups, g)
	}
	return out
}

func statsLedger(scenario string) LedgerQuery {
	rows := statsSummaries()
	switch scenario {
	case "empty":
		rows = nil
	case "codes":
		rows = codePair()
	}
	return func(_ context.Context, _ ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		return statsFromSummaries(rows, req), nil
	}
}
