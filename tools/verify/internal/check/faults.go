package check

import (
	"fmt"
	"slices"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/fakeup"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

const (
	PhaseBefore = "before_content"
	PhaseAfter  = "after_content"
)

func killCut(u *record.Upstream) bool { return u.CutByUs && u.CutByKill }

func phaseOf(u *record.Upstream) string {
	if u.FirstNS == 0 && u.ContentBytes == 0 && u.ContentFrames == 0 {
		return PhaseBefore
	}
	return PhaseAfter
}

func inventoryKind(u *record.Upstream) string {
	switch {
	case Observation(u) != "":
		return ""
	case killCut(u):
		return "kill"
	case u.CutByUs && (u.Fault == "drop_before" || u.Fault == "drop_mid"):
		return "drop"
	case u.Fault == "rate429" && u.Status == 429:
		return "429"
	case u.Fault == "err5xx" && u.Status >= 500:
		return "5xx"
	case u.Fault == "dead" && u.Status == 401:
		return "401"
	}
	return ""
}

func Class(u *record.Upstream) string {
	switch k := inventoryKind(u); {
	case Observation(u) != "":
		return "inconsistent"
	case k != "":
		return k
	case u.Fault == fakeup.KindOK:
		return "ok"
	}
	return "other"
}

type stepMatch struct {
	step    Step
	account string
	event   int
}

func (w *world) matchSteps() ([]stepMatch, []int) {
	used := map[int]bool{}
	var out []stepMatch
	for _, s := range w.in.Steps {
		for _, a := range s.Accounts {
			m := stepMatch{step: s, account: a, event: -1}
			for i, e := range w.in.Events {
				if !used[i] && e.Kind == s.Kind && e.Account == a && e.TNS >= int64(s.At) && e.TNS <= int64(s.At+w.in.Params.Slack) {
					used[i], m.event = true, i
					break
				}
			}
			out = append(out, m)
		}
	}
	var extra []int
	for i := range w.in.Events {
		if !used[i] {
			extra = append(extra, i)
		}
	}
	return out, extra
}

func (w *world) lateness() (int64, int) {
	var worst int64
	n := 0
	ms, _ := w.matchSteps()
	for _, m := range ms {
		if m.event >= 0 {
			worst, n = max(worst, w.in.Events[m.event].TNS-int64(m.step.At)), n+1
		}
	}
	if w.in.CutoffNS > 0 && w.in.PlannedLoad > 0 {
		worst, n = max(worst, w.in.CutoffNS-int64(w.in.PlannedLoad)), n+1
	}
	return worst, n
}

func (w *world) scriptedFaults() Result {
	if len(w.in.Steps) == 0 && len(w.in.Inventory) == 0 && len(w.in.KillWitnesses) == 0 {
		return skip("scripted_faults", "the scene scripts no fault")
	}
	var bad examples
	ms, extra := w.matchSteps()
	for _, m := range ms {
		if m.event < 0 {
			bad.add("scripted %s of %s at %s left no event", m.step.Kind, m.account, m.step.At)
		}
	}
	for _, i := range extra {
		e := w.in.Events[i]
		bad.add("unscripted %s event for %s at %.3fs", e.Kind, e.Account, float64(e.TNS)/1e9)
	}
	inv := map[string]int{}
	for _, i := range sortedInts(w.upJoin) {
		if k := inventoryKind(&w.in.Upstream[i]); k != "" {
			inv[k]++
		}
	}
	for _, k := range w.in.Inventory {
		if inv[k] == 0 {
			bad.add("the scene requires a %s observation and none was joined to a call", k)
		}
	}
	cuts := w.killCuts(&bad, ms)
	values := map[string]any{"scripted_events": len(ms), "inventory": inv, "kill_cuts": cuts}
	for _, kw := range w.in.KillWitnesses {
		ok, why := w.killWitness(kw)
		values["witness_"+kw.Phase+"/"+kw.Job] = witness(ok, why)
		if !ok {
			bad.add("kill witness %s (%s): %s", kw.Job, kw.Phase, why)
		}
	}
	return result("scripted_faults", bad.n == 0, bad.or(fmt.Sprintf("%d scripted event(s) on schedule; required faults %v observed; %d kill cut(s) before and %d after content, each listed by its kill event, joined to its call and delivered as required", len(ms), w.in.Inventory, cuts[PhaseBefore], cuts[PhaseAfter])), values)
}

func (w *world) killCuts(bad *examples, ms []stepMatch) map[string]int {
	byRID := map[string]int{}
	for i := range w.in.Upstream {
		byRID[w.in.Upstream[i].RequestID] = i
	}
	listed := map[int]int{}
	for _, m := range ms {
		if m.step.Kind != "kill" || m.event < 0 {
			continue
		}
		e := w.in.Events[m.event]
		for _, rid := range e.Requests {
			i, ok := byRID[rid]
			if !ok {
				bad.add("the kill of %s lists %s, which never arrived", e.Account, rid)
				continue
			}
			u := &w.in.Upstream[i]
			switch {
			case u.Account != e.Account || !killCut(u):
				bad.add("the kill of %s lists %s, which it did not cut", e.Account, rid)
			case u.LastNS < e.TNS-int64(w.in.Params.Slack) || u.LastNS > e.TNS+int64(w.in.Params.Slack):
				bad.add("%s was cut at %.3fs, away from the kill of %s at %.3fs", rid, float64(u.LastNS)/1e9, e.Account, float64(e.TNS)/1e9)
			}
			listed[i]++
		}
	}
	counts := map[string]int{PhaseBefore: 0, PhaseAfter: 0}
	for i := range w.in.Upstream {
		u := &w.in.Upstream[i]
		if !killCut(u) {
			continue
		}
		if listed[i] != 1 {
			bad.add("%s on %s was cut by a kill, listed %d time(s) by the kill events", u.RequestID, u.Account, listed[i])
		}
		uj, joined := w.upJoin[i]
		if !joined {
			bad.add("kill cut %s joins no call", u.RequestID)
			continue
		}
		c := w.calls[uj.call]
		phase := phaseOf(u)
		counts[phase]++
		if why := w.cutDelivery(c, u, phase, uj.attempt == len(c.lc.Attempts)-1); why != "" {
			bad.add("%s (%s, call %s): %s", u.RequestID, phase, c.id, why)
		}
	}
	return counts
}

func (w *world) cutDelivery(c *call, u *record.Upstream, phase string, final bool) string {
	cl := c.client
	switch {
	case cl == nil:
		return "no client record"
	case phase == PhaseAfter && !final:
		return "the gateway retried after content had reached the client"
	case phase == PhaseAfter:
		switch {
		case cl.Status != 200 || cl.HeaderNS == 0:
			return fmt.Sprintf("the client got HTTP %d instead of the started 200 stream", cl.Status)
		case cl.ContentBytes != u.ContentBytes || cl.ContentFrames != u.ContentFrames:
			return fmt.Sprintf("the client got %d bytes in %d frames of the %d in %d the upstream sent", cl.ContentBytes, cl.ContentFrames, u.ContentBytes, u.ContentFrames)
		case cl.Terminal != "error" || cl.ErrorCode != "no_sources" || !cl.ErrorShape:
			return fmt.Sprintf("the stream ended %s %q, want exactly one in-stream no_sources error", cl.Terminal, cl.ErrorCode)
		case c.rec.Outcome != "exhausted" || c.lc.Stop != "final_failure" || c.lc.Code != "no_sources":
			return fmt.Sprintf("ledger %s/%s/%s, want exhausted/final_failure/no_sources", c.rec.Outcome, c.lc.Stop, c.lc.Code)
		}
	case final:
		if cl.Terminal == "done" || cl.ContentBytes != 0 || c.rec.Outcome == "success" {
			return "a cut before content ended the call, yet the client saw content or success"
		}
	case cl.Terminal == "done":
		f := w.upstreamOf(c, len(c.lc.Attempts)-1)
		if f == nil || f.Fault != "ok" || f.CutByUs || f.LastNS == 0 {
			return "the retry that answered has no clean upstream row"
		}
		if cl.ContentBytes != f.ContentBytes || cl.ContentFrames != f.ContentFrames {
			return fmt.Sprintf("the retry delivered %d bytes in %d frames of the %d in %d the final upstream sent", cl.ContentBytes, cl.ContentFrames, f.ContentBytes, f.ContentFrames)
		}
	}
	return ""
}

func (w *world) killWitness(kw KillWitness) (bool, string) {
	c, why := w.one(kw.Job)
	if c == nil {
		return false, why
	}
	for k := range c.lc.Attempts {
		for _, i := range w.attUp[attKey{c.id, k}] {
			u := &w.in.Upstream[i]
			if !killCut(u) || phaseOf(u) != kw.Phase {
				continue
			}
			got, _ := w.answeredBy(kw.Job)
			if len(kw.Want) > 0 && !slices.Equal(got, kw.Want) {
				return false, fmt.Sprintf("answered by %v, want %v", got, kw.Want)
			}
			return true, fmt.Sprintf("%s on %s was cut %s after %d bytes; the call ended %s", u.RequestID, u.Account, kw.Phase, u.ContentBytes, c.client.Terminal)
		}
	}
	return false, "no request of the job was cut by a kill in this phase"
}

func Cuts(in Input) map[string]string {
	w := build(in)
	out := map[string]string{}
	for _, i := range sortedInts(w.upJoin) {
		u := &w.in.Upstream[i]
		if !killCut(u) {
			continue
		}
		if id := w.upJoin[i].call; out[id] != PhaseAfter {
			out[id] = phaseOf(u)
		}
	}
	return out
}
