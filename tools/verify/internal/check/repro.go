package check

import (
	"fmt"
	"time"
)

const ExpectedDeviation = "EXPECTED DEVIATION REPRODUCED"

type Reproduction struct {
	ID     string `json:"id"`
	Check  string `json:"check"`
	Held   bool   `json:"held"`
	Detail string `json:"detail"`
}

var ReproducibleChecks = map[string]string{"rpm-continuation": "account_rpm_upstream", "stall-short": "experiment_stalled"}

func Reproduce(in Input, id, check string) Reproduction {
	w := build(in)
	var ok bool
	var why string
	switch {
	case ReproducibleChecks[id] == "" || ReproducibleChecks[id] != check:
		why = fmt.Sprintf("reproduction %q is not defined for check %s", id, check)
	case id == "rpm-continuation":
		ok, why = w.rpmContinuation()
	case id == "stall-short":
		ok, why = w.stallShort()
	}
	if n := w.join.unresolved(); n > 0 {
		ok, why = false, fmt.Sprintf("%d unresolved join(s); %s", n, why)
	}
	return Reproduction{ID: id, Check: check, Held: ok, Detail: why}
}

func (w *world) rpmContinuation() (bool, string) {
	var limited []AccountLimit
	for _, a := range w.in.Accounts {
		if a.MaxRPM > 0 {
			limited = append(limited, a)
		}
	}
	if len(limited) != 1 || limited[0].MaxRPM != 2 {
		return false, "rpm-continuation needs exactly one account with max_rpm 2"
	}
	acct := limited[0].ID
	if len(w.order) != 1 {
		return false, fmt.Sprintf("rpm-continuation needs exactly one call, found %d", len(w.order))
	}
	c := w.calls[w.order[0]]
	var root, links []int
	for _, a := range c.lc.Attempts {
		if a.Continues == 0 {
			root = append(root, a.Seq)
		} else {
			links = append(links, a.Continues)
		}
	}
	if len(root) != 1 || len(links) != 2 || links[0] != 1 || links[1] != 2 || root[0] != c.lc.Attempts[0].Seq {
		return false, fmt.Sprintf("attempts: roots %v, continuations %v; want the root first and continuations 1 and 2", root, links)
	}
	prev := int64(0)
	for k, a := range c.lc.Attempts {
		u := w.upstreamOf(c, k)
		if u == nil || u.Account != acct || u.ArriveNS <= prev || u.Chained != (a.Continues > 0) {
			return false, fmt.Sprintf("attempt %d has no upstream request in chain order on %s (continuation requests carry the partial answer)", k+1, acct)
		}
		prev = u.ArriveNS
	}
	var ts []int64
	for _, u := range w.in.Upstream {
		if u.Account == acct {
			ts = append(ts, u.ArriveNS)
		}
	}
	if n, _ := maxWindow(ts, int64(time.Minute)); n != 3 || len(ts) != 3 {
		return false, fmt.Sprintf("%d arrivals, %d in one literal minute; want 3 and 3", len(ts), n)
	}
	if adm := w.accountRPM(false); adm.Status != Pass {
		return false, "the admission diagnostic does not pass: " + adm.Detail
	}
	return true, fmt.Sprintf("max_rpm 2 on %s; one root and continuations 1, 2 reached the upstream inside one literal minute; admitted attempts stayed within the limit", acct)
}

func (w *world) stallShort() (bool, string) {
	var p ProjectLimit
	found := false
	for _, x := range w.in.Projects {
		if x.ExpectStalled {
			p, found = x, true
		}
	}
	if !found {
		return false, "stall-short needs a project that expects stalled"
	}
	want := 0
	jobs := map[string]bool{}
	for _, j := range w.in.Jobs {
		if j.Project == p.Name {
			want += j.Agents * j.Calls
			jobs[j.Name] = true
		}
	}
	n := 0
	for i, cl := range w.in.Client {
		if cl.Project != p.Name {
			if cl.ErrorCode == "no_sources" || w.clientOf[i] != nil && w.clientOf[i].lc.Stop == "wait_too_long" {
				return false, fmt.Sprintf("%s/%d/%d outside project %s shows the stall-short signature", cl.Job, cl.Agent, cl.Seq, p.Name)
			}
			continue
		}
		if !jobs[cl.Job] {
			return false, fmt.Sprintf("%s/%d/%d in project %s comes from no job of that project", cl.Job, cl.Agent, cl.Seq, p.Name)
		}
		n++
		c := w.clientOf[i]
		if c == nil {
			return false, "a scoped call has no ledger record"
		}
		took := time.Duration(cl.EndNS - cl.StartNS)
		switch {
		case cl.Status != 503 || cl.ErrorCode != "no_sources":
			return false, fmt.Sprintf("call %s answered %d %s, want 503 no_sources", c.id, cl.Status, cl.ErrorCode)
		case c.lc.Stop != "wait_too_long" || c.lc.Message != "":
			return false, fmt.Sprintf("call %s stop %s message %q, want wait_too_long from the policy limit", c.id, c.lc.Stop, c.lc.Message)
		case c.lc.Deadline != 0:
			return false, fmt.Sprintf("call %s carries a deadline %s", c.id, c.lc.Deadline)
		case c.lc.RetryAfter <= p.Stall:
			return false, fmt.Sprintf("call %s next wait %s, want longer than the %s window", c.id, c.lc.RetryAfter, p.Stall)
		case took > w.in.Params.Prompt:
			return false, fmt.Sprintf("call %s took %.1fs, want an end within %s", c.id, took.Seconds(), w.in.Params.Prompt)
		}
	}
	if n == 0 || n != want {
		return false, fmt.Sprintf("%d scoped call(s), want %d", n, want)
	}
	return true, fmt.Sprintf("all %d scoped calls ended at once with 503 no_sources, stop wait_too_long, no deadline and a next wait longer than the %s window", n, p.Stall)
}
