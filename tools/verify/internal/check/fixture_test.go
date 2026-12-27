package check

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/fakeup"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

var t0 = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

const ms = time.Millisecond

func at(d time.Duration) time.Time { return t0.Add(d) }

type fx struct {
	in Input
	n  int
}

type ref struct{ cl, led, up int }

type spec struct {
	job, project, model, account, session string
	agent                                 int
	from, to                              time.Duration
}

const runID = "0000abcd"

func newFx(accounts ...AccountLimit) *fx {
	if len(accounts) == 0 {
		accounts = []AccountLimit{{ID: "a1"}, {ID: "a2"}, {ID: "a3"}}
	}
	for i := range accounts {
		if accounts[i].Adapter == "" {
			accounts[i].Adapter = "openai-compat"
		}
	}
	f := &fx{in: Input{RunID: runID, Isolation: IsolationVerified, Accounts: accounts, Params: DefaultParams(), StartWall: t0}}
	f.in.Ledger = append(f.in.Ledger,
		record.LedgerRecord{Kind: "process", At: t0, Process: &record.LedgerProcess{Phase: "start"}},
		record.LedgerRecord{Kind: "process", At: at(10 * time.Minute), Process: &record.LedgerProcess{Phase: "stop", Drained: true}})
	return f
}

func (f *fx) jobFor(s spec) {
	for i := range f.in.Jobs {
		j := &f.in.Jobs[i]
		if j.Name == s.job {
			if j.Ingress == "" {
				j.Ingress = "chat"
			}
			j.Until = max(j.Until, 10*time.Minute)
			j.Agents = max(j.Agents, s.agent+1)
			return
		}
	}
	f.in.Jobs = append(f.in.Jobs, JobSpec{Name: s.job, Ingress: "chat", Project: s.project, Model: s.model, Agents: s.agent + 1, Until: 10 * time.Minute})
}

func (f *fx) call(s spec) ref {
	f.n++
	if s.model == "" {
		s.model = "m"
	}
	f.jobFor(s)
	if s.session == "" {
		s.session = fmt.Sprintf("%s-%d", s.job, s.agent)
	}
	seq := 1
	for _, c := range f.in.Client {
		if c.Job == s.job && c.Agent == s.agent {
			seq++
		}
	}
	marker := fakeup.Marker(runID, s.job, s.agent, seq)
	id, rid := fmt.Sprintf("call-%d", f.n), fmt.Sprintf("up-%d", f.n)
	start, end := int64(s.from), int64(s.to)
	f.in.Intents = append(f.in.Intents, record.Intent{Marker: marker, Job: s.job, Agent: s.agent, Seq: seq, Ingress: "chat", Project: s.project, Model: s.model, Session: s.session, AtNS: start})
	f.in.Client = append(f.in.Client, record.Client{
		Marker: marker, Job: s.job, Agent: s.agent, Seq: seq, Ingress: "chat", Project: s.project, ProjectEcho: s.project, Model: s.model, Session: s.session, Policy: "standard",
		StartNS: start, HeaderNS: start + int64(100*ms), FirstByteNS: start + int64(100*ms), FirstContentNS: start + int64(100*ms), EndNS: end,
		Status: 200, CallID: id, Account: s.account, Outcome: "success", Terminal: "done", MaxGapNS: int64(50 * ms), ContentFrames: 5, ContentBytes: 10,
	})
	f.in.Ledger = append(f.in.Ledger, record.LedgerRecord{Kind: "call_end", At: at(s.to), CallID: id, Outcome: "success", Status: 200, Call: &record.LedgerCall{
		Start: at(s.from), Project: s.project, Model: s.model, Session: s.session, Ingress: "openai-chat", Protocol: "chat", Stream: true, Policy: "standard", Stop: "answered",
		Attempts: []record.LedgerAttempt{{Seq: 1, Account: s.account, Adapter: "openai-compat", Admission: "immediate", Start: at(s.from + ms), Sent: true, End: "answered", RequestID: rid}},
	}})
	f.in.Upstream = append(f.in.Upstream, record.Upstream{
		RequestID: rid, Marker: marker, Account: s.account, Protocol: "chat", Model: s.model, Stream: true, Fault: "ok", Status: 200,
		ArriveNS: start + int64(2*ms), FirstNS: start + int64(50*ms), LastNS: end - int64(2*ms), EndNS: end - int64(ms), ContentBytes: 10, ContentFrames: 5,
	})
	return ref{len(f.in.Client) - 1, len(f.in.Ledger) - 1, len(f.in.Upstream) - 1}
}

func (f *fx) cl(r ref) *record.Client                { return &f.in.Client[r.cl] }
func (f *fx) rec(r ref) *record.LedgerRecord         { return &f.in.Ledger[r.led] }
func (f *fx) lc(r ref) *record.LedgerCall            { return f.in.Ledger[r.led].Call }
func (f *fx) att(r ref, k int) *record.LedgerAttempt { return &f.in.Ledger[r.led].Call.Attempts[k] }
func (f *fx) up(r ref) *record.Upstream              { return &f.in.Upstream[r.up] }

func (f *fx) fail(r ref, status int, code, outcome, stop string) {
	c := f.cl(r)
	c.Status, c.Terminal, c.Outcome, c.ErrorCode, c.ErrorShape = status, "error", outcome, code, true
	c.FirstContentNS, c.ContentBytes, c.ContentFrames, c.Account = 0, 0, 0, ""
	if status >= 400 {
		c.HeaderNS, c.FirstByteNS = c.EndNS, c.EndNS
	}
	f.rec(r).Outcome, f.rec(r).Status = outcome, status
	f.lc(r).Code, f.lc(r).Stop = code, stop
}

func (f *fx) wait(r ref, stage, account string, from, d time.Duration) {
	f.lc(r).Waits = append(f.lc(r).Waits, record.LedgerWait{Stage: stage, Account: account, Start: at(from), Duration: d})
}

func (f *fx) change(account, transition, reason string, when, rest time.Duration) {
	order := uint64(1)
	for _, r := range f.in.Ledger {
		if r.Kind == "account_change" {
			order++
		}
	}
	f.in.Ledger = append(f.in.Ledger, record.LedgerRecord{Kind: "account_change", At: at(when), AccountID: account, AccountChange: &record.LedgerChange{Transition: transition, Order: order, Until: at(when + rest), Reason: reason}})
}

func (f *fx) row(account string, status int, arrive, end time.Duration) *record.Upstream {
	f.n++
	fault := "ok"
	if status == 429 {
		fault = "rate429"
	}
	f.in.Upstream = append(f.in.Upstream, record.Upstream{RequestID: fmt.Sprintf("up-%d", f.n), Account: account, Protocol: "chat", Model: "m", Fault: fault, Status: status, ArriveNS: int64(arrive), EndNS: int64(end)})
	return &f.in.Upstream[len(f.in.Upstream)-1]
}

func find(rs []Result, name string) Result {
	for _, r := range rs {
		if r.Name == name {
			return r
		}
	}
	return Result{Name: name, Status: "missing"}
}

func expect(t *testing.T, r Result, status, contains string) {
	t.Helper()
	if r.Status != status || !strings.Contains(r.Detail, contains) {
		t.Fatalf("%s = %s %q\nwant %s containing %q", r.Name, r.Status, r.Detail, status, contains)
	}
}

func run(t *testing.T, in Input, name, status, contains string) Result {
	t.Helper()
	r := find(Run(in), name)
	expect(t, r, status, contains)
	return r
}

func only(t *testing.T, in Input, judge func(*world) Result, status, contains string) Result {
	t.Helper()
	r := judge(build(in))
	expect(t, r, status, contains)
	return r
}

func base() (*fx, []ref) {
	f := newFx(AccountLimit{ID: "a1", MaxConcurrency: 1, MaxRPM: 3}, AccountLimit{ID: "a2"}, AccountLimit{ID: "a3"})
	f.in.Projects = []ProjectLimit{{Name: "p", MaxConcurrency: 1, Accounts: []string{"a1", "a2"}}, {Name: "q"}}
	f.in.Jobs = []JobSpec{{Name: "j", Ingress: "chat", Project: "p", Model: "m", Agents: 1, Calls: 3, Until: 10 * time.Minute}, {Name: "k", Ingress: "chat", Project: "q", Model: "m", Agents: 1, Calls: 1, Until: 10 * time.Minute}}
	rs := []ref{
		f.call(spec{job: "j", project: "p", account: "a1", from: time.Second, to: 3 * time.Second}),
		f.call(spec{job: "j", project: "p", account: "a2", from: 4 * time.Second, to: 6 * time.Second}),
		f.call(spec{job: "j", project: "p", account: "a1", from: 7 * time.Second, to: 9 * time.Second}),
		f.call(spec{job: "k", project: "q", account: "a3", from: time.Second, to: 2 * time.Second}),
	}
	return f, rs
}

func TestBaseFixtureIsAccepted(t *testing.T) {
	f, _ := base()
	want := map[string]string{
		"no_outbound": Pass, "account_concurrency": Pass, "account_rpm_upstream": Pass, "account_rpm_admitted": Pass, "project_concurrency": Pass, "no_lost_calls": Pass,
		"reason_codes_readable": Pass, "failures_explained": Pass, "healthy_success": Pass, "deadline_bound": Skip, "experiment_no_full": Skip, "account_scope": Pass,
		"hold_and_keepalive": Pass, "cooldown_once_per_batch": Skip, "scripted_faults": Skip, "experiment_stalled": Skip, "shutdown_drain": Skip, "queue_waits_ms": Info, "gateway_overhead_ms": Info,
	}
	rs := Run(f.in)
	if len(rs) != len(Judges)+len(Infos) {
		t.Fatalf("%d results, want %d", len(rs), len(Judges)+len(Infos))
	}
	for _, r := range rs {
		if want[r.Name] != r.Status {
			t.Errorf("%s = %s %q, want %s", r.Name, r.Status, r.Detail, want[r.Name])
		}
	}
	if j := find(rs, "no_lost_calls").Values["upstream_joins"].(map[string]int); j[joinByRequestID] != 4 {
		t.Fatalf("joins %v", j)
	}
}
