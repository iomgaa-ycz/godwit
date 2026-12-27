package engine

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

type fakePolicy struct {
	table contract.PolicyTable
	read  func() (contract.PolicyTable, error)
	calls int
}

func (p *fakePolicy) Table() (contract.PolicyTable, error) {
	p.calls++
	if p.read != nil {
		return p.read()
	}
	return p.table, nil
}

func policyPlugin(name string, p contract.Policy) contract.Manifest {
	return plugin("policy-"+name, func(c contract.Ctx) error {
		_, err := c.Registry().Policy(name, p)
		return err //nolint:wrapcheck
	})
}
func policyPtr[T any](v T) *T { return &v }
func withPolicy(name string, table contract.PolicyTable) func(*fx) {
	return func(f *fx) {
		if f.policies == nil {
			f.policies = map[string]contract.Policy{}
		}
		f.policies[name] = &fakePolicy{table: table}
	}
}

func experimentTable() contract.PolicyTable {
	return contract.PolicyTable{RetryBudget: policyPtr(contract.Unlimited), RoundWaitMax: policyPtr(contract.WaitForStall), StallWindow: policyPtr(30 * time.Minute), Deadline: policyPtr(time.Duration(0)), OnFull: policyPtr(contract.FullWait), Transient: &contract.FailureRule{Retry: true, MaxFailures: contract.Unlimited}}
}

func wantPolicyLog(t *testing.T, f *fx, message, policy string) {
	t.Helper()
	for line := range strings.SplitSeq(f.logs.String(), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decode log: %v", err)
		}
		if record["msg"] == message && record["policy"] == policy {
			return
		}
	}
	t.Fatalf("missing log %q with policy %q: %s", message, policy, f.logs.String())
}

func TestPolicyConfigurationNames(t *testing.T) {
	for _, tc := range []struct {
		name   string
		models map[string]ModelPolicy
		defs   map[string]PolicyDefinition
		want   string
	}{
		{name: "default", models: map[string]ModelPolicy{"m": {Policy: "p"}}},
		{name: "allowed", models: map[string]ModelPolicy{"m": {Policies: []string{"p", "standard"}}}},
		{name: "derived", defs: map[string]PolicyDefinition{"custom": {Base: "p"}}, models: map[string]ModelPolicy{"m": {Policy: "custom"}}},
		{name: "unknown default", models: map[string]ModelPolicy{"m": {Policy: "missing"}}, want: "unknown policy"},
		{name: "unknown allowed", models: map[string]ModelPolicy{"m": {Policies: []string{"missing"}}}, want: "unknown policy"},
		{name: "default excluded", models: map[string]ModelPolicy{"m": {Policy: "p", Policies: []string{"standard"}}}, want: "must be in policies"},
		{name: "standard excluded", models: map[string]ModelPolicy{"m": {Policies: []string{"p"}}}, want: "set policy explicitly"},
		{name: "empty allowed", models: map[string]ModelPolicy{"m": {Policies: []string{}}}, want: "policies is empty"},
		{name: "empty fallback", models: map[string]ModelPolicy{"m": {Fallback: []string{}}}, want: "fallback is empty"},
		{name: "repeated fallback", models: map[string]ModelPolicy{"m": {Fallback: []string{"b", "b"}}}, want: "duplicate or self"},
		{name: "self fallback", models: map[string]ModelPolicy{"m": {Fallback: []string{"m"}}}, want: "duplicate or self"},
		{name: "standard reserved", defs: map[string]PolicyDefinition{"standard": {Base: "p"}}, want: "duplicates"},
		{name: "plugin collision", defs: map[string]PolicyDefinition{"p": {Base: "standard"}}, want: "duplicates"},
		{name: "missing plugin", defs: map[string]PolicyDefinition{"custom": {Base: "offline"}}, want: "enabled plugin mode"},
		{name: "nested base", defs: map[string]PolicyDefinition{"custom": {Base: "standard"}, "nested": {Base: "custom"}}, want: "enabled plugin mode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withPolicy("p", contract.PolicyTable{}), withModels(tc.models), func(f *fx) { f.opts.Policies = tc.defs; f.expectNewErr = true })
				if tc.want == "" {
					if f.newErr != nil {
						t.Fatal(f.newErr)
					}
					return
				}
				if f.newErr == nil || !strings.Contains(f.newErr.Error(), tc.want) {
					t.Fatalf("New error %v, want %q", f.newErr, tc.want)
				}
				if f.count(SlotEngine, "", EventPolicyFailed) != 1 || !strings.Contains(f.logs.String(), "policy configuration refused") {
					t.Fatal("configuration refusal was not logged and counted")
				}
			})
		})
	}
}

func TestPolicyConfigurationValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		table contract.PolicyTable
		read  func() (contract.PolicyTable, error)
		want  string
	}{
		{name: "plugin error", read: func() (contract.PolicyTable, error) { return contract.PolicyTable{}, errors.New("table failed") }, want: "table failed"},
		{name: "plugin panic", read: func() (contract.PolicyTable, error) { panic("table panic") }, want: "panic"},
		{name: "base exceeds max", table: contract.PolicyTable{BackoffBase: policyPtr(31 * time.Second)}, want: "above the backoff max"},
		{name: "negative base", table: contract.PolicyTable{BackoffBase: policyPtr(-time.Second)}, want: "negative"},
		{name: "unlimited without backoff", table: contract.PolicyTable{RetryBudget: policyPtr(contract.Unlimited), BackoffBase: policyPtr(time.Duration(0))}, want: "nonzero backoff"},
		{name: "uncounted without backoff", table: contract.PolicyTable{RetryBudget: policyPtr(contract.Limit(0)), BackoffBase: policyPtr(time.Duration(0)), Transient: &contract.FailureRule{Retry: true, MaxFailures: contract.Unlimited}}, want: "nonzero backoff"},
		{name: "full wait without backoff", table: contract.PolicyTable{RetryBudget: policyPtr(contract.Limit(0)), BackoffBase: policyPtr(time.Duration(0)), OnFull: policyPtr(contract.FullWait)}, want: "nonzero backoff"},
		{name: "bad rounds", table: contract.PolicyTable{MaxRounds: policyPtr(contract.Limit(0))}, want: "round limit"},
		{name: "bad row", table: contract.PolicyTable{Transient: &contract.FailureRule{}}, want: "max_failures"},
		{name: "bad full", table: contract.PolicyTable{OnFull: policyPtr(contract.FullAction("other"))}, want: "on_full"},
		{name: "bad stall", table: contract.PolicyTable{StallWindow: policyPtr(time.Duration(0))}, want: "stall window"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &fakePolicy{table: tc.table, read: tc.read}
				f := newFx(t, func(f *fx) { f.policies = map[string]contract.Policy{"p": p}; f.expectNewErr = true })
				if f.newErr == nil || !strings.Contains(f.newErr.Error(), tc.want) {
					t.Fatalf("New error %v, want %q", f.newErr, tc.want)
				}
				if p.calls != 1 || f.count(SlotEngine, "", EventPolicyFailed) != 1 {
					t.Fatalf("reads %d, failure count %d", p.calls, f.count(SlotEngine, "", EventPolicyFailed))
				}
				wantPolicyLog(t, f, "policy configuration refused", "p")
				if tc.read != nil && f.count(hook.SlotPolicy, "policy-p", hook.EventInternal) != 1 {
					t.Fatal("plugin failure not counted")
				}
			})
		})
	}
}

func TestPolicyPushbackZeroBackoffException(t *testing.T) {
	for _, tc := range []struct {
		name    string
		table   contract.PolicyTable
		refused bool
	}{
		{"nonstandard pushback only", contract.PolicyTable{}, false},
		{"experiment", experimentTable(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withPolicy("p", tc.table), func(f *fx) {
					f.kind.retries = 0
					f.kind.backoffBase = 0
					f.kind.backoffMax = 0
					f.kind.roundWaitMax = 0
					f.expectNewErr = true
				})
				if (f.newErr != nil) != tc.refused {
					t.Fatalf("New error %v, want refused %v", f.newErr, tc.refused)
				}
				if !tc.refused {
					r := f.req(body("m", false))
					r.Header.Set(contract.HeaderPolicy, "p")
					if got := f.serveReq(r).Code; got != 200 {
						t.Fatalf("status %d", got)
					}
				}
			})
		})
	}
}

func TestPolicySkipsBrokenKindDefaults(t *testing.T) {
	for _, broken := range []string{"invalid", "panic"} {
		t.Run(broken, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withPolicy("p", experimentTable()), func(f *fx) {
					if broken == "invalid" {
						f.kind.retries = -1
					} else {
						f.panicAt("kind.Defaults")
					}
				})
				before := f.count(hook.SlotKind, "kind", hook.EventInternal)
				r := f.req(body("m", false))
				r.Header.Set(contract.HeaderPolicy, "p")
				if rec := f.serveReq(r); rec.Code != 500 {
					t.Fatalf("status %d", rec.Code)
				}
				if f.count(hook.SlotKind, "kind", hook.EventInternal) != before+1 {
					t.Fatal("runtime kind failure not counted")
				}
			})
		})
	}
}

func TestPolicySelectionPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, header, modelDefault string
		allowed                    []string
		want                       time.Duration
		status                     int
	}{
		{name: "standard", want: 7 * time.Second, status: 200},
		{name: "model", modelDefault: "p", want: 3 * time.Second, status: 200},
		{name: "header", modelDefault: "p", header: "q", want: 5 * time.Second, status: 200},
		{name: "unknown", header: "missing", status: 400},
		{name: "disallowed", header: "q", allowed: []string{"standard", "p"}, status: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var deadline time.Time
				f := newFx(t, withPolicy("p", contract.PolicyTable{Deadline: policyPtr(3 * time.Second)}), withPolicy("q", contract.PolicyTable{Deadline: policyPtr(5 * time.Second)}), withModels(map[string]ModelPolicy{"m": {Policy: tc.modelDefault, Policies: tc.allowed}}), func(f *fx) {
					f.kind.deadline = 7 * time.Second
					f.kind.onEstimate = func(c *contract.Call) { deadline = c.Deadline }
				})
				start := time.Now()
				r := f.req(body("m", false))
				if tc.header != "" {
					r.Header.Set(contract.HeaderPolicy, tc.header)
				}
				rec := f.serveReq(r)
				if rec.Code != tc.status {
					t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
				}
				if tc.status == 200 {
					if !deadline.Equal(start.Add(tc.want)) {
						t.Fatalf("deadline %v, want %v", deadline.Sub(start), tc.want)
					}
				} else {
					if f.count(SlotEngine, "", EventPolicyRejected) != 1 {
						t.Fatal("selection refusal not counted")
					}
					wantPolicyLog(t, f, "requested policy refused", tc.header)
					for _, name := range tc.allowed {
						if !strings.Contains(rec.Body.String(), name) {
							t.Fatalf("refusal lacks allowed policy %q: %s", name, rec.Body.String())
						}
					}
					if tc.allowed == nil {
						for _, name := range []string{"standard", "p", "q"} {
							if !strings.Contains(rec.Body.String(), name) {
								t.Fatalf("refusal lacks %q: %s", name, rec.Body.String())
							}
						}
					}
				}
			})
		})
	}
}

func TestDerivedPolicyAndWarnings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("p", contract.PolicyTable{RoundWaitMax: policyPtr(contract.WaitForStall)}), func(f *fx) {
			f.opts.Policies = map[string]PolicyDefinition{"custom": {Base: "p", Table: contract.PolicyTable{StallWindow: policyPtr(2 * time.Hour), Fallback: policyPtr(true)}}}
			f.opts.Models = map[string]ModelPolicy{"m": {Fallback: []string{"unserved"}}}
		})
		if f.count(SlotEngine, "", EventFallbackUnserved) != 1 || f.count(SlotEngine, "", EventFallbackFiniteBudget) != 1 {
			t.Fatalf("warning counts missing: %s", f.logs.String())
		}
		if !strings.Contains(f.logs.String(), `"msg":"fallback model has no serving account","model":"m","fallback":"unserved"`) {
			t.Fatal("unserved fallback warning lacks model names")
		}
		wantPolicyLog(t, f, "finite retry budget may prevent reaching fallback models", "custom")
		name, table, _, refusal := selectPolicy(*f.eng.opts.Load(), nil, "m", "custom")
		if refusal != nil || name != "custom" {
			t.Fatalf("derived policy refused: %+v", refusal)
		}

		p := mergePolicy(table, contract.GovernanceDefaults{Retries: 2, BackoffBase: time.Second, BackoffMax: time.Second})
		if p.RoundWaitMax != 7200*time.Second {
			t.Fatalf("round wait %v", p.RoundWaitMax)
		}
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderPolicy, "custom")
		if rec := f.serveReq(r); rec.Code != 200 {
			t.Fatalf("status %d", rec.Code)
		}
	})
}

func TestPolicyTablesReadOnceAndOwned(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		deadline := 3 * time.Second
		p := &fakePolicy{table: contract.PolicyTable{Deadline: &deadline}}
		f := newFx(t, func(f *fx) {
			f.policies = map[string]contract.Policy{"p": p}
			f.opts.Policies = map[string]PolicyDefinition{"custom": {Base: "p"}}
		})
		deadline = 99 * time.Second
		for range 2 {
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderPolicy, "p")
			if rec := f.serveReq(r); rec.Code != 200 {
				t.Fatal(rec.Code)
			}
		}
		if p.calls != 1 {
			t.Fatalf("table read %d times", p.calls)
		}
		tables := f.eng.opts.Load().policyTables
		if *tables["p"].Deadline != 3*time.Second || *tables["custom"].Deadline != 3*time.Second {
			t.Fatal("plugin mutated stored table")
		}
		if tables["p"].Deadline == tables["custom"].Deadline {
			t.Fatal("derived table shares pointers")
		}
	})
}

func TestPolicyReloadRejectsAndPreserves(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*fx) Change
	}{
		{"collision after enabling plugin", func(f *fx) Change {
			return ReplaceConfig(append(slices.Clone(f.entries), pluginrt.Entry{ID: "policy-later"}), *f.eng.opts.Load())
		}},
		{"invalid merged policy", func(f *fx) Change {
			opts := *f.eng.opts.Load()
			opts.Policies = map[string]PolicyDefinition{"custom": {Base: "standard", Table: contract.PolicyTable{BackoffBase: policyPtr(40 * time.Second)}}}
			return ReplaceConfig(f.entries, opts)
		}},
		{"bad model policy", func(f *fx) Change {
			opts := *f.eng.opts.Load()
			opts.Models = map[string]ModelPolicy{"m": {Policy: "absent"}}
			return ReplaceConfig(f.entries, opts)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, func(f *fx) {
					f.opts.Policies = map[string]PolicyDefinition{"later": {Base: "standard"}}
					f.sparePolicies = map[string]contract.Policy{"later": &fakePolicy{}}
				})
				before := f.eng.opts.Load()
				gen := f.setGen()
				if err := f.eng.Reload(context.Background(), tc.change(f)); err == nil {
					t.Fatal("Reload accepted")
				} else if tc.name == "collision after enabling plugin" && !strings.Contains(err.Error(), "duplicates") {
					t.Fatalf("collision error %v, want duplicates", err)
				}
				if f.eng.opts.Load() != before || f.setGen() != gen {
					t.Fatal("refused reload replaced configuration")
				}
				r := f.req(body("m", false))
				r.Header.Set(contract.HeaderPolicy, "later")
				if rec := f.serveReq(r); rec.Code != 200 {
					t.Fatal(rec.Code)
				}
			})
		})
	}
}

func TestPolicyReloadKeepsCallSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.opts.Policies = map[string]PolicyDefinition{"custom": {Base: "standard", Table: contract.PolicyTable{Deadline: policyPtr(4 * time.Second)}}}
			f.opts.Models = map[string]ModelPolicy{"m": {Policy: "custom", Fallback: []string{"old"}}}
		})
		set, release := f.rt.Acquire()
		defer release()
		in, _ := set.Ingress(contract.Route{Method: http.MethodPost, Path: callPath})
		r := f.req(body("m", false))
		c := newRun(f.eng, set, in, httptest.NewRecorder(), r)
		opts := *f.eng.opts.Load()
		opts.Policies = map[string]PolicyDefinition{"custom": {Base: "standard", Table: contract.PolicyTable{Deadline: policyPtr(9 * time.Second)}}}
		opts.Models = map[string]ModelPolicy{"m": {Policy: "custom", Fallback: []string{"new"}}}
		if err := f.eng.Reload(context.Background(), ReplaceConfig(f.entries, opts)); err != nil {
			t.Fatal(err)
		}
		_, table, _, rejection := selectPolicy(c.opts, nil, "m", "")
		if rejection != nil || *table.Deadline != 4*time.Second || !slices.Equal(c.opts.Models["m"].Fallback, []string{"old"}) {
			t.Fatal("in-flight policy or fallback changed")
		}
		_, table, _, rejection = selectPolicy(*f.eng.opts.Load(), nil, "m", "")
		if rejection != nil || *table.Deadline != 9*time.Second || !slices.Equal(f.eng.opts.Load().Models["m"].Fallback, []string{"new"}) {
			t.Fatal("new call did not take replacement")
		}
	})
}

func TestPolicyDeadlineStartsBeforeDecode(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		duration     time.Duration
		want         time.Duration
		status       int
	}{
		{"default elapsed", "", 3 * time.Second, 3 * time.Second, 200},
		{"removed default", "", 0, 0, 200},
		{"explicit wins", "7", 0, 7 * time.Second, 200},
		{"already expired", "", time.Second, time.Second, 504},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var callDeadline, ctxDeadline time.Time
				f := newFx(t, withPolicy("p", contract.PolicyTable{Deadline: policyPtr(tc.duration)}), withModels(map[string]ModelPolicy{"m": {Policy: "p"}}), func(f *fx) {
					f.kind.deadline = 15 * time.Second
					f.transforms = []*fakeTransform{{f: f, id: "slow", req: func(b []byte) ([]byte, error) { time.Sleep(2 * time.Second); return b, nil }}}
					f.ups[0].send = func(ctx context.Context, c *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						callDeadline = c.Deadline
						ctxDeadline, _ = ctx.Deadline()
						return contract.Reply{Result: defaultResult()}, nil
					}
				})
				start := time.Now()
				r := f.req(body("m", false))
				if tc.header != "" {
					r.Header.Set(contract.HeaderDeadline, tc.header)
				}
				rec := f.serveReq(r)
				if rec.Code != tc.status {
					t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
				}
				if tc.status != 200 {
					if f.j.count("up.Send") != 0 {
						t.Fatal("expired call reached upstream")
					}
					return
				}
				if tc.want == 0 {
					if !callDeadline.IsZero() || !ctxDeadline.IsZero() {
						t.Fatal("deadline was not removed")
					}
				} else if !callDeadline.Equal(start.Add(tc.want)) || !ctxDeadline.Equal(callDeadline) {
					t.Fatalf("call deadline %v context deadline %v, want offset %v", callDeadline, ctxDeadline, tc.want)
				}
			})
		})
	}
}

type pausePublication struct {
	slog.Handler
	armed  *bool
	paused chan struct{}
	resume chan struct{}
}

func (h pausePublication) Handle(ctx context.Context, r slog.Record) error {
	if *h.armed && r.Message == "plugin set published" {
		close(h.paused)
		<-h.resume
	}
	return h.Handler.Handle(ctx, r) //nolint:wrapcheck
}

func TestPolicyPublicationPairsSetAndOptions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		armed := false
		paused, resume := make(chan struct{}), make(chan struct{})
		f := newFx(t, func(f *fx) {
			f.sparePolicies = map[string]contract.Policy{"next": &fakePolicy{table: contract.PolicyTable{Deadline: policyPtr(9 * time.Second)}}}
			f.logWrap = func(h slog.Handler) slog.Handler {
				return pausePublication{Handler: h, armed: &armed, paused: paused, resume: resume}
			}
		})
		armed = true
		opts := *f.eng.opts.Load()
		opts.Models = map[string]ModelPolicy{"m": {Policy: "next", Fallback: []string{"m2"}}}
		entries := append(slices.Clone(f.entries), pluginrt.Entry{ID: "policy-next"})
		reloadDone := make(chan error, 1)
		go func() { reloadDone <- f.eng.Reload(context.Background(), ReplaceConfig(entries, opts)) }()
		<-paused
		requestDone := make(chan int, 1)
		go func() { requestDone <- f.serve(false).Code }()
		if f.eng.publishMu.TryRLock() {
			f.eng.publishMu.RUnlock()
			t.Error("request snapshot lock is free during split publication")
		}
		close(resume)
		if err := <-reloadDone; err != nil {
			t.Fatal(err)
		}
		if status := <-requestDone; status != 200 {
			t.Fatalf("request status %d", status)
		}
		if f.eng.opts.Load().Models["m"].Policy != "next" {
			t.Fatal("replacement policy missing")
		}
	})
}

func TestDirectPolicyKeepsStandardLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("p", experimentTable()), withModels(map[string]ModelPolicy{"m": {Policy: "p"}}), func(f *fx) {
			f.opts.AllowDirectKeys = true
			f.auth.caller = &contract.Caller{KeyID: "key-1", DirectKey: true}
			f.accounts[0].Template = true
		})
		set, release := f.rt.Acquire()
		defer release()
		in, _ := set.Ingress(contract.Route{Method: http.MethodPost, Path: callPath})
		r := f.req(body("m", false))
		r.Header.Set(headerUpstreamKey, upKey)
		c := newRun(f.eng, set, in, httptest.NewRecorder(), r)
		c.serve()
		p := c.own.policy
		if p.RetryBudget != 2 || p.MaxRounds != contract.Unlimited || !p.Transient.Count || p.SourceDead.Retry || !p.Pushback.Count || p.RequestRejected.Retry || p.Fallback {
			t.Fatalf("standard limits changed: %+v", p)
		}
		if p.StallWindow != 30*time.Minute || p.RoundWaitMax != 30*time.Minute || p.Deadline != 0 || p.OnFull != contract.FullWait {
			t.Fatalf("selected timing not retained: %+v", p)
		}
	})
}

func TestStandardBaseFallbackWarnsWithFiniteBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.opts.Policies = map[string]PolicyDefinition{"custom": {Base: contract.StandardPolicy, Table: contract.PolicyTable{Fallback: policyPtr(true)}}}
		})
		if n := f.count(SlotEngine, "", EventFallbackFiniteBudget); n != 1 {
			t.Fatalf("warning count %d, want 1", n)
		}
		var warnings int
		for _, entry := range f.logged("WARN") {
			if entry["policy"] == "custom" && entry["kind"] == kindName && entry["msg"] == "finite retry budget may prevent reaching fallback models" {
				warnings++
			}
		}
		if warnings != 1 {
			t.Fatalf("found %d finite-budget warnings: %s", warnings, f.logs.String())
		}
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderPolicy, "custom")
		if rec := f.serveReq(r); rec.Code != 200 {
			t.Fatalf("derived mode refused: %d", rec.Code)
		}
	})
}

func TestPolicyOnlineModelRequiresEnabledOnline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("experiment", executionExperiment()), withModels(map[string]ModelPolicy{"m": {Policy: "online"}}), func(f *fx) { f.expectNewErr = true })
		if f.newErr == nil || !strings.Contains(f.newErr.Error(), "unknown policy") {
			t.Fatalf("New error %v, want unknown policy", f.newErr)
		}
	})
}
