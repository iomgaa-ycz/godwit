package check

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/fakeup"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

const (
	joinByRequestID = "request_id"
	joinPreHeader   = "pre_header"
	joinReask       = "reask"
)

var ledgerIngress = map[string]string{"chat": "openai-chat", "messages": "anthropic-messages", "responses": "openai-responses"}

var adapterProtocol = map[string]string{"openai-compat": "chat", "anthropic": "messages", "codex": "responses"}

func routeOK(ingress, adapter string) bool {
	p, ok := adapterProtocol[adapter]
	return ok && (p == ingress || ingress == "chat" && adapter == "anthropic")
}

type call struct {
	id     string
	rec    *record.LedgerRecord
	lc     *record.LedgerCall
	client *record.Client
	intent *record.Intent
}

func (c *call) last() *record.LedgerAttempt {
	if c == nil || c.lc == nil || len(c.lc.Attempts) == 0 {
		return nil
	}
	return &c.lc.Attempts[len(c.lc.Attempts)-1]
}

type upJoin struct {
	call    string
	attempt int
	how     string
}

type attKey struct {
	call    string
	attempt int
}

type joinReport struct {
	problems  map[string]int
	ambiguous int
	examples  []string
}

func (j *joinReport) note(kind, example string) {
	j.problems[kind]++
	if len(j.examples) < 6 {
		j.examples = append(j.examples, kind+": "+example)
	}
}

func (j *joinReport) unresolved() int {
	n := 0
	for _, v := range j.problems {
		n += v
	}
	return n + j.ambiguous
}

type world struct {
	in       Input
	calls    map[string]*call
	order    []string
	byMarker map[string]*call
	clientOf map[int]*call
	upJoin   map[int]upJoin
	attUp    map[attKey][]int
	join     joinReport
}

func build(in Input) *world {
	w := &world{in: in, calls: map[string]*call{}, byMarker: map[string]*call{}, clientOf: map[int]*call{}, upJoin: map[int]upJoin{}, attUp: map[attKey][]int{}, join: joinReport{problems: map[string]int{}}}
	w.joinCalls()
	w.joinUpstream()
	w.observe()
	w.spans()
	return w
}

func (w *world) rel(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return int64(t.Sub(w.in.StartWall))
}

func (w *world) joinCalls() {
	j := &w.join
	for i := range w.in.Ledger {
		r := &w.in.Ledger[i]
		if r.Kind != "call_end" {
			continue
		}
		if r.CallID == "" || r.Call == nil {
			j.note("ledger_call_without_id", fmt.Sprintf("record %d", i+1))
			continue
		}
		if _, dup := w.calls[r.CallID]; dup {
			j.note("duplicate_ledger_call", r.CallID)
			continue
		}
		c := &call{id: r.CallID, rec: r, lc: r.Call}
		w.calls[r.CallID] = c
		w.order = append(w.order, r.CallID)
		if n := r.Call.OmittedAttempts + r.Call.OmittedWaits + r.Call.OmittedSkips; n > 0 {
			j.note("omitted_detail", fmt.Sprintf("%s omitted %d/%d/%d attempts/waits/skips", r.CallID, r.Call.OmittedAttempts, r.Call.OmittedWaits, r.Call.OmittedSkips))
		}
	}
	intents := map[string]*record.Intent{}
	if !w.in.Legacy {
		perAgent := map[string][]int{}
		for i := range w.in.Intents {
			it := &w.in.Intents[i]
			if it.Marker == "" {
				j.note("intent_without_marker", fmt.Sprintf("%s/%d/%d", it.Job, it.Agent, it.Seq))
				continue
			}
			if _, dup := intents[it.Marker]; dup {
				j.note("duplicate_intent", it.Marker)
				continue
			}
			intents[it.Marker] = it
			w.bindIntent(it, perAgent)
		}
		for _, k := range sortedKeys(perAgent) {
			seqs := perAgent[k]
			slices.Sort(seqs)
			for i, s := range seqs {
				if s != i+1 {
					j.note("intent_sequence_gap", fmt.Sprintf("%s has steps %v", k, seqs))
					break
				}
			}
		}
	}
	completed := map[string]bool{}
	byID := map[string]int{}
	for i := range w.in.Client {
		cl := &w.in.Client[i]
		if !w.in.Legacy {
			it := intents[cl.Marker]
			switch {
			case cl.Marker == "" || it == nil:
				j.note("completion_without_intent", fmt.Sprintf("%s/%d/%d", cl.Job, cl.Agent, cl.Seq))
			case completed[cl.Marker]:
				j.note("duplicate_completion", cl.Marker)
			case it.Job != cl.Job || it.Agent != cl.Agent || it.Seq != cl.Seq || it.Project != cl.Project || it.Model != cl.Model || it.Ingress != cl.Ingress || it.Session != cl.Session:
				j.note("completion_differs_from_intent", cl.Marker)
			}
			completed[cl.Marker] = true
		}
		if cl.CallID == "" {
			j.note("completion_without_call_id", fmt.Sprintf("%s/%d/%d %s %s", cl.Job, cl.Agent, cl.Seq, cl.Terminal, cl.ClientErr))
			continue
		}
		if prev, dup := byID[cl.CallID]; dup {
			j.note("duplicate_client_call_id", fmt.Sprintf("%s (client lines %d and %d)", cl.CallID, prev+1, i+1))
			continue
		}
		byID[cl.CallID] = i
		c := w.calls[cl.CallID]
		if c == nil {
			j.note("client_call_missing_in_ledger", cl.CallID)
			continue
		}
		c.client = cl
		c.intent = intents[cl.Marker]
		w.clientOf[i] = c
		if cl.Marker != "" {
			w.byMarker[cl.Marker] = c
		}
		w.matchFields(c)
	}
	if !w.in.Legacy {
		for _, m := range sortedKeys(intents) {
			if !completed[m] {
				j.note("intent_without_completion", m)
			}
		}
	}
	for _, id := range w.order {
		if w.calls[id].client == nil {
			j.note("ledger_call_without_client", id)
		}
	}
}

func (w *world) bindIntent(it *record.Intent, perAgent map[string][]int) {
	j := &w.join
	spec, ok := w.job(it.Job)
	switch {
	case !ok:
		j.note("intent_for_unknown_job", it.Marker)
		return
	case it.Agent < 0 || it.Agent >= spec.Agents:
		j.note("intent_agent_out_of_range", fmt.Sprintf("%s agent %d of %d", it.Marker, it.Agent, spec.Agents))
		return
	case it.Marker != fakeup.Marker(w.in.RunID, it.Job, it.Agent, it.Seq):
		j.note("intent_marker_not_bound_to_run", fmt.Sprintf("%s, run %s", it.Marker, w.in.RunID))
	case it.Ingress != spec.Ingress || it.Project != spec.Project || it.Model != spec.Model || it.Session != spec.session(it.Agent):
		j.note("intent_differs_from_job", it.Marker)
	case time.Duration(it.AtNS) < spec.From || time.Duration(it.AtNS) >= spec.Until:
		j.note("intent_outside_job_window", fmt.Sprintf("%s at %.3fs, window [%s, %s)", it.Marker, float64(it.AtNS)/1e9, spec.From, spec.Until))
	}
	key := fmt.Sprintf("%s/%d", it.Job, it.Agent)
	perAgent[key] = append(perAgent[key], it.Seq)
}

func earlyHeaders(cl *record.Client) bool {
	return len(cl.KeepaliveNS) > 0 && (cl.FirstContentNS == 0 || cl.KeepaliveNS[0] <= cl.FirstContentNS)
}

func (w *world) matchFields(c *call) {
	cl, lc := c.client, c.lc
	var bad []string
	if cl.Project != lc.Project {
		bad = append(bad, fmt.Sprintf("project %q vs %q", cl.Project, lc.Project))
	}
	if cl.ProjectEcho != lc.Project {
		bad = append(bad, fmt.Sprintf("project echo %q vs %q", cl.ProjectEcho, lc.Project))
	}
	if cl.Model != lc.Model {
		bad = append(bad, fmt.Sprintf("model %q vs %q", cl.Model, lc.Model))
	}
	if cl.Session != lc.Session {
		bad = append(bad, fmt.Sprintf("session %q vs %q", cl.Session, lc.Session))
	}
	if spec, ok := w.job(cl.Job); ok && spec.Policy != "" && lc.Policy != spec.Policy {
		bad = append(bad, fmt.Sprintf("policy %q, fixture %q", lc.Policy, spec.Policy))
	}
	if cl.Policy != lc.Policy {
		bad = append(bad, fmt.Sprintf("policy header %q vs %q", cl.Policy, lc.Policy))
	}
	if want := ledgerIngress[cl.Ingress]; want != lc.Ingress {
		bad = append(bad, fmt.Sprintf("ingress %q vs %q", cl.Ingress, lc.Ingress))
	}
	if (cl.Terminal == "done") != (c.rec.Outcome == "success") {
		bad = append(bad, fmt.Sprintf("terminal %s vs outcome %s", cl.Terminal, c.rec.Outcome))
	}
	if last := c.last(); cl.Account != "" && (last == nil || last.Account != cl.Account) {
		bad = append(bad, fmt.Sprintf("answer header %s vs last attempt", cl.Account))
	}
	if cl.Status == 200 && cl.Account == "" && !earlyHeaders(cl) {
		bad = append(bad, "no account header on a 200 answer whose headers came with content")
	}
	for _, a := range lc.Attempts {
		if ad := w.adapter(a.Account); a.Adapter != ad || !routeOK(cl.Ingress, ad) {
			bad = append(bad, fmt.Sprintf("attempt on %s via %q, fixture adapter %q, ingress %s", a.Account, a.Adapter, ad, cl.Ingress))
		}
	}
	if len(bad) > 0 {
		w.join.note("client_ledger_mismatch", c.id+" "+strings.Join(bad, ", "))
	}
}

func (w *world) knownAccount(id string) bool {
	return slices.ContainsFunc(w.in.Accounts, func(a AccountLimit) bool { return a.ID == id })
}

func statusAgrees(a *record.LedgerAttempt, u *record.Upstream) bool {
	switch {
	case u.Status >= 400:
		return a.Status == u.Status
	case u.Status == 0:
		return a.Status == 0
	case u.CutByUs:
		return a.Status == 502 && a.End == "failure"
	case u.GoneEarly:
		return a.Status == 0
	case u.LastNS > 0:
		return a.Status == 0 && a.End != "failure"
	}
	return false
}

func (w *world) checkJoined(i int, c *call, k int) {
	u, a := &w.in.Upstream[i], &c.lc.Attempts[k]
	j := &w.join
	if a.Account != u.Account {
		j.note("account_differs", fmt.Sprintf("%s upstream %s ledger %s", u.RequestID, u.Account, a.Account))
	}
	if !w.in.Legacy && (c.client == nil || u.Marker != c.client.Marker) {
		j.note("marker_differs", fmt.Sprintf("%s carries %q, call %s", u.RequestID, u.Marker, c.id))
	}
	if u.Model != c.lc.Model {
		j.note("model_differs", fmt.Sprintf("%s asked %q, call %s %q", u.RequestID, u.Model, c.id, c.lc.Model))
	}
	if !statusAgrees(a, u) {
		j.note("status_differs", fmt.Sprintf("%s upstream %d (%s), attempt %d %s", u.RequestID, u.Status, u.Fault, a.Status, a.End))
	}
}

func (w *world) joinUpstream() {
	j := &w.join
	byRID := map[string]attKey{}
	for _, id := range w.order {
		c := w.calls[id]
		for k := range c.lc.Attempts {
			a := &c.lc.Attempts[k]
			if a.RequestID == "" {
				continue
			}
			if prev, dup := byRID[a.RequestID]; dup {
				j.note("duplicate_request_id_in_ledger", fmt.Sprintf("%s in %s and %s", a.RequestID, prev.call, id))
				continue
			}
			byRID[a.RequestID] = attKey{id, k}
		}
	}
	seen := map[string]bool{}
	var loose []int
	for i := range w.in.Upstream {
		u := &w.in.Upstream[i]
		switch {
		case u.RequestID == "":
			j.note("arrival_without_request_id", fmt.Sprintf("arrival at %.3fs on %q", float64(u.ArriveNS)/1e9, u.Account))
			continue
		case u.Fault == "unknown_key" || u.Account == "" || !w.knownAccount(u.Account):
			j.note("unknown_account", fmt.Sprintf("%s account %q", u.RequestID, u.Account))
			continue
		case u.Fault == "unknown_path":
			j.note("unknown_path", u.RequestID)
			continue
		case seen[u.RequestID]:
			j.note("duplicate_upstream_request_id", u.RequestID)
			continue
		}
		seen[u.RequestID] = true
		if want := adapterProtocol[w.adapter(u.Account)]; u.Protocol != want {
			j.note("protocol_differs", fmt.Sprintf("%s on %s spoke %q, the account's adapter speaks %q", u.RequestID, u.Account, u.Protocol, want))
		}
		key, found := byRID[u.RequestID]
		if !found {
			loose = append(loose, i)
			continue
		}
		w.checkJoined(i, w.calls[key.call], key.attempt)
		w.upJoin[i] = upJoin{call: key.call, attempt: key.attempt, how: joinByRequestID}
		w.attUp[key] = append(w.attUp[key], i)
	}
	for _, rid := range sortedKeys(byRID) {
		if !seen[rid] {
			j.note("ledger_request_id_without_upstream_row", fmt.Sprintf("%s in %s", rid, byRID[rid].call))
		}
	}
	w.reconcile(loose)
	w.successEvidence()
}

func (w *world) inAttemptWindow(c *call, k int, u *record.Upstream) bool {
	tol := int64(w.in.Params.Timer)
	from := w.rel(c.lc.Attempts[k].Start) - tol
	to := w.rel(c.rec.At) + tol
	if k+1 < len(c.lc.Attempts) {
		to = w.rel(c.lc.Attempts[k+1].Start) + tol
	}
	return u.ArriveNS >= from && u.ArriveNS <= to
}

func (w *world) reconcile(loose []int) {
	j := &w.join
	sort.SliceStable(loose, func(a, b int) bool { return w.in.Upstream[loose[a]].ArriveNS < w.in.Upstream[loose[b]].ArriveNS })
	used := map[attKey]int{}
	for _, i := range loose {
		u := &w.in.Upstream[i]
		if u.Marker == "" {
			j.ambiguous++
			if len(j.examples) < 6 {
				j.examples = append(j.examples, "ambiguous: "+u.RequestID+" carries no marker")
			}
			continue
		}
		c := w.byMarker[u.Marker]
		if c == nil {
			j.note("upstream_marker_without_call", fmt.Sprintf("%s %s", u.RequestID, u.Marker))
			continue
		}
		preHeader := u.Status == 0
		reask := u.Status == 200 && u.ContentBytes == 0 && !u.CutByUs
		var cands []int
		for k := range c.lc.Attempts {
			a := &c.lc.Attempts[k]
			key := attKey{c.id, k}
			if a.Account != u.Account || !w.inAttemptWindow(c, k, u) {
				continue
			}
			if preHeader && a.RequestID == "" && a.Sent && used[key] == 0 || reask && a.RequestID != "" && a.Reasks > used[key] {
				cands = append(cands, k)
			}
		}
		switch len(cands) {
		case 0:
			j.note("upstream_row_not_reconciled", fmt.Sprintf("%s %s on %s status %d in call %s", u.RequestID, u.Marker, u.Account, u.Status, c.id))
		case 1:
			key := attKey{c.id, cands[0]}
			used[key]++
			how := joinPreHeader
			if reask {
				how = joinReask
			}
			w.checkJoined(i, c, cands[0])
			w.upJoin[i] = upJoin{call: c.id, attempt: cands[0], how: how}
			w.attUp[key] = append(w.attUp[key], i)
		default:
			j.ambiguous++
			if len(j.examples) < 6 {
				j.examples = append(j.examples, fmt.Sprintf("tie: %s fits attempts %v of call %s", u.RequestID, cands, c.id))
			}
		}
	}
	if w.in.Legacy {
		return
	}
	for _, id := range w.order {
		c := w.calls[id]
		for k := range c.lc.Attempts {
			a := &c.lc.Attempts[k]
			switch n := used[attKey{id, k}]; {
			case a.RequestID == "" && a.Sent && n == 0:
				j.note("sent_attempt_without_arrival", fmt.Sprintf("%s attempt %d on %s", id, k+1, a.Account))
			case a.RequestID != "" && a.Reasks != n:
				j.note("reask_without_arrival", fmt.Sprintf("%s attempt %d on %s re-asked %d time(s), %d arrival(s)", id, k+1, a.Account, a.Reasks, n))
			}
		}
	}
}

func (w *world) successEvidence() {
	for _, id := range w.order {
		c := w.calls[id]
		if c.rec.Outcome != "success" {
			continue
		}
		k := len(c.lc.Attempts) - 1
		if k < 0 || !c.lc.Attempts[k].Sent {
			w.join.note("success_without_sent_attempt", id)
			continue
		}
		if u := w.upstreamOf(c, k); u == nil || u.Fault != "ok" || u.CutByUs || u.LastNS == 0 {
			w.join.note("success_without_clean_upstream_answer", id)
		}
	}
}

func ordered(ts ...int64) bool {
	prev := int64(0)
	for _, t := range ts {
		if t == 0 {
			continue
		}
		if t < prev {
			return false
		}
		prev = t
	}
	return true
}

func (w *world) spans() {
	j := &w.join
	tol := int64(w.in.Params.Timer)
	for i := range w.in.Client {
		cl := &w.in.Client[i]
		ok := cl.StartNS > 0 && ordered(cl.StartNS, cl.HeaderNS, cl.FirstByteNS, cl.FirstContentNS, cl.EndNS) && cl.EndNS >= cl.StartNS
		for k, t := range cl.KeepaliveNS {
			ok = ok && t >= cl.HeaderNS && t <= cl.EndNS && (k == 0 || t >= cl.KeepaliveNS[k-1])
		}
		if !ok {
			j.note("client_span_out_of_order", fmt.Sprintf("%s/%d/%d", cl.Job, cl.Agent, cl.Seq))
		}
	}
	for i := range w.in.Upstream {
		u := &w.in.Upstream[i]
		if u.ArriveNS <= 0 || !ordered(u.ArriveNS, u.FirstNS, u.LastNS) || u.EndNS < u.ArriveNS || u.LastNS > u.EndNS {
			j.note("upstream_span_out_of_order", u.RequestID)
		}
	}
	for _, id := range w.order {
		c := w.calls[id]
		start, end := w.rel(c.lc.Start), w.rel(c.rec.At)
		ok := end >= start
		for _, a := range c.lc.Attempts {
			ok = ok && w.rel(a.Start) >= start && w.rel(a.Start) <= end
		}
		for _, wt := range c.lc.Waits {
			ok = ok && wt.Duration >= 0 && w.rel(wt.Start) >= start && w.rel(wt.End()) <= end
		}
		if !ok {
			j.note("ledger_span_out_of_order", id)
		}
		if cl := c.client; cl != nil && (start < cl.StartNS-tol || start > cl.EndNS+tol || end > cl.EndNS+tol) {
			j.note("ledger_span_outside_client_call", fmt.Sprintf("%s ledger [%.3fs, %.3fs], client [%.3fs, %.3fs]", id, float64(start)/1e9, float64(end)/1e9, float64(cl.StartNS)/1e9, float64(cl.EndNS)/1e9))
		}
	}
	for _, i := range sortedInts(w.upJoin) {
		uj := w.upJoin[i]
		c, u := w.calls[uj.call], &w.in.Upstream[i]
		if cl := c.client; cl != nil && (u.ArriveNS < cl.StartNS || u.ArriveNS > cl.EndNS || u.ArriveNS < w.rel(c.lc.Attempts[uj.attempt].Start)-tol) {
			j.note("upstream_span_outside_call", fmt.Sprintf("%s arrived at %.3fs, call %s client [%.3fs, %.3fs]", u.RequestID, float64(u.ArriveNS)/1e9, c.id, float64(cl.StartNS)/1e9, float64(cl.EndNS)/1e9))
		}
	}
}

func sortedInts[V any](m map[int]V) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (w *world) upstreamOf(c *call, k int) *record.Upstream {
	ids := w.attUp[attKey{c.id, k}]
	for _, i := range ids {
		if w.upJoin[i].how != joinReask {
			return &w.in.Upstream[i]
		}
	}
	return nil
}

func (w *world) projectOfUpstream(i int) (string, bool) {
	j, ok := w.upJoin[i]
	if !ok {
		return "", false
	}
	return w.calls[j.call].lc.Project, true
}
