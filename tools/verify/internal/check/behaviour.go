package check

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

func (w *world) experimental(c *call) bool {
	return c != nil && (c.lc.Policy == "experiment" || slices.Contains(w.in.ExperimentPolicies, c.lc.Policy))
}

func (w *world) experimentNoFull() Result {
	checked := 0
	var bad examples
	for i, cl := range w.in.Client {
		c := w.clientOf[i]
		if !w.experimental(c) {
			continue
		}
		checked++
		switch {
		case cl.Status == 429 && cl.ErrorCode != "budget_exceeded" || cl.ErrorCode == "project_full":
			bad.add("%s/%d/%d refused as full: status %d code %s", cl.Job, cl.Agent, cl.Seq, cl.Status, cl.ErrorCode)
		case cl.Status == 503 && !w.explained(i):
			bad.add("%s/%d/%d answered 503 %s while it could have waited", cl.Job, cl.Agent, cl.Seq, cl.ErrorCode)
		}
	}
	values := map[string]any{"experiment_calls": checked}
	for _, job := range w.in.Cohorts {
		ok, why := w.cohort(job)
		values["cohort_"+job] = witness(ok, why)
		if !ok {
			bad.add("cohort %s: %s", job, why)
		}
	}
	if checked == 0 && len(w.in.Cohorts) == 0 {
		return skip("experiment_no_full", "no call ran under an experiment policy")
	}
	return result("experiment_no_full", bad.n == 0, bad.or(fmt.Sprintf("%d experiment call(s): none refused as full, none answered 503 for waiting; %d saturated cohort(s) queued and all succeeded", checked, len(w.in.Cohorts))), values)
}

func (w *world) cohort(job string) (bool, string) {
	spec, ok := w.job(job)
	if !ok {
		return false, "not a job of the scene"
	}
	p, ok := w.project(spec.Project)
	if !ok || p.MaxConcurrency <= 0 || !p.Experiment {
		return false, "the cohort's project is not an experiment project with a cap"
	}
	calls := w.callsOf(job)
	if len(calls) == 0 {
		return false, "the cohort job made no call"
	}
	var occ []span
	for _, id := range w.order {
		c := w.calls[id]
		if c.lc.Project == p.Name && w.heldSlot(c) {
			occ = append(occ, span{w.gatePass(c), w.rel(c.rec.At)})
		}
	}
	queued := 0
	for _, c := range calls {
		if c.rec.Outcome != "success" || c.client.Terminal != "done" {
			return false, fmt.Sprintf("call %s ended %s/%s", c.id, c.rec.Outcome, c.client.Terminal)
		}
		if len(c.lc.Attempts) != 1 {
			return false, fmt.Sprintf("call %s needed %d attempts: capacity caused a retry", c.id, len(c.lc.Attempts))
		}
		if !w.experimental(c) || spec.Policy != "" && c.lc.Policy != spec.Policy {
			return false, fmt.Sprintf("call %s ran under policy %q, the fixture configures %q", c.id, c.lc.Policy, spec.Policy)
		}
		for _, wt := range c.lc.Waits {
			if wt.Stage != "project" || wt.Duration <= 0 {
				continue
			}
			at := w.rel(wt.Start)
			busy := 0
			for _, s := range occ {
				if s.from <= at && at < s.to {
					busy++
				}
			}
			if busy >= p.MaxConcurrency {
				queued++
			}
		}
	}
	for _, r := range w.in.Ledger {
		if r.Kind == "account_change" && slices.Contains(p.Accounts, r.AccountID) {
			return false, fmt.Sprintf("%s changed state (%s) during the cohort", r.AccountID, r.AccountChange.Transition)
		}
	}
	if queued == 0 {
		return false, "no call waited at the project gate while the cap was occupied"
	}
	return true, fmt.Sprintf("%d calls, %d waited while %d earlier calls held the cap, all succeeded first time", len(calls), queued, p.MaxConcurrency)
}

func (w *world) accountScope() Result {
	checked := 0
	var bad examples
	values := map[string]any{}
	for _, p := range w.in.Projects {
		if len(p.Accounts) == 0 {
			continue
		}
		checked++
		seen := 0
		for _, id := range w.order {
			c := w.calls[id]
			if c.lc.Project != p.Name {
				continue
			}
			seen++
			for _, at := range c.lc.Attempts {
				if !slices.Contains(p.Accounts, at.Account) {
					bad.add("%s call %s attempt on %s", p.Name, id, at.Account)
				}
			}
			for _, sk := range c.lc.Skips {
				if !slices.Contains(p.Accounts, sk.Account) {
					bad.add("%s call %s considered %s (%s)", p.Name, id, sk.Account, sk.Reason)
				}
			}
			if c.client != nil && c.client.Account != "" && !slices.Contains(p.Accounts, c.client.Account) {
				bad.add("%s call %s answered by %s", p.Name, id, c.client.Account)
			}
		}
		for i := range w.in.Upstream {
			if proj, ok := w.projectOfUpstream(i); ok && proj == p.Name && !slices.Contains(p.Accounts, w.in.Upstream[i].Account) {
				bad.add("%s upstream request %s on %s", p.Name, w.in.Upstream[i].RequestID, w.in.Upstream[i].Account)
			}
		}
		if seen == 0 {
			bad.add("%s: no call, the account list has no evidence", p.Name)
		}
	}
	for _, wt := range w.in.Witnesses {
		ok, why := w.scopeWitness(wt)
		values[wt.Path+"/"+wt.Job] = witness(ok, why)
		if !ok {
			bad.add("%s (%s): %s", wt.Path, wt.Job, why)
		}
	}
	if checked == 0 && len(w.in.Witnesses) == 0 {
		return skip("account_scope", "no project lists accounts")
	}
	values["violations"] = bad.n
	return result("account_scope", bad.n == 0, bad.or(fmt.Sprintf("%d project(s): no attempt, skip, answer header or upstream request outside the list; %d path witness(es) held", checked, len(w.in.Witnesses))), values)
}

func (w *world) answeredBy(job string) ([]string, []*call) {
	cs := w.callsOf(job)
	sort.Slice(cs, func(i, j int) bool { return cs[i].client.StartNS < cs[j].client.StartNS })
	var out []string
	for _, c := range cs {
		acct := ""
		if c.rec.Outcome == "success" {
			if last := c.last(); last != nil {
				acct = last.Account
			}
		}
		out = append(out, acct)
	}
	return out, cs
}

func (w *world) scopeWitness(wt Witness) (bool, string) {
	got, calls := w.answeredBy(wt.Job)
	if len(calls) == 0 {
		return false, "no call: evidence missing"
	}
	if len(wt.Want) > 0 && !slices.Equal(got, wt.Want) {
		return false, fmt.Sprintf("answered by %v, want %v", got, wt.Want)
	}
	if wt.Holder != "" {
		h, why := w.one(wt.Holder)
		if h == nil {
			return false, why
		}
		hs, ok := w.upSpan(h)
		if !ok {
			return false, "the holder has no upstream request"
		}
		for _, c := range calls {
			if c.client.StartNS < hs.from || c.client.StartNS >= hs.to {
				return false, fmt.Sprintf("call %s started at %.3fs, outside the holder's request [%.3fs, %.3fs)", c.id, float64(c.client.StartNS)/1e9, float64(hs.from)/1e9, float64(hs.to)/1e9)
			}
		}
	}
	if ref := wt.SameSession + wt.OtherSession; ref != "" {
		r, why := w.one(ref)
		if r == nil {
			return false, why
		}
		for _, c := range calls {
			if same := c.lc.Session == r.lc.Session; same != (wt.SameSession != "") {
				return false, fmt.Sprintf("call %s ran in session %q, %s ran in %q", c.id, c.lc.Session, ref, r.lc.Session)
			}
		}
	}
	if wt.Has != "" && !slices.Contains(got, wt.Has) {
		return false, fmt.Sprintf("answered by %v, never by %s", got, wt.Has)
	}
	if wt.Pair != "" {
		pair, _ := w.answeredBy(wt.Pair)
		mapped := make([]string, len(got))
		for i, a := range got {
			mapped[i] = wt.Map[a]
		}
		distinct := map[string]bool{}
		for _, a := range got {
			distinct[a] = true
		}
		if !slices.Equal(mapped, pair) || len(distinct) < 2 {
			return false, fmt.Sprintf("sequence %v maps to %v, the paired run without the excluded account gave %v", got, mapped, pair)
		}
	}
	return true, fmt.Sprintf("answered by %v", got)
}

func (w *world) holdKeepalive() Result {
	p := w.in.Params
	checked := 0
	var bad examples
	held := map[string]int{}
	for _, c := range w.in.Client {
		if c.Status != 200 || c.Terminal == "non_sse" || c.HeaderNS == 0 {
			continue
		}
		checked++
		wait := time.Duration(c.HeaderNS - c.StartNS)
		early := wait < p.HoldLimit-p.Slack
		withContent := c.FirstContentNS > 0 && time.Duration(c.FirstContentNS-c.HeaderNS) <= p.Slack
		switch {
		case wait > p.HoldLimit+p.Slack:
			bad.add("%s/%d/%d headers only after %.1fs", c.Job, c.Agent, c.Seq, wait.Seconds())
		case withContent:
		case early && c.FirstContentNS == 0:
			bad.add("%s/%d/%d headers at %.1fs with no content (%s)", c.Job, c.Agent, c.Seq, wait.Seconds(), c.Terminal)
		case early:
			bad.add("%s/%d/%d headers at %.1fs, %.1fs before any content", c.Job, c.Agent, c.Seq, wait.Seconds(), float64(c.FirstContentNS-c.HeaderNS)/1e9)
		default:
			held[c.Job]++
			if why := w.cadence(c); why != "" {
				bad.add("%s/%d/%d held: %s", c.Job, c.Agent, c.Seq, why)
			}
		}
		if time.Duration(c.MaxGapNS) > p.Keepalive+p.Slack {
			bad.add("%s/%d/%d silent for %.1fs", c.Job, c.Agent, c.Seq, float64(c.MaxGapNS)/1e9)
		}
	}
	values := map[string]any{"checked": checked, "held": held}
	for _, job := range w.in.HeldJobs {
		cs := w.clientsOf(job)
		done := 0
		for _, c := range cs {
			if c.Terminal == "done" {
				done++
			}
		}
		ok := len(cs) > 0 && held[job] == len(cs) && done == len(cs)
		why := fmt.Sprintf("%d of %d call(s) reached the hold boundary, %d delivered their answer", held[job], len(cs), done)
		values["held_"+job] = witness(ok, why)
		if !ok {
			bad.add("held cohort %s: %s", job, why)
		}
	}
	if checked == 0 && len(w.in.HeldJobs) == 0 {
		return skip("hold_and_keepalive", "no streamed answer")
	}
	return result("hold_and_keepalive", bad.n == 0, bad.or(fmt.Sprintf("%d streamed answer(s): headers wait for the first content up to %s, then a keepalive at least every %s until content or the end", checked, p.HoldLimit, p.Keepalive+p.Slack)), values)
}

func (w *world) cadence(c record.Client) string {
	p := w.in.Params
	end := c.EndNS
	if c.FirstContentNS > 0 {
		end = c.FirstContentNS
	}
	prev, seen := c.HeaderNS, 0
	for _, t := range c.KeepaliveNS {
		if t > end {
			break
		}
		seen++
		if time.Duration(t-prev) > p.Keepalive+p.Slack {
			return fmt.Sprintf("%.1fs without a keepalive", float64(t-prev)/1e9)
		}
		prev = t
	}
	if seen == 0 {
		return "no keepalive before the content"
	}
	if time.Duration(end-prev) > p.Keepalive+p.Slack {
		return fmt.Sprintf("%.1fs without a keepalive", float64(end-prev)/1e9)
	}
	return ""
}

func (w *world) cooldownOncePerBatch() Result {
	var bad examples
	batches, records := w.rateBatches(&bad)
	none, escalated, multi := 0, 0, 0
	steps := map[string][]int{}
	for _, b := range batches {
		if len(b.Rows) > 1 {
			multi++
		}
		if len(b.Rests) == 0 {
			none++
			bad.add("%s: %d 429(s) for %s from %.2fs left no cooldown record", b.Account, len(b.Rows), b.Model, float64(b.From)/1e9)
			continue
		}
		steps[b.Account] = append(steps[b.Account], b.Steps[0])
		if lo, hi := slices.Min(b.Rests), slices.Max(b.Rests); hi-lo > w.in.Params.Slack {
			escalated++
			bad.add("%s: %d 429s from %.2fs rested it for %s and then %s", b.Account, len(b.Rows), float64(b.From)/1e9, lo.Round(time.Second), hi.Round(time.Second))
		}
	}
	for _, e := range w.in.Cooldowns {
		var got []time.Duration
		for _, b := range batches {
			if b.Account == e.Account && len(b.Rests) > 0 {
				got = append(got, b.Rests[0])
			}
		}
		if len(got) != len(e.Rests) {
			bad.add("%s: %d cooldown batch(es), want %d with rests %v", e.Account, len(got), len(e.Rests), e.Rests)
			continue
		}
		for i := range got {
			if d := got[i] - e.Rests[i]; d > w.in.Params.Slack || -d > w.in.Params.Slack {
				bad.add("%s batch %d rested %s, want %s", e.Account, i+1, got[i].Round(time.Second), e.Rests[i])
			}
		}
	}
	if w.in.MultiBatch && multi == 0 {
		bad.add("no batch held more than one 429: the once-per-batch rule was not exercised")
	}
	early := w.freshSends(&bad)
	if len(batches) == 0 && len(w.in.Cooldowns) == 0 && bad.n == 0 {
		return Result{Name: "cooldown_once_per_batch", Status: Skip, Detail: "no 429 reached the gateway", Values: map[string]any{"fresh_sends_while_resting": early}}
	}
	return result("cooldown_once_per_batch", bad.n == 0, bad.or(fmt.Sprintf("%d batch(es) of 429: each left an account-wide rate_limit cooldown whose rest follows godwit's rate step after the account's history (1 min doubling to 30 min, a longer Retry-After wins), none escalated inside the batch, declared rests matched, no fresh send while resting", len(batches))), map[string]any{"batches": len(batches), "multi_request_batches": multi, "escalated": escalated, "no_cooldown": none, "cooldown_records": records, "rate_steps": steps, "fresh_sends_while_resting": early})
}

func (w *world) freshSends(bad *examples) int {
	early := 0
	race := int64(w.in.Params.RaceWindow)
	for _, r := range w.in.Ledger {
		c := r.AccountChange
		if r.Kind != "account_change" || c == nil || c.Until.IsZero() {
			continue
		}
		switch c.Transition {
		case "cooldown", "model_cooldown", "breaker_opened":
		default:
			continue
		}
		from, to := w.rel(r.At)+race, w.rel(w.restEnd(r))-race
		for _, u := range w.in.Upstream {
			if u.Account != r.AccountID || c.Model != "" && u.Model != c.Model {
				continue
			}
			if u.ArriveNS > from && u.ArriveNS < to {
				early++
				bad.add("%s received %s at %.2fs while resting (%s from %.2fs)", u.Account, u.RequestID, float64(u.ArriveNS)/1e9, c.Transition, float64(w.rel(r.At))/1e9)
			}
		}
	}
	return early
}

func (w *world) restEnd(rest record.LedgerRecord) time.Time {
	from := rest.AccountChange
	end := from.Until
	if from.Transition != "breaker_opened" {
		return end
	}
	for _, r := range w.in.Ledger {
		c := r.AccountChange
		probed := r.Kind == "account_change" && c != nil && c.Transition == "breaker_half_open"
		if probed && r.AccountID == rest.AccountID && c.Order > from.Order && r.At.Before(end) {
			end = r.At
		}
	}
	return end
}

func (w *world) stalled() Result {
	checked, expected := 0, 0
	var bad examples
	values := map[string]any{}
	for _, p := range w.in.Projects {
		if !p.ExpectStalled {
			continue
		}
		expected++
		var model string
		for _, j := range w.in.Jobs {
			if j.Project != p.Name {
				continue
			}
			model = j.Model
			if n := len(w.clientsOf(j.Name)); j.Calls > 0 && n != j.Agents*j.Calls {
				bad.add("%s: job %s made %d call(s), want %d", p.Name, j.Name, n, j.Agents*j.Calls)
			}
		}
		outside := 0
		for i, cl := range w.in.Client {
			if cl.Project != p.Name {
				continue
			}
			checked++
			c := w.clientOf[i]
			took := time.Duration(cl.EndNS - cl.StartNS)
			switch {
			case c == nil:
				bad.add("%s/%d/%d has no ledger call", cl.Job, cl.Agent, cl.Seq)
				continue
			case cl.ErrorCode != "stalled" || c.lc.Stop != "stalled" || c.rec.Outcome != "stalled" || c.lc.Code != "stalled":
				bad.add("%s/%d/%d wire %s, ledger stop %s outcome %s code %s", cl.Job, cl.Agent, cl.Seq, cl.ErrorCode, c.lc.Stop, c.rec.Outcome, c.lc.Code)
			case took < p.Stall-w.in.Params.Slack || took > p.Stall+5*w.in.Params.Slack:
				bad.add("%s/%d/%d stalled after %.1fs, window %s", cl.Job, cl.Agent, cl.Seq, took.Seconds(), p.Stall)
			}
			n, why := w.stallInterval(p, model, cl.StartNS, cl.EndNS)
			outside += n
			if why != "" {
				bad.add("%s/%d/%d: %s", cl.Job, cl.Agent, cl.Seq, why)
			}
		}
		values[p.Name] = map[string]any{"calls": checked, "outside_successes": outside}
	}
	if expected == 0 {
		return skip("experiment_stalled", "no project expects stalled")
	}
	if checked == 0 {
		bad.add("no call in a project that expects stalled")
	}
	return result("experiment_stalled", bad.n == 0, bad.or(fmt.Sprintf("%d call(s) stalled at the window with every listed account failing or resting, no success inside the list and repeated successes outside it", checked)), values)
}

func (w *world) restingDuring(account, model string, from, to int64) bool {
	for _, r := range w.in.Ledger {
		c := r.AccountChange
		if r.Kind != "account_change" || c == nil || r.AccountID != account || c.Until.IsZero() || c.Model != "" && c.Model != model {
			continue
		}
		if w.rel(r.At) < to && w.rel(c.Until) > from {
			return true
		}
	}
	return false
}

func (w *world) stallInterval(p ProjectLimit, model string, from, to int64) (int, string) {
	for _, a := range p.Accounts {
		failed := false
		for _, u := range w.in.Upstream {
			if u.Account != a || u.ArriveNS < from || u.ArriveNS > to {
				continue
			}
			if u.Status == 200 && u.Fault == "ok" && !u.CutByUs && u.LastNS > 0 {
				return 0, fmt.Sprintf("listed account %s answered %s inside the stalled interval", a, u.RequestID)
			}
			failed = true
		}
		if !failed && !w.restingDuring(a, model, from, to) {
			return 0, fmt.Sprintf("listed account %s neither failed nor rested during the interval", a)
		}
	}
	outside := 0
	for _, cl := range w.in.Client {
		if cl.StartNS < from || cl.EndNS > to || cl.Terminal != "done" {
			continue
		}
		if cl.Project == p.Name {
			return 0, fmt.Sprintf("in-scope call %s/%d/%d succeeded inside the interval", cl.Job, cl.Agent, cl.Seq)
		}
		if cl.Model == model {
			outside++
		}
	}
	if outside < 2 {
		return outside, fmt.Sprintf("%d same-model success(es) outside the list during the interval, want repeated", outside)
	}
	return outside, ""
}

func (w *world) shutdownDrain() Result {
	s := w.in.Shutdown
	var bad examples
	if s.Limit != w.in.ShutdownLimit {
		bad.add("shutdown.json records the limit %s, the scene sets shutdown_wait %s", s.Limit, w.in.ShutdownLimit)
	}
	if !w.in.StopUnderLoad && !s.Requested {
		if bad.n > 0 {
			return result("shutdown_drain", false, bad.or(""), nil)
		}
		return skip("shutdown_drain", "no stop under load in this scene")
	}
	if !w.in.StopUnderLoad || !s.Requested {
		bad.add("the scene plans a stop under load: %v; the run recorded one: %v", w.in.StopUnderLoad, s.Requested)
	}
	inflight, finished, deadlined := 0, 0, 0
	for i, c := range w.in.Client {
		if c.StartNS <= s.SignalNS && (c.EndNS >= s.SignalNS || c.EndNS == 0) {
			inflight++
			switch {
			case c.Terminal == "done":
				finished++
			case w.endedByDeadline(w.clientOf[i]):
				deadlined++
			default:
				bad.add("%s/%d/%d in flight at the stop ended %s %s", c.Job, c.Agent, c.Seq, c.Terminal, c.ErrorCode)
			}
		}
	}
	var phases []string
	drained := false
	for _, r := range w.in.Ledger {
		if r.Kind == "process" && r.Process != nil {
			phases = append(phases, r.Process.Phase)
			drained = r.Process.Drained
		}
	}
	switch {
	case inflight == 0:
		bad.add("no call was in flight at the stop: a stop without load proves nothing")
	case s.SignalErr != "":
		bad.add("signal failed: %s", s.SignalErr)
	case s.Killed:
		bad.add("the gateway had to be killed")
	case s.Exit != 0:
		bad.add("exit %d", s.Exit)
	case s.Drain > s.Limit:
		bad.add("drain took %s, limit %s", s.Drain, s.Limit)
	}
	if !slices.Equal(phases, []string{"start", "stop"}) || !drained {
		bad.add("ledger process records %v with final drained=%v, want start then stop with drained=true", phases, drained)
	}
	return result("shutdown_drain", bad.n == 0, bad.or(fmt.Sprintf("stop drained in %.1fs (limit %s); of %d in-flight calls %d finished and %d ended at their own deadline; exit %d; ledger start/stop drained", s.Drain.Seconds(), s.Limit, inflight, finished, deadlined, s.Exit)), map[string]any{"drain_ms": s.Drain.Milliseconds(), "inflight": inflight, "finished": finished, "deadline": deadlined, "exit": s.Exit, "process_phases": phases, "drained": drained})
}
