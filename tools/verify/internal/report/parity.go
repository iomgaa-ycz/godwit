package report

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/check"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/fakeup"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

type Run struct {
	Meta      Meta
	Verdicts  []Verdict
	Accepted  bool
	Problems  []string
	Accounts  map[string]AccountLine
	Jobs      map[string]Line
	Witnesses map[string]Line
}

type Line struct {
	Cell  string
	Key   string
	Draws map[string]string
}

type AccountLine struct {
	Requests int
	Detail   string
	Shape    string
	Draws    map[string]string
}

func episodes(changes []*record.LedgerRecord, gap time.Duration) []string {
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].AccountChange.Order < changes[j].AccountChange.Order })
	var out []string
	var lastKey string
	var lastAt time.Time
	for _, r := range changes {
		c := r.AccountChange
		rest := ""
		if !c.Until.IsZero() {
			rest = "," + c.Until.Sub(r.At).Round(time.Second).String()
		}
		scope := "account"
		if c.Model != "" {
			scope = "model " + c.Model
		}
		key := fmt.Sprintf("%s(%s%s, %s)", c.Transition, or(c.Reason, c.Cause), rest, scope)
		if key == lastKey && r.At.Sub(lastAt) <= gap {
			lastAt = r.At
			continue
		}
		out = append(out, key)
		lastKey, lastAt = key, r.At
	}
	return out
}

func modeLabel(line []check.ModeStep, m record.Mode) string {
	for i, s := range line {
		if s.Mode == m {
			return fmt.Sprintf("mode %d", i)
		}
	}
	return "unscripted mode"
}

func drawn(u *record.Upstream) bool {
	return u.Draw != nil && fakeup.Seeded(u.Draw.Mode) && u.Fault != fakeup.KindOK
}

var compared = map[string]string{"429": "429", "5xx": "5xx", "drop": "cut", "401": "401"}

func Behaviour(in check.Input) map[string]AccountLine {
	gap := in.Params.BurstGap
	carried := map[*record.LedgerRecord]bool{}
	batchOf := map[*record.Upstream]*check.Batch{}
	for _, b := range check.RateBatches(in) {
		for _, u := range b.Rows {
			batchOf[u] = b
		}
		if b.Drawn() && len(b.Records) > 0 {
			for _, r := range b.Records {
				carried[r] = true
			}
		}
	}
	ups := map[string]*faults{}
	kinds := map[string]map[string]bool{}
	draws := map[string]map[string]string{}
	for i := range in.Upstream {
		u := &in.Upstream[i]
		f := ups[u.Account]
		if f == nil {
			f, kinds[u.Account], draws[u.Account] = &faults{}, map[string]bool{}, map[string]string{}
			ups[u.Account] = f
		}
		f.add(*u)
		class := check.Class(u)
		if !drawn(u) {
			if k, ok := compared[class]; ok {
				kinds[u.Account][k] = true
			}
			continue
		}
		key := fmt.Sprintf("#%d %s %s", u.Draw.Ordinal, modeLabel(in.Modes[u.Account], u.Draw.Mode), u.Model)
		value := or(compared[class], class)
		if b := batchOf[u]; b != nil && len(b.Records) > 0 {
			key += fmt.Sprintf(" step %d", b.Steps[0])
			value += " → " + strings.Join(episodes(slices.Clone(b.Records), gap), " → ")
		}
		draws[u.Account][key] = value
	}
	moves := map[string][]*record.LedgerRecord{}
	strict := map[string][]*record.LedgerRecord{}
	for i := range in.Ledger {
		if r := &in.Ledger[i]; r.Kind == "account_change" && r.AccountChange != nil {
			moves[r.AccountID] = append(moves[r.AccountID], r)
			if !carried[r] {
				strict[r.AccountID] = append(strict[r.AccountID], r)
			}
		}
	}
	out := map[string]AccountLine{}
	for _, a := range in.Accounts {
		id := a.ID
		f, seen := ups[id]
		eps := episodes(moves[id], gap)
		if !seen && len(eps) == 0 {
			out[id] = AccountLine{Detail: "absent", Shape: "absent"}
			continue
		}
		if f == nil {
			f = &faults{}
		}
		var ks []string
		for _, k := range []string{"429", "5xx", "cut", "401"} {
			if kinds[id][k] {
				ks = append(ks, k)
			}
		}
		state := "present"
		if f.n == 0 {
			state = "no requests"
		}
		shape := state + "; faults " + or(strings.Join(ks, "+"), "none") + "; episodes " + or(strings.Join(episodes(strict[id], gap), " → "), "none")
		detail := fmt.Sprintf("%d req; %d×429, %d×5xx, %d cut, %d cut by a kill, %d×401; %s", f.n, f.r429, f.r5xx, f.cut, f.killed, f.dead, or(strings.Join(eps, " → "), "no transition"))
		out[id] = AccountLine{Requests: f.n, Detail: detail, Shape: shape, Draws: draws[id]}
	}
	return out
}

func drawsAgree(runs []Run, draws func(Run) map[string]string) bool {
	for i := range runs {
		for j := i + 1; j < len(runs); j++ {
			a, b := draws(runs[i]), draws(runs[j])
			for k, v := range a {
				if w, ok := b[k]; ok && w != v {
					return false
				}
			}
		}
	}
	return true
}

func drawCell(mine map[string]string, runs []Run, draws func(Run) map[string]string) string {
	if len(mine) == 0 {
		return ""
	}
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(mine)) {
		shared := 0
		for _, r := range runs {
			if _, ok := draws(r)[k]; ok {
				shared++
			}
		}
		mark := ""
		if shared < len(runs) {
			mark = fmt.Sprintf(" (reached by %d of %d runs)", shared, len(runs))
		}
		parts = append(parts, fmt.Sprintf("%s: %s%s", k, mine[k], mark))
	}
	return "; seeded draws " + strings.Join(parts, "; ")
}

func outcomeClass(c record.Client, ledger map[string]*record.LedgerRecord) string {
	stop := "-"
	if r := ledger[c.CallID]; r != nil && r.Call != nil {
		stop = r.Call.Stop
	}
	if c.Terminal == "done" {
		return "done/" + stop
	}
	return fmt.Sprintf("%s:%s/%s", c.Terminal, or(c.ErrorCode, "-"), stop)
}

var KillRows = map[string]string{check.PhaseBefore: "calls hit by an account kill before content", check.PhaseAfter: "calls hit by an account kill after content"}

func Jobs(client []record.Client, ledger []record.LedgerRecord, cuts map[string]string) map[string]Line {
	byID := map[string]*record.LedgerRecord{}
	for i := range ledger {
		if ledger[i].Kind == "call_end" {
			byID[ledger[i].CallID] = &ledger[i]
		}
	}
	classes := map[string]map[string]int{}
	for _, c := range client {
		job := c.Job
		if row, hit := KillRows[cuts[c.CallID]]; hit {
			job = row
		}
		if classes[job] == nil {
			classes[job] = map[string]int{}
		}
		classes[job][outcomeClass(c, byID)]++
	}
	out := map[string]Line{}
	for job, m := range classes {
		keys := slices.Sorted(maps.Keys(m))
		out[job] = Line{Cell: counts(m), Key: strings.Join(keys, ", ")}
	}
	return out
}

func Witnesses(results []check.Result) map[string]Line {
	out := map[string]Line{}
	for _, r := range results {
		for k, v := range r.Values {
			w, ok := v.(map[string]any)
			if !ok {
				continue
			}
			held, ok := w["ok"].(bool)
			if !ok {
				continue
			}
			key := "failed"
			if held {
				key = "held"
			}
			out[r.Name+" · "+k] = Line{Cell: key, Key: key}
		}
	}
	return out
}

func Parity(runs []Run, exploratory bool) (string, int) {
	if len(runs) == 0 {
		return "# Release parity: no runs to compare\n", 1
	}
	var b strings.Builder
	bad := 0
	if exploratory {
		b.WriteString("# EXPLORATORY COMPARISON — mixed builds or partial ingress set; this is not release parity\n\n")
	} else {
		fmt.Fprintf(&b, "# Release parity: scene `%s`, seed %d, godwit sha256 %s, checker %s\n\n", runs[0].Meta.Scene, runs[0].Meta.Seed, short(runs[0].Meta.BinarySHA256), runs[0].Meta.CheckerVersion)
	}
	b.WriteString("Verdicts are recomputed from the raw records of each run. A row is accepted when every run agrees on the compared key and every verdict is accepted. Counts follow scheduling and are shown but not compared.\n\n")
	header := func(first string) {
		fmt.Fprintf(&b, "| %s |", first)
		for _, r := range runs {
			fmt.Fprintf(&b, " %s/%s (%s) |", r.Meta.Scene, r.Meta.Ingress, short(r.Meta.BinarySHA256))
		}
		b.WriteString(" same everywhere |\n| --- |")
		for range runs {
			b.WriteString(" --- |")
		}
		b.WriteString(" --- |\n")
	}
	row := func(name string, cell, key func(Run) string, accepted func(Run) bool, optional bool, draws func(Run) map[string]string) {
		fmt.Fprintf(&b, "| %s |", name)
		same, have, ref := true, false, ""
		for _, r := range runs {
			c := cell(r)
			if draws != nil {
				c += drawCell(draws(r), runs, draws)
			}
			fmt.Fprintf(&b, " %s |", strings.ReplaceAll(c, "|", "/"))
			k := key(r)
			if optional && k == "absent" {
				continue
			}
			if !have {
				have, ref = true, k
			}
			same = same && k == ref && accepted(r)
		}
		if draws != nil {
			same = same && drawsAgree(runs, draws)
		}
		if !same {
			bad++
		}
		fmt.Fprintf(&b, " %v |\n", same)
	}
	always := func(Run) bool { return true }
	b.WriteString("## Verdicts\n\n")
	header("check")
	for _, n := range append(slices.Clone(check.Judges), check.Infos...) {
		find := func(r Run) (Verdict, bool) {
			for _, v := range r.Verdicts {
				if v.Name == n {
					return v, true
				}
			}
			return Verdict{}, false
		}
		cell := func(r Run) string {
			v, ok := find(r)
			if !ok {
				return "missing"
			}
			s := v.Status
			if v.Reproduced != "" {
				s += " · reproduced " + v.Reproduced
			}
			if !v.Accepted {
				s += " · NOT ACCEPTED"
			}
			return s
		}
		key := func(r Run) string {
			v, _ := find(r)
			return fmt.Sprintf("%s|%v|%s", v.Status, v.Accepted, v.Reproduced)
		}
		accepted := func(r Run) bool {
			v, ok := find(r)
			return ok && v.Accepted
		}
		row(n, cell, key, accepted, false, nil)
	}
	row("run accepted (every verdict, measurement and timeline)", func(r Run) string {
		if r.Accepted {
			return "accepted"
		}
		return "REJECTED: " + or(strings.Join(r.Problems, "; "), "a verdict is not accepted")
	}, func(r Run) string {
		if r.Accepted {
			return "accepted"
		}
		return "rejected"
	}, func(r Run) bool { return r.Accepted }, false, nil)
	section := func(title string, lines func(Run) map[string]Line, optional ...string) {
		fmt.Fprintf(&b, "\n## %s\n\n", title)
		header("subject")
		names := map[string]bool{}
		for _, r := range runs {
			for k := range lines(r) {
				names[k] = true
			}
		}
		for _, n := range slices.Sorted(maps.Keys(names)) {
			var draws func(Run) map[string]string
			for _, r := range runs {
				if l, ok := lines(r)[n]; ok && l.Draws != nil {
					draws = func(r Run) map[string]string { return lines(r)[n].Draws }
				}
			}
			row(n, func(r Run) string {
				l, ok := lines(r)[n]
				if !ok {
					return "absent"
				}
				return l.Cell
			}, func(r Run) string {
				l, ok := lines(r)[n]
				if !ok {
					return "absent"
				}
				return l.Key
			}, always, slices.Contains(optional, n), draws)
		}
	}
	section("Outcome and stop classes by job (compared: the set of classes; calls hit by an account kill move to one row per delivery phase, compared between the runs that saw a cut in that phase, each run's kill reconciliation being part of its accepted verdicts)", func(r Run) map[string]Line { return r.Jobs }, KillRows[check.PhaseBefore], KillRows[check.PhaseAfter])
	section("Witnesses (compared: held or failed)", func(r Run) map[string]Line { return r.Witnesses })
	section("What each account went through (compared: presence, the fault kinds of fixed modes, and every episode with its transition, reason, rest and scope, one batch of records counting once; a seeded draw is keyed by the account's request ordinal, active mode, model and, for a 429, the rate step its history gives, and its fault and resulting episodes are compared wherever two runs reached that draw; draws only one run reached are listed as scheduling-dependent; counted, not compared: streams cut by an account kill)", func(r Run) map[string]Line {
		out := map[string]Line{}
		for id, l := range r.Accounts {
			d := l.Draws
			if d == nil {
				d = map[string]string{}
			}
			out[id] = Line{Cell: l.Detail, Key: l.Shape, Draws: d}
		}
		return out
	})
	fmt.Fprintf(&b, "\n**%d differing or unaccepted row(s)**\n", bad)
	return b.String(), bad
}
