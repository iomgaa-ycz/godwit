package engine

import (
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const quickProbe = 15 * time.Second

type outage struct {
	policy   string
	accounts int
	down     time.Duration
	dead     string
	workers  int
}

type outageResult struct {
	recovery     time.Duration
	failedProbes map[string][]time.Duration
	failedAfter  int
	longest      time.Duration
	openings     map[string][]time.Duration
	advances     uint64
}

func (o outage) replay(t *testing.T) outageResult {
	t.Helper()
	m := outageResult{recovery: -1, failedProbes: map[string][]time.Duration{}, openings: map[string][]time.Duration{}}
	var ids []string
	for i := range o.accounts {
		ids = append(ids, fmt.Sprintf("a%d", i+1))
	}
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var f *fx
		var mu sync.Mutex
		start := time.Now()
		f = newFx(t, withPolicy("experiment", executionExperiment()), withPolicy("online", executionOnline()), accountsFor(ids...), scripted(&l, func(_ int, id string) error {
			sent := time.Since(start)
			state, _ := f.brk(id)
			time.Sleep(200 * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			if sent >= o.down && id != o.dead {
				if m.recovery < 0 {
					m.recovery = sent - o.down
				}
				return nil
			}
			if state.State == breaker.HalfOpen {
				m.failedProbes[id] = append(m.failedProbes[id], sent)
			}
			return fail()
		}))
		defer f.stop()
		call := func() {
			r := f.req(body("m", false))
			if o.policy != "standard" {
				r.Header.Set(contract.HeaderPolicy, o.policy)
			}
			if rec := f.serveReq(r); rec.Code != http.StatusOK && time.Since(start) > o.down {
				mu.Lock()
				m.failedAfter++
				mu.Unlock()
			}
		}
		end := start.Add(o.down + 12*time.Minute)
		var wg sync.WaitGroup
		for range o.workers {
			wg.Go(func() {
				for time.Now().Before(end) {
					call()
					time.Sleep(time.Second)
				}
			})
		}
		for at := start; o.workers == 0 && at.Before(end); at = at.Add(2 * time.Second) {
			wg.Go(func() {
				time.Sleep(time.Until(at))
				call()
			})
		}
		wg.Wait()
		m.advances = f.count(SlotEngine, "", breaker.EventProbeAdvanced)
		outcomes, _, _, _, _ := f.in.written()
		for _, out := range outcomes {
			m.longest = max(m.longest, out.RetryAfter)
		}
		for _, r := range recordsOf(f.records(), contract.RecordAccountChange) {
			if c := r.AccountChange; c.Transition == contract.TransitionBreakerOpened {
				m.openings[r.AccountID] = append(m.openings[r.AccountID], c.Until.Sub(r.At))
			}
		}
	})
	return m
}

func TestCallsRecoverSoonAfterAnOutageOfEveryAccount(t *testing.T) {
	longestBackoff := 30 * time.Second
	for _, tc := range []struct {
		name        string
		o           outage
		within      time.Duration
		failedAfter int
	}{
		{"standard, five accounts", outage{policy: "standard", accounts: 5, down: 6 * time.Minute}, 20 * time.Second, 15},
		{"standard, one account", outage{policy: "standard", accounts: 1, down: 6 * time.Minute}, 20 * time.Second, 15},
		{"online, five accounts", outage{policy: "online", accounts: 5, down: 6 * time.Minute}, 20 * time.Second, 15},
		{"experiment, five accounts", outage{policy: "experiment", accounts: 5, down: 6 * time.Minute, workers: 5}, longestBackoff + time.Second, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.o.replay(t)
			if m.recovery < 0 || m.recovery > tc.within || m.failedAfter > tc.failedAfter || m.longest > quickProbe {
				t.Fatalf("first answer %v after the outage, %d failed calls since, longest Retry-After %v", m.recovery, m.failedAfter, m.longest)
			}
			if len(m.failedProbes) != tc.o.accounts {
				t.Fatalf("probes on %d accounts, want all %d", len(m.failedProbes), tc.o.accounts)
			}
			for id, sent := range m.failedProbes {
				if bound := int((tc.o.down + quickProbe - 1) / quickProbe); len(sent) > bound {
					t.Errorf("%s: %d failed probes in %v, want at most %d", id, len(sent), tc.o.down, bound)
				}
				for i := 1; i < len(sent); i++ {
					if gap := sent[i] - sent[i-1]; gap < quickProbe {
						t.Errorf("%s: probes %v apart", id, gap)
					}
				}
				for _, rest := range m.openings[id] {
					if rest != time.Minute {
						t.Errorf("%s: an opening of %v during the outage, want the cooldown to stay at a minute", id, rest)
					}
				}
			}
		})
	}
}

func TestADeadAccountStillBacksOffBesideHealthyOnes(t *testing.T) {
	m := outage{policy: "standard", accounts: 5, dead: "a1"}.replay(t)
	want := []time.Duration{time.Minute, time.Minute, 2 * time.Minute, 4 * time.Minute}
	if got := m.openings["a1"]; len(m.openings) != 1 || len(got) < len(want) || !slices.Equal(got[:len(want)], want) || slices.Max(got) > 5*time.Minute {
		t.Fatalf("openings %v, want a1 alone with %v and then at most 5m", m.openings, want)
	}
	if m.failedAfter != 0 || m.advances != 0 {
		t.Fatalf("%d failed calls and %d advances, want none", m.failedAfter, m.advances)
	}
}

func TestOnlyTheWaitLimitDecidesWhetherACallWaitsForTheProbe(t *testing.T) {
	limit := func(d time.Duration) *contract.WaitLimit { return policyPtr(contract.WaitLimit(d)) }
	stall := func(d time.Duration) contract.PolicyTable {
		return contract.PolicyTable{RoundWaitMax: policyPtr(contract.WaitForStall), StallWindow: policyPtr(d)}
	}
	type result struct {
		code, sends, waits int
		end                contract.CallStop
	}
	refused := result{code: http.StatusServiceUnavailable, end: contract.CallStopWaitTooLong}
	waited := result{code: http.StatusOK, sends: 1, waits: 1, end: contract.CallStopAnswered}
	for _, tc := range []struct {
		name, base, deadline string
		table                contract.PolicyTable
		want                 result
	}{
		{"the standard table", "standard", "", contract.PolicyTable{}, waited},
		{"the experiment table", "experiment", "", contract.PolicyTable{}, waited},
		{"the online table", "online", "", contract.PolicyTable{}, refused},
		{"online with 20 seconds", "online", "", contract.PolicyTable{RoundWaitMax: limit(20 * time.Second)}, waited},
		{"standard with 10 seconds", "standard", "", contract.PolicyTable{RoundWaitMax: limit(10 * time.Second)}, refused},
		{"up to a stall window of 20 seconds", "online", "", stall(20 * time.Second), waited},
		{"up to a stall window of 12 seconds", "online", "", stall(12 * time.Second), refused},
		{"exactly the time to the probe", "standard", "", contract.PolicyTable{RoundWaitMax: limit(quickProbe)}, waited},
		{"a millisecond less", "standard", "", contract.PolicyTable{RoundWaitMax: limit(quickProbe - time.Millisecond)}, refused},
		{"a deadline before the probe", "standard", "10", contract.PolicyTable{}, refused},
		{"a deadline after the probe", "standard", "30", contract.PolicyTable{}, waited},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"first-name", "other-name"} {
				synctest.Test(t, func(t *testing.T) {
					var l attemptLog
					f := newFx(t, withPolicy("experiment", executionExperiment()), withPolicy("online", executionOnline()), scripted(&l, func(int, string) error { return nil }), func(f *fx) {
						f.opts.Policies = map[string]PolicyDefinition{mode: {Base: tc.base, Table: tc.table}}
					})
					defer f.stop()
					f.openBreaker("a1")
					r := f.policyReq(mode)
					if tc.deadline != "" {
						r.Header.Set(contract.HeaderDeadline, tc.deadline)
					}
					start := time.Now()
					rec := f.serveReq(r)
					wait, longest := time.Since(start), quickProbe+cooldownJitterCap
					if tc.want == refused {
						if wait != 0 {
							t.Errorf("%s: refused after %v, want at once", mode, wait)
						}
						wait = f.outcomeWritten().RetryAfter
					}
					if tc.table.RoundWaitMax != nil && *tc.table.RoundWaitMax <= contract.WaitLimit(quickProbe) && *tc.table.RoundWaitMax > 0 {
						longest = quickProbe
					}
					if wait < quickProbe || wait > longest {
						t.Errorf("%s: a wait of %v, want %v to %v", mode, wait, quickProbe, longest)
					}
					end := endRecord(t, f).Call
					if got := (result{rec.Code, len(l.sent()), len(end.Waits), end.Stop}); got != tc.want {
						t.Errorf("%s: %+v, want %+v", mode, got, tc.want)
					}
				})
			}
		})
	}
}

func TestTheBreakerAndTheWaitNameNoPolicy(t *testing.T) {
	kernel := os.DirFS("..")
	files, err := fs.Glob(kernel, "breaker/*.go")
	if err != nil {
		t.Fatal(err)
	}
	files = slices.DeleteFunc(files, func(name string) bool { return strings.HasSuffix(name, "_test.go") })
	files = append(files, "engine/source.go", "engine/wait.go")
	named := regexp.MustCompile(`(?i)"(standard|online|experiment)|StandardPolicy|policyName`)
	for _, name := range files {
		b, err := fs.ReadFile(kernel, name)
		if err != nil {
			t.Fatal(err)
		}
		if found := named.FindString(string(b)); found != "" {
			t.Errorf("%s reads the policy name: %s", name, found)
		}
	}
	if len(files) < 5 {
		t.Fatalf("only %v checked", files)
	}
}
