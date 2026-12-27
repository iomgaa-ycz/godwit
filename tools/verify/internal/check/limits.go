package check

import (
	"fmt"
	"sort"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

const (
	codexRefreshDest = "auth.openai.com:443"
	refreshWindow    = 5 * time.Second
)

func (w *world) killedAt(account string) (int64, bool) {
	for _, e := range w.in.Events {
		if e.Kind == "kill" && e.Account == account {
			return e.TNS, true
		}
	}
	return 0, false
}

func (w *world) noOutbound() Result {
	var eligible []*record.Upstream
	for i := range w.in.Upstream {
		u := &w.in.Upstream[i]
		if u.Protocol != "responses" || u.Status != 401 || u.Fault != "dead" || u.LastNS == 0 {
			continue
		}
		if at, killed := w.killedAt(u.Account); killed && at <= u.LastNS {
			eligible = append(eligible, u)
		}
	}
	sort.Slice(eligible, func(i, j int) bool { return eligible[i].LastNS < eligible[j].LastNS })
	used := make([]bool, len(eligible))
	out := append([]record.Outbound(nil), w.in.Outbound...)
	sort.Slice(out, func(i, j int) bool { return out[i].TNS < out[j].TNS })
	refused := 0
	var bad examples
	if w.in.Isolation != IsolationVerified {
		bad.add("no verified loopback-only launch record (isolation %q)", w.in.Isolation)
	}
	for _, o := range out {
		if o.Method == "CONNECT" && o.Destination == codexRefreshDest && o.Disposition == "refused" && !o.BeforeLoad {
			matched := false
			for k, u := range eligible {
				if !used[k] && u.LastNS <= o.TNS && o.TNS <= u.LastNS+int64(refreshWindow) {
					used[k], matched = true, true
					break
				}
			}
			if matched {
				refused++
				continue
			}
		}
		bad.add("%.3fs %s %s (%s)", float64(o.TNS)/1e9, o.Method, o.Destination, o.Disposition)
	}
	detail := fmt.Sprintf("no connection except to the fake upstream; %d refused codex token refresh(es), each after its own scripted-revocation 401 within %s (bounded correlation, not per-account attribution)", refused, refreshWindow)
	return result("no_outbound", bad.n == 0, bad.or(detail), map[string]any{"unexpected": bad.n, "refused_codex_refresh": refused, "eligible_401": len(eligible), "isolation": w.in.Isolation})
}

type span struct{ from, to int64 }

func rawClose(u *record.Upstream) int64 {
	if u.LastNS > 0 {
		return u.LastNS
	}
	return u.EndNS
}

func (w *world) adjustedClose(u *record.Upstream) int64 {
	switch {
	case u.LastNS > 0:
		return u.LastNS
	case u.GoneEarly:
		return max(u.ArriveNS, u.EndNS-int64(w.in.Params.AbortSlack))
	}
	return u.EndNS
}

func peak(spans []span) (int, int64) {
	type edge struct {
		t int64
		d int
	}
	edges := make([]edge, 0, 2*len(spans))
	for _, s := range spans {
		edges = append(edges, edge{s.from, 1}, edge{s.to, -1})
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].t != edges[j].t {
			return edges[i].t < edges[j].t
		}
		return edges[i].d < edges[j].d
	})
	cur, best := 0, 0
	var at int64
	for _, e := range edges {
		cur += e.d
		if cur > best {
			best, at = cur, e.t
		}
	}
	return best, at
}

func excess(spans []span, limit int) []span {
	type edge struct {
		t int64
		d int
	}
	edges := make([]edge, 0, 2*len(spans))
	for _, s := range spans {
		edges = append(edges, edge{s.from, 1}, edge{s.to, -1})
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].t != edges[j].t {
			return edges[i].t < edges[j].t
		}
		return edges[i].d < edges[j].d
	})
	var out []span
	cur := 0
	var from int64
	for _, e := range edges {
		before := cur
		cur += e.d
		if before <= limit && cur > limit {
			from = e.t
		}
		if before > limit && cur <= limit {
			out = append(out, span{from, e.t})
		}
	}
	return out
}

func (w *world) accountConcurrency() Result {
	values := map[string]any{}
	checked := 0
	var bad examples
	for _, a := range w.in.Accounts {
		if a.MaxConcurrency <= 0 {
			continue
		}
		checked++
		var raw, adj []span
		for i := range w.in.Upstream {
			u := &w.in.Upstream[i]
			if u.Account == a.ID {
				raw = append(raw, span{u.ArriveNS, rawClose(u)})
				adj = append(adj, span{u.ArriveNS, w.adjustedClose(u)})
			}
		}
		rp, at := peak(raw)
		ap, _ := peak(adj)
		values[a.ID] = map[string]any{"limit": a.MaxConcurrency, "raw_peak": rp, "adjusted_peak_diagnostic": ap, "requests": len(raw)}
		switch {
		case len(raw) == 0:
			bad.add("%s: no upstream request, the limit has no evidence", a.ID)
		case rp > a.MaxConcurrency && ap <= a.MaxConcurrency:
			bad.add("%s raw peak %d > %d at %.3fs, attributable only to uncertain abort timing: investigate", a.ID, rp, a.MaxConcurrency, float64(at)/1e9)
		case rp > a.MaxConcurrency:
			bad.add("%s raw peak %d > %d at %.3fs", a.ID, rp, a.MaxConcurrency, float64(at)/1e9)
		}
	}
	if checked == 0 {
		return skip("account_concurrency", "no account sets max_concurrency")
	}
	return result("account_concurrency", bad.n == 0, bad.or(fmt.Sprintf("%d account(s): raw upstream in-flight [arrive,last) never above max_concurrency", checked)), values)
}

func maxWindow(ts []int64, width int64) (int, int64) {
	ts = append([]int64(nil), ts...)
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	best, j := 0, 0
	var at int64
	for i := range ts {
		for j < len(ts) && ts[j]-ts[i] < width {
			j++
		}
		if j-i > best {
			best, at = j-i, ts[i]
		}
	}
	return best, at
}

func admitted(a record.LedgerAttempt) bool {
	return a.Sent && a.Admission != "" && a.Admission != "none"
}

func (w *world) accountRPM(literal bool) Result {
	name := "account_rpm_admitted"
	if literal {
		name = "account_rpm_upstream"
	}
	width := int64(time.Minute)
	values := map[string]any{}
	checked := 0
	var bad examples
	for _, a := range w.in.Accounts {
		if a.MaxRPM <= 0 {
			continue
		}
		checked++
		var ts []int64
		continuations, reasks, unadmitted := 0, 0, 0
		if literal {
			for _, u := range w.in.Upstream {
				if u.Account == a.ID {
					ts = append(ts, u.ArriveNS)
				}
			}
		} else {
			for _, id := range w.order {
				for _, at := range w.calls[id].lc.Attempts {
					if at.Account != a.ID {
						continue
					}
					reasks += at.Reasks
					switch {
					case at.Continues > 0:
						continuations++
					case admitted(at):
						ts = append(ts, w.rel(at.Start))
					case at.Sent:
						unadmitted++
					}
				}
			}
		}
		n, at := maxWindow(ts, width)
		edge, _ := maxWindow(ts, width-int64(w.in.Params.RPMEdge))
		v := map[string]any{"limit": a.MaxRPM, "max_in_60s": n, "max_in_59_75s_jitter_diagnostic": edge, "counted": len(ts)}
		if !literal {
			v["continuations"], v["reasks"], v["sent_without_admission"] = continuations, reasks, unadmitted
		}
		values[a.ID] = v
		switch {
		case len(ts) == 0:
			bad.add("%s: nothing counted, the limit has no evidence", a.ID)
		case n > a.MaxRPM:
			bad.add("%s saw %d in the 60 s window [%.3fs, +60s) (limit %d)", a.ID, n, float64(at)/1e9, a.MaxRPM)
		}
	}
	if checked == 0 {
		return skip(name, "no account sets max_rpm")
	}
	what := "ordinary admissions observed at attempt start in the ledger (diagnostic; continuations and re-asks counted separately)"
	if literal {
		what = "inference arrivals at the fake upstream, half-open [t, t+60s) on its clock"
	}
	return result(name, bad.n == 0, bad.or(fmt.Sprintf("%d account(s): %s never above max_rpm", checked, what)), values)
}

func (w *world) gatePass(c *call) int64 {
	pass := w.rel(c.lc.Start)
	for _, wt := range c.lc.Waits {
		if wt.Stage == "project" {
			pass = max(pass, w.rel(wt.End()))
		}
	}
	return pass
}

func (w *world) heldSlot(c *call) bool {
	if len(c.lc.Attempts) > 0 {
		return true
	}
	for _, wt := range c.lc.Waits {
		if wt.Stage != "project" {
			return true
		}
	}
	return c.lc.Stop != "deadline" && c.lc.Stop != "caller_gone"
}

func (w *world) projectConcurrency() Result {
	values := map[string]any{}
	checked := 0
	var bad examples
	for _, p := range w.in.Projects {
		if p.MaxConcurrency <= 0 {
			continue
		}
		checked++
		up, conflicts := w.callSpans(p.Name, &bad)
		lower, lowerAt := peak(up)
		var occ []span
		for _, id := range w.order {
			c := w.calls[id]
			if c.lc.Project == p.Name && w.heldSlot(c) {
				occ = append(occ, span{w.gatePass(c), w.rel(c.rec.At)})
			}
		}
		upper, at := peak(occ)
		over := excess(occ, p.MaxConcurrency)
		handoffs, definite := 0, 0
		for _, s := range over {
			if s.to-s.from <= int64(w.in.Params.Handoff) {
				handoffs++
			} else {
				definite++
			}
		}
		v := map[string]any{"limit": p.MaxConcurrency, "upstream_lower_bound": lower, "ledger_upper_bound": upper, "calls_holding_a_slot": len(occ), "handoff_overlaps_unverified": handoffs, "definite_excess": definite, "upstream_outside_slot": conflicts}
		switch {
		case len(occ) == 0 || len(up) == 0:
			bad.add("%s: %d call(s) held a project slot and %d upstream span(s) were joined: the cap has no evidence", p.Name, len(occ), len(up))
		case lower > p.MaxConcurrency:
			bad.add("%s: %d distinct calls were in flight upstream at %.3fs, above the cap of %d: investigate", p.Name, lower, float64(lowerAt)/1e9, p.MaxConcurrency)
		case definite > 0:
			bad.add("%s: %d call(s) held a slot beyond the cap of %d (upper bound %d at %.3fs)", p.Name, definite, p.MaxConcurrency, upper, float64(at)/1e9)
		}
		for _, pw := range w.in.ProjectWitnesses {
			if pw.Project == p.Name {
				ok, why := w.projectWitness(p, pw)
				values["witness_"+p.Name] = witness(ok, why)
				if !ok {
					bad.add("%s witness: %s", p.Name, why)
				}
			}
		}
		values[p.Name] = v
	}
	if checked == 0 {
		return skip("project_concurrency", "no project sets max_concurrency")
	}
	return result("project_concurrency", bad.n == 0, bad.or(fmt.Sprintf("%d project(s): distinct calls in flight upstream never above the cap, every upstream request inside its call's slot, no call held a project slot beyond the cap; sub-millisecond release/record handoffs are reported unverified pending a public permit observation (kernel tests internal/kernel/engine/project_gate_test.go TestProjectGateGivesTheSlotBackOnce and TestProjectGateHoldsOneSlotThroughSubAttemptsAndContinuations)", checked)), values)
}

func (w *world) callSpans(project string, bad *examples) ([]span, int) {
	tol := int64(w.in.Params.Timer)
	per := map[string][]span{}
	conflicts := 0
	for _, i := range sortedInts(w.upJoin) {
		c := w.calls[w.upJoin[i].call]
		if c.lc.Project != project {
			continue
		}
		u := &w.in.Upstream[i]
		if u.ArriveNS < w.gatePass(c)-tol || u.ArriveNS > w.rel(c.rec.At)+tol || u.LastNS > 0 && u.LastNS > w.rel(c.rec.At)+tol {
			conflicts++
			bad.add("%s: %s of call %s ran [%.3fs, %.3fs] outside the call's slot [%.3fs, %.3fs]", project, u.RequestID, c.id, float64(u.ArriveNS)/1e9, float64(rawClose(u))/1e9, float64(w.gatePass(c))/1e9, float64(w.rel(c.rec.At))/1e9)
		}
		per[c.id] = append(per[c.id], span{u.ArriveNS, rawClose(u)})
	}
	var out []span
	for _, id := range sortedKeys(per) {
		ss := per[id]
		sort.Slice(ss, func(i, j int) bool { return ss[i].from < ss[j].from })
		cur := ss[0]
		for _, s := range ss[1:] {
			if s.from <= cur.to {
				cur.to = max(cur.to, s.to)
				continue
			}
			out = append(out, cur)
			cur = s
		}
		out = append(out, cur)
	}
	return out, conflicts
}

func (w *world) one(job string) (*call, string) {
	cs := w.callsOf(job)
	if len(cs) != 1 {
		return nil, fmt.Sprintf("job %s has %d call(s), want 1", job, len(cs))
	}
	return cs[0], ""
}

func (w *world) upSpan(c *call) (span, bool) {
	k := len(c.lc.Attempts) - 1
	if k < 0 {
		return span{}, false
	}
	u := w.upstreamOf(c, k)
	if u == nil {
		return span{}, false
	}
	return span{u.ArriveNS, rawClose(u)}, true
}

func (w *world) projectWitness(p ProjectLimit, pw ProjectWitness) (bool, string) {
	a, why := w.one(pw.Holder)
	if a == nil {
		return false, why
	}
	b, why := w.one(pw.Pending)
	if b == nil {
		return false, why
	}
	c, why := w.one(pw.Waiter)
	if c == nil {
		return false, why
	}
	for _, x := range []*call{a, b, c} {
		if x.rec.Outcome != "success" {
			return false, fmt.Sprintf("call %s ended %s, want success", x.id, x.rec.Outcome)
		}
	}
	aUp, ok := w.upSpan(a)
	if !ok {
		return false, "holder has no upstream request"
	}
	var admission *record.LedgerWait
	for k := range b.lc.Waits {
		if b.lc.Waits[k].Stage == "admission" {
			admission = &b.lc.Waits[k]
		}
	}
	if admission == nil {
		return false, "the pending call never waited for an account"
	}
	from, to := w.rel(admission.Start), w.rel(admission.End())
	if from >= aUp.to || aUp.from >= to {
		return false, "the pending call's account wait did not overlap the holder's upstream request"
	}
	active := 0
	for i := range w.in.Upstream {
		if proj, ok := w.projectOfUpstream(i); ok && proj == p.Name {
			u := &w.in.Upstream[i]
			if u.ArriveNS <= from && from < rawClose(u) {
				active++
			}
		}
	}
	if active > 1 {
		return false, fmt.Sprintf("%d upstream requests active while two slots were claimed, want at most 1", active)
	}
	var project *record.LedgerWait
	for k := range c.lc.Waits {
		if c.lc.Waits[k].Stage == "project" {
			project = &c.lc.Waits[k]
		}
	}
	if project == nil || project.Duration <= 0 {
		return false, "the waiting call passed the project gate without waiting"
	}
	firstRelease := min(w.rel(a.rec.At), w.rel(b.rec.At))
	if w.rel(project.End()) < firstRelease-int64(w.in.Params.Handoff) {
		return false, fmt.Sprintf("the waiting call passed the gate at %.3fs, before the first slot was released at %.3fs", float64(w.rel(project.End()))/1e9, float64(firstRelease)/1e9)
	}
	if w.gatePass(b) > w.rel(project.Start) {
		return false, "the waiting call started waiting before both slots were claimed"
	}
	return true, fmt.Sprintf("two slots claimed with %d active upstream request; the third call waited %.1fs at the project gate until the first release", active, project.Duration.Seconds())
}
