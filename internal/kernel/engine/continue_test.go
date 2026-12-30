package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type continuingKind struct {
	contract.Kind
	next func(context.Context, *contract.Call, []contract.Event) (any, contract.EventFilter, error)
}

func (k continuingKind) Continue(ctx context.Context, call *contract.Call, forwarded []contract.Event) (any, contract.EventFilter, error) {
	return k.next(ctx, call, forwarded)
}

func continuationFixture(f *fx) {
	withTranslated(f)
	f.ups[1].prefill = func(contract.UpstreamAccount, string) bool { return true }
	f.kinds["v1"] = continuingKind{Kind: f.kind, next: func(_ context.Context, call *contract.Call, _ []contract.Event) (any, contract.EventFilter, error) {
		return call.IR, nil, nil
	}}
}

func emptyFailure() *contract.Failure {
	return &contract.Failure{Category: contract.Transient, EmptyReply: true, Status: 502, Message: "empty reply"}
}

func TestContinuationJoinsForwardedAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var forwarded, completed []contract.Event
		f := newFx(t, continuationFixture, func(f *fx) {
			f.kinds["v1"] = continuingKind{Kind: f.kind, next: func(_ context.Context, call *contract.Call, evs []contract.Event) (any, contract.EventFilter, error) {
				forwarded = slices.Clone(evs)
				return call.IR, nil, nil
			}}
			f.kind.complete = func(_ context.Context, _ *contract.Call, ans contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
				completed = slices.Clone(ans.Events)
				return ans, nil
			}
			f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				if at.Seq == 1 {
					return contract.Reply{Stream: f.stream(metadata("head"), content("hel"), errEv(fail()))}, nil
				}
				return contract.Reply{Stream: f.stream(content("lo"), endEv())}, nil
			}
		})
		defer f.stop()
		rec := f.serve(true)
		if rec.Body.String() != "t:head\nt:hel\nt:lo\nt:end\n" || len(f.in.streamErrs) != 0 {
			t.Fatalf("body=%q errors=%v", rec.Body.String(), f.in.streamErrs)
		}
		if len(forwarded) != 2 || len(completed) != 4 || string(completed[1].Raw) != "t:hel" || string(completed[2].Raw) != "t:lo" {
			t.Fatalf("forwarded=%v completed=%v", forwarded, completed)
		}
		_, tries, _ := f.ups[1].sent()
		if len(tries) != 2 || tries[0].Seq != 1 || tries[1].Seq != 2 || tries[0].Target != tries[1].Target {
			t.Fatalf("tries=%v", tries)
		}
	})
}

func TestEmptyReplyReasksWithinAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sends := 0
		f := newFx(t, continuationFixture, withMeter("meter"), func(f *fx) {
			f.accounts = append(f.accounts, account.Account{ID: "a2", Adapter: "up2", Models: []string{"m"}})
			f.transforms = append(f.transforms, &fakeTransform{f: f, id: "rewrite", try: func(b []byte) ([]byte, error) { return b, nil }})
			f.ups[1].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				sends++
				if sends == 1 {
					return contract.Reply{Stream: f.stream(metadata("discard"), usageEv(use(0, 0)), errEv(emptyFailure()))}, nil
				}
				return contract.Reply{Stream: timed(ctx, []contract.Event{content("done"), usageEv(use(5, 7)), endEv()}, 2*time.Second)}, nil
			}
		})
		t.Cleanup(f.stop)
		c := refusalRun(t, f, true)
		out := c.handle()
		c.close(out)
		_, tries, _ := f.ups[1].sent()
		if sends != 2 || len(tries) != 2 || tries[0].Seq != tries[1].Seq || f.j.count("tr.Request") != 1 || len(f.in.events) != 3 || string(f.in.events[0].Raw) != "t:done" {
			t.Fatalf("sends=%d tries=%v events=%v", sends, tries, f.in.events)
		}
		if len(f.meters[0].recorded) != 1 || f.meters[0].recorded[0]["in"].Value != 5 || f.meters[0].recorded[0]["out"].Value != 7 {
			t.Fatalf("usage=%v", f.meters[0].recorded)
		}
		if f.j.count("rewrite.RewriteTry") != 1 || c.led.counted != 0 || c.seq != 1 {
			t.Fatalf("ledger=%+v seq=%d journal=%v", c.led, c.seq, f.j.all())
		}
		if c.counters.failed != 0 || c.counters.switches != 0 || len(c.trace.attempts) != 1 {
			t.Fatalf("an empty reply reask invented counters or attempts: %+v, %d attempts", c.counters, len(c.trace.attempts))
		}
		synctest.Wait()
		recs := recordsOf(f.obs.records(), contract.RecordAttempt)
		if len(recs) != 1 || recs[0].FirstEvent != 2*time.Second || recs[0].FirstEvent < 0 {
			t.Fatalf("records=%v", recs)
		}
		st, _ := f.brk("a1")
		if st.Samples != 1 || st.Failures != 0 {
			t.Fatalf("breaker=%+v", st)
		}
	})
}

func TestEmptyReplyWithUsageEndsAttempt(t *testing.T) {
	empty := func(before contract.Event, in, out float64) []contract.Event {
		return []contract.Event{before, usageEv(use(in, out)), errEv(emptyFailure())}
	}
	done := []contract.Event{content("done"), usageEv(use(5, 7)), endEv()}
	for _, tc := range []struct {
		name     string
		thinking bool
		retries  int
		replies  [][]contract.Event
		seqs     []int
		recorded []contract.Usage
		reasks   uint64
		outcome  contract.OutcomeKind
	}{
		{"held", false, 1, [][]contract.Event{empty(metadata("hidden"), 2, 3), done}, []int{1, 2}, []contract.Usage{use(2, 3), use(5, 7)}, 0, contract.OutcomeSuccess},
		{"held without retries", false, 0, [][]contract.Event{empty(metadata("hidden"), 2, 3)}, []int{1}, []contract.Usage{use(2, 3)}, 0, contract.OutcomeExhausted},
		{"held after a reask", false, 1, [][]contract.Event{empty(metadata("hidden"), 0, 0), empty(metadata("hidden"), 2, 3), done}, []int{1, 1, 2}, []contract.Usage{use(2, 3), use(5, 7)}, 1, contract.OutcomeSuccess},
		{"released", true, 1, [][]contract.Event{empty(thought("shown"), 2, 3)}, []int{1}, []contract.Usage{use(2, 3)}, 0, contract.OutcomeExhausted},
		{"released without usage", true, 1, [][]contract.Event{empty(thought("shown"), 0, 0), done}, []int{1, 1}, []contract.Usage{use(5, 7)}, 1, contract.OutcomeSuccess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var seqs []int
				f := newFx(t, continuationFixture, withMeter("meter"), func(f *fx) {
					f.kind.retries = tc.retries
					f.ups[1].thinking = func() (bool, error) { return tc.thinking, nil }
					f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						seqs = append(seqs, at.Seq)
						if len(seqs) > len(tc.replies) {
							return contract.Reply{}, errors.New("unexpected send")
						}
						return contract.Reply{Stream: f.stream(tc.replies[len(seqs)-1]...)}, nil
					}
				})
				t.Cleanup(f.stop)
				c := refusalRun(t, f, true)
				out := c.handle()
				c.close(out)
				if !slices.Equal(seqs, tc.seqs) || !reflect.DeepEqual(f.meters[0].recorded, tc.recorded) || out.Kind != tc.outcome {
					t.Fatalf("seqs=%v recorded=%v out=%+v", seqs, f.meters[0].recorded, out)
				}
				if f.count(SlotEngine, "", EventEmptyReask) != tc.reasks || f.count(SlotEngine, "", EventContinuation) != 0 || f.count(SlotEngine, "", EventEmptyExhausted) != 0 {
					t.Fatalf("counts=%v", f.g.Counts())
				}
				if failed := out.Kind != contract.OutcomeSuccess; tc.thinking && failed != (len(f.in.streamErrs) == 1) {
					t.Fatalf("stream errors=%v out=%+v", f.in.streamErrs, out)
				}
				synctest.Wait()
				recs := recordsOf(f.obs.records(), contract.RecordAttempt)
				if len(recs) != len(tc.recorded) {
					t.Fatalf("attempt records=%v", recs)
				}
				for i, rec := range recs {
					if failed := i < len(recs)-1 || tc.outcome != contract.OutcomeSuccess; rec.Seq != i+1 || !reflect.DeepEqual(rec.Usage, tc.recorded[i]) || failed != (rec.Category == contract.Transient) {
						t.Fatalf("attempt record %d=%+v", i, rec)
					}
				}
			})
		})
	}
}

func TestContinuationSettlesChainOnce(t *testing.T) {
	for _, probe := range []bool{false, true} {
		t.Run(map[bool]string{false: "closed", true: "half open"}[probe], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				limits := admission.Limits{MaxConcurrency: 1, MaxRPM: 1}
				var times []time.Time
				cut := &contract.Failure{Category: contract.Transient, Status: 429, Pushback: true}
				f := newFx(t, continuationFixture, withMeter("meter"), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}), func(f *fx) {
					f.accounts[0].Limits = limits
					f.kind.measures = cacheMeasures
					f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						times = append(times, time.Now())
						if busy := f.eng.admit.Busy("a1"); busy != 1 {
							t.Fatalf("busy during chain=%d", busy)
						}
						st, _ := f.brk("a1")
						if probe && st.State != breaker.HalfOpen || !probe && st.Samples != 0 {
							t.Fatalf("health changed before chain ended: %+v", st)
						}
						if at.Seq == 1 {
							return contract.Reply{Stream: f.stream(content("hel"), usageEv(useCache(7, 0, 2)), errEv(cut))}, nil
						}
						if len(f.sessions()) != 1 {
							t.Fatal("session forgotten before continuation")
						}
						return contract.Reply{Stream: f.stream(content("lo"), usageEv(useCache(11, 1, 3)), endEv())}, nil
					}
				})
				t.Cleanup(f.stop)
				f.seed("a1", 0, 4, 0)
				if probe {
					cand, _ := f.acct.Candidates("m", time.Now(), nil, nil)
					tk, _ := f.eng.breakers.Enter("a1", cand[0].Generation, time.Now(), "seed")
					f.eng.breakers.Write(tk, time.Now(), breaker.Failure, 1)
					time.Sleep(time.Minute)
				}
				c := refusalRun(t, f, true)
				c.r = f.req(sessionBody("m", "S", 2, false, true))
				out := c.handle()
				c.close(out)
				st, _ := f.brk("a1")
				if out.Kind != contract.OutcomeSuccess || c.seq != 2 || c.sent != 1 || c.led.counted != 0 || c.led.rows != ([5]int{}) || c.led.rounds != 1 {
					t.Fatalf("out=%+v seq=%d sent=%d ledger=%+v", out, c.seq, c.sent, c.led)
				}
				if st.State != breaker.Closed || st.Failures != 0 || st.Consecutive != 0 || st.Samples != 1 {
					t.Fatalf("breaker=%+v", st)
				}
				if probe && (f.count(SlotEngine, "", breaker.EventHalfOpen) != 1 || f.count(SlotEngine, "", breaker.EventClosed) != 1) {
					t.Fatalf("counts=%v", f.g.Counts())
				}
				if f.eng.admit.Busy("a1") != 0 || f.eng.admit.Ready("a1", admission.Limits{MaxRPM: 1}) {
					t.Fatal("slot leaked or minute reservation changed")
				}
				cands, back := f.acct.Candidates("m", time.Now(), nil, nil)
				if len(cands) != 1 || !back.IsZero() || len(f.sessions()) != 1 || f.count(SlotEngine, "", EventAffinityDropped) != 0 {
					t.Fatalf("candidates=%v back=%v sessions=%v", cands, back, f.sessions())
				}
				if len(times) != 2 || times[1].Sub(times[0]) != time.Second {
					t.Fatalf("times=%v", times)
				}
				meter := f.meters[0]
				if len(meter.recorded) != 2 || meter.recorded[0]["in"].Value != 7 || meter.recorded[1]["in"].Value != 11 || meter.tries[0].Seq != 1 || meter.tries[1].Seq != 2 {
					t.Fatalf("meter usage=%v tries=%v", meter.recorded, meter.tries)
				}
				if f.count(SlotEngine, "", EventContinuation) != 1 || f.count(SlotEngine, "", EventContinuationSuccess) != 1 {
					t.Fatalf("counts=%v", f.g.Counts())
				}
			})
		})
	}
}

func TestContinuationExhaustionMatchesOriginalCut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		type state struct {
			account  contract.State
			breaker  breaker.Status
			ledger   ledger
			sessions []contract.AffinityRecord
			outcome  contract.Outcome
		}
		var states []state
		for _, enabled := range []bool{false, true} {
			var times []time.Time
			f := newFx(t, continuationFixture, withMeter("meter"), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}), func(f *fx) {
				f.accounts[0].Limits = admission.Limits{MaxConcurrency: 1, MaxRPM: 1}
				f.ups[1].prefill = func(contract.UpstreamAccount, string) bool { return enabled }
				f.ups[1].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
					times = append(times, time.Now())
					return contract.Reply{Stream: f.stream(content("hel"), usageEv(use(1, 1)), errEv(&contract.Failure{Category: contract.Transient, Status: 429, Pushback: true, Message: "cut"}))}, nil
				}
			})
			t.Cleanup(f.stop)
			f.seed("a1", 0, 4, 0)
			c := refusalRun(t, f, true)
			c.r = f.req(sessionBody("m", "S", 2, false, true))
			out := c.handle()
			c.close(out)
			st, _ := f.brk("a1")
			st.Until = time.Time{}
			snapshot := f.eng.AccountState(time.Now())
			for i := range snapshot.Cooldowns {
				snapshot.Cooldowns[i].Until = time.Time{}
			}
			led := c.led
			led.start = time.Time{}
			led.productive = 0
			states = append(states, state{snapshot, st, led, f.sessions(), out})
			want := 1
			if enabled {
				want = 3
			}
			if len(times) != want || len(f.meters[0].recorded) != want || len(f.in.streamErrs) != 1 || f.eng.admit.Busy("a1") != 0 {
				t.Fatalf("times=%v usage=%v errors=%v", times, f.meters[0].recorded, f.in.streamErrs)
			}
			if enabled && (times[1].Sub(times[0]) != time.Second || times[2].Sub(times[1]) != 2*time.Second) {
				t.Fatalf("intervals=%v", times)
			}
		}

		states[0].ledger.last = nil
		states[1].ledger.last = nil
		if !reflect.DeepEqual(states[0], states[1]) {
			t.Fatalf("disabled=%+v enabled=%+v", states[0], states[1])
		}
	})
}

func TestContinuationEligibility(t *testing.T) {
	for _, tc := range []struct {
		name   string
		events []contract.Event
		setup  func(*fx)
		stream bool
		sends  int
	}{
		{name: "refusal", events: []contract.Event{content("hel"), errEv(safetyRefusal("refused"))}, stream: true, sends: 1},
		{name: "irreversible", events: []contract.Event{{Class: contract.EventIrreversible, Raw: []byte("tool")}, errEv(fail())}, stream: true, sends: 1},
		{name: "metadata only", events: []contract.Event{metadata(strings.Repeat("x", streamHoldBytes+1)), errEv(fail())}, stream: true, sends: 1},
		{name: "prefill false", events: []contract.Event{content("hel"), errEv(fail())}, setup: func(f *fx) { f.ups[1].prefill = func(contract.UpstreamAccount, string) bool { return false } }, stream: true, sends: 1},
		{name: "no translator", events: []contract.Event{content("hel"), errEv(fail())}, setup: func(f *fx) { f.ups[1].proto = protoIn }, stream: true, sends: 1},
		{name: "non streaming", setup: func(f *fx) { noRetries(f) }, sends: 1},
		{name: "held failover", events: []contract.Event{metadata("discard"), errEv(fail())}, setup: func(f *fx) {
			f.accounts = append(f.accounts, account.Account{ID: "a2", Adapter: "up2", Models: []string{"m"}})
		}, stream: true, sends: 2},
		{name: "kind cannot continue", events: []contract.Event{content("hel"), errEv(fail())}, setup: func(f *fx) { f.kinds["v1"] = f.kind }, stream: true, sends: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				continued := 0
				f := newFx(t, continuationFixture, func(f *fx) {
					f.kinds["v1"] = continuingKind{Kind: f.kind, next: func(context.Context, *contract.Call, []contract.Event) (any, contract.EventFilter, error) {
						continued++
						return reqIR{}, nil, nil
					}}
					if tc.setup != nil {
						tc.setup(f)
					}
					f.ups[1].send = func(_ context.Context, call *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						if !call.Stream {
							return contract.Reply{}, &contract.Failure{Category: contract.RequestRejected, Status: 400}
						}
						if at.Target.AccountID == "a2" {
							return contract.Reply{Stream: f.stream(content("winner"), endEv())}, nil
						}
						return contract.Reply{Stream: f.stream(tc.events...)}, nil
					}
				})
				defer f.stop()
				f.serve(tc.stream)
				_, tries, _ := f.ups[1].sent()
				if len(tries) != tc.sends || continued != 0 {
					t.Fatalf("tries=%v Continue=%d", tries, continued)
				}
				if tc.name == "held failover" && (len(f.in.events) != 2 || string(f.in.events[0].Raw) != "t:winner") {
					t.Fatalf("held content leaked: %v", f.in.events)
				}
			})
		})
	}
	for _, tc := range []struct {
		name   string
		events []contract.Event
		want   bool
	}{
		{"nothing", nil, false},
		{"metadata", []contract.Event{metadata("head")}, false},
		{"thinking and usage", []contract.Event{metadata("head"), thought("think"), usageEv(use(1, 0))}, true},
		{"content", []contract.Event{content("hel")}, true},
		{"irreversible", []contract.Event{content("hel"), {Class: contract.EventIrreversible}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := resumablePrefix(tc.events); got != tc.want {
				t.Fatalf("resumable=%v", got)
			}
		})
	}
}

func TestContinuationStreamStatusAndWatchdog(t *testing.T) {
	for _, watchdog := range []bool{false, true} {
		t.Run(map[bool]string{false: "status 400", true: "watchdog"}[watchdog], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, continuationFixture, streamDefaults, func(f *fx) {
					f.ups[1].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						if at.Seq > 1 {
							return contract.Reply{Stream: f.stream(content("lo"), endEv())}, nil
						}
						if watchdog {
							return contract.Reply{Stream: timed(ctx, []contract.Event{content("hel")})}, nil
						}
						return contract.Reply{Stream: f.stream(content("hel"), errEv(&contract.Failure{Category: contract.RequestRejected, Status: 400, Message: "stream cut"}))}, nil
					}
				})
				defer f.stop()
				f.serve(true)
				f.wantOutcome(contract.OutcomeSuccess, 200)
				if f.j.count("up2.Send") != 2 || len(f.in.streamErrs) != 0 {
					t.Fatalf("journal=%v errors=%v", f.j.all(), f.in.streamErrs)
				}
				st, _ := f.brk("a1")
				if st.Failures != 0 || st.Samples != 1 {
					t.Fatalf("breaker=%+v", st)
				}
				if watchdog && f.count(SlotEngine, "", EventWatchdog) != 1 {
					t.Fatal("watchdog was not exercised")
				}
			})
		})
	}
}

func TestContinuationOpeningFailures(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		status                int
		refused, success      bool
		wantSends, wantStatus int
	}{
		{"429 then succeeds", 429, false, true, 3, 200},
		{"429 exhausted", 429, false, false, 3, 429},
		{"503 exhausted", 503, false, false, 3, 503},
		{"connection exhausted", 0, false, false, 3, 0},
		{"400 remembered", 400, true, false, 2, 0},
		{"400 not remembered", 400, false, false, 2, 400},
		{"404 not remembered", 404, false, false, 2, 404},
		{"422 remembered", 422, true, false, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cut := &contract.Failure{Category: contract.Transient, Message: "original cut"}
				prefill := true
				f := newFx(t, continuationFixture, func(f *fx) {
					f.accounts[0].Limits = admission.Limits{MaxConcurrency: 1, MaxRPM: 1}
					f.ups[1].prefill = func(contract.UpstreamAccount, string) bool { return prefill }
					f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						if at.Seq == 1 {
							return contract.Reply{Stream: f.stream(content("hel"), errEv(cut))}, nil
						}
						if at.Seq == 3 && tc.success {
							return contract.Reply{Stream: f.stream(content("lo"), endEv())}, nil
						}
						prefill = !tc.refused
						failure := &contract.Failure{Category: contract.Transient, Status: tc.status, Message: "opening failure"}
						if tc.status == 429 {
							failure.Pushback = true
						}
						if tc.status == 0 {
							failure.Unreached = true
						}
						if tc.status == 400 || tc.status == 404 || tc.status == 422 {
							failure.Category = contract.RequestRejected
						}
						return contract.Reply{}, failure
					}
				})
				defer f.stop()
				f.serve(true)
				if f.j.count("up2.Send") != tc.wantSends {
					t.Fatalf("journal=%v", f.j.all())
				}
				st, _ := f.brk("a1")
				failures := 1
				if tc.success {
					failures = 0
				}
				if st.Failures != failures || st.Samples != 1 || f.eng.admit.Busy("a1") != 0 {
					t.Fatalf("breaker=%+v busy=%d", st, f.eng.admit.Busy("a1"))
				}
				cands, back := f.acct.Candidates("m", time.Now(), nil, nil)
				if len(cands) != 1 || !back.IsZero() {
					t.Fatalf("opening failure cooled account: candidates=%v back=%v", cands, back)
				}
				if tc.success {
					f.wantOutcome(contract.OutcomeSuccess, 200)
				} else {
					if len(f.in.streamErrs) != 1 {
						t.Fatalf("errors=%v", f.in.streamErrs)
					}
					o := f.in.streamErrs[0]
					if o.Status != tc.wantStatus {
						t.Fatalf("caller error=%+v", o)
					}
					if tc.refused && o.Message != "" {
						t.Fatalf("original transient outcome was replaced: %+v", o)
					}
				}
				if tc.refused && f.count(SlotEngine, "", EventContinuationRefused) != 1 {
					t.Fatal("no refused continuation event")
				}
			})
		})
	}
}

func TestContinuationKindFailures(t *testing.T) {
	for _, mode := range []string{"continue error", "continue panic", "filter error", "filter panic", "filter class"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, continuationFixture, func(f *fx) {
					f.accounts[0].Limits = admission.Limits{MaxConcurrency: 1}
					f.kinds["v1"] = continuingKind{Kind: f.kind, next: func(_ context.Context, call *contract.Call, _ []contract.Event) (any, contract.EventFilter, error) {
						if mode == "continue error" {
							return nil, nil, errors.New("kind failed")
						}
						if mode == "continue panic" {
							panic("kind failed")
						}
						return call.IR, func(contract.Event) ([]contract.Event, error) {
							if mode == "filter panic" {
								panic("filter failed")
							}
							if mode == "filter error" {
								return nil, errors.New("filter failed")
							}
							return []contract.Event{endEv()}, nil
						}, nil
					}}
					f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						if at.Seq == 1 {
							return contract.Reply{Stream: f.stream(content("hel"), errEv(fail()))}, nil
						}
						return contract.Reply{Stream: f.stream(content("lo"), endEv())}, nil
					}
				})
				defer f.stop()
				f.serve(true)
				f.wantOutcome(contract.OutcomeInternal, 500)
				st, _ := f.brk("a1")
				if st.Failures != 1 || st.Samples != 1 || f.eng.admit.Busy("a1") != 0 || f.count(hook.SlotKind, "kind", hook.EventInternal) != 1 {
					t.Fatalf("breaker=%+v counts=%v", st, f.g.Counts())
				}
				if strings.HasSuffix(mode, "panic") && f.count(hook.SlotKind, "kind", hook.EventPanic) != 1 {
					t.Fatal("panic not guarded")
				}
			})
		})
	}
}

func TestContinuationJournalsFilteredEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var prefixes [][]contract.Event
		f := newFx(t, continuationFixture, func(f *fx) {
			f.kinds["v1"] = continuingKind{Kind: f.kind, next: func(_ context.Context, call *contract.Call, evs []contract.Event) (any, contract.EventFilter, error) {
				prefixes = append(prefixes, slices.Clone(evs))
				buffered := false
				return call.IR, func(ev contract.Event) ([]contract.Event, error) {
					switch ev.Class {
					case contract.EventThinking:
						return nil, nil
					case contract.EventContent:
						if !buffered {
							buffered = true
							return nil, nil
						}
						a, b := ev, ev
						a.Raw = []byte("one")
						b.Raw = []byte("two")
						return []contract.Event{a, b}, nil
					}
					return []contract.Event{ev}, nil
				}, nil
			}}
			f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				if at.Seq == 1 {
					return contract.Reply{Stream: f.stream(content("hel"), errEv(fail()))}, nil
				}
				if at.Seq == 2 {
					return contract.Reply{Stream: f.stream(thought("drop"), content("held"), content("split"), errEv(fail()))}, nil
				}
				return contract.Reply{Stream: f.stream(content("held"), content("split"), endEv())}, nil
			}
		})
		defer f.stop()
		r := f.serve(true)
		if r.Body.String() != "t:hel\none\ntwo\none\ntwo\nt:end\n" {
			t.Fatalf("body=%q", r.Body.String())
		}
		if len(prefixes) != 2 || len(prefixes[0]) != 1 || len(prefixes[1]) != 3 || string(prefixes[1][1].Raw) != "one" || string(prefixes[1][2].Raw) != "two" {
			t.Fatalf("prefixes=%v", prefixes)
		}
		if len(f.kind.answers) != 1 || len(f.kind.answers[0].Events) != 6 {
			t.Fatalf("Complete=%v", f.kind.answers)
		}
	})
}

type cacheContinuingKind struct {
	*fakeCacheKind
	next contract.ContinuableKind
}

func (k cacheContinuingKind) Continue(ctx context.Context, c *contract.Call, e []contract.Event) (any, contract.EventFilter, error) {
	ir, filter, err := k.next.Continue(ctx, c, e)
	if err != nil {
		return nil, nil, fmt.Errorf("cacheable kind continuation: %w", err)
	}
	return ir, filter, nil
}

func TestContinuationCachesWholeAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, continuationFixture, func(f *fx) {
			next := f.kinds["v1"].(contract.ContinuableKind)
			withCache(nil)(f)
			f.kinds["v1"] = cacheContinuingKind{fakeCacheKind: f.kinds["v1"].(*fakeCacheKind), next: next}
			f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				if at.Seq == 1 {
					return contract.Reply{Stream: f.stream(content("hel"), errEv(fail()))}, nil
				}
				return contract.Reply{Stream: f.stream(content("lo"), endEv())}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		if len(f.cache.stored) != 1 || string(f.cache.stored[0].Raw) != "t:helt:lo" || f.j.count("kind.Complete") != 1 {
			t.Fatalf("cache=%v answers=%v", f.cache.stored, f.kind.answers)
		}
		if f.j.count("up2.Send") != 2 {
			t.Fatal("not a continuation")
		}
	})
}

func TestContinuationAndEmptyWaitStops(t *testing.T) {
	for _, empty := range []bool{false, true} {
		for _, reason := range []string{"caller", "deadline", "stalled"} {
			t.Run(map[bool]string{false: "continue", true: "empty"}[empty]+"/"+reason, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					var c *run
					f := newFx(t, continuationFixture, func(f *fx) {
						if reason == "deadline" {
							f.kind.deadline = 500 * time.Millisecond
						}
						f.accounts[0].Limits = admission.Limits{MaxConcurrency: 1}
						f.ups[1].send = func(_ context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
							if reason == "caller" {
								time.AfterFunc(500*time.Millisecond, cancel)
							}
							if reason == "stalled" {
								c.scope.StopStalled()
							}
							failure := fail()
							ev := content("hel")
							if empty {
								failure = emptyFailure()
								ev = thought("think")
							}
							return contract.Reply{Stream: f.stream(ev, errEv(failure))}, nil
						}
					})
					t.Cleanup(f.stop)
					c = refusalRun(t, f, true)
					c.r = f.req(body("m", true)).WithContext(ctx)
					began := time.Now()
					out := c.handle()
					c.close(out)
					elapsed := 500 * time.Millisecond
					if reason == "stalled" {
						elapsed = 0
					}
					if f.j.count("up2.Send") != 1 || c.seq != 1 || time.Since(began) != elapsed || f.eng.admit.Busy("a1") != 0 {
						t.Fatalf("seq=%d elapsed=%v journal=%v", c.seq, time.Since(began), f.j.all())
					}
					want := contract.OutcomeCanceled
					if reason != "caller" {
						want = contract.OutcomeStalled
						if reason == "deadline" {
							want = contract.OutcomeDeadline
						}
					}
					if out.Kind != want {
						t.Fatalf("out=%+v", out)
					}
					st, _ := f.brk("a1")

					if !empty && reason != "stalled" && st.Failures != 1 {
						t.Fatalf("breaker=%+v", st)
					}
				})
			})
		}
	}
}

func TestEmptyReplyMatesLastAndNoResult(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "whole", true: "stream"}[stream], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var asked []string
				f := newFx(t, continuationFixture, withPolicy("online", fallbackOnline()), withModels(map[string]ModelPolicy{"m": {Policy: "online", Fallback: []string{"n"}}}), func(f *fx) {
					f.policies["online"].(*fakePolicy).table.Transient.Count = true
					f.accounts = []account.Account{{ID: "a", Adapter: "up2", Models: []string{"m"}}, {ID: "b", Adapter: "up2", Models: []string{"m"}}, {ID: "c", Adapter: "up2", Models: []string{"n"}}}
					f.ups[1].send = func(_ context.Context, call *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						asked = append(asked, at.Target.AccountID)
						if at.Target.AccountID == "a" {
							if !call.Stream {
								return contract.Reply{}, emptyFailure()
							}
							return contract.Reply{Stream: f.stream(metadata("hidden"), errEv(emptyFailure()))}, nil
						}
						if at.Target.AccountID == "c" {
							return contract.Reply{}, &contract.Failure{Category: contract.Transient}
						}
						if !call.Stream {
							return contract.Reply{Result: defaultResult()}, nil
						}
						return contract.Reply{Stream: f.stream(content("winner"), endEv())}, nil
					}
				})
				t.Cleanup(f.stop)
				c := refusalRun(t, f, stream)
				out := c.handle()
				c.close(out)
				want := []string{"a", "c", "b"}
				if stream {
					want = []string{"a", "a", "c", "b"}
				}
				if !slices.Equal(asked, want) || out.Kind != contract.OutcomeSuccess || c.led.counted != 2 || c.led.rows[2] != 2 {
					t.Fatalf("asked=%v out=%+v ledger=%+v", asked, out, c.led)
				}
				st, _ := f.brk("a")
				if st.Samples != 0 || st.Failures != 0 || st.Health != 1 {
					t.Fatalf("breaker=%+v", st)
				}
				cands, back := f.acct.Candidates("m", time.Now(), nil, nil)
				if len(cands) != 2 || !back.IsZero() {
					t.Fatal("empty reply cooled account")
				}
				if f.count(SlotEngine, "", EventContinuation) != 0 {
					t.Fatal("empty reply was continued")
				}
			})
		})
	}
}

func TestEmptyReplyRetryTiers(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mode      string
		retries   uint64
		intervals []time.Duration
	}{
		{"held not last", "held", 1, []time.Duration{time.Second}},
		{"held last", "last", 2, []time.Duration{time.Second, 2 * time.Second}},
		{"thinking released", "thinking", 3, []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}},
		{"hold limit released", "limit", 2, []time.Duration{time.Second, 2 * time.Second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var times []time.Time
				f := newFx(t, continuationFixture, noRetries, func(f *fx) {
					if tc.mode == "held" || tc.mode == "limit" {
						f.accounts = append(f.accounts, account.Account{ID: "a2", Adapter: "up2", Models: []string{"m"}})
					}
					f.ups[1].thinking = func() (bool, error) { return tc.mode == "thinking", nil }
					f.ups[1].send = func(_ context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						times = append(times, time.Now())
						ev := metadata("hidden")
						if tc.mode == "thinking" {
							ev = thought("retained")
						}
						if tc.mode == "limit" {
							ev = metadata(strings.Repeat("x", streamHoldBytes+1))
						}
						return contract.Reply{Stream: f.stream(ev, errEv(emptyFailure()))}, nil
					}
				})
				t.Cleanup(f.stop)
				c := refusalRun(t, f, true)
				out := c.handle()
				c.close(out)
				if len(times) != len(tc.intervals)+1 || c.seq != 1 || f.j.count("tr.Request") != 1 {
					t.Fatalf("times=%v seq=%d journal=%v", times, c.seq, f.j.all())
				}
				for i, d := range tc.intervals {
					if got := times[i+1].Sub(times[i]); got != d {
						t.Fatalf("interval %d=%v want=%v", i, got, d)
					}
				}
				st, _ := f.brk("a1")
				if st.Samples != 0 || st.Failures != 0 {
					t.Fatalf("breaker=%+v", st)
				}
				if f.count(SlotEngine, "", EventEmptyReask) != tc.retries || f.count(SlotEngine, "", EventEmptyExhausted) != 1 {
					t.Fatalf("counts=%v", f.g.Counts())
				}
				if tc.mode == "thinking" && len(f.in.events) != 4 {
					t.Fatalf("thoughts=%v", f.in.events)
				}
				released := tc.mode == "thinking" || tc.mode == "limit"
				if released && (len(f.in.streamErrs) != 1 || c.led.counted != 0) {
					t.Fatalf("errors=%v ledger=%+v", f.in.streamErrs, c.led)
				}
				if !released && (len(f.in.events) != 0 || c.led.counted != 1) {
					t.Fatalf("events=%v ledger=%+v", f.in.events, c.led)
				}
				if out.Kind != contract.OutcomeExhausted {
					t.Fatalf("outcome=%+v", out)
				}
			})
		})
	}
}

func TestEmptyReplyKeepsReleasedThinking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sends := 0
		f := newFx(t, continuationFixture, func(f *fx) {
			f.ups[1].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				sends++
				if sends == 1 {
					return contract.Reply{Stream: f.stream(thought("old"), errEv(emptyFailure()))}, nil
				}
				return contract.Reply{Stream: f.stream(thought("new"), content("done"), endEv())}, nil
			}
		})
		defer f.stop()
		r := f.serve(true)
		if r.Body.String() != "t:old\nt:new\nt:done\nt:end\n" || f.j.count("tr.Request") != 1 {
			t.Fatalf("body=%q journal=%v", r.Body.String(), f.j.all())
		}
		f.wantOutcome(contract.OutcomeSuccess, 200)
	})
}

func TestEmptyReplyWithoutTranslationDoesNotReask(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, noRetries, sendErr(emptyFailure()))
		defer f.stop()
		f.serve(true)
		if f.j.count("up.Send") != 1 || f.count(SlotEngine, "", EventEmptyReask) != 0 {
			t.Fatalf("journal=%v", f.j.all())
		}
		st, _ := f.brk("a1")
		if st.Samples != 0 {
			t.Fatalf("breaker=%+v", st)
		}
	})
}

func TestContinuationEmptyReplyUsesSameFilter(t *testing.T) {
	for _, exhaust := range []bool{false, true} {
		t.Run(map[bool]string{false: "succeeds", true: "exhausts"}[exhaust], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				continued, filtered := 0, 0
				var seqs []int
				f := newFx(t, continuationFixture, func(f *fx) {
					f.kinds["v1"] = continuingKind{Kind: f.kind, next: func(_ context.Context, call *contract.Call, _ []contract.Event) (any, contract.EventFilter, error) {
						continued++
						return call.IR, func(ev contract.Event) ([]contract.Event, error) {
							filtered++
							if ev.Class == contract.EventThinking {
								return nil, nil
							}
							return []contract.Event{ev}, nil
						}, nil
					}}
					f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						seqs = append(seqs, at.Seq)
						if at.Seq == 1 {
							return contract.Reply{Stream: f.stream(thought("prefix"), errEv(fail()))}, nil
						}
						if exhaust || len(seqs) < 4 {
							return contract.Reply{Stream: f.stream(thought("drop"), errEv(emptyFailure()))}, nil
						}
						return contract.Reply{Stream: f.stream(content("done"), endEv())}, nil
					}
				})
				defer f.stop()
				r := f.serve(true)
				want := []int{1, 2, 2, 2}
				if exhaust {
					want = append(want, 2)
				}
				if !slices.Equal(seqs, want) || continued != 1 || f.j.count("tr.Request") != 2 || filtered != 4 {
					t.Fatalf("seqs=%v continue=%d filtered=%d", seqs, continued, filtered)
				}
				st, _ := f.brk("a1")
				if st.Failures != 0 {
					t.Fatalf("breaker=%+v", st)
				}
				if exhaust {
					if st.Samples != 0 || len(f.in.streamErrs) != 1 || r.Body.String() != "t:prefix\n" {
						t.Fatalf("breaker=%+v body=%q errors=%v", st, r.Body.String(), f.in.streamErrs)
					}
				} else {
					if st.Samples != 1 || r.Body.String() != "t:prefix\nt:done\nt:end\n" {
						t.Fatalf("breaker=%+v body=%q", st, r.Body.String())
					}
				}
			})
		})
	}
}

func TestContinuationEarlyFinishPaths(t *testing.T) {
	for _, mode := range []string{"unsupported", "translation failure", "rewrite stopped", "bad reply shape", "send panic"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rewrites := 0
				var c *run
				f := newFx(t, continuationFixture, withMeter("meter"), func(f *fx) {
					f.accounts[0].Limits = admission.Limits{MaxConcurrency: 1}
					f.transforms = append(f.transforms, &fakeTransform{f: f, id: "rewrite", try: func(b []byte) ([]byte, error) {
						rewrites++
						if rewrites == 2 && mode == "rewrite stopped" {
							c.scope.StopStalled()
							return b, nil
						}
						return b, nil
					}})
					f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						if at.Seq == 1 {
							if mode == "unsupported" {
								f.translator.reqErr = &contract.Unsupported{Feature: "feature-a"}
							}
							if mode == "translation failure" {
								f.translator.reqErr = errors.New("translator failed")
							}
							return contract.Reply{Stream: f.stream(content("hel"), usageEv(use(1, 1)), errEv(fail()))}, nil
						}
						if mode == "send panic" {
							panic("send failed")
						}
						return contract.Reply{Result: defaultResult()}, nil
					}
				})
				t.Cleanup(f.stop)
				c = refusalRun(t, f, true)
				out := c.handle()
				c.close(out)
				st, _ := f.brk("a1")
				if st.Failures != 1 || st.Samples != 1 || f.eng.admit.Busy("a1") != 0 {
					t.Fatalf("breaker=%+v busy=%d", st, f.eng.admit.Busy("a1"))
				}
				if f.count(SlotEngine, "", EventTranslatorUnsupported) != 0 {
					t.Fatal("chain fell through candidate skipping")
				}
				cands, back := f.acct.Candidates("m", time.Now(), nil, nil)
				if len(cands) != 1 || !back.IsZero() {
					t.Fatal("send-side chain failure cooled account")
				}
				if len(f.in.streamErrs) != 1 || f.j.count("rewrite.RewriteTry") != 2 {
					t.Fatalf("errors=%v journal=%v", f.in.streamErrs, f.j.all())
				}
				if mode == "unsupported" || mode == "bad reply shape" || mode == "send panic" {
					if out.Kind != contract.OutcomeInternal {
						t.Fatalf("outcome=%+v", out)
					}
				}
			})
		})
	}
}

func TestContinuationPrefillPanicDegradesWithContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, continuationFixture, func(f *fx) {
			f.ups[1].prefill = func(contract.UpstreamAccount, string) bool { panic("prefill failed") }
			f.ups[1].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{Stream: f.stream(content("hel"), errEv(fail()))}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		if f.j.count("up2.Send") != 1 || f.count(SlotEngine, "", EventPrefillPanic) != 1 || f.count(hook.SlotUpstream, "up-up2", hook.EventDegraded) != 1 {
			t.Fatalf("counts=%v journal=%v", f.g.Counts(), f.j.all())
		}
		for _, line := range f.logged("ERROR") {
			if line["msg"] == "continuation capability panicked" {
				if line["call"] == "" || line["account"] != "a1" || line["model"] != "m" || line["retry"] != float64(0) {
					t.Fatalf("context=%v", line)
				}
				return
			}
		}
		t.Fatal("no capability diagnostic with call context")
	})
}

func TestContinuationFinalFailureSelection(t *testing.T) {
	for _, ending := range []string{"http", "cut", "caller", "deadline", "complete"} {
		t.Run(ending, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				opening := &contract.Failure{Category: contract.Transient, Status: 429, Pushback: true, Message: "last HTTP error", Protocol: protoUp, Raw: []byte("error-body"), Type: "limit", Code: "slow", Param: "input"}
				f := newFx(t, continuationFixture, func(f *fx) {
					if ending == "deadline" {
						f.kind.deadline = 1500 * time.Millisecond
					}
					if ending == "complete" {
						f.kind.complete = func(_ context.Context, _ *contract.Call, a contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
							return a, opening
						}
					}
					f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						if at.Seq == 1 {
							return contract.Reply{Stream: f.stream(content("hel"), errEv(fail()))}, nil
						}
						if at.Seq == 2 {
							if ending == "caller" {
								time.AfterFunc(500*time.Millisecond, cancel)
							}
							return contract.Reply{}, opening
						}
						switch ending {
						case "http":
							return contract.Reply{}, opening
						case "complete":
							return contract.Reply{Stream: f.stream(content("lo"), endEv())}, nil
						default:
							return contract.Reply{Stream: f.stream(content("part"), errEv(fail()))}, nil
						}
					}
				})
				t.Cleanup(f.stop)
				c := refusalRun(t, f, true)
				c.r = f.req(body("m", true)).WithContext(ctx)
				out := c.handle()
				c.close(out)
				switch ending {
				case "http":
					if out.Kind != contract.OutcomeRequestRejected || out.StatusCode() != 429 || out.Message != opening.Message || out.Protocol != opening.Protocol || string(out.Raw) != "error-body" || out.Type != "limit" || out.Code != "slow" || out.Param != "input" || c.continuationFailure != opening {
						t.Fatalf("outcome=%+v", out)
					}
					synctest.Wait()
					attempts := recordsOf(f.obs.records(), contract.RecordAttempt)
					failures := recordsOf(f.obs.records(), contract.RecordCallFailure)
					if len(attempts) != 3 || attempts[1].Category != contract.Transient || attempts[2].Status != 429 || len(failures) != 1 || failures[0].Outcome != contract.OutcomeRequestRejected || failures[0].Status != 429 {
						t.Fatalf("attempts=%v failures=%v", attempts, failures)
					}
				case "caller":
					if out.Kind != contract.OutcomeCanceled {
						t.Fatalf("out=%+v", out)
					}
				case "deadline":
					if out.Kind != contract.OutcomeDeadline {
						t.Fatalf("out=%+v", out)
					}
				default:
					if out.Kind != contract.OutcomeExhausted || out.StatusCode() != 503 || c.continuationFailure != nil {
						t.Fatalf("out=%+v marker=%v", out, c.continuationFailure)
					}
				}
				if ending != "http" && c.continuationFailure != nil {
					t.Fatal("an old HTTP failure was selected")
				}
			})
		})
	}
}

func TestEmptyReaskOpeningFailureEndsAttempt(t *testing.T) {
	for _, released := range []bool{false, true} {
		t.Run(map[bool]string{false: "held", true: "released"}[released], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				sends := 0
				f := newFx(t, continuationFixture, noRetries, func(f *fx) {
					if !released {
						f.accounts = append(f.accounts, account.Account{ID: "a2", Adapter: "up2", Models: []string{"m"}})
					}
					f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						sends++
						if at.Target.AccountID == "a2" {
							return contract.Reply{Stream: f.stream(content("winner"), endEv())}, nil
						}
						if sends == 1 {
							first := metadata("hidden")
							if released {
								first = thought("kept")
							}
							return contract.Reply{Stream: f.stream(first, errEv(emptyFailure()))}, nil
						}
						return contract.Reply{}, &contract.Failure{Category: contract.Transient, Status: 429, Pushback: true}
					}
				})
				t.Cleanup(f.stop)
				c := refusalRun(t, f, true)
				out := c.handle()
				c.close(out)
				wantSends, wantSeq := 2, 1
				if !released {
					wantSends, wantSeq = 3, 2
				}
				if sends != wantSends || c.seq != wantSeq || f.j.count("tr.Request") != wantSeq || f.count(SlotEngine, "", EventContinuation) != 0 || c.continuationFailure != nil {
					t.Fatalf("sends=%d seq=%d journal=%v", sends, c.seq, f.j.all())
				}

				if released && (out.Kind != contract.OutcomeExhausted || out.StatusCode() != 503) || !released && out.Kind != contract.OutcomeSuccess {
					t.Fatalf("out=%+v", out)
				}
				cands, _ := f.acct.Candidates("m", time.Now(), nil, nil)
				want := 0
				if !released {
					want = 1
				}
				if len(cands) != want {
					t.Fatalf("candidates=%v", cands)
				}
			})
		})
	}
}

func TestContinuationAndEmptyReaskKeepQuota(t *testing.T) {
	for _, empty := range []bool{false, true} {
		t.Run(map[bool]string{false: "continue", true: "empty"}[empty], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				sends := 0
				f := newFx(t, continuationFixture, func(f *fx) {
					f.ups[1].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
						sends++
						if sends == 1 {
							ev := content("hel")
							failure := fail()
							if empty {
								ev = metadata("hidden")
								failure = emptyFailure()
							}
							st := f.stream(ev, errEv(failure))
							st.quota = &contract.QuotaSignal{ObservedAt: time.Now(), Windows: []contract.QuotaWindow{{Name: "window", Used: 42}}}
							return contract.Reply{Stream: st}, nil
						}
						state := f.eng.AccountState(time.Now())
						if len(state.Quotas) != 1 || len(state.Quotas[0].Windows) != 1 || state.Quotas[0].Windows[0].Used != 42 {
							t.Fatalf("quota missing on resend: %+v", state.Quotas)
						}
						st, _ := f.brk("a1")
						if st.Samples != 0 {
							t.Fatalf("health settled early: %+v", st)
						}
						return contract.Reply{Stream: f.stream(content("done"), endEv())}, nil
					}
				})
				defer f.stop()
				f.serve(true)
				f.wantOutcome(contract.OutcomeSuccess, 200)
				if sends != 2 || len(f.eng.AccountState(time.Now()).Quotas) != 1 {
					t.Fatal("quota lost")
				}
			})
		})
	}
}

func TestContinuationKernelPanicReturnsResources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, continuationFixture, func(f *fx) {
			f.accounts[0].Limits = admission.Limits{MaxConcurrency: 1, MaxRPM: 1}
			f.logWrap = func(h slog.Handler) slog.Handler { return panicHandler{Handler: h, msg: EventContinuation} }
			f.ups[1].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{Stream: f.stream(content("hel"), errEv(fail()))}, nil
			}
		})
		defer f.stop()
		var panicked any
		func() { defer func() { panicked = recover() }(); f.serve(true) }()
		if panicked == nil || f.eng.admit.Busy("a1") != 0 {
			t.Fatalf("panic=%v busy=%d", panicked, f.eng.admit.Busy("a1"))
		}
		st, _ := f.brk("a1")
		if st.Failures != 1 || st.Samples != 1 {
			t.Fatalf("breaker=%+v", st)
		}
	})
}

func TestContinuationSendSafetyRefusalKeepsPriority(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		refusal := &contract.Failure{Category: contract.ResultInvalid, Refused: true, Status: 403, Message: "safety refusal", RetryAfter: time.Hour, Protocol: protoUp, Raw: []byte("refused-body"), Type: "safety", Code: "filtered", Param: "input", Header: http.Header{"Retry-After": {"3600"}}}
		f := newFx(t, continuationFixture, func(f *fx) {
			f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				if at.Seq == 1 {
					return contract.Reply{Stream: f.stream(content("hel"), errEv(fail()))}, nil
				}
				return contract.Reply{}, refusal
			}
		})
		t.Cleanup(f.stop)
		c := refusalRun(t, f, true)
		out := c.handle()
		c.close(out)
		if out.Kind != contract.OutcomeRequestRejected || out.StatusCode() != 400 || !c.safetyRefusalEnded || out.Message != refusal.Message || out.Protocol != protoUp || string(out.Raw) != "refused-body" || out.Type != "safety" || out.Code != "filtered" || out.Param != "input" || out.RetryAfter != 0 {
			t.Fatalf("out=%+v safety=%v", out, c.safetyRefusalEnded)
		}
		if len(f.in.streamErrs) != 1 || f.in.streamErrs[0].StatusCode() != 400 || f.in.streamErrs[0].RetryAfter != 0 || f.j.count("up2.Send") != 2 {
			t.Fatalf("errors=%v journal=%v", f.in.streamErrs, f.j.all())
		}
		st, _ := f.brk("a1")
		if st.Samples != 1 || st.Failures != 1 {
			t.Fatalf("breaker=%+v", st)
		}
	})
}

func TestEmptyReplyCanceledWaitKeepsFailureQuota(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		t.Run(map[bool]string{false: "caller", true: "deadline"}[deadline], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				f := newFx(t, continuationFixture, func(f *fx) {
					if deadline {
						f.kind.deadline = 500 * time.Millisecond
					}
					f.accounts = append(f.accounts, account.Account{ID: "a2", Adapter: "up2", Models: []string{"m"}})
					f.ups[1].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
						if !deadline {
							time.AfterFunc(500*time.Millisecond, cancel)
						}
						failure := emptyFailure()
						failure.Quota = &contract.QuotaSignal{ObservedAt: time.Now(), Windows: []contract.QuotaWindow{{Name: "window", Used: 55}}}
						return contract.Reply{Stream: f.stream(metadata("hidden"), errEv(failure))}, nil
					}
				})
				t.Cleanup(f.stop)
				c := refusalRun(t, f, true)
				c.r = f.req(body("m", true)).WithContext(ctx)
				out := c.handle()
				c.close(out)
				state := f.eng.AccountState(time.Now())
				if len(state.Quotas) != 1 || len(state.Quotas[0].Windows) != 1 || state.Quotas[0].Windows[0].Used != 55 {
					t.Fatalf("failure quota lost during retry wait: %+v", state.Quotas)
				}
				if f.j.count("up2.Send") != 1 {
					t.Fatal("sent after cancellation")
				}
				want := contract.OutcomeCanceled
				if deadline {
					want = contract.OutcomeDeadline
				}
				if out.Kind != want {
					t.Fatalf("out=%+v", out)
				}
			})
		})
	}
}
