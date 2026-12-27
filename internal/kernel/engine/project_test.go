package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

func withProject(tag string, project *Project) func(*fx) {
	return func(f *fx) {
		caller := contract.Caller{KeyID: "key-1"}
		if f.auth.caller != nil {
			caller = *f.auth.caller
		}
		caller.Tags = map[string]string{contract.TagProject: tag}
		f.auth.caller = &caller
		if project != nil {
			f.opts.Projects = map[string]Project{tag: *project}
		}
	}
}

func warnings(f *fx, message string) []map[string]any {
	var out []map[string]any
	for line := range strings.SplitSeq(f.logs.String(), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == message {
			out = append(out, record)
		}
	}
	return out
}

func TestProjectPolicyOrder(t *testing.T) {
	for _, header := range []bool{false, true} {
		for _, project := range []bool{false, true} {
			for _, model := range []bool{false, true} {
				t.Run(fmt.Sprintf("header=%t/project=%t/model=%t", header, project, model), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						entry := &Project{}
						if project {
							entry.Policy = "pp"
						}
						f := newFx(t, withPolicy("hp", contract.PolicyTable{}), withPolicy("pp", contract.PolicyTable{}), withPolicy("mp", contract.PolicyTable{}), withProject("eval", entry), func(f *fx) {
							if model {
								f.opts.Models = map[string]ModelPolicy{"m": {Policy: "mp"}}
							}
						})
						defer f.stop()
						r := f.req(body("m", false))
						if header {
							r.Header.Set(contract.HeaderPolicy, "hp")
						}
						w := f.serveReq(r)
						want, source := "standard", contract.PolicyFromStandard
						switch {
						case header:
							want, source = "hp", contract.PolicyFromHeader
						case project:
							want, source = "pp", contract.PolicyFromProject
						case model:
							want, source = "mp", contract.PolicyFromModel
						}
						call := endRecord(t, f).Call
						if w.Code != http.StatusOK || call.Policy != want || call.PolicySource != source || w.Header().Get("X-Godwit-Policy") != want {
							t.Fatalf("status %d policy %q from %q, header %q, want %q from %q", w.Code, call.Policy, call.PolicySource, w.Header().Get("X-Godwit-Policy"), want, source)
						}
					})
				})
			}
		}
	}
}

func TestProjectDeadlineOrder(t *testing.T) {
	for _, header := range []bool{false, true} {
		for _, project := range []string{"unset", "zero", "seven"} {
			for _, table := range []bool{false, true} {
				t.Run(fmt.Sprintf("header=%t/project=%s/table=%t", header, project, table), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						var tableDeadline *time.Duration
						if table {
							tableDeadline = policyPtr(5 * time.Second)
						}
						entry := &Project{Policy: "pp"}
						switch project {
						case "zero":
							entry.Deadline = policyPtr(time.Duration(0))
						case "seven":
							entry.Deadline = policyPtr(7 * time.Second)
						}
						f := newFx(t, withPolicy("pp", contract.PolicyTable{Deadline: tableDeadline}), withProject("eval", entry), func(f *fx) { f.kind.deadline = 11 * time.Second })
						defer f.stop()
						r := f.req(body("m", false))
						if header {
							r.Header.Set(contract.HeaderDeadline, "30")
						}
						f.serveReq(r)
						want, source := 11*time.Second, contract.DeadlineFromKind
						switch {
						case header:
							want, source = 30*time.Second, contract.DeadlineFromHeader
						case project == "zero":
							want, source = 0, contract.DeadlineFromProject
						case project == "seven":
							want, source = 7*time.Second, contract.DeadlineFromProject
						case table:
							want, source = 5*time.Second, contract.DeadlineFromPolicy
						}
						call := endRecord(t, f).Call
						if call.Deadline != want || call.DeadlineSource != source {
							t.Fatalf("deadline %v from %q, want %v from %q", call.Deadline, call.DeadlineSource, want, source)
						}
					})
				})
			}
		}
	}
}

func slowUpstream(after time.Duration) func(*fx) {
	return func(f *fx) {
		f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
			select {
			case <-time.After(after):
				return contract.Reply{Result: defaultResult()}, nil
			case <-ctx.Done():
				return contract.Reply{}, ctx.Err()
			}
		}
	}
}

func TestProjectDeadlineTakesEffect(t *testing.T) {
	for _, tc := range []struct {
		name    string
		project *time.Duration
		after   time.Duration
		outcome contract.OutcomeKind
		at      time.Duration
	}{
		{"no project deadline, table 5s, upstream answers at 6s", nil, 6 * time.Second, contract.OutcomeDeadline, 5 * time.Second},
		{"project deadline 0, table 5s, upstream answers at 6s", policyPtr(time.Duration(0)), 6 * time.Second, contract.OutcomeSuccess, 6 * time.Second},
		{"project deadline 7s, table 5s, upstream answers at 6s", policyPtr(7 * time.Second), 6 * time.Second, contract.OutcomeSuccess, 6 * time.Second},
		{"project deadline 7s, upstream never answers", policyPtr(7 * time.Second), time.Hour, contract.OutcomeDeadline, 7 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withPolicy("pp", contract.PolicyTable{Deadline: policyPtr(5 * time.Second)}), withProject("eval", &Project{Policy: "pp", Deadline: tc.project}), slowUpstream(tc.after))
				defer f.stop()
				start := time.Now()
				f.serve(false)
				took := time.Since(start)
				if outcome := endRecord(t, f).Outcome; outcome != tc.outcome || took != tc.at {
					t.Fatalf("outcome %q after %v, want %q after %v", outcome, took, tc.outcome, tc.at)
				}
			})
		})
	}
}

func TestProjectNotListedGetsNoSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("pp", contract.PolicyTable{}), withProject("other", nil), func(f *fx) {
			f.opts.Projects = map[string]Project{"eval": {Policy: "pp", Deadline: policyPtr(7 * time.Second)}}
			f.kind.deadline = 11 * time.Second
		})
		defer f.stop()
		w := f.serve(false)
		call := endRecord(t, f).Call
		if call.Policy != "standard" || call.PolicySource != contract.PolicyFromStandard || call.Deadline != 11*time.Second || call.DeadlineSource != contract.DeadlineFromKind || w.Header().Get("X-Godwit-Project") != "other" {
			t.Fatalf("policy %q from %q, deadline %v from %q, header %q", call.Policy, call.PolicySource, call.Deadline, call.DeadlineSource, w.Header().Get("X-Godwit-Project"))
		}
	})
}

func TestProjectDefaultRefusedByTheModel(t *testing.T) {
	long := strings.Repeat("m", 300)
	for _, tc := range []struct {
		name    string
		model   string
		header  string
		message string
	}{
		{"the project default", "m", "", `policy "p" (project "eval" default) is not allowed for model "m"; allowed policies: standard, x`},
		{"the request header", "m", "p", `policy is unknown or not allowed; allowed policies: standard, x`},
		{"a long model name", long, "", `policy "p" (project "eval" default) is not allowed for model "` + redact.Text(long, 256) + `"; allowed policies: standard, x`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withPolicy("p", contract.PolicyTable{}), withPolicy("x", contract.PolicyTable{}), withProject("eval", &Project{Policy: "p"}), func(f *fx) {
					f.accounts = []account.Account{{ID: "a1", Adapter: "up", Models: []string{tc.model}}}
					f.opts.Models = map[string]ModelPolicy{tc.model: {Policies: []string{"standard", "x"}}}
				})
				defer f.stop()
				r := f.req(body(tc.model, false))
				if tc.header != "" {
					r.Header.Set(contract.HeaderPolicy, tc.header)
				}
				w := f.serveReq(r)
				o := f.outcomeWritten()
				if w.Code != http.StatusBadRequest || o.Code != "policy_not_allowed" || o.Message != tc.message {
					t.Fatalf("status %d code %q message %q, want %q", w.Code, o.Code, o.Message, tc.message)
				}
				if f.count(SlotEngine, "", EventPolicyRejected) != 1 || len(warnings(f, "requested policy refused")) != 1 {
					t.Fatalf("policy_rejected counted %d times, %d warnings", f.count(SlotEngine, "", EventPolicyRejected), len(warnings(f, "requested policy refused")))
				}
				if got := w.Header().Values("X-Godwit-Project"); !slices.Equal(got, []string{"eval"}) || w.Header().Get("X-Godwit-Policy") != "" {
					t.Fatalf("headers %v", w.Header())
				}
			})
		})
	}
}

func TestProjectUndefinedPolicyIsRefusedAtStartAndReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.opts.Projects = map[string]Project{"eval": {Policy: "nope"}}
			f.expectNewErr = true
		})
		if f.newErr == nil || f.newErr.Error() != `projects.eval: policy "nope" is not defined` {
			t.Fatalf("New returned %v", f.newErr)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("pp", contract.PolicyTable{}), withProject("eval", &Project{Policy: "pp"}))
		defer f.stop()
		next := f.opts
		next.Projects = map[string]Project{"eval": {Policy: "nope"}}
		err := f.eng.Reload(context.Background(), ReplaceConfig(f.entries, next))
		if err == nil || err.Error() != `engine: reload step 2 (check the projects): projects.eval: policy "nope" is not defined` {
			t.Fatalf("Reload returned %v", err)
		}
		f.serve(false)
		if call := endRecord(t, f).Call; call.Policy != "pp" || call.PolicySource != contract.PolicyFromProject {
			t.Fatalf("after the refused reload the call used %q from %q", call.Policy, call.PolicySource)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("p-plugin", contract.PolicyTable{}), withProject("eval", &Project{Policy: "p-plugin"}))
		defer f.stop()
		f.serve(false)
		if call := endRecord(t, f).Call; call.Policy != "p-plugin" || call.PolicySource != contract.PolicyFromProject {
			t.Fatalf("a plugin mode was used as %q from %q", call.Policy, call.PolicySource)
		}
	})
}

func TestProjectDefaultWarningsAtStartAndReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("fb-on", fallbackOnline()), func(f *fx) {
			f.opts.Models = map[string]ModelPolicy{"m1": {Policies: []string{"standard"}}, "m2": {}, "m3": {Policies: []string{"standard", "fb-on"}}}
			f.opts.Projects = map[string]Project{"eval": {Policy: "fb-on"}, "ops": {Policy: "standard"}}
		})
		defer f.stop()
		const message = "project default policy is not allowed for some models"
		for want := 1; want <= 2; want++ {
			hits := warnings(f, message)
			if len(hits) != want || hits[0]["project"] != "eval" || hits[0]["policy"] != "fb-on" || fmt.Sprint(hits[0]["models"]) != "[m1]" {
				t.Fatalf("%d warnings, want %d: %v", len(hits), want, hits)
			}
			if want == 1 {
				if err := f.eng.Reload(context.Background(), ReplaceConfig(f.entries, f.opts)); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}

func TestProjectIsEchoedInTheAnswerHeader(t *testing.T) {
	configured := withProject("eval", &Project{Policy: "pp"})
	for _, tc := range []struct {
		name string
		mods []func(*fx)
		key  string
		want []string
	}{
		{"success", []func(*fx){configured}, goodKey, []string{"eval"}},
		{"failure", []func(*fx){configured, sendErr(&contract.Failure{Category: contract.SourceDead})}, goodKey, []string{"eval"}},
		{"unknown model", []func(*fx){configured, func(f *fx) { f.accounts = nil }}, goodKey, []string{"eval"}},
		{"no project", nil, goodKey, nil},
		{"authentication refused", []func(*fx){configured}, "bad-key", nil},
		{"an identity without a project tag", []func(*fx){func(f *fx) { f.auth.caller = &contract.Caller{KeyID: "key-1"} }}, goodKey, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				mods := append([]func(*fx){withPolicy("pp", contract.PolicyTable{}), replyWithHeader(http.Header{"X-Godwit-Project": {"forged"}})}, tc.mods...)
				f := newFx(t, mods...)
				defer f.stop()
				r := f.req(body("m", false))
				r.Header.Set(contract.HeaderProject, "eval")
				r.Header.Set("X-Key", tc.key)
				w := f.serveReq(r)
				if got := w.Header().Values("X-Godwit-Project"); !slices.Equal(got, tc.want) {
					t.Fatalf("status %d project header %q, want %q", w.Code, got, tc.want)
				}
			})
		})
	}
}

func TestProjectIsEchoedOnCacheReplayAndKeepaliveCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withCache(nil), withPolicy("pp", contract.PolicyTable{}), withProject("eval", &Project{Policy: "pp", Deadline: policyPtr(time.Hour)}))
		defer f.stop()
		f.serve(false)
		second := f.serve(false)
		if f.j.count("up.Send") != 1 || !slices.Equal(second.Header().Values("X-Godwit-Project"), []string{"eval"}) {
			t.Fatalf("sends %d, headers %v", f.j.count("up.Send"), second.Header())
		}
		calls := recordsOf(f.records(), contract.RecordCallEnd)
		if len(calls) != 2 || !calls[1].Call.CacheHit || calls[1].Call.PolicySource != contract.PolicyFromProject || calls[1].Call.DeadlineSource != contract.DeadlineFromProject {
			t.Fatalf("records %+v", calls)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, accountsFor("a1", "a2"), streamDefaults, withProject("eval", nil), func(f *fx) {
			f.ups[0].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				if at.Target.AccountID == "a1" {
					time.Sleep(20 * time.Second)
					return contract.Reply{}, &contract.Failure{Category: contract.SourceDead}
				}
				return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
			}
		})
		defer f.stop()
		w := f.serve(true)
		if f.count(SlotEngine, "", EventKeepalive) != 1 || !slices.Equal(w.Header().Values("X-Godwit-Project"), []string{"eval"}) {
			t.Fatalf("keepalives %d, headers %v", f.count(SlotEngine, "", EventKeepalive), w.Header())
		}
	})
}

func TestProjectSettingsApplyToUpstreamKeyCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withDirect, withPolicy("pp", contract.PolicyTable{}), withProject("eval", &Project{Policy: "pp", Deadline: policyPtr(7 * time.Second)}))
		defer f.stop()
		if w := f.serveReq(f.directReq("m", false)); w.Code != http.StatusOK {
			t.Fatalf("status %d", w.Code)
		}
		call := endRecord(t, f).Call
		if call.PolicySource != contract.PolicyFromProject || call.Deadline != 7*time.Second || call.DeadlineSource != contract.DeadlineFromProject {
			t.Fatalf("policy from %q, deadline %v from %q", call.PolicySource, call.Deadline, call.DeadlineSource)
		}
	})
}

func TestProjectReloadDuringACallKeepsTheStartingSettings(t *testing.T) {
	for _, change := range []string{"delete", "deadline"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				f := newFx(t, withPolicy("pp", contract.PolicyTable{}), withProject("eval", &Project{Policy: "pp", Deadline: policyPtr(7 * time.Second)}), func(f *fx) {
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						select {
						case <-release:
							return contract.Reply{Result: defaultResult()}, nil
						case <-ctx.Done():
							return contract.Reply{}, ctx.Err()
						}
					}
				})
				defer f.stop()
				done := make(chan struct{})
				go func() { f.serve(false); close(done) }()
				synctest.Wait()
				next := f.opts
				next.Projects = nil
				secondWant := contract.PolicyFromStandard
				if change == "deadline" {
					next.Projects = map[string]Project{"eval": {Policy: "pp", Deadline: policyPtr(time.Hour)}}
					secondWant = contract.PolicyFromProject
				}
				reloaded := make(chan error, 1)
				go func() { reloaded <- f.eng.Reload(t.Context(), ReplaceConfig(f.entries, next)) }()
				synctest.Wait()
				select {
				case err := <-reloaded:
					if err != nil {
						t.Fatal(err)
					}
				default:
					t.Fatal("the reload waited for the call in flight")
				}
				close(release)
				<-done
				f.serve(false)
				calls := recordsOf(f.records(), contract.RecordCallEnd)
				if len(calls) != 2 {
					t.Fatalf("%d call records", len(calls))
				}
				first, second := calls[0].Call, calls[1].Call
				if first.PolicySource != contract.PolicyFromProject || first.Deadline != 7*time.Second || first.DeadlineSource != contract.DeadlineFromProject {
					t.Fatalf("the call in flight recorded %q, %v from %q", first.PolicySource, first.Deadline, first.DeadlineSource)
				}
				if second.PolicySource != secondWant || (change == "deadline" && second.Deadline != time.Hour) {
					t.Fatalf("the next call recorded %q, %v", second.PolicySource, second.Deadline)
				}
			})
		})
	}
}

func TestAdminProjectsAreSortedCopies(t *testing.T) {
	six := 6 * time.Hour
	f := newFx(t, func(f *fx) {
		f.opts.Projects = map[string]Project{"eval": {Policy: "standard", Deadline: &six}, "B": {Policy: "standard"}}
	})
	view := f.eng.AdminView()
	defer view.Release()
	six = time.Minute
	check := func(got []AdminProject) {
		t.Helper()
		if len(got) != 2 || got[0].Name != "B" || got[0].Deadline != nil || got[1].Name != "eval" || got[1].Deadline == nil || *got[1].Deadline != 6*time.Hour {
			t.Fatalf("projects %+v", got)
		}
	}
	first := view.Projects()
	check(first)
	first[0].Name, *first[1].Deadline = "changed", 0
	check(view.Projects())
}
