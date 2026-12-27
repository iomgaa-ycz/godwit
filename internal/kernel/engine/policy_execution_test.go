package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func executionExperiment() contract.PolicyTable {
	p := experimentTable()
	p.Unreached = &contract.FailureRule{Retry: true, MaxFailures: contract.Unlimited}
	p.SourceDead = &contract.FailureRule{Retry: true, MaxFailures: contract.Unlimited}
	p.RequestRejected = &contract.FailureRule{Retry: true, MaxFailures: 15}
	return p
}

func executionOnline() contract.PolicyTable {
	p := executionExperiment()
	p.MaxRounds = policyPtr(contract.Limit(3))
	p.BackoffBase, p.BackoffMax = policyPtr(time.Second), policyPtr(2*time.Second)
	p.RoundWaitMax = policyPtr(contract.WaitLimit(8 * time.Second))
	p.StallWindow, p.Deadline = nil, nil
	p.OnFull = policyPtr(contract.FullEnd)
	p.RequestRejected = &contract.FailureRule{Count: true, MaxFailures: contract.Unlimited}
	return p
}

func (f *fx) policyReq(name string) *http.Request {
	r := f.req(body("m", false))
	r.Header.Set(contract.HeaderPolicy, name)
	return r
}

func TestExperimentKeepsTransientFailuresUntilStalled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("experiment", executionExperiment()), scripted(&l, func(int, string) error { return fail() }))
		defer f.stop()
		start := time.Now()
		rec := f.serveReq(f.policyReq("experiment"))

		if d := time.Since(start); d != 30*time.Minute+50*time.Millisecond {
			t.Fatalf("elapsed %v, want 30m0.05s", d)
		}
		if len(l.sent()) <= 3 || rec.Code != 503 || f.outcomeWritten().Kind != contract.OutcomeStalled {
			t.Fatalf("sends %d, status %d, outcome %+v", len(l.sent()), rec.Code, f.outcomeWritten())
		}
		if f.count(SlotEngine, "", EventRoundWaitTooLong) != 0 || f.count(SlotEngine, "", EventStalled) != 1 {
			t.Fatalf("events %v", f.g.Counts())
		}
	})
}

func TestExperimentRejectedRequestStopsWithFifteenthFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		rejected := &contract.Failure{Category: contract.RequestRejected, Status: 400, Message: "upstream refusal", Code: "refusal-code", Raw: []byte("refused"), Protocol: protoIn}
		f := newFx(t, withPolicy("experiment", executionExperiment()), accountsFor("a1", "a2"), scripted(&l, func(int, string) error { return rejected }))
		defer f.stop()
		rec := f.serveReq(f.policyReq("experiment"))
		if n := len(l.sent()); n != 15 {
			t.Fatalf("sends %d, want 15", n)
		}
		for i, id := range l.sent() {
			want := "a1"
			if i%2 == 1 {
				want = "a2"
			}
			if id != want {
				t.Fatalf("send %d with %s, want %s", i+1, id, want)
			}
		}
		o := f.outcomeWritten()
		if rec.Code != 400 || o.Kind != contract.OutcomeRequestRejected || o.Code != rejected.Code || string(o.Raw) != "refused" || o.Reason == contract.ReasonRetryExhausted {
			t.Fatalf("status %d, outcome %+v", rec.Code, o)
		}
		if f.count(SlotEngine, "", EventFailureLimit) != 1 || !strings.Contains(f.logs.String(), `"policy":"experiment"`) {
			t.Fatal("row limit missing policy log or counter")
		}
		wantPolicyLog(t, f, "the call ends on its failure row limit", "experiment")
	})
}

func TestExperimentWaitsForTenMinutePushback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("experiment", executionExperiment()), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				return pushedFor(10 * time.Minute)
			}
			return nil
		}))
		defer f.stop()
		if rec := f.serveReq(f.policyReq("experiment")); rec.Code != 200 {
			t.Fatalf("status %d", rec.Code)
		}

		if gaps := l.gaps(); len(gaps) != 1 || gaps[0] < 10*time.Minute || gaps[0] >= 10*time.Minute+2*time.Second {
			t.Fatalf("gaps %v", gaps)
		}
	})
}

func TestPolicyFullQueueWaitsOrEnds(t *testing.T) {
	for _, mode := range []string{"standard", "experiment"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				hold := make(chan struct{})
				var release sync.Once
				f := newFx(t, withPolicy("experiment", executionExperiment()), limitedAccounts(admission.Limits{MaxConcurrency: 1, QueueLimit: 1}), scripted(&l, holding(map[int]chan struct{}{1: hold})))
				defer f.stop()
				defer release.Do(func() { close(hold) })
				var holders sync.WaitGroup
				f.callFor(&holders, "oa1")
				synctest.Wait()
				f.callFor(&holders, "oa1")
				synctest.Wait()
				done := make(chan *httptest.ResponseRecorder, 1)
				go func() { done <- f.serveReq(f.policyReq(mode)) }()
				synctest.Wait()
				if f.eng.admit.Busy("a1") != 1 || f.eng.admit.Waiting("a1") != 1 || f.count(SlotEngine, "", EventAdmissionRejected) != 1 {
					t.Fatal("third call did not meet the actual full queue")
				}
				if mode == "standard" {
					select {
					case rec := <-done:
						f.wantExhausted(rec, time.Second)
					default:
						t.Fatal("standard call did not end on queue rejection")
					}
				} else {
					select {
					case rec := <-done:
						t.Fatalf("experiment ended with status %d while queue full", rec.Code)
					default:
					}
					if f.count(SlotEngine, "", EventFullWait) != 1 {
						t.Fatal("capacity wait not counted")
					}
					wantPolicyLog(t, f, "the call waits for capacity in another round", "experiment")
				}
				release.Do(func() { close(hold) })
				holders.Wait()
				if mode == "experiment" {
					rec := <-done
					if rec.Code != 200 || len(l.sent()) != 3 {
						t.Fatalf("status %d, sends %v", rec.Code, l.sent())
					}
				}
			})
		})
	}
}

func TestExperimentSkipAdapterWaitsForRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("experiment", executionExperiment()), accountsFor("a1", "a2"), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				return &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true, RetryAfter: 10 * time.Minute}
			}
			return nil
		}))
		defer f.stop()
		if rec := f.serveReq(f.policyReq("experiment")); rec.Code != 200 {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1", "a1")
		if gaps := l.gaps(); len(gaps) != 1 || gaps[0] != 10*time.Minute {
			t.Fatalf("gaps %v, want ten minutes", gaps)
		}
		if f.count(SlotEngine, "", EventFullWait) != 1 {
			t.Fatal("adapter capacity wait not counted")
		}
	})
}

func TestExperimentBackoffCountsUncountedFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("experiment", executionExperiment()), func(f *fx) { f.kind.backoffBase, f.kind.backoffMax = time.Second, 4*time.Second }, scripted(&l, func(n int, _ string) error {
			if n <= 4 {
				return fail()
			}
			return nil
		}))
		defer f.stop()
		if rec := f.serveReq(f.policyReq("experiment")); rec.Code != 200 {
			t.Fatalf("status %d", rec.Code)
		}

		gaps := l.gaps()
		low := []time.Duration{800 * time.Millisecond, 1600 * time.Millisecond, 3200 * time.Millisecond, 3200 * time.Millisecond}
		high := []time.Duration{1200 * time.Millisecond, 2400 * time.Millisecond, 4 * time.Second, 4 * time.Second}
		if len(gaps) != 4 {
			t.Fatalf("gaps %v", gaps)
		}
		for i, gap := range gaps {
			if gap < low[i] || gap > high[i] {
				t.Fatalf("gap %d = %v, want %v to %v", i, gap, low[i], high[i])
			}
		}
	})
}

func TestExperimentUncountedAttemptTimeIsUnproductive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("experiment", executionExperiment()), scripted(&l, func(int, string) error {
			time.Sleep(10 * time.Minute)
			return fail()
		}))
		defer f.stop()
		start := time.Now()
		f.serveReq(f.policyReq("experiment"))

		if d := time.Since(start); d < 30*time.Minute+4800*time.Millisecond || d > 30*time.Minute+7200*time.Millisecond || len(l.sent()) != 3 {
			t.Fatalf("elapsed %v, sends %d", d, len(l.sent()))
		}
		f.wantOutcome(contract.OutcomeStalled, 503)
	})
}

func TestOnlineStopsAfterThreeRounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("online", executionOnline()), accountsFor("a1", "a2"), scripted(&l, func(int, string) error { return fail() }))
		defer f.stop()
		rec := f.serveReq(f.policyReq("online"))
		l.want(t, "a1", "a2", "a1", "a2", "a1", "a2")
		gaps := l.gaps()

		if len(gaps) != 5 || gaps[0] != 0 || gaps[2] != 0 || gaps[4] != 0 || gaps[1] < 1600*time.Millisecond || gaps[1] > 2*time.Second || gaps[3] < 1600*time.Millisecond || gaps[3] > 2*time.Second {
			t.Fatalf("gaps %v", gaps)
		}
		if rec.Code != 503 || f.outcomeWritten().Reason != contract.ReasonRetryExhausted || f.count(SlotEngine, "", EventRoundLimit) != 1 || f.count(SlotEngine, "", EventRoundWait) != 2 {
			t.Fatalf("status %d, outcome %+v, events %v", rec.Code, f.outcomeWritten(), f.g.Counts())
		}

		if f.outcomeWritten().RetryAfter != 0 || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("Retry-After %v, header %q", f.outcomeWritten().RetryAfter, rec.Header().Get("Retry-After"))
		}
		wantPolicyLog(t, f, "the call ends on its round limit", "online")
	})
}

func TestOnlinePushbackAndRejectionEndImmediately(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure *contract.Failure
		status  int
		after   time.Duration
	}{
		{"pushback", &contract.Failure{Category: contract.Transient, Pushback: true, Status: 429}, 503, time.Minute},
		{"rejected", &contract.Failure{Category: contract.RequestRejected, Status: 400}, 400, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, withPolicy("online", executionOnline()), scripted(&l, func(int, string) error { return tc.failure }))
				defer f.stop()
				start := time.Now()
				rec := f.serveReq(f.policyReq("online"))
				if rec.Code != tc.status || len(l.sent()) != 1 || time.Since(start) != 0 || f.outcomeWritten().RetryAfter != tc.after {
					t.Fatalf("status %d, sends %d, elapsed %v, outcome %+v", rec.Code, len(l.sent()), time.Since(start), f.outcomeWritten())
				}
			})
		})
	}
}

func TestPolicyFailureRowsAndLimits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure *contract.Failure
		field   func(*contract.PolicyTable, *contract.FailureRule)
		status  int
	}{
		{"pushback precedes category", &contract.Failure{Category: contract.Transient, Pushback: true}, func(p *contract.PolicyTable, r *contract.FailureRule) { p.Pushback = r }, 503},
		{"unreached precedes category", &contract.Failure{Category: contract.Transient, Unreached: true}, func(p *contract.PolicyTable, r *contract.FailureRule) { p.Unreached = r }, 503},
		{"transient", &contract.Failure{Category: contract.Transient}, func(p *contract.PolicyTable, r *contract.FailureRule) { p.Transient = r }, 503},
		{"source dead", &contract.Failure{Category: contract.SourceDead}, func(p *contract.PolicyTable, r *contract.FailureRule) { p.SourceDead = r }, 503},
		{"request rejected", &contract.Failure{Category: contract.RequestRejected, Status: 400}, func(p *contract.PolicyTable, r *contract.FailureRule) { p.RequestRejected = r }, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := executionExperiment()
				tc.field(&p, &contract.FailureRule{Retry: true, MaxFailures: 2})
				var l attemptLog
				f := newFx(t, withPolicy("p", p), accountsFor("a1", "a2", "a3"), scripted(&l, func(int, string) error { return tc.failure }))
				defer f.stop()
				rec := f.serveReq(f.policyReq("p"))
				if len(l.sent()) != 2 || rec.Code != tc.status || f.count(SlotEngine, "", EventFailureLimit) != 1 || f.outcomeWritten().Reason == contract.ReasonRetryExhausted {
					t.Fatalf("status %d, sends %v, outcome %+v", rec.Code, l.sent(), f.outcomeWritten())
				}
			})
		})
	}
}

func TestPolicyLocalAndInvalidFailuresNeverRetry(t *testing.T) {
	for _, failure := range []*contract.Failure{{Category: contract.RequestRejected}, {Category: contract.ResultInvalid, Status: 422}} {
		t.Run(string(failure.Category), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, withPolicy("experiment", executionExperiment()), accountsFor("a1", "a2"), scripted(&l, func(int, string) error { return failure }))
				defer f.stop()
				f.serveReq(f.policyReq("experiment"))
				l.want(t, "a1")
			})
		})
	}
}

func TestPolicyRowsShareTheirLimitWithSubAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := executionExperiment()
		p.RequestRejected = &contract.FailureRule{Retry: true, MaxFailures: 3}
		var l attemptLog
		var subErr error
		f := newFx(t, withPolicy("p", p), reaskCapturing(&subErr), scripted(&l, func(n int, _ string) error {
			if n == 2 {
				return nil
			}
			return &contract.Failure{Category: contract.RequestRejected, Status: 400}
		}))
		defer f.stop()
		rec := f.serveReq(f.policyReq("p"))
		var failure *contract.Failure
		if len(l.sent()) != 4 || rec.Code != 400 || !errors.As(subErr, &failure) || failure.Status != 400 {
			t.Fatalf("sends %v, status %d, sub error %v", l.sent(), rec.Code, subErr)
		}
	})
}

func TestPolicyRoundsSharedWithSubAttempts(t *testing.T) {
	for _, successfulLast := range []bool{false, true} {
		t.Run(fmt.Sprint(successfulLast), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				var subErr error
				f := newFx(t, withPolicy("online", executionOnline()), scripted(&l, func(n int, _ string) error {
					if n == 2 || successfulLast {
						return nil
					}
					return fail()
				}))
				defer f.stop()
				f.kind.complete = func(ctx context.Context, _ *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
					for range 3 {
						_, subErr = sub.SubAttempt(ctx, reqIR{Model: "m", Text: "again"})
						if subErr != nil {
							return contract.Answer{}, fmt.Errorf("sub: %w", subErr)
						}
					}
					return ans, nil
				}
				rec := f.serveReq(f.policyReq("online"))
				var stop *contract.Stopped
				if len(l.sent()) != 3 || rec.Code != 503 || !errors.As(subErr, &stop) || stop.Reason != contract.StopRetryBudget {
					t.Fatalf("sends %v, status %d, sub error %v", l.sent(), rec.Code, subErr)
				}
			})
		})
	}
}

func TestPolicyNoCandidateWaitDoesNotSpendRounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := executionOnline()
		p.MaxRounds = policyPtr(contract.Limit(1))
		var l attemptLog
		f := newFx(t, withPolicy("p", p), scripted(&l, func(int, string) error { return nil }))
		defer f.stop()
		f.coolUntil("a1", 5*time.Second)
		if rec := f.serveReq(f.policyReq("p")); rec.Code != 200 {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "a1")
		if f.count(SlotEngine, "", EventRoundWait) != 1 || f.count(SlotEngine, "", EventRoundLimit) != 0 {
			t.Fatal("empty view spent a round")
		}
	})
}

func TestDirectKeyPolicyKeepsStandardFailureRules(t *testing.T) {
	for _, tc := range []struct {
		name          string
		failure       *contract.Failure
		sends, status int
	}{
		{"pushback", &contract.Failure{Category: contract.Transient, Pushback: true, Status: 429}, 3, 503},
		{"source dead", &contract.Failure{Category: contract.SourceDead, Status: 401}, 1, 401},
		{"rejected", &contract.Failure{Category: contract.RequestRejected, Status: 400}, 1, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, withPolicy("experiment", executionExperiment()), twoTemplates("up", protoIn), scripted(&l, func(int, string) error { return tc.failure }))
				defer f.stop()
				r := f.directReq("m", false)
				r.Header.Set(contract.HeaderPolicy, "experiment")
				rec := f.serveReq(r)
				if rec.Code != tc.status || len(l.sent()) != tc.sends {
					t.Fatalf("status %d, sends %v", rec.Code, l.sent())
				}
				for _, id := range l.sent() {
					if id != "t1" {
						t.Fatalf("sent to %s", id)
					}
				}
				if tc.name == "pushback" {
					gaps := l.gaps()
					if gaps[0] < 1600*time.Millisecond || gaps[0] > 2400*time.Millisecond || gaps[1] < 3200*time.Millisecond || gaps[1] > 4800*time.Millisecond {
						t.Fatalf("gaps %v", gaps)
					}
					if f.outcomeWritten().Reason != contract.ReasonRetryExhausted {
						t.Fatal("pushbacks did not spend standard budget")
					}
				}
			})
		})
	}
}

func TestDirectKeyPolicyKeepsStandardRoundLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		p := executionOnline()
		p.MaxRounds = policyPtr(contract.Limit(1))
		f := newFx(t, withPolicy("p", p), twoTemplates("up", protoIn), scripted(&l, func(n int, _ string) error {
			if n <= 2 {
				return fail()
			}
			return nil
		}))
		defer f.stop()
		r := f.directReq("m", false)
		r.Header.Set(contract.HeaderPolicy, "p")
		if rec := f.serveReq(r); rec.Code != 200 {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "t1", "t1", "t1")
		if f.count(SlotEngine, "", EventRoundLimit) != 0 {
			t.Fatal("selected mode replaced standard direct round limit")
		}
	})
}

func TestPolicyAdmissionTimerUsesCallStallWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		var l attemptLog
		p := executionExperiment()
		p.StallWindow = policyPtr(10 * time.Minute)
		f := newFx(t, withPolicy("p", p), limitedAccounts(admission.Limits{MaxConcurrency: 1}), scripted(&l, holding(map[int]chan struct{}{1: hold})))
		defer f.stop()
		var wg sync.WaitGroup
		f.callFor(&wg, "oa1")
		synctest.Wait()
		done := make(chan *httptest.ResponseRecorder, 1)
		start := time.Now()
		go func() { done <- f.serveReq(f.policyReq("p")) }()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		select {
		case rec := <-done:
			t.Fatalf("ended at boundary with %d", rec.Code)
		default:
		}
		rec := <-done
		if time.Since(start) != 10*time.Minute+50*time.Millisecond || rec.Code != 503 || f.outcomeWritten().Kind != contract.OutcomeStalled {
			t.Fatalf("elapsed %v, status %d", time.Since(start), rec.Code)
		}
		close(hold)
		wg.Wait()
	})
}

func TestDirectKeyPolicyWaitsWithSelectedTiming(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		p := executionExperiment()
		p.BackoffBase, p.BackoffMax = policyPtr(time.Second), policyPtr(time.Second)
		p.RoundWaitMax = policyPtr(contract.WaitLimit(2 * time.Minute))
		f := newFx(t, withPolicy("p", p), twoTemplates("up", protoIn), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				return &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true, RetryAfter: time.Minute}
			}
			return nil
		}))
		defer f.stop()
		r := f.directReq("m", false)
		r.Header.Set(contract.HeaderPolicy, "p")
		if rec := f.serveReq(r); rec.Code != 200 {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "t1", "t1")
		if gaps := l.gaps(); len(gaps) != 1 || gaps[0] != time.Minute {
			t.Fatalf("gaps %v", gaps)
		}
	})
}

func TestExperimentDeadlineOnlyWhenCallerSetsIt(t *testing.T) {
	for _, header := range []string{"", "3"} {
		t.Run("header="+header, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var callDeadline, ctxDeadline time.Time
				f := newFx(t, withPolicy("experiment", executionExperiment()), func(f *fx) { f.kind.deadline = 15 * time.Second })
				defer f.stop()
				f.ups[0].send = func(ctx context.Context, call *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
					callDeadline = call.Deadline
					ctxDeadline, _ = ctx.Deadline()
					if header != "" {
						<-ctx.Done()
						return contract.Reply{}, ctx.Err()
					}
					time.Sleep(20 * time.Second)
					return contract.Reply{Result: defaultResult()}, nil
				}
				start := time.Now()
				r := f.policyReq("experiment")
				if header != "" {
					r.Header.Set(contract.HeaderDeadline, header)
				}
				rec := f.serveReq(r)
				if header == "" {
					if rec.Code != 200 || !callDeadline.IsZero() || !ctxDeadline.IsZero() || time.Since(start) != 20*time.Second {
						t.Fatalf("status %d, deadlines %v/%v, elapsed %v", rec.Code, callDeadline, ctxDeadline, time.Since(start))
					}
				} else if rec.Code != 504 || !callDeadline.Equal(start.Add(3*time.Second)) || !ctxDeadline.Equal(callDeadline) || time.Since(start) != 3*time.Second {
					t.Fatalf("status %d, deadlines %v/%v, elapsed %v", rec.Code, callDeadline, ctxDeadline, time.Since(start))
				}
			})
		})
	}
}

func TestPolicyCapacityWaitStillHonorsWaitLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		p := executionExperiment()
		p.RoundWaitMax = policyPtr(contract.WaitLimit(8 * time.Second))
		f := newFx(t, withPolicy("p", p), scripted(&l, func(int, string) error {
			return &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true, RetryAfter: time.Minute}
		}))
		defer f.stop()
		start := time.Now()
		rec := f.serveReq(f.policyReq("p"))
		f.wantExhausted(rec, time.Minute)
		l.want(t, "a1")
		if time.Since(start) != 0 {
			t.Fatal("overlong capacity wait was made")
		}
	})
}

func TestPolicyCapacityWaitStillEndsForMissingAdapter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("experiment", executionExperiment()))
		defer f.stop()
		f.dropPlugin("up-up")
		start := time.Now()
		rec := f.serveReq(f.policyReq("experiment"))
		if o := f.outcomeWritten(); rec.Code != 503 || o.Reason != contract.ReasonNoSources || o.RetryAfter != 0 || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("status %d, outcome %+v", rec.Code, o)
		}
		if time.Since(start) != 0 || f.count(SlotEngine, "", EventRoundWait) != 0 {
			t.Fatal("missing adapter caused a capacity wait")
		}
	})
}

func TestPolicyFiniteBudgetCountsOnlySelectedRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		p := executionExperiment()
		p.RetryBudget = policyPtr(contract.Limit(1))
		p.Unreached = &contract.FailureRule{Retry: true, Count: true, MaxFailures: contract.Unlimited}
		f := newFx(t, withPolicy("p", p), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				return fail()
			}
			return &contract.Failure{Category: contract.Transient, Unreached: true}
		}))
		defer f.stop()
		rec := f.serveReq(f.policyReq("p"))
		l.want(t, "a1", "a1", "a1")
		if rec.Code != 503 || f.outcomeWritten().Reason != contract.ReasonRetryExhausted {
			t.Fatalf("status %d, outcome %+v", rec.Code, f.outcomeWritten())
		}
	})
}

func TestDirectKeyPolicyUsesSelectedStallWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		p := executionExperiment()
		p.StallWindow = policyPtr(10 * time.Second)
		f := newFx(t, withPolicy("p", p), twoTemplates("up", protoIn), scripted(&l, func(int, string) error {
			time.Sleep(6 * time.Second)
			return &contract.Failure{Category: contract.Transient, Pushback: true, Status: 429}
		}))
		defer f.stop()
		start := time.Now()
		r := f.directReq("m", false)
		r.Header.Set(contract.HeaderPolicy, "p")
		f.serveReq(r)

		if elapsed := time.Since(start); elapsed < 13600*time.Millisecond || elapsed > 14400*time.Millisecond || len(l.sent()) != 2 {
			t.Fatalf("elapsed %v, sends %v", elapsed, l.sent())
		}
		f.wantOutcome(contract.OutcomeStalled, 503)
	})
}

func TestPolicyInFlightRetryKeepsItsTableAfterReload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("experiment", executionExperiment()), func(f *fx) {
			f.opts.Policies = map[string]PolicyDefinition{"custom": {Base: "experiment"}}
		})
		defer f.stop()
		f.ups[0].send = func(ctx context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			n := l.add(try.Target.AccountID)
			if n == 1 {
				opts := *f.eng.opts.Load()
				opts.Policies = map[string]PolicyDefinition{"custom": {Base: "standard", Table: contract.PolicyTable{RetryBudget: policyPtr(contract.Limit(0))}}}
				if err := f.eng.Reload(ctx, ReplaceConfig(f.entries, opts)); err != nil {
					return contract.Reply{}, fmt.Errorf("reload: %w", err)
				}
			}
			if n <= 3 {
				return contract.Reply{}, fail()
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
		if rec := f.serveReq(f.policyReq("custom")); rec.Code != 200 {
			t.Fatalf("in-flight status %d", rec.Code)
		}
		l.want(t, "a1", "a1", "a1", "a1")
		f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
			return contract.Reply{}, fail()
		}
		f.serveReq(f.policyReq("custom"))
		if f.outcomeWritten().Reason != contract.ReasonRetryExhausted {
			t.Fatal("new call did not take reloaded budget")
		}
	})
}

func TestDirectKeyExperimentHasNoDefaultDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withPolicy("experiment", executionExperiment()), twoTemplates("up", protoIn), func(f *fx) { f.kind.deadline = 15 * time.Second })
		defer f.stop()
		var callDeadline, ctxDeadline time.Time
		f.ups[0].send = func(ctx context.Context, call *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
			callDeadline = call.Deadline
			ctxDeadline, _ = ctx.Deadline()
			time.Sleep(20 * time.Second)
			return contract.Reply{Result: defaultResult()}, nil
		}
		r := f.directReq("m", false)
		r.Header.Set(contract.HeaderPolicy, "experiment")
		start := time.Now()
		rec := f.serveReq(r)
		if rec.Code != 200 || !callDeadline.IsZero() || !ctxDeadline.IsZero() || time.Since(start) != 20*time.Second {
			t.Fatalf("status %d, deadlines %v/%v, elapsed %v", rec.Code, callDeadline, ctxDeadline, time.Since(start))
		}
	})
}

func TestDirectKeyExperimentBackoffOverridesKind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := executionExperiment()
		p.BackoffBase, p.BackoffMax = policyPtr(10*time.Second), policyPtr(10*time.Second)
		var l attemptLog
		f := newFx(t, withPolicy("experiment", p), twoTemplates("up", protoIn), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				return &contract.Failure{Category: contract.Transient, Pushback: true, RetryAfter: time.Second}
			}
			return nil
		}))
		defer f.stop()
		r := f.directReq("m", false)
		r.Header.Set(contract.HeaderPolicy, "experiment")
		if rec := f.serveReq(r); rec.Code != 200 {
			t.Fatalf("status %d", rec.Code)
		}
		l.want(t, "t1", "t1")

		if gaps := l.gaps(); len(gaps) != 1 || gaps[0] < 8*time.Second || gaps[0] > 10*time.Second {
			t.Fatalf("gaps %v, want 8..10s", gaps)
		}
	})
}
