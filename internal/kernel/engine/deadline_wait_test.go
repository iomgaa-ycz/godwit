package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

const deadlineWaitLog = "the call does not wait for the next round: the wait would end at or after the call's deadline"

func wantDeadlineWait(t *testing.T, f *fx, rec *httptest.ResponseRecorder, low, high, left time.Duration, policy string) *contract.CallRecord {
	t.Helper()
	o := f.outcomeWritten()
	if o.Kind != contract.OutcomeExhausted || o.Reason != contract.ReasonNoSources || o.Message != deadlineWaitMessage ||
		o.RetryAfter < low || o.RetryAfter > high || rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, outcome %+v; want 503, exhausted/no_sources, the fixed message and a wait of %v to %v",
			rec.Code, o, low, high)
	}
	var ends []*contract.CallRecord
	for _, r := range recordsOf(f.records(), contract.RecordCallEnd) {
		if r.Call != nil && r.Call.Stop == contract.CallStopWaitTooLong {
			ends = append(ends, r.Call)
		}
	}
	if len(ends) != 1 {
		t.Fatalf("%d call ends with wait_too_long, want 1", len(ends))
	}
	end := ends[0]
	if end.Message != deadlineWaitMessage || end.Reason != contract.ReasonNoSources || end.Code != "no_sources" || end.RetryAfter != o.RetryAfter {
		t.Fatalf("call record %+v", end)
	}
	if n := f.count(SlotEngine, "", EventRoundWaitTooLong); n != 1 {
		t.Fatalf("%s counted %d times, want 1", EventRoundWaitTooLong, n)
	}
	lines := 0
	for line := range strings.SplitSeq(f.logs.String(), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decode log: %v", err)
		}
		if record["msg"] != deadlineWaitLog {
			continue
		}
		lines++
		if record["level"] != "INFO" || record["call"] == "" || record["policy"] != policy || record["wait"] != float64(o.RetryAfter) || record["deadline_left"] != float64(left) {
			t.Fatalf("log fields %v, want policy %q, wait %v, deadline_left %v", record, policy, o.RetryAfter, left)
		}
	}
	if lines != 1 {
		t.Fatalf("%d logs of the bounded wait, want 1:\n%s", lines, f.logs.String())
	}
	return end
}

func noRoundWait(t *testing.T, end *contract.CallRecord) {
	t.Helper()
	for _, w := range end.Waits {
		if w.Stage == contract.WaitRound {
			t.Fatalf("a round wait was recorded: %+v", end.Waits)
		}
	}
}

func noDeadlineWait(t *testing.T, f *fx) {
	t.Helper()
	if strings.Contains(f.logs.String(), deadlineWaitLog) {
		t.Fatalf("the bounded wait was judged:\n%s", f.logs.String())
	}
}

func coolingFor(d time.Duration) func(n int, acct string) error {
	return func(int, string) error { return pushedFor(d) }
}

func TestDeadlineBoundedRoundWaitDoesNotLeakIntoAnotherOutcome(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.accounts[0].Credential = contract.NewCredential([]byte("deadline"))
			f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
				if !try.Sub {
					return contract.Reply{Result: defaultResult()}, nil
				}
				return contract.Reply{}, fail()
			}
			f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
				if _, err := sub.SubAttempt(ctx, reqIR{Model: "m"}); err == nil {
					t.Error("the sub-attempt did not end on the deadline")
				}
				return contract.Answer{}, &contract.Failure{Category: contract.RequestRejected, Status: 400, Message: deadlineWaitMessage}
			}
		})
		defer f.stop()
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderDeadline, "1")
		rec := f.serveReq(r)
		if n := f.count(SlotEngine, "", EventRoundWaitTooLong); n != 1 {
			t.Fatalf("%s counted %d times, want 1", EventRoundWaitTooLong, n)
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400", rec.Code)
		}
		want := "no account can serve this model before the call's " + redact.Masked
		if got := endRecord(t, f).Call.Message; got != want {
			t.Fatalf("call record message %q, want the last attempt's text with the account key masked: %q", got, want)
		}
	})
}

func TestDeadlineBoundedRoundWait(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mod    func(*fx)
		req    func(*fx) *http.Request
		policy string
	}{
		{"the request header", func(*fx) {}, func(f *fx) *http.Request {
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "10")
			return r
		}, "standard"},
		{
			"the policy deadline", withPolicy("p", contract.PolicyTable{Deadline: policyPtr(10 * time.Second)}),
			func(f *fx) *http.Request { return f.policyReq("p") }, "p",
		},
		{
			"the kind default", func(f *fx) { f.kind.deadline = 10 * time.Second },
			func(f *fx) *http.Request { return f.req(body("m", false)) }, "standard",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, tc.mod, cooldownLimit(30*time.Second), scripted(&l, coolingFor(30*time.Second)))
				defer f.stop()
				start := time.Now()
				rec := f.serveReq(tc.req(f))
				if d := time.Since(start); d != 0 {
					t.Fatalf("the call ended after %v, want at once", d)
				}
				l.want(t, "a1")
				end := wantDeadlineWait(t, f, rec, 30*time.Second, 30*time.Second, 10*time.Second, tc.policy)
				noRoundWait(t, end)
			})
		})
	}
}

func TestDeadlineBoundedRoundWaitEdges(t *testing.T) {
	t.Run("the wait ends exactly at the deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, cooldownLimit(30*time.Second), scripted(&l, coolingFor(30*time.Second)))
			defer f.stop()
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "30")
			end := wantDeadlineWait(t, f, f.serveReq(r), 30*time.Second, 30*time.Second, 30*time.Second, "standard")
			noRoundWait(t, end)
		})
	})

	t.Run("the wait fits before the deadline and is cut by the stall window", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, withPolicy("p", contract.PolicyTable{
				StallWindow:  policyPtr(10 * time.Second),
				RoundWaitMax: policyPtr(contract.WaitLimit(60 * time.Second)),
			}), scripted(&l, coolingFor(30*time.Second)))
			defer f.stop()
			start := time.Now()
			r := f.policyReq("p")
			r.Header.Set(contract.HeaderDeadline, "60")
			rec := f.serveReq(r)
			if d := time.Since(start); d != 10*time.Second+50*time.Millisecond {
				t.Fatalf("the call ended after %v, want the stall window plus its slack", d)
			}
			if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || o.Kind != contract.OutcomeStalled {
				t.Fatalf("status %d, outcome %+v; want 503, stalled", rec.Code, o)
			}
			noDeadlineWait(t, f)
			waits := endRecord(t, f).Call.Waits
			if len(waits) != 1 || waits[0].Stage != contract.WaitRound || waits[0].Duration != 10*time.Second+50*time.Millisecond {
				t.Fatalf("waits %+v, want one round wait cut to the stall window", waits)
			}
		})
	})

	t.Run("the deadline is not after the decision", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, sendErr(fail()), func(f *fx) {
				f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
					time.Sleep(5 * time.Second)
					return contract.Reply{}, fail()
				}
			})
			defer f.stop()
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "1")
			rec := f.serveReq(r)
			if rec.Code != http.StatusGatewayTimeout {
				t.Fatalf("status %d, want 504", rec.Code)
			}
			f.wantOutcome(contract.OutcomeDeadline, http.StatusGatewayTimeout)
			noDeadlineWait(t, f)
		})
	})

	t.Run("a call without a deadline waits as before", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, cooldownLimit(30*time.Second), scripted(&l, func(n int, _ string) error {
				if n == 1 {
					return pushedFor(30 * time.Second)
				}
				return nil
			}))
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusOK {
				t.Fatalf("status %d, want 200", rec.Code)
			}
			if gaps := l.gaps(); len(gaps) != 1 || gaps[0] != 30*time.Second {
				t.Fatalf("gaps %v, want one wait of 30 seconds", gaps)
			}
			noDeadlineWait(t, f)
		})
	})
}

func TestDeadlineBoundedRoundWaitKeepsEarlierEnds(t *testing.T) {
	t.Run("the wait is longer than the policy allows", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, cooldownLimit(5*time.Second), scripted(&l, coolingFor(30*time.Second)))
			defer f.stop()
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "1")
			rec := f.serveReq(r)
			want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: 30 * time.Second}
			if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || !reflect.DeepEqual(o, want) {
				t.Fatalf("status %d, outcome %+v; want 503, %+v", rec.Code, o, want)
			}
			end := endRecord(t, f).Call
			if end.Stop != contract.CallStopWaitTooLong || end.Message != "" || end.RetryAfter != 30*time.Second {
				t.Fatalf("call record %+v", end)
			}
			if n := f.count(SlotEngine, "", EventRoundWaitTooLong); n != 1 {
				t.Fatalf("%s counted %d times, want 1", EventRoundWaitTooLong, n)
			}
			noDeadlineWait(t, f)
		})
	})

	t.Run("an adapter skip under on_full=end", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			skip := &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true, RetryAfter: 7 * time.Second}
			f := newFx(t, withPolicy("end", contract.PolicyTable{OnFull: policyPtr(contract.FullEnd)}), accountsFor("a1"), sendErr(skip))
			defer f.stop()
			r := f.policyReq("end")
			r.Header.Set(contract.HeaderDeadline, "1")
			rec := f.serveReq(r)
			want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: 7 * time.Second}
			if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || !reflect.DeepEqual(o, want) {
				t.Fatalf("status %d, outcome %+v; want 503, %+v", rec.Code, o, want)
			}
			if end := endRecord(t, f).Call; end.Stop != contract.CallStopAdapterFull {
				t.Fatalf("call record %+v, want adapter_full", end)
			}
			noDeadlineWait(t, f)
		})
	})

	t.Run("no account will come back", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t)
			defer f.stop()
			locked := &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}}
			if err := f.acct.Fail("a1", 1, "m", locked, false, time.Now()); err != nil {
				t.Fatal(err)
			}
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "1")
			rec := f.serveReq(r)
			want := contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}
			if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || !reflect.DeepEqual(o, want) {
				t.Fatalf("status %d, outcome %+v; want 503, %+v", rec.Code, o, want)
			}
			if end := endRecord(t, f).Call; end.Stop != contract.CallStopNoCandidates {
				t.Fatalf("call record %+v, want no candidates", end)
			}
			noDeadlineWait(t, f)
		})
	})

	t.Run("a quota restoration succeeds", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			p := &restoreProbe{}
			f := newRestoreFx(t, p, cooldownLimit(30*time.Second), scripted(&l, func(n int, _ string) error {
				if n == 1 {
					return pushedFor(30 * time.Second)
				}
				return nil
			}))
			defer f.stop()
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "1")
			if rec := f.serveReq(r); rec.Code != http.StatusOK {
				t.Fatalf("status %d, want 200", rec.Code)
			}
			wantRestores(t, p, "a1")
			l.want(t, "a1", "a1")
			noDeadlineWait(t, f)
		})
	})
}

func TestDeadlineBoundedRoundWaitAppliesTo(t *testing.T) {
	t.Run("the rounds of a sub-attempt", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, cooldownLimit(30*time.Second), func(f *fx) {
				f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					if !try.Sub {
						return contract.Reply{Result: defaultResult()}, nil
					}
					return contract.Reply{}, pushedFor(30 * time.Second)
				}
				f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
					_, err := sub.SubAttempt(ctx, reqIR{Model: "m"})
					return contract.Answer{}, err //nolint:wrapcheck
				}
			})
			defer f.stop()
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "10")
			end := wantDeadlineWait(t, f, f.serveReq(r), 30*time.Second, 30*time.Second, 10*time.Second, "standard")
			noRoundWait(t, end)
		})
	})

	t.Run("a capacity wait under on_full=wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			hold := make(chan struct{})
			f := newFx(t, withPolicy("wait", contract.PolicyTable{
				OnFull:       policyPtr(contract.FullWait),
				BackoffBase:  policyPtr(500 * time.Millisecond),
				RoundWaitMax: policyPtr(contract.WaitLimit(30 * time.Second)),
			}), limitedAccounts(admission.Limits{MaxConcurrency: 1, QueueLimit: 1}), scripted(&l, holding(map[int]chan struct{}{1: hold})))
			defer f.stop()
			var wg sync.WaitGroup
			f.callFor(&wg, "oa1")
			f.callFor(&wg, "oa1")
			synctest.Wait()
			r := f.policyReq("wait")
			r.Header.Set(contract.HeaderDeadline, "1")
			rec := f.serveReq(r)
			if n := f.count(SlotEngine, "", EventFullWait); n != 1 {
				t.Fatalf("%s counted %d times, want 1", EventFullWait, n)
			}
			close(hold)
			wg.Wait()
			wantDeadlineWait(t, f, rec, time.Second, time.Second, time.Second, "wait")
		})
	})
}
