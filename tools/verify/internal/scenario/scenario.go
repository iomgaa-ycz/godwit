package scenario

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/check"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/fakeup"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/gateway"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/load"
)

type Step struct {
	At       time.Duration `json:"at"`
	Kind     string        `json:"kind"`
	Accounts []string      `json:"accounts"`
	Mode     fakeup.Mode   `json:"mode"`
	Note     string        `json:"note"`
}

func (s Step) Fault() bool {
	m := s.Mode
	return s.Kind == "kill" || s.Kind == "set" && (m.Kind != "" && m.Kind != fakeup.KindOK || m.P429 > 0 || m.P5xx > 0 || m.PDrop > 0)
}

func (s Step) EventKind() string {
	if s.Kind == "set" && s.Fault() {
		return "fault"
	}
	return s.Kind
}

type Scenario struct {
	Name             string                 `json:"name"`
	Title            string                 `json:"title"`
	Ingress          string                 `json:"ingress"`
	Duration         time.Duration          `json:"duration"`
	Seed             uint64                 `json:"seed"`
	Upstream         fakeup.Mode            `json:"upstream"`
	Accounts         []gateway.Account      `json:"accounts"`
	Projects         []gateway.Project      `json:"projects"`
	Policies         []gateway.Policy       `json:"policies,omitempty"`
	Models           []gateway.Model        `json:"models,omitempty"`
	Jobs             []load.Job             `json:"jobs"`
	Steps            []Step                 `json:"steps,omitempty"`
	StopUnderLoad    bool                   `json:"stop_under_load,omitempty"`
	ShutdownWait     string                 `json:"shutdown_wait"`
	Params           check.Params           `json:"params"`
	Stalled          []string               `json:"expect_stalled_projects,omitempty"`
	Allow            []check.Allowance      `json:"allow,omitempty"`
	Degraded         []check.Degraded       `json:"degraded,omitempty"`
	Cooldowns        []check.CooldownExpect `json:"cooldowns,omitempty"`
	MultiBatch       bool                   `json:"multi_batch,omitempty"`
	Witnesses        []check.Witness        `json:"witnesses,omitempty"`
	ProjectWitnesses []check.ProjectWitness `json:"project_witnesses,omitempty"`
	KillWitnesses    []check.KillWitness    `json:"kill_witnesses,omitempty"`
	Inventory        []string               `json:"inventory,omitempty"`
	Cohorts          []string               `json:"cohorts,omitempty"`
	DeadlineStages   []string               `json:"deadline_stages,omitempty"`
	HeldJobs         []string               `json:"held_jobs,omitempty"`
	ErrorShapes      []string               `json:"error_shapes,omitempty"`
	Inapplicable     []string               `json:"inapplicable,omitempty"`
	Expect           map[string]string      `json:"expect,omitempty"`
	Reproduce        map[string]string      `json:"reproduce,omitempty"`
	Measure          bool                   `json:"measure,omitempty"`
}

const (
	poolModel       = "pool-model"
	translatedModel = "translated-model"
	demoPolicy      = "demo-experiment"
)

func (s Scenario) ExperimentPolicies() []string {
	out := []string{"experiment"}
	for _, p := range s.Policies {
		if p.Base == "experiment" {
			out = append(out, p.Name)
		}
	}
	return out
}

func (s Scenario) effectivePolicy(j load.Job) string {
	if j.Policy != "" {
		return j.Policy
	}
	for _, p := range s.Projects {
		if p.Name == j.Project && p.Policy != "" {
			return p.Policy
		}
	}
	for _, m := range s.Models {
		if m.Name == j.Model && m.Policy != "" {
			return m.Policy
		}
	}
	return "standard"
}

func (s Scenario) Applicable() map[string]bool {
	ex := map[string]bool{}
	for _, n := range check.Judges {
		ex[n] = false
	}
	for _, n := range []string{"no_outbound", "no_lost_calls", "reason_codes_readable", "failures_explained", "healthy_success", "hold_and_keepalive"} {
		ex[n] = true
	}
	experiment := s.ExperimentPolicies()
	models, projects := map[string]bool{}, map[string]bool{}
	for _, j := range s.Jobs {
		models[j.Model], projects[j.Project] = true, true
		ex["deadline_bound"] = ex["deadline_bound"] || j.Deadline != ""
		ex["experiment_no_full"] = ex["experiment_no_full"] || slices.Contains(experiment, s.effectivePolicy(j))
	}
	for _, a := range s.Accounts {
		if !slices.ContainsFunc(a.Models, func(m string) bool { return models[m] }) {
			continue
		}
		ex["account_concurrency"] = ex["account_concurrency"] || a.MaxConcurrency > 0
		ex["account_rpm_upstream"] = ex["account_rpm_upstream"] || a.MaxRPM > 0
		ex["account_rpm_admitted"] = ex["account_rpm_admitted"] || a.MaxRPM > 0
	}
	for _, p := range s.Projects {
		if !projects[p.Name] {
			continue
		}
		ex["project_concurrency"] = ex["project_concurrency"] || p.MaxConcurrency > 0
		ex["account_scope"] = ex["account_scope"] || len(p.Accounts) > 0
		ex["deadline_bound"] = ex["deadline_bound"] || p.Deadline != ""
	}
	ex["account_scope"] = ex["account_scope"] || len(s.Witnesses) > 0
	ex["experiment_no_full"] = ex["experiment_no_full"] || len(s.Cohorts) > 0
	ex["project_concurrency"] = ex["project_concurrency"] || len(s.ProjectWitnesses) > 0
	rate := s.Upstream.P429 > 0 || s.Upstream.Kind == fakeup.KindRate429 || len(s.Cooldowns) > 0
	for _, st := range s.Steps {
		rate = rate || st.Kind == "set" && (st.Mode.Kind == fakeup.KindRate429 || st.Mode.P429 > 0)
	}
	ex["cooldown_once_per_batch"] = rate
	ex["experiment_stalled"] = len(s.Stalled) > 0
	ex["shutdown_drain"] = s.StopUnderLoad
	ex["scripted_faults"] = len(s.Steps) > 0 || len(s.Inventory) > 0 || len(s.KillWitnesses) > 0
	for _, n := range s.Inapplicable {
		ex[n] = false
	}
	return ex
}

func adapterFor(ingress string) string {
	switch ingress {
	case load.IngressMessages:
		return "anthropic"
	case load.IngressResponses:
		return "codex"
	}
	return "openai-compat"
}

func pool(prefix string, n int, ingress, model string, conc, rpm int) []gateway.Account {
	out := make([]gateway.Account, n)
	for i := range out {
		out[i] = gateway.Account{ID: fmt.Sprintf("%s%d", prefix, i+1), Adapter: adapterFor(ingress), Models: []string{model}, MaxConcurrency: conc, MaxRPM: rpm}
	}
	return out
}

func ids(accts []gateway.Account) []string {
	out := make([]string, len(accts))
	for i, a := range accts {
		out[i] = a.ID
	}
	return out
}

func (s Scenario) Modes() map[string][]check.ModeStep {
	base := fakeup.Base(s.Upstream)
	out := map[string][]check.ModeStep{}
	for _, a := range s.Accounts {
		line := []check.ModeStep{{Mode: base}}
		for _, st := range s.Steps {
			if !slices.Contains(st.Accounts, a.ID) {
				continue
			}
			m := base
			switch st.Kind {
			case "set":
				m = fakeup.Effective(base, st.Mode)
			case "kill":
				m = fakeup.Effective(base, fakeup.Mode{Kind: fakeup.KindDead})
			}
			line = append(line, check.ModeStep{At: st.At, Mode: m})
		}
		out[a.ID] = line
	}
	return out
}

func Names() []string {
	return []string{"demo", "smoke", "controls", "rpm-continuation", "stall", "stall-short", "held", "tier"}
}

func Get(name, ingress string, agents int, duration time.Duration, mode string) (Scenario, error) {
	switch name {
	case "demo":
		return Demo(ingress), nil
	case "smoke":
		return Smoke(ingress), nil
	case "controls":
		return Controls(ingress), nil
	case "rpm-continuation":
		return RPMContinuation(), nil
	case "stall":
		return Stall(ingress), nil
	case "stall-short":
		return StallShort(ingress), nil
	case "held":
		return Held(ingress, agents), nil
	case "tier":
		return Tier(ingress, agents, duration, mode), nil
	}
	return Scenario{}, fmt.Errorf("unknown scene %q (known: %v)", name, Names())
}

func Demo(ingress string) Scenario {
	accts := pool("a", 8, ingress, poolModel, 6, 0)
	return Scenario{
		Name: "demo", Title: "Two jobs share one pool of eight accounts; one rate-limits, one cuts streams, three die", Ingress: ingress,
		Duration: 90 * time.Second, Seed: 20261225,
		Upstream: fakeup.Mode{TTFT: 400 * time.Millisecond, Gap: 60 * time.Millisecond, Chunks: 20, P5xx: 0.01},
		Accounts: accts,
		Models:   []gateway.Model{{Name: poolModel, Strategy: "weighted"}},
		Policies: []gateway.Policy{{Name: demoPolicy, Base: "experiment", Stall: "60s"}},
		Projects: []gateway.Project{{Name: "eval", Policy: demoPolicy, MaxConcurrency: 8}, {Name: "agents"}},
		Jobs: []load.Job{
			{Name: "eval", Ingress: ingress, Project: "eval", Model: poolModel, Agents: 24, ThinkMin: 500 * time.Millisecond, ThinkMax: 2 * time.Second, Until: 75 * time.Second},
			{Name: "agents", Ingress: ingress, Project: "agents", Model: poolModel, Agents: 12, ThinkMin: 2 * time.Second, ThinkMax: 5 * time.Second, Until: 75 * time.Second},
		},
		Steps: []Step{
			{At: 15 * time.Second, Kind: "set", Accounts: []string{"a1"}, Mode: fakeup.Mode{Kind: fakeup.KindRate429, RetryAfter: 15}, Note: "a1 answers every request with 429 (Retry-After 15)"},
			{At: 30 * time.Second, Kind: "set", Accounts: []string{"a2"}, Mode: fakeup.Mode{Kind: fakeup.KindDropBefore}, Note: "a2 cuts every stream before the first token"},
			{At: 45 * time.Second, Kind: "kill", Accounts: []string{"a6", "a7", "a8"}, Note: "a6, a7 and a8 die: streams in flight are cut, every later request gets 401"},
			{At: 60 * time.Second, Kind: "reset", Accounts: []string{"a1", "a2"}, Note: "a1 and a2 recover"},
		},
		ShutdownWait: "2m", Params: check.DefaultParams(),
		Degraded: []check.Degraded{
			{Accounts: []string{"a1"}, From: 15 * time.Second, Until: 60 * time.Second, Transition: "cooldown", Reason: "rate_limit"},
			{Accounts: []string{"a2"}, From: 30 * time.Second, Until: 60 * time.Second, Transition: "breaker_opened"},
			{Accounts: []string{"a6", "a7", "a8"}, From: 45 * time.Second, Until: 75 * time.Second, Transition: "cooldown", Reason: "source_dead"},
		},
		Cooldowns:   []check.CooldownExpect{{Account: "a1", Rests: []time.Duration{time.Minute}}},
		ErrorShapes: []string{"stream"},
		Inventory:   []string{"429", "5xx", "drop", "401"},
		Measure:     true,
	}
}

func Smoke(ingress string) Scenario {
	accts := pool("s", 8, ingress, poolModel, 4, 30)
	return Scenario{
		Name: "smoke", Title: "Fifty agents, account limits on, two projects with caps, one with an account list, stop under load", Ingress: ingress,
		Duration: 3 * time.Minute, Seed: 7,
		Upstream: fakeup.Mode{TTFT: 500 * time.Millisecond, Gap: 50 * time.Millisecond, Chunks: 30, P429: 0.005, P5xx: 0.005},
		Accounts: accts,
		Models:   []gateway.Model{{Name: poolModel, Strategy: "weighted"}},
		Policies: []gateway.Policy{{Name: demoPolicy, Base: "experiment", Stall: "60s"}},
		Projects: []gateway.Project{
			{Name: "team", Policy: demoPolicy, MaxConcurrency: 20},
			{Name: "eval", Policy: demoPolicy, MaxConcurrency: 10, Accounts: ids(accts[:4])},
		},
		Jobs: []load.Job{
			{Name: "team", Ingress: ingress, Project: "team", Model: poolModel, Agents: 30, ThinkMin: 2 * time.Second, ThinkMax: 8 * time.Second, Until: 3 * time.Minute},
			{Name: "eval", Ingress: ingress, Project: "eval", Model: poolModel, Agents: 15, ThinkMin: time.Second, ThinkMax: 4 * time.Second, Until: 3 * time.Minute},
			{Name: "deadline", Ingress: ingress, Project: "eval", Model: poolModel, Deadline: "8", Agents: 5, ThinkMin: time.Second, ThinkMax: 3 * time.Second, Until: 3 * time.Minute},
		},
		StopUnderLoad: true, ShutdownWait: "2m", Params: check.DefaultParams(),
		DeadlineStages: []string{"project", "admission", "rpm"},
		ErrorShapes:    []string{"http"},
		Measure:        true,
	}
}

func account(id, ingress, model string, priority, weight, conc int) gateway.Account {
	return gateway.Account{ID: id, Adapter: adapterFor(ingress), Models: []string{model}, Priority: priority, Weight: weight, MaxConcurrency: conc}
}

func single(name, ingress, project, model, session string, from time.Duration) load.Job {
	return load.Job{Name: name, Ingress: ingress, Project: project, Model: model, Session: session, Agents: 1, Calls: 1, Burst: true, From: from, Until: from + 20*time.Second}
}

func serial(name, ingress, project, model string, from time.Duration) load.Job {
	return load.Job{Name: name, Ingress: ingress, Project: project, Model: model, Agents: 1, Calls: 6, Burst: true, ThinkMin: 300 * time.Millisecond, ThinkMax: 300 * time.Millisecond, From: from, Until: from + 20*time.Second}
}

func Controls(ingress string) Scenario {
	accts := []gateway.Account{
		account("f1", ingress, "m-full", 3, 0, 1), account("f0", ingress, "m-full", 2, 0, 0), account("f2", ingress, "m-full", 1, 0, 0),
		account("g2", ingress, "m-sess", 2, 0, 1), account("g1", ingress, "m-sess", 1, 0, 0),
		account("w1", ingress, "m-w", 0, 3, 0), account("w2", ingress, "m-w", 0, 1, 0), account("w3", ingress, "m-w", 0, 2, 0),
		account("v2", ingress, "m-wp", 0, 1, 0), account("v3", ingress, "m-wp", 0, 2, 0),
		account("p1", ingress, "m-cap", 0, 0, 1),
		account("q1", ingress, "m-cohort", 0, 0, 0), account("q2", ingress, "m-cohort", 0, 0, 0),
		account("d1", ingress, "m-err", 0, 0, 0), account("e1", ingress, "m-late", 0, 0, 0),
		account("k1", ingress, "m-kill", 0, 0, 0), account("k2", ingress, "m-kill-b", 2, 0, 0), account("k3", ingress, "m-kill-b", 1, 0, 0),
	}
	cohort := load.Job{Name: "cohort", Ingress: ingress, Project: "cohort", Model: "m-cohort", Agents: 9, Calls: 2, Burst: true, ThinkMin: 200 * time.Millisecond, ThinkMax: 200 * time.Millisecond, From: time.Second, Until: 20 * time.Second}
	late := single("late", ingress, "late", "m-late", "", 2*time.Second)
	late.Deadline = "20"
	return Scenario{
		Name: "controls", Title: "Deterministic witnesses: a held project cap, a saturated experiment cohort, three account-list paths, both error shapes and accounts killed before and after content", Ingress: ingress,
		Duration: 35 * time.Second, Seed: 13,
		Upstream: fakeup.Mode{TTFT: 300 * time.Millisecond, Gap: 50 * time.Millisecond, Chunks: 10},
		Accounts: accts,
		Models: []gateway.Model{
			{Name: "m-full", Strategy: "ordered"},
			{Name: "m-sess", Strategy: "ordered", Affinity: "session"},
			{Name: "m-w", Strategy: "weighted", Affinity: "off"},
			{Name: "m-wp", Strategy: "weighted", Affinity: "off"},
			{Name: "m-kill-b", Strategy: "ordered"},
		},
		Policies: []gateway.Policy{{Name: demoPolicy, Base: "experiment", Stall: "60s"}},
		Projects: []gateway.Project{
			{Name: "capped", Policy: demoPolicy, MaxConcurrency: 2, Accounts: []string{"p1"}},
			{Name: "cohort", Policy: demoPolicy, MaxConcurrency: 3, Accounts: []string{"q1", "q2"}},
			{Name: "scope", Accounts: []string{"f1", "f2", "g2", "w2", "w3"}},
			{Name: "open"},
			{Name: "dead", Accounts: []string{"d1"}},
			{Name: "late", Accounts: []string{"e1"}},
			{Name: "killed", Accounts: []string{"k1"}},
			{Name: "killed-b", Accounts: []string{"k2", "k3"}},
		},
		Jobs: []load.Job{
			single("cap-holder", ingress, "capped", "m-cap", "", time.Second),
			single("cap-pending", ingress, "capped", "m-cap", "", 2*time.Second),
			single("cap-waiter", ingress, "capped", "m-cap", "", 3*time.Second),
			cohort,
			single("full-holder", ingress, "open", "m-full", "", time.Second),
			single("full-control", ingress, "open", "m-full", "", 3*time.Second),
			single("full-probe", ingress, "scope", "m-full", "", 4*time.Second),
			single("sess-holder", ingress, "open", "m-sess", "hold-g", 11*time.Second),
			single("sess-establish", ingress, "open", "m-sess", "shared-s", 12*time.Second),
			single("sess-control", ingress, "open", "m-sess", "shared-s", 19*time.Second),
			single("sess-fresh", ingress, "open", "m-sess", "fresh-s", 20*time.Second),
			single("sess-probe", ingress, "scope", "m-sess", "shared-s", 21*time.Second),
			serial("w-probe", ingress, "scope", "m-w", 25*time.Second),
			serial("w-pair", ingress, "open", "m-wp", 25*time.Second),
			serial("w-control", ingress, "open", "m-w", 25*time.Second),
			single("dead", ingress, "dead", "m-err", "", 2*time.Second),
			late,
			single("kill-after", ingress, "killed", "m-kill", "", time.Second),
			single("kill-before", ingress, "killed-b", "m-kill-b", "", time.Second),
		},
		Steps: []Step{
			{At: 0, Kind: "set", Accounts: []string{"p1"}, Mode: fakeup.Mode{TTFT: 6 * time.Second}, Note: "p1, the only account of project capped, takes 6 s to its first token"},
			{At: 0, Kind: "set", Accounts: []string{"f1"}, Mode: fakeup.Mode{TTFT: 7 * time.Second}, Note: "f1, first in order for m-full, takes 7 s so the holder keeps it full"},
			{At: 0, Kind: "kill", Accounts: []string{"d1"}, Note: "d1 is dead: an HTTP error before any content"},
			{At: 0, Kind: "set", Accounts: []string{"e1"}, Mode: fakeup.Mode{Kind: fakeup.KindHang}, Note: "e1 never answers: the 20 s deadline ends the held stream with an in-stream error"},
			{At: 0, Kind: "set", Accounts: []string{"k1"}, Mode: fakeup.Mode{TTFT: 300 * time.Millisecond, Gap: 200 * time.Millisecond, Chunks: 30}, Note: "k1 streams slowly: 30 tokens 200 ms apart"},
			{At: 0, Kind: "set", Accounts: []string{"k2"}, Mode: fakeup.Mode{TTFT: 8 * time.Second}, Note: "k2, first in order for m-kill-b, takes 8 s to its first token"},
			{At: 4 * time.Second, Kind: "kill", Accounts: []string{"k1", "k2"}, Note: "k1 dies in the middle of its stream and k2 dies before its first token"},
			{At: 9 * time.Second, Kind: "reset", Accounts: []string{"f1"}, Note: "f1 answers at normal speed again"},
			{At: 10 * time.Second, Kind: "set", Accounts: []string{"g2"}, Mode: fakeup.Mode{TTFT: 6 * time.Second}, Note: "g2, first in order for m-sess, takes 6 s so the holder keeps it full"},
			{At: 17500 * time.Millisecond, Kind: "reset", Accounts: []string{"g2"}, Note: "g2 answers at normal speed again"},
		},
		ShutdownWait: "1m", Params: check.DefaultParams(),
		Witnesses: []check.Witness{
			{Path: "full_gives_way", Job: "full-holder", Want: []string{"f1"}},
			{Path: "full_gives_way", Job: "full-control", Want: []string{"f0"}, Holder: "full-holder"},
			{Path: "full_gives_way", Job: "full-probe", Want: []string{"f2"}, Holder: "full-holder"},
			{Path: "session_affinity", Job: "sess-establish", Want: []string{"g1"}, Holder: "sess-holder"},
			{Path: "session_affinity", Job: "sess-control", Want: []string{"g1"}, SameSession: "sess-establish"},
			{Path: "session_affinity", Job: "sess-fresh", Want: []string{"g2"}, OtherSession: "sess-establish"},
			{Path: "session_affinity", Job: "sess-probe", Want: []string{"g2"}, SameSession: "sess-establish"},
			{Path: "weighted_exclusion", Job: "w-probe", Pair: "w-pair", Map: map[string]string{"w2": "v2", "w3": "v3"}},
			{Path: "weighted_exclusion", Job: "w-control", Has: "w1"},
		},
		ProjectWitnesses: []check.ProjectWitness{{Project: "capped", Holder: "cap-holder", Pending: "cap-pending", Waiter: "cap-waiter"}},
		KillWitnesses:    []check.KillWitness{{Job: "kill-after", Phase: check.PhaseAfter}, {Job: "kill-before", Phase: check.PhaseBefore, Want: []string{"k3"}}},
		Inventory:        []string{"401", "kill"},
		Cohorts:          []string{"cohort"},
		ErrorShapes:      []string{"http", "stream"},
	}
}

func RPMContinuation() Scenario {
	return Scenario{
		Name: "rpm-continuation", Title: "One Chat call on a translated path whose stream breaks twice, against an account with max_rpm 2", Ingress: load.IngressChat,
		Duration: 40 * time.Second, Seed: 3,
		Upstream:     fakeup.Mode{TTFT: 200 * time.Millisecond, Gap: 50 * time.Millisecond, Chunks: 10},
		Accounts:     []gateway.Account{{ID: "c1", Adapter: "anthropic", Models: []string{translatedModel}, MaxConcurrency: 1, MaxRPM: 2}},
		Jobs:         []load.Job{{Name: "one", Ingress: load.IngressChat, Model: translatedModel, Agents: 1, Calls: 1, Burst: true, From: time.Second, Until: 30 * time.Second}},
		Steps:        []Step{{At: 0, Kind: "set", Accounts: []string{"c1"}, Mode: fakeup.Mode{Kind: fakeup.KindDropMid}, Note: "c1 breaks every stream half way"}},
		ShutdownWait: "1m", Params: check.DefaultParams(), Inventory: []string{"drop"},
		Inapplicable: []string{"healthy_success"},
		Expect:       map[string]string{"account_rpm_upstream": check.Fail},
		Reproduce:    map[string]string{"account_rpm_upstream": "rpm-continuation"},
	}
}

func Stall(ingress string) Scenario {
	scoped := pool("x", 2, ingress, poolModel, 0, 0)
	free := pool("y", 2, ingress, poolModel, 0, 0)
	return Scenario{
		Name: "stall", Title: "A project whose listed accounts keep answering 429 stalls at the end of its 150 s window while another project keeps succeeding", Ingress: ingress,
		Duration: 3 * time.Minute, Seed: 11,
		Upstream: fakeup.Mode{TTFT: 300 * time.Millisecond, Gap: 50 * time.Millisecond, Chunks: 10},
		Accounts: append(scoped, free...),
		Policies: []gateway.Policy{{Name: "short-stall", Base: "experiment", Stall: "150s"}},
		Projects: []gateway.Project{
			{Name: "scoped", Policy: "short-stall", Accounts: ids(scoped)},
			{Name: "free", Policy: "short-stall", Accounts: ids(free)},
			{Name: "bounded", Policy: "short-stall", Deadline: "90s", Accounts: ids(scoped)},
		},
		Jobs: []load.Job{
			{Name: "scoped", Ingress: ingress, Project: "scoped", Model: poolModel, Agents: 3, Calls: 1, Burst: true, From: 3 * time.Second, Until: 10 * time.Second},
			{Name: "free", Ingress: ingress, Project: "free", Model: poolModel, Agents: 6, ThinkMin: time.Second, ThinkMax: 3 * time.Second, Until: 160 * time.Second},
			{Name: "bounded", Ingress: ingress, Project: "bounded", Model: poolModel, Agents: 1, Calls: 1, Burst: true, From: 5 * time.Second, Until: 10 * time.Second},
		},
		Steps:        []Step{{At: 0, Kind: "set", Accounts: ids(scoped), Mode: fakeup.Mode{Kind: fakeup.KindRate429}, Note: "both accounts of project scoped answer every request with 429 from the start"}},
		ShutdownWait: "1m", Params: check.DefaultParams(), Stalled: []string{"scoped"},
		Allow:          []check.Allowance{{Project: "scoped", Job: "scoped", Code: "stalled"}},
		Cooldowns:      []check.CooldownExpect{{Account: "x1", Rests: []time.Duration{time.Minute, 2 * time.Minute}}, {Account: "x2", Rests: []time.Duration{time.Minute, 2 * time.Minute}}},
		MultiBatch:     true,
		DeadlineStages: []string{"round"},
		ErrorShapes:    []string{"stream"},
		Inventory:      []string{"429"},
	}
}

func StallShort(ingress string) Scenario {
	scoped := pool("x", 2, ingress, poolModel, 0, 0)
	free := pool("y", 2, ingress, poolModel, 0, 0)
	return Scenario{
		Name: "stall-short", Title: "A stall window shorter than the cooldown of dead accounts: calls of the stuck project end at once instead of stalling", Ingress: ingress,
		Duration: 75 * time.Second, Seed: 11,
		Upstream: fakeup.Mode{TTFT: 300 * time.Millisecond, Gap: 50 * time.Millisecond, Chunks: 10},
		Accounts: append(scoped, free...),
		Policies: []gateway.Policy{{Name: "short-stall", Base: "experiment", Stall: "30s"}},
		Projects: []gateway.Project{{Name: "scoped", Policy: "short-stall", Accounts: ids(scoped)}, {Name: "free", Policy: "short-stall", Accounts: ids(free)}},
		Jobs: []load.Job{
			{Name: "scoped", Ingress: ingress, Project: "scoped", Model: poolModel, Agents: 3, Calls: 1, Burst: true, From: 3 * time.Second, Until: 10 * time.Second},
			{Name: "free", Ingress: ingress, Project: "free", Model: poolModel, Agents: 6, ThinkMin: time.Second, ThinkMax: 3 * time.Second, Until: 50 * time.Second},
		},
		Steps:        []Step{{At: 0, Kind: "kill", Accounts: ids(scoped), Note: "both accounts of project scoped are dead from the start (30 min rest, longer than the 30 s window)"}},
		ShutdownWait: "1m", Params: check.DefaultParams(), Stalled: []string{"scoped"},
		Allow:       []check.Allowance{{Project: "scoped", Job: "scoped", Code: "no_sources"}},
		ErrorShapes: []string{"http"},
		Inventory:   []string{"401"},
		Expect:      map[string]string{"experiment_stalled": check.Fail},
		Reproduce:   map[string]string{"experiment_stalled": "stall-short"},
	}
}

func Tier(ingress string, agents int, duration time.Duration, mode string) Scenario {
	if agents <= 0 {
		agents = 50
	}
	if duration <= 0 {
		duration = time.Hour
	}
	if mode == "" {
		mode = "open"
	}
	conc, rpm := 0, 0
	if mode != "open" {
		active := float64(agents) * 2.5 / (2.5 + 17.5)
		conc = max(1, int(active*0.8/16+0.5))
		rpm = max(2, int(float64(agents)*60/20*0.8/16+0.5))
	}
	accts := pool("t", 16, ingress, poolModel, conc, rpm)
	sc := Scenario{
		Name: fmt.Sprintf("tier-%d-%s", agents, mode), Ingress: ingress,
		Duration: duration, Seed: uint64(agents),
		Upstream:      fakeup.Mode{TTFT: 800 * time.Millisecond, Gap: 50 * time.Millisecond, Chunks: 34, P429: 0.005, P5xx: 0.002, PDrop: 0.001},
		Accounts:      accts,
		Models:        []gateway.Model{{Name: poolModel, Strategy: "weighted"}},
		Policies:      []gateway.Policy{{Name: demoPolicy, Base: "experiment", Stall: "30m"}},
		StopUnderLoad: true, ShutdownWait: "15m", Params: check.DefaultParams(), Measure: true,
	}
	job := func(name, project string, n int) load.Job {
		return load.Job{Name: name, Ingress: ingress, Project: project, Model: poolModel, Agents: n, ThinkMin: 5 * time.Second, ThinkMax: 30 * time.Second, Until: duration}
	}
	switch mode {
	case "multi":
		half := agents / 2
		stuck := pool("k", 2, ingress, poolModel, conc, rpm)
		sc.Accounts = append(sc.Accounts, stuck...)
		sc.Title = fmt.Sprintf("%d agents for %s in two jobs that share sixteen limited accounts t1-t16, each job under its own project cap, and a third project whose only two accounts are dead", agents, duration)
		sc.Projects = []gateway.Project{
			{Name: "job-a", Policy: demoPolicy, MaxConcurrency: max(2, agents/10), Accounts: ids(accts)},
			{Name: "job-b", Policy: demoPolicy, MaxConcurrency: max(2, agents/20), Accounts: ids(accts)},
			{Name: "stuck", Policy: demoPolicy, Accounts: ids(stuck)},
		}
		stuckJob := job("stuck", "stuck", 2)
		stuckJob.Until = max(time.Minute, duration-31*time.Minute)
		sc.Jobs = []load.Job{job("job-a", "job-a", agents-half), job("job-b", "job-b", half), stuckJob}
		sc.Steps = []Step{{At: 0, Kind: "kill", Accounts: ids(stuck), Note: "k1 and k2, the only accounts of project stuck, are dead from the start"}}
		sc.Stalled = []string{"stuck"}
		sc.Allow = []check.Allowance{{Project: "stuck", Job: "stuck", Code: "stalled"}}
	default:
		sc.Title = fmt.Sprintf("%d agents for %s on sixteen accounts, account limits %s", agents, duration, map[bool]string{true: "on (max_concurrency and max_rpm)", false: "off"}[mode == "limits"])
		sc.Projects = []gateway.Project{{Name: "agents", Policy: demoPolicy}}
		sc.Jobs = []load.Job{job("agents", "agents", agents)}
	}
	return sc
}

func Held(ingress string, agents int) Scenario {
	if agents <= 0 {
		agents = 200
	}
	return Scenario{
		Name: fmt.Sprintf("held-%d", agents), Title: fmt.Sprintf("%d streams held before their first token for 45 s, to measure memory per held stream and the keepalive cadence", agents), Ingress: ingress,
		Duration: 70 * time.Second, Seed: 5,
		Upstream:     fakeup.Mode{TTFT: 45 * time.Second, Gap: 20 * time.Millisecond, Chunks: 10},
		Accounts:     pool("h", 4, ingress, poolModel, 0, 0),
		Jobs:         []load.Job{{Name: "held", Ingress: ingress, Model: poolModel, Agents: agents, Calls: 1, Burst: true, From: 5 * time.Second, Until: 10 * time.Second}},
		ShutdownWait: "2m", Params: check.DefaultParams(),
		HeldJobs: []string{"held"},
		Measure:  true,
	}
}

func (s Scenario) Input() check.Input {
	in := check.Input{Params: s.Params, Allow: s.Allow, Degraded: s.Degraded, Cooldowns: s.Cooldowns, MultiBatch: s.MultiBatch, Witnesses: s.Witnesses, ProjectWitnesses: s.ProjectWitnesses, KillWitnesses: s.KillWitnesses, Inventory: s.Inventory, Cohorts: s.Cohorts, DeadlineStages: s.DeadlineStages, HeldJobs: s.HeldJobs, ErrorShapes: s.ErrorShapes, ExperimentPolicies: s.ExperimentPolicies(), StopUnderLoad: s.StopUnderLoad, PlannedLoad: s.Duration}
	in.ShutdownLimit, _ = time.ParseDuration(s.ShutdownWait)
	for _, st := range s.Steps {
		in.Steps = append(in.Steps, check.Step{At: st.At, Kind: st.EventKind(), Accounts: st.Accounts})
	}
	in.Seed, in.Modes = s.Seed, s.Modes()
	for _, a := range s.Accounts {
		in.Accounts = append(in.Accounts, check.AccountLimit{ID: a.ID, Adapter: a.Adapter, MaxConcurrency: a.MaxConcurrency, MaxRPM: a.MaxRPM})
	}
	policies := map[string]gateway.Policy{}
	for _, p := range s.Policies {
		policies[p.Name] = p
	}
	for _, p := range s.Projects {
		pl := check.ProjectLimit{Name: p.Name, MaxConcurrency: p.MaxConcurrency, Accounts: p.Accounts}
		if pol, ok := policies[p.Policy]; ok && pol.Base == "experiment" || p.Policy == "experiment" {
			pl.Experiment = true
			pl.Stall, _ = time.ParseDuration(pol.Stall)
		}
		if p.Deadline != "" {
			pl.Deadline, _ = time.ParseDuration(p.Deadline)
		}
		pl.ExpectStalled = slices.Contains(s.Stalled, p.Name)
		in.Projects = append(in.Projects, pl)
	}
	for _, j := range s.Jobs {
		in.Jobs = append(in.Jobs, check.JobSpec{Name: j.Name, Ingress: j.Ingress, Project: j.Project, Model: j.Model, Policy: s.effectivePolicy(j), Session: j.Session, Agents: j.Agents, Calls: j.Calls, From: j.From, Until: j.Until})
	}
	return in
}

func Canonical(s Scenario) ([]byte, error) {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode scene %s: %w", s.Name, err)
	}
	return append(b, '\n'), nil
}

func Rebuild(stored Scenario) (Scenario, error) {
	name, ingress := stored.Name, stored.Ingress
	if !slices.Contains([]string{load.IngressChat, load.IngressMessages, load.IngressResponses}, ingress) {
		return Scenario{}, fmt.Errorf("scene %q: unknown ingress %q", name, ingress)
	}
	switch {
	case strings.HasPrefix(name, "held-"):
		n, err := strconv.Atoi(strings.TrimPrefix(name, "held-"))
		if err != nil || n <= 0 || strconv.Itoa(n) != strings.TrimPrefix(name, "held-") {
			return Scenario{}, fmt.Errorf("scene %q: not a held cohort size", name)
		}
		return Held(ingress, n), nil
	case strings.HasPrefix(name, "tier-"):
		parts := strings.Split(name, "-")
		if len(parts) != 3 {
			return Scenario{}, fmt.Errorf("scene %q: want tier-AGENTS-MODE", name)
		}
		n, err := strconv.Atoi(parts[1])
		if err != nil || n <= 0 || strconv.Itoa(n) != parts[1] || !slices.Contains([]string{"open", "limits", "multi"}, parts[2]) {
			return Scenario{}, fmt.Errorf("scene %q: want tier-AGENTS-MODE", name)
		}
		return Tier(ingress, n, stored.Duration, parts[2]), nil
	case name == "held" || name == "tier":
		return Scenario{}, fmt.Errorf("scene %q: a recorded scene carries its size", name)
	}
	return Get(name, ingress, 0, 0, "")
}
