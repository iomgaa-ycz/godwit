package report

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/tools/verify/internal/check"
	"github.com/iomgaa-ycz/godwit/tools/verify/internal/record"
)

type Meta struct {
	RunID          string        `json:"run_id"`
	Scene          string        `json:"scene"`
	Title          string        `json:"title"`
	Ingress        string        `json:"ingress"`
	Label          string        `json:"godwit_label"`
	Binary         string        `json:"godwit_binary"`
	BinarySHA256   string        `json:"godwit_sha256"`
	Version        string        `json:"godwit_version"`
	Harness        string        `json:"harness_go"`
	CheckerVersion string        `json:"checker_version"`
	CPU            string        `json:"cpu"`
	Cores          int           `json:"cores"`
	MemKiB         int64         `json:"mem_kib"`
	Kernel         string        `json:"kernel"`
	GatewayCPUs    string        `json:"gateway_cpus"`
	Isolation      string        `json:"isolation"`
	Seed           uint64        `json:"seed"`
	ProcessStarted time.Time     `json:"process_started"`
	Ready          time.Time     `json:"ready"`
	Started        time.Time     `json:"load_started"`
	PlannedLoad    time.Duration `json:"planned_load"`
	ActualLoad     time.Duration `json:"actual_load"`
	CutoffNS       int64         `json:"cutoff_ns"`
	LastCompletion int64         `json:"last_completion_ns"`
	ExitNS         int64         `json:"exit_ns"`
	ClockTicks     int           `json:"clock_ticks"`
}

type Verdict struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Expected   string `json:"expected"`
	Accepted   bool   `json:"accepted"`
	Reproduced string `json:"reproduced,omitempty"`
	Detail     string `json:"detail"`
}

func isInfo(name string) bool { return slices.Contains(check.Infos, name) }

var Exemptions = map[string]map[string]string{"rpm-continuation": {"account_rpm_upstream": "rpm-continuation"}, "stall-short": {"experiment_stalled": "stall-short"}}

var Overrides = map[string][]string{"rpm-continuation": {"healthy_success"}}

func Validate(scene string, expect, reproduce map[string]string, inapplicable []string) error {
	allowed := Exemptions[scene]
	for _, name := range slices.Sorted(maps.Keys(expect)) {
		switch want := expect[name]; {
		case !slices.Contains(check.Judges, name):
			return fmt.Errorf("expectation for unknown check %q", name)
		case want != check.Fail || allowed[name] == "":
			return fmt.Errorf("scene %s may not expect %q for %s (allowed: %v)", scene, want, name, allowed)
		case reproduce[name] != allowed[name]:
			return fmt.Errorf("%s in scene %s needs reproduction %s, got %q", name, scene, allowed[name], reproduce[name])
		}
	}
	for _, name := range slices.Sorted(maps.Keys(reproduce)) {
		if expect[name] != check.Fail || check.ReproducibleChecks[reproduce[name]] != name {
			return fmt.Errorf("reproduction %q for %s without its expected failure", reproduce[name], name)
		}
	}
	seen := map[string]bool{}
	for _, n := range inapplicable {
		if seen[n] || !slices.Contains(Overrides[scene], n) {
			return fmt.Errorf("scene %s may not declare %s inapplicable (allowed once each: %v)", scene, n, Overrides[scene])
		}
		seen[n] = true
	}
	return nil
}

func Judge(results []check.Result, expect map[string]string, exercised map[string]bool, repro map[string]check.Reproduction) ([]Verdict, bool) {
	all := true
	var out []Verdict
	seen := map[string]int{}
	for _, r := range results {
		seen[r.Name]++
		known := slices.Contains(check.Judges, r.Name) || isInfo(r.Name)
		want := check.Pass
		if e, ok := expect[r.Name]; ok {
			want = e
		}
		info := isInfo(r.Name)
		if info {
			want = check.Info
		}
		detail := r.Detail
		ok := info && r.Status == check.Info || !info && (want == check.Pass && (r.Status == check.Pass || r.Status == check.Skip && !exercised[r.Name]) ||
			want == check.Fail && exercised[r.Name] && r.Status == check.Fail)
		v := Verdict{Name: r.Name, Status: r.Status, Expected: want}
		if want == check.Fail {
			rp, has := repro[r.Name]
			switch {
			case !has || !rp.Held:
				ok = false
				detail = fmt.Sprintf("the reproduction predicate %s does not hold: %s; %s", rp.ID, rp.Detail, detail)
			case ok:
				v.Reproduced = rp.ID
				detail = fmt.Sprintf("%s (%s): %s; raw result: %s", check.ExpectedDeviation, rp.ID, rp.Detail, detail)
			}
		}
		if r.Status == check.Skip && exercised[r.Name] {
			detail += "; the scene sets this check up, so the run had to produce evidence for it"
		}
		switch {
		case !known:
			ok, detail = false, "unknown check name; "+detail
		case seen[r.Name] > 1:
			ok, detail = false, "duplicate result row; "+detail
		}
		v.Accepted, v.Detail = ok, detail
		all = all && ok
		out = append(out, v)
	}
	for _, n := range append(slices.Clone(check.Judges), check.Infos...) {
		if seen[n] == 0 {
			all = false
			out = append(out, Verdict{Name: n, Status: "missing", Expected: "a row", Detail: "the checker produced no row for this registered name"})
		}
	}
	return out, all
}

func Reproduced(verdicts []Verdict) []string {
	var out []string
	for _, v := range verdicts {
		if v.Reproduced != "" {
			out = append(out, v.Reproduced)
		}
	}
	return out
}

func Headline(verdicts []Verdict, ok bool) string {
	if !ok {
		return "SOME ASSERTIONS DO NOT HOLD"
	}
	if r := Reproduced(verdicts); len(r) > 0 {
		return fmt.Sprintf("ALL ASSERTIONS HOLD · %s (%s): a reproduction gives no credit toward compliance", check.ExpectedDeviation, strings.Join(r, ", "))
	}
	return "ALL ASSERTIONS HOLD"
}

func split(s []record.Sample, cutoff int64) ([]record.Sample, []record.Sample) {
	i := 0
	for i < len(s) && s[i].TNS <= cutoff {
		i++
	}
	return s[:i], s[i:]
}

func Measurements(samples []record.Sample, results []check.Result, required bool, m Meta) []string {
	if !required {
		return nil
	}
	var out []string
	if m.ClockTicks <= 0 {
		out = append(out, fmt.Sprintf("clock tick rate %d is not usable", m.ClockTicks))
	}
	for i, x := range samples {
		if x.TNS < 0 || x.RSSKiB <= 0 || i > 0 && (x.TNS <= samples[i-1].TNS || x.UTimeTicks+x.STimeTicks < samples[i-1].UTimeTicks+samples[i-1].STimeTicks) {
			out = append(out, fmt.Sprintf("process sample %d is out of order or not usable", i+1))
			break
		}
	}
	load, _ := split(samples, m.CutoffNS)
	if len(load) < 2 {
		out = append(out, fmt.Sprintf("%d process sample(s) inside the load interval, need at least 2", len(load)))
	} else if cover := float64(load[len(load)-1].TNS-load[0].TNS) / float64(m.CutoffNS); cover < 0.9 {
		out = append(out, fmt.Sprintf("process samples cover %.0f%% of the load interval, need 90%%", cover*100))
	}
	for _, r := range results {
		if r.Name != "gateway_overhead_ms" {
			continue
		}
		q, _ := r.Values["first_content/steady"].(map[string]any)
		if n, _ := q["n"].(int); n == 0 {
			out = append(out, "the planned overhead cohort (single-attempt calls without waits) is empty")
		}
	}
	return out
}

func Markdown(m Meta, events []record.Event, client []record.Client, up []record.Upstream, ledger []record.LedgerRecord, samples []record.Sample, results []check.Result, verdicts []Verdict, ok bool, missing []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", m.Title)
	fmt.Fprintf(&b, "scene `%s` · ingress `%s` · planned load %s, actual %s · seed %d · godwit `%s` (%s, sha256 %s) · checker %s\n\n", m.Scene, m.Ingress, m.PlannedLoad, m.ActualLoad.Round(time.Millisecond), m.Seed, m.Label, m.Version, short(m.BinarySHA256), m.CheckerVersion)
	fmt.Fprintf(&b, "machine: %s × %d cores · %d MiB · Linux %s · gateway CPUs `%s` · harness %s · %s · gateway ready %.2fs after launch\n\n", m.CPU, m.Cores, m.MemKiB/1024, m.Kernel, or(m.GatewayCPUs, "unpinned"), m.Harness, or(m.Isolation, "isolation not recorded"), m.Ready.Sub(m.ProcessStarted).Seconds())
	head := Headline(verdicts, ok)
	if len(missing) > 0 {
		head = "SOME ASSERTIONS DO NOT HOLD (measurement missing)"
	}
	fmt.Fprintf(&b, "**%s**\n\nTimes are seconds from the start of load.\n\n## What happened\n\n", head)
	for _, e := range events {
		fmt.Fprintf(&b, "- t=%5.1fs %s\n", float64(e.TNS)/1e9, e.Detail)
	}
	b.WriteString("\n## What the gateway did to accounts (ledger)\n\n")
	changes := 0
	for _, r := range ledger {
		if r.Kind != "account_change" || r.AccountChange == nil {
			continue
		}
		changes++
		c := r.AccountChange
		until := ""
		if !c.Until.IsZero() {
			until = fmt.Sprintf(" until t=%.1fs", c.Until.Sub(m.Started).Seconds())
		}
		fmt.Fprintf(&b, "- t=%5.1fs %s %s%s (%s)\n", r.At.Sub(m.Started).Seconds(), r.AccountID, c.Transition, until, or(c.Reason, c.Cause))
	}
	if changes == 0 {
		b.WriteString("- no account changed state\n")
	}
	b.WriteString("\n## What the agents saw\n\n| job | agents | calls | answered | failed | agents that saw a failure | failure codes |\n| --- | ---: | ---: | ---: | ---: | ---: | --- |\n")
	type agg struct {
		calls, done, failed int
		hurt, seen          map[int]bool
		codes               map[string]int
	}
	jobs := map[string]*agg{}
	for _, c := range client {
		a := jobs[c.Job]
		if a == nil {
			a = &agg{hurt: map[int]bool{}, codes: map[string]int{}, seen: map[int]bool{}}
			jobs[c.Job] = a
		}
		a.calls++
		a.seen[c.Agent] = true
		if c.Terminal == "done" {
			a.done++
			continue
		}
		a.failed++
		a.hurt[c.Agent] = true
		a.codes[or(c.ErrorCode, c.Terminal)]++
	}
	for _, n := range slices.Sorted(maps.Keys(jobs)) {
		a := jobs[n]
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d | %s |\n", n, len(a.seen), a.calls, a.done, a.failed, len(a.hurt), counts(a.codes))
	}
	b.WriteString("\n## What the fake upstream saw\n\n| account | requests | ok | 429 | 5xx | cut by a scripted drop | cut by an account kill | dead (401) | other |\n| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	ups := map[string]*faults{}
	for _, u := range up {
		f := ups[u.Account]
		if f == nil {
			f = &faults{}
			ups[u.Account] = f
		}
		f.add(u)
	}
	for _, n := range slices.Sorted(maps.Keys(ups)) {
		f := ups[n]
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d | %d | %d | %d |\n", or(n, "(unknown key)"), f.n, f.ok, f.r429, f.r5xx, f.cut, f.killed, f.dead, f.other)
	}
	b.WriteString("\n## Assertions\n\n| check | raw result | expected | accepted | detail |\n| --- | --- | --- | --- | --- |\n")
	for _, v := range verdicts {
		mark := v.Status
		if v.Reproduced != "" {
			mark = v.Status + " · " + check.ExpectedDeviation + " (" + v.Reproduced + ")"
		}
		acc := "yes"
		if !v.Accepted {
			acc, mark = "**no**", "**"+mark+"**"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", v.Name, mark, v.Expected, acc, strings.ReplaceAll(v.Detail, "|", "/"))
	}
	b.WriteString("\n## Measurements\n\n")
	fmt.Fprintf(&b, "Quantiles: %s; values rounded with math.Round(x*100)/100.\n\n", check.QuantileConvention)
	b.WriteString("| measurement (ms) | series | n | p50 | p90 | p99 | max |\n| --- | --- | ---: | ---: | ---: | ---: | ---: |\n")
	for _, r := range results {
		if r.Status != check.Info {
			continue
		}
		for _, k := range slices.Sorted(maps.Keys(r.Values)) {
			q, _ := r.Values[k].(map[string]any)
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n", r.Name, k, cell(q, "n"), cell(q, "p50"), cell(q, "p90"), cell(q, "p99"), cell(q, "max"))
		}
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "- gateway process: %s\n", processLine(samples, m))
	fmt.Fprintf(&b, "- timeline: load from 0 to the cutoff at %.3fs (planned %s), last completion %.3fs, gateway exit %.3fs\n", float64(m.CutoffNS)/1e9, m.PlannedLoad, float64(m.LastCompletion)/1e9, float64(m.ExitNS)/1e9)
	for _, x := range missing {
		fmt.Fprintf(&b, "- **MEASUREMENT MISSING**: %s\n", x)
	}
	b.WriteString("- goroutines: unavailable from outside the process at this version; pending a separate admin runtime-count task\n")
	b.WriteString("- requests per second: not reported by design\n")
	return b.String()
}

type faults struct{ n, ok, r429, r5xx, cut, killed, dead, other int }

func Timeline(m Meta, stop check.Shutdown, intents []record.Intent, client []record.Client, slack time.Duration, underLoad bool) []string {
	var out []string
	if m.ActualLoad != time.Duration(m.CutoffNS) || m.ActualLoad < m.PlannedLoad || m.ActualLoad > m.PlannedLoad+slack {
		out = append(out, fmt.Sprintf("timeline: timed load %s (cutoff %.3fs), planned %s: the cutoff must come within %s after the plan", m.ActualLoad, float64(m.CutoffNS)/1e9, m.PlannedLoad, slack))
	}
	var last int64
	for _, c := range client {
		last = max(last, c.EndNS)
	}
	for _, it := range intents {
		if it.AtNS >= m.CutoffNS {
			out = append(out, fmt.Sprintf("timeline: %s dispatched at %.3fs, after the cutoff", it.Marker, float64(it.AtNS)/1e9))
			break
		}
	}
	switch {
	case m.LastCompletion != last:
		out = append(out, fmt.Sprintf("timeline: last completion recorded at %.3fs, the client records end at %.3fs", float64(m.LastCompletion)/1e9, float64(last)/1e9))
	case stop.SignalNS < m.CutoffNS || !underLoad && stop.SignalNS < last:
		out = append(out, fmt.Sprintf("timeline: stop signal at %.3fs before the cutoff %.3fs or, without a stop under load, before the last completion %.3fs", float64(stop.SignalNS)/1e9, float64(m.CutoffNS)/1e9, float64(last)/1e9))
	case m.ExitNS < stop.SignalNS || time.Duration(m.ExitNS-stop.SignalNS-int64(stop.Drain)).Abs() > time.Millisecond:
		out = append(out, fmt.Sprintf("timeline: gateway exit at %.3fs does not follow the signal at %.3fs by the recorded drain %s", float64(m.ExitNS)/1e9, float64(stop.SignalNS)/1e9, stop.Drain))
	}
	return out
}

func (f *faults) add(u record.Upstream) {
	f.n++
	switch check.Class(&u) {
	case "kill":
		f.killed++
	case "drop":
		f.cut++
	case "ok":
		f.ok++
	case "429":
		f.r429++
	case "5xx":
		f.r5xx++
	case "401":
		f.dead++
	default:
		f.other++
	}
}

func cell(q map[string]any, k string) string {
	if v, ok := q[k]; ok {
		return fmt.Sprint(v)
	}
	return "-"
}

func processLine(all []record.Sample, m Meta) string {
	s, drain := split(all, m.CutoffNS)
	ticks := m.ClockTicks
	if len(s) < 2 || ticks <= 0 || m.CutoffNS <= 0 {
		return fmt.Sprintf("no usable samples (%d samples in the load interval, clock tick rate %d)", len(s), ticks)
	}
	var rss []int64
	var maxRSS, hwm int64
	maxThreads, maxFDs := 0, 0
	for _, x := range s {
		rss = append(rss, x.RSSKiB)
		maxRSS, hwm = max(maxRSS, x.RSSKiB), max(hwm, x.HWMKiB)
		maxThreads, maxFDs = max(maxThreads, x.Threads), max(maxFDs, x.FDs)
	}
	slices.Sort(rss)
	first, last := s[0], s[len(s)-1]
	secs := float64(last.TNS-first.TNS) / 1e9
	cpu := float64(last.UTimeTicks+last.STimeTicks-first.UTimeTicks-first.STimeTicks) / float64(ticks) / secs * 100
	coverage := secs / (float64(m.CutoffNS) / 1e9) * 100
	stop := "no sample after the cutoff"
	if len(drain) > 0 && m.ExitNS > m.CutoffNS {
		stop = fmt.Sprintf("%d sample(s) after the cutoff covering %.0f%% of the %.1fs until exit", len(drain), float64(drain[len(drain)-1].TNS-m.CutoffNS)/float64(m.ExitNS-m.CutoffNS)*100, float64(m.ExitNS-m.CutoffNS)/1e9)
	}
	return fmt.Sprintf("load interval: %d samples covering %.1fs (%.0f%%); after the cutoff: %s; RSS median %d MiB, max %d MiB, peak (VmHWM) %d MiB; CPU %.1f%% of one core on average at %d ticks/s; threads max %d; open files max %d", len(s), secs, coverage, stop, rss[len(rss)/2]/1024, maxRSS/1024, hwm/1024, cpu, ticks, maxThreads, maxFDs)
}

func counts(m map[string]int) string {
	if len(m) == 0 {
		return ""
	}
	parts := make([]string, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		parts = append(parts, fmt.Sprintf("%s×%d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func or(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func Hardware() (string, int, int64, string) {
	cpu, cores := "", 0
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "processor") {
				cores++
			}
			if cpu == "" && strings.HasPrefix(l, "model name") {
				if _, v, ok := strings.Cut(l, ":"); ok {
					cpu = strings.TrimSpace(v)
				}
			}
		}
	}
	var mem int64
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "MemTotal:") {
				_, _ = fmt.Sscanf(strings.TrimSpace(strings.TrimPrefix(l, "MemTotal:")), "%d", &mem)
			}
		}
	}
	kernel := ""
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		kernel = strings.TrimSpace(string(b))
	}
	return cpu, cores, mem, kernel
}
