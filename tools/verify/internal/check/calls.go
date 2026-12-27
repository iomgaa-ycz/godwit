package check

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

const deadlineWaitMessage = "no account can serve this model before the call's deadline"

func terminalOK(t string) bool { return t == "done" || t == "error" || t == "incomplete" }

func (w *world) noLostCalls() Result {
	bad := examples{n: w.join.unresolved(), list: append([]string(nil), w.join.examples...)}
	invalid, content := 0, 0
	for _, c := range w.in.Client {
		if !terminalOK(c.Terminal) || c.Malformed > 0 {
			invalid++
			bad.add("%s/%d/%d ended %s (malformed frames %d) %s", c.Job, c.Agent, c.Seq, c.Terminal, c.Malformed, c.ClientErr)
		}
	}
	for _, id := range w.order {
		content += w.passthroughContent(w.calls[id], &bad)
	}
	missing := w.participation(&bad)
	gaps := w.orderGaps(&bad)
	starts, stops := 0, 0
	for _, r := range w.in.Ledger {
		if r.Kind == "process" && r.Process != nil {
			switch r.Process.Phase {
			case "start":
				starts++
			case "stop":
				stops++
			}
		}
	}
	if starts != 1 || stops != 1 {
		bad.add("ledger has %d process start and %d stop record(s), want 1 and 1", starts, stops)
	}
	if w.in.Legacy {
		bad.add("legacy run without intent and draw records: one completion per intent and the seeded draws cannot be shown")
	}
	values := map[string]any{"client_calls": len(w.in.Client), "intents": len(w.in.Intents), "ledger_calls": len(w.order), "upstream_requests": len(w.in.Upstream), "join_problems": w.join.problems, "ambiguous": w.join.ambiguous, "invalid_streams": invalid, "content_mismatch": content, "participation": missing, "account_change_order_gaps": gaps}
	joined := map[string]int{}
	for _, j := range w.upJoin {
		joined[j.how]++
	}
	values["upstream_joins"] = joined
	detail := fmt.Sprintf("%d intents, %d completions, %d ledger calls and %d upstream requests joined exactly (%d by request id, %d pre-header aborts and %d re-asks inside their own marked call)", len(w.in.Intents), len(w.in.Client), len(w.order), len(w.in.Upstream), joined[joinByRequestID], joined[joinPreHeader], joined[joinReask])
	return result("no_lost_calls", bad.n == 0, bad.or(detail), values)
}

func (w *world) passthroughContent(c *call, bad *examples) int {
	if c.client == nil || c.client.Terminal != "done" || len(c.lc.Attempts) == 0 {
		return 0
	}
	k := len(c.lc.Attempts) - 1
	u := w.upstreamOf(c, k)
	if u == nil || u.Protocol != c.client.Ingress {
		return 0
	}
	n := 0
	if c.client.ContentBytes != u.ContentBytes || c.client.ContentFrames != u.ContentFrames {
		n++
		bad.add("%s delivered %d content bytes in %d frames, its final upstream answer %s sent %d in %d", c.id, c.client.ContentBytes, c.client.ContentFrames, u.RequestID, u.ContentBytes, u.ContentFrames)
	}
	for e := range k {
		for _, i := range w.attUp[attKey{c.id, e}] {
			if p := &w.in.Upstream[i]; content(p) {
				n++
				bad.add("%s succeeded on attempt %d after %s on %s had already sent %d content bytes in %d frames", c.id, k+1, p.RequestID, p.Account, p.ContentBytes, p.ContentFrames)
			}
		}
	}
	return n
}

func (w *world) participation(bad *examples) int {
	missing := 0
	for _, j := range w.in.Jobs {
		agents := map[int]int{}
		for _, c := range w.in.Client {
			if c.Job == j.Name {
				agents[c.Agent]++
			}
		}
		if len(agents) != j.Agents {
			missing++
			bad.add("job %s: %d of %d agents made a call", j.Name, len(agents), j.Agents)
			continue
		}
		if j.Calls > 0 {
			for _, a := range sortedInts(agents) {
				if n := agents[a]; n != j.Calls {
					missing++
					bad.add("job %s agent %d made %d of %d calls", j.Name, a, n, j.Calls)
				}
			}
		}
	}
	return missing
}

func (w *world) orderGaps(bad *examples) int {
	var changes []*record.LedgerRecord
	for i := range w.in.Ledger {
		if r := &w.in.Ledger[i]; r.Kind == "account_change" && r.AccountChange != nil {
			changes = append(changes, r)
		}
	}
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].AccountChange.Order < changes[j].AccountChange.Order })
	gaps := 0
	for i, r := range changes {
		if o := r.AccountChange.Order; o != uint64(i+1) {
			gaps++
			bad.add("account change order %d found at position %d: a ledger row is missing or repeated", o, i+1)
			break
		}
		if i > 0 && r.At.Before(changes[i-1].At) {
			gaps++
			bad.add("account change %d at %s precedes change %d at %s: order and time disagree", r.AccountChange.Order, r.At.Format(time.RFC3339Nano), changes[i-1].AccountChange.Order, changes[i-1].At.Format(time.RFC3339Nano))
			break
		}
	}
	return gaps
}

func (w *world) reasonCodes() Result {
	codes := map[string]int{}
	var bad examples
	httpErr, streamErr := 0, 0
	for i, c := range w.in.Client {
		if c.Terminal != "error" {
			continue
		}
		if c.Status >= 400 {
			httpErr++
		} else {
			streamErr++
		}
		lc := w.clientOf[i]
		switch {
		case c.ErrorCode == "":
			bad.add("%s/%d/%d status %d: no reason code (type %q)", c.Job, c.Agent, c.Seq, c.Status, c.ErrorType)
		case !c.ErrorShape:
			bad.add("%s/%d/%d: error body is not the %s error shape", c.Job, c.Agent, c.Seq, c.Ingress)
		case lc == nil:
			bad.add("%s/%d/%d: no ledger call to match the code against", c.Job, c.Agent, c.Seq)
		case lc.lc.Code != c.ErrorCode:
			bad.add("%s/%d/%d answered %s but the ledger says %s", c.Job, c.Agent, c.Seq, c.ErrorCode, lc.lc.Code)
		}
		codes[c.ErrorCode]++
	}
	for _, want := range w.in.ErrorShapes {
		if want == "http" && httpErr == 0 || want == "stream" && streamErr == 0 {
			bad.add("the scene requires an %s error and none occurred", want)
		}
	}
	return result("reason_codes_readable", bad.n == 0, bad.or(fmt.Sprintf("%d HTTP and %d in-stream error(s): each has the protocol's error shape and the code the ledger recorded", httpErr, streamErr)), map[string]any{"codes": codes, "http_errors": httpErr, "stream_errors": streamErr})
}

func (w *world) endedByDeadline(c *call) bool {
	if c == nil || c.lc.Deadline <= 0 || c.client == nil || c.client.EndNS == 0 {
		return false
	}
	took := time.Duration(c.client.EndNS - c.client.StartNS)
	slack := w.in.Params.Slack
	switch c.lc.Stop {
	case "deadline":
		return c.lc.Code == "deadline_exceeded" && took >= c.lc.Deadline-slack
	case "wait_too_long":
		return c.lc.Message == deadlineWaitMessage && took+c.lc.RetryAfter >= c.lc.Deadline-slack
	}
	return false
}

func injected(u *record.Upstream) bool {
	return u.Fault != "ok" || u.CutByUs || u.Status >= 400
}

func (w *world) faultExplains(c *call) bool {
	if c == nil || c.client == nil || c.rec.Outcome == "success" {
		return false
	}
	k := len(c.lc.Attempts) - 1
	if k < 0 {
		return false
	}
	u := w.upstreamOf(c, k)
	if u == nil || !injected(u) {
		return false
	}
	race := int64(w.in.Params.RaceWindow)
	if u.ArriveNS < c.client.StartNS-race || u.ArriveNS > c.client.EndNS {
		return false
	}
	switch c.lc.Stop {
	case "answered", "deadline", "stalled", "caller_gone", "internal_error", "unsupported", "":
		return false
	}
	return c.lc.Code != "" || c.lc.Reason != ""
}

func (w *world) allowed(cl record.Client) bool {
	for _, a := range w.in.Allow {
		if a.Project == cl.Project && a.Job == cl.Job && a.Code == cl.ErrorCode && cl.StartNS >= int64(a.From) && (a.Until == 0 || cl.StartNS < int64(a.Until)) {
			return true
		}
	}
	return false
}

func (w *world) explained(i int) bool {
	c := w.clientOf[i]
	return w.endedByDeadline(c) || w.faultExplains(c) || w.allowed(w.in.Client[i])
}

func (w *world) failuresExplained() Result {
	var bad examples
	failed := 0
	for i, cl := range w.in.Client {
		if cl.Terminal == "done" {
			continue
		}
		failed++
		if !w.explained(i) {
			bad.add("%s/%d/%d status=%d code=%s", cl.Job, cl.Agent, cl.Seq, cl.Status, cl.ErrorCode)
		}
	}
	return result("failures_explained", bad.n == 0, bad.or(fmt.Sprintf("%d failed call(s): each ended on an injected fault in its own final request, at its own deadline, or with a code allowed for its project, job and phase", failed)), map[string]any{"failed": failed, "unexplained": bad.n})
}

func (w *world) cleanFinal(c *call) bool {
	if c == nil || len(c.lc.Attempts) == 0 {
		return false
	}
	k := len(c.lc.Attempts) - 1
	u := w.upstreamOf(c, k)
	return u != nil && u.Fault == "ok" && !u.CutByUs && !w.endedByDeadline(c)
}

func (w *world) transitionSeen(d Degraded, account string) bool {
	for _, r := range w.in.Ledger {
		c := r.AccountChange
		if r.Kind != "account_change" || c == nil || r.AccountID != account || c.Transition != d.Transition {
			continue
		}
		if d.Reason != "" && c.Reason != d.Reason {
			continue
		}
		if at := w.rel(r.At); at >= int64(d.From) && at < int64(d.Until) {
			return true
		}
	}
	return false
}

func (w *world) healthySuccess() Result {
	clean, good := 0, 0
	var bad examples
	for _, id := range w.order {
		c := w.calls[id]
		if c.client == nil || !w.cleanFinal(c) {
			continue
		}
		clean++
		if c.client.Terminal == "done" {
			good++
		} else {
			bad.add("%s failed although its last request reached a healthy account cleanly", id)
		}
	}
	values := map[string]any{"clean": clean, "succeeded": good}
	var intervals []map[string]any
	for _, d := range w.in.Degraded {
		affected := map[string]bool{}
		for _, a := range d.Accounts {
			affected[a] = true
			if !w.transitionSeen(d, a) {
				bad.add("%s: no %s(%s) in [%s, %s)", a, d.Transition, d.Reason, d.From, d.Until)
			}
		}
		eligible, ok, early := 0, 0, 0
		for i := range w.in.Client {
			cl := &w.in.Client[i]
			if cl.StartNS < int64(d.From) || cl.StartNS >= int64(d.Until) {
				continue
			}
			c := w.clientOf[i]
			if c != nil && len(c.lc.Attempts) == 0 && cl.Terminal != "done" && !w.explained(i) {
				early++
				bad.add("%s/%d/%d failed before it was assigned an account during [%s, %s)", cl.Job, cl.Agent, cl.Seq, d.From, d.Until)
				continue
			}
			if c == nil || !w.cleanFinal(c) || affected[c.last().Account] {
				continue
			}
			eligible++
			if cl.Terminal == "done" {
				ok++
			}
		}
		if ok == 0 {
			bad.add("[%s, %s): %d eligible call(s) on unaffected accounts, %d succeeded; isolation needs traffic and successes", d.From, d.Until, eligible, ok)
		}
		intervals = append(intervals, map[string]any{"from": d.From.String(), "until": d.Until.String(), "accounts": strings.Join(d.Accounts, ","), "eligible": eligible, "succeeded": ok, "failed_before_assignment": early})
	}
	if len(intervals) > 0 {
		values["degraded"] = intervals
	}
	if clean == 0 {
		return Result{Name: "healthy_success", Status: Skip, Detail: "no call ended on a healthy account", Values: values}
	}
	return result("healthy_success", bad.n == 0, bad.or(fmt.Sprintf("%d of %d calls whose last request reached a healthy account cleanly succeeded; %d degraded interval(s) kept traffic and successes on unaffected accounts", good, clean, len(intervals))), values)
}

func parseDeadline(s string) (time.Duration, bool) {
	var secs float64
	if _, err := fmt.Sscanf(s, "%g", &secs); err != nil || secs <= 0 {
		return 0, false
	}
	return time.Duration(secs * float64(time.Second)), true
}

func (w *world) deadlineBound() Result {
	checked := 0
	var bad examples
	var worst, worstWait time.Duration
	timer := w.in.Params.Timer
	stages := map[string]int{}
	sources := map[string]int{}
	for _, id := range w.order {
		c := w.calls[id]
		cl := c.client
		if cl == nil {
			continue
		}
		wantSource, want := "", time.Duration(0)
		if cl.Deadline != "" {
			d, ok := parseDeadline(cl.Deadline)
			if !ok {
				bad.add("%s: unreadable deadline header %q", id, cl.Deadline)
				continue
			}
			wantSource, want = "header", d
		} else if p, ok := w.project(cl.Project); ok && p.Deadline > 0 {
			wantSource, want = "project", p.Deadline
		}
		if wantSource != "" && (c.lc.DeadlineSource != wantSource || c.lc.Deadline != want) {
			bad.add("%s: ledger deadline %s from %q, want %s from %q", id, c.lc.Deadline, c.lc.DeadlineSource, want, wantSource)
			continue
		}
		d := c.lc.Deadline
		if d <= 0 {
			continue
		}
		checked++
		sources[c.lc.DeadlineSource]++
		if cl.EndNS == 0 {
			bad.add("%s: the client saw no end", id)
			continue
		}
		took := time.Duration(cl.EndNS - cl.StartNS)
		worst = max(worst, took-d)
		if took > d+w.in.Params.Slack {
			bad.add("%s took %.2fs, deadline %s", id, took.Seconds(), d)
		}
		for _, wt := range c.lc.Waits {
			stages[wt.Stage]++
			over := wt.End().Sub(c.lc.Start.Add(d))
			worstWait = max(worstWait, over)
			if over > timer {
				bad.add("%s: %s wait ends %.3fs after its deadline (timer bound %s)", id, wt.Stage, over.Seconds(), timer)
			}
		}
	}
	late, samples := w.lateness()
	if checked > 0 && time.Duration(late) > timer {
		bad.add("measured timer lateness %.1f ms exceeds the %s bound: internal wait ends cannot be judged", float64(late)/1e6, timer)
	}
	for _, st := range w.in.DeadlineStages {
		if stages[st] == 0 {
			bad.add("no %s wait among calls with a deadline: the stage was not exercised", st)
		}
	}
	values := map[string]any{"checked": checked, "worst_client_excess_ms": worst.Milliseconds(), "client_tolerance": w.in.Params.Slack.String(), "worst_wait_excess_us": worstWait.Microseconds(), "timer_bound": timer.String(), "timer_lateness_us": late / 1e3, "timer_samples": samples, "waits_by_stage": stages, "sources": sources}
	if checked == 0 && bad.n == 0 {
		return Result{Name: "deadline_bound", Status: Skip, Detail: "no call carries a deadline", Values: values}
	}
	return result("deadline_bound", bad.n == 0, bad.or(fmt.Sprintf("%d call(s) with an effective ledger deadline: source matches the fixture, the client saw the end within %s of it and no internal wait ended more than %s past it (measured timer lateness %.1f ms)", checked, w.in.Params.Slack, timer, float64(late)/1e6)), values)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
