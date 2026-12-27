package check

import (
	"fmt"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

const Version = "verify-1"

const IsolationVerified = "network namespace with loopback only (verified: every interface is loopback)"

const (
	Pass = "pass"
	Fail = "fail"
	Skip = "skip"
	Info = "info"
)

var Judges = []string{"no_outbound", "account_concurrency", "account_rpm_upstream", "account_rpm_admitted", "project_concurrency", "no_lost_calls", "scripted_faults", "reason_codes_readable", "failures_explained", "healthy_success", "deadline_bound", "experiment_no_full", "account_scope", "hold_and_keepalive", "cooldown_once_per_batch", "experiment_stalled", "shutdown_drain"}

var Infos = []string{"queue_waits_ms", "gateway_overhead_ms"}

type AccountLimit struct {
	ID             string `json:"id"`
	Adapter        string `json:"adapter,omitempty"`
	MaxConcurrency int    `json:"max_concurrency,omitempty"`
	MaxRPM         int    `json:"max_rpm,omitempty"`
}

type ProjectLimit struct {
	Name           string        `json:"name"`
	MaxConcurrency int           `json:"max_concurrency,omitempty"`
	Experiment     bool          `json:"experiment,omitempty"`
	Accounts       []string      `json:"accounts,omitempty"`
	Deadline       time.Duration `json:"deadline,omitempty"`
	ExpectStalled  bool          `json:"expect_stalled,omitempty"`
	Stall          time.Duration `json:"stall,omitempty"`
}

type JobSpec struct {
	Name    string        `json:"name"`
	Ingress string        `json:"ingress,omitempty"`
	Project string        `json:"project,omitempty"`
	Model   string        `json:"model"`
	Policy  string        `json:"policy,omitempty"`
	Session string        `json:"session,omitempty"`
	Agents  int           `json:"agents"`
	Calls   int           `json:"calls,omitempty"`
	From    time.Duration `json:"from"`
	Until   time.Duration `json:"until"`
}

type Params struct {
	AbortSlack time.Duration `json:"abort_slack"`
	RPMEdge    time.Duration `json:"rpm_edge"`
	HoldLimit  time.Duration `json:"hold_limit"`
	Keepalive  time.Duration `json:"keepalive"`
	Slack      time.Duration `json:"slack"`
	BurstGap   time.Duration `json:"burst_gap"`
	RaceWindow time.Duration `json:"race_window"`
	Handoff    time.Duration `json:"handoff"`
	Prompt     time.Duration `json:"prompt"`
	Timer      time.Duration `json:"timer"`
}

func DefaultParams() Params {
	return Params{AbortSlack: 100 * time.Millisecond, RPMEdge: 250 * time.Millisecond, HoldLimit: 15 * time.Second, Keepalive: 15 * time.Second, Slack: time.Second, BurstGap: 2 * time.Second, RaceWindow: 50 * time.Millisecond, Handoff: time.Millisecond, Prompt: 5 * time.Second, Timer: 50 * time.Millisecond}
}

type Allowance struct {
	Project string        `json:"project"`
	Job     string        `json:"job"`
	Code    string        `json:"code"`
	From    time.Duration `json:"from"`
	Until   time.Duration `json:"until"`
}

type Degraded struct {
	Accounts   []string      `json:"accounts"`
	From       time.Duration `json:"from"`
	Until      time.Duration `json:"until"`
	Transition string        `json:"transition"`
	Reason     string        `json:"reason"`
}

type CooldownExpect struct {
	Account string          `json:"account"`
	Rests   []time.Duration `json:"rests"`
}

type Witness struct {
	Path         string            `json:"path"`
	Job          string            `json:"job"`
	Want         []string          `json:"want,omitempty"`
	Holder       string            `json:"holder,omitempty"`
	Pair         string            `json:"pair,omitempty"`
	Map          map[string]string `json:"map,omitempty"`
	Has          string            `json:"has,omitempty"`
	SameSession  string            `json:"same_session,omitempty"`
	OtherSession string            `json:"other_session,omitempty"`
}

type KillWitness struct {
	Job   string   `json:"job"`
	Phase string   `json:"phase"`
	Want  []string `json:"want,omitempty"`
}

type Step struct {
	At       time.Duration `json:"at"`
	Kind     string        `json:"kind"`
	Accounts []string      `json:"accounts"`
}

type ModeStep struct {
	At   time.Duration `json:"at"`
	Mode record.Mode   `json:"mode"`
}

type ProjectWitness struct {
	Project string `json:"project"`
	Holder  string `json:"holder"`
	Pending string `json:"pending"`
	Waiter  string `json:"waiter"`
}

type Shutdown struct {
	Requested bool          `json:"requested"`
	SignalNS  int64         `json:"signal_ns"`
	SignalErr string        `json:"signal_error,omitempty"`
	Drain     time.Duration `json:"drain"`
	Limit     time.Duration `json:"limit"`
	Exit      int           `json:"exit"`
	Killed    bool          `json:"killed"`
}

type Input struct {
	RunID              string
	Isolation          string
	Accounts           []AccountLimit
	Projects           []ProjectLimit
	Jobs               []JobSpec
	Params             Params
	Allow              []Allowance
	Degraded           []Degraded
	Cooldowns          []CooldownExpect
	MultiBatch         bool
	Witnesses          []Witness
	ProjectWitnesses   []ProjectWitness
	KillWitnesses      []KillWitness
	Steps              []Step
	Seed               uint64
	Modes              map[string][]ModeStep
	Inventory          []string
	StopUnderLoad      bool
	ShutdownLimit      time.Duration
	PlannedLoad        time.Duration
	CutoffNS           int64
	Cohorts            []string
	ExperimentPolicies []string
	DeadlineStages     []string
	HeldJobs           []string
	ErrorShapes        []string
	Intents            []record.Intent
	Client             []record.Client
	Upstream           []record.Upstream
	Ledger             []record.LedgerRecord
	Events             []record.Event
	Outbound           []record.Outbound
	StartWall          time.Time
	Shutdown           Shutdown
	Legacy             bool
}

type Result struct {
	Name   string         `json:"name"`
	Status string         `json:"status"`
	Detail string         `json:"detail"`
	Values map[string]any `json:"values,omitempty"`
}

func Run(in Input) []Result {
	w := build(in)
	out := []Result{
		w.noOutbound(),
		w.accountConcurrency(),
		w.accountRPM(true),
		w.accountRPM(false),
		w.projectConcurrency(),
		w.noLostCalls(),
		w.scriptedFaults(),
		w.reasonCodes(),
		w.failuresExplained(),
		w.healthySuccess(),
		w.deadlineBound(),
		w.experimentNoFull(),
		w.accountScope(),
		w.holdKeepalive(),
		w.cooldownOncePerBatch(),
		w.stalled(),
		w.shutdownDrain(),
		w.waits(),
		w.overhead(),
	}
	if n := w.join.unresolved(); n > 0 {
		for i := range out {
			r := &out[i]
			if r.Name == "no_outbound" || r.Name == "no_lost_calls" || r.Status == Info {
				continue
			}
			r.Detail = fmt.Sprintf("refused: %d unresolved or ambiguous join(s), see no_lost_calls; own result %s: %s", n, r.Status, r.Detail)
			r.Status = Fail
		}
	}
	return out
}

func result(name string, ok bool, detail string, values map[string]any) Result {
	s := Pass
	if !ok {
		s = Fail
	}
	return Result{Name: name, Status: s, Detail: detail, Values: values}
}

func skip(name, detail string) Result { return Result{Name: name, Status: Skip, Detail: detail} }

func witness(ok bool, detail string) map[string]any {
	return map[string]any{"ok": ok, "detail": detail}
}

func detailOr(bad []string, good string) string {
	if len(bad) == 0 {
		return good
	}
	return strings.Join(bad, "; ")
}

type examples struct {
	n    int
	list []string
}

func (e *examples) add(format string, args ...any) {
	e.n++
	if len(e.list) < 5 {
		e.list = append(e.list, fmt.Sprintf(format, args...))
	}
}

func (e *examples) or(good string) string { return detailOr(e.list, good) }

func (w *world) job(name string) (JobSpec, bool) {
	for _, j := range w.in.Jobs {
		if j.Name == name {
			return j, true
		}
	}
	return JobSpec{}, false
}

func (j JobSpec) session(agent int) string {
	if j.Session != "" {
		return j.Session
	}
	return fmt.Sprintf("%s-%d", j.Name, agent)
}

func (w *world) adapter(account string) string {
	for _, a := range w.in.Accounts {
		if a.ID == account {
			return a.Adapter
		}
	}
	return ""
}

func (w *world) project(name string) (ProjectLimit, bool) {
	for _, p := range w.in.Projects {
		if p.Name == name {
			return p, true
		}
	}
	return ProjectLimit{}, false
}

func (w *world) callsOf(job string) []*call {
	var out []*call
	for i := range w.in.Client {
		if w.in.Client[i].Job == job {
			if c := w.clientOf[i]; c != nil {
				out = append(out, c)
			}
		}
	}
	return out
}

func (w *world) clientsOf(job string) []record.Client {
	var out []record.Client
	for _, c := range w.in.Client {
		if c.Job == job {
			out = append(out, c)
		}
	}
	return out
}
