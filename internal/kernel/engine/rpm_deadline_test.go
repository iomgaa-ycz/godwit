package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const admissionRejectedLog = "an attempt is not admitted: its account has no room for it; the next candidate is tried"

func rejections(t *testing.T, f *fx) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.SplitSeq(f.logs.String(), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decode log: %v", err)
		}
		if record["msg"] == admissionRejectedLog {
			out = append(out, record)
		}
	}
	return out
}

func wantDeadlineLeft(t *testing.T, record map[string]any, left time.Duration) {
	t.Helper()
	got, ok := record["deadline_left"]
	if left == 0 {
		if ok {
			t.Fatalf("log has deadline_left %v, want none: %v", got, record)
		}
		return
	}
	if !ok || got != float64(left) {
		t.Fatalf("log deadline_left %v (present %t), want %v: %v", got, ok, left, record)
	}
}

func callEndWithStop(t *testing.T, f *fx, stop contract.CallStop) *contract.CallRecord {
	t.Helper()
	var out []*contract.CallRecord
	for _, r := range recordsOf(f.records(), contract.RecordCallEnd) {
		if r.Call.Stop == stop {
			out = append(out, r.Call)
		}
	}
	if len(out) != 1 {
		t.Fatalf("%d call ends with %s, want 1", len(out), stop)
	}
	return out[0]
}

func lastCallEnd(t *testing.T, f *fx) *contract.CallRecord {
	t.Helper()
	ends := recordsOf(f.records(), contract.RecordCallEnd)
	if len(ends) == 0 {
		t.Fatal("no call end record")
	}
	return ends[len(ends)-1].Call
}

func skipsOf(end *contract.CallRecord, reason contract.SkipReason) []contract.SkipRecord {
	var out []contract.SkipRecord
	for _, s := range end.Skips {
		if s.Reason == reason {
			out = append(out, s)
		}
	}
	return out
}

func noRPMWait(t *testing.T, end *contract.CallRecord) {
	t.Helper()
	for _, w := range end.Waits {
		if w.Stage == contract.WaitRPM {
			t.Fatalf("an rpm wait was recorded: %+v", end.Waits)
		}
	}
}

func roundWaits(end *contract.CallRecord) []time.Duration {
	var out []time.Duration
	for _, w := range end.Waits {
		if w.Stage == contract.WaitRound {
			out = append(out, w.Duration)
		}
	}
	return out
}

func occupyMinute(t *testing.T, f *fx, id string) {
	t.Helper()
	if _, err := f.eng.admit.Admit(context.Background(), id, admission.Limits{MaxRPM: 1}); err != nil {
		t.Fatal(err)
	}
}

func TestRPMDeadlineSingleAccountEndsTheCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, limitedAccounts(admission.Limits{MaxRPM: 1}), scripted(&l, holding(nil)))
		defer f.stop()
		f.serve(false)
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderDeadline, "10")
		start := time.Now()
		rec := f.serveReq(r)
		if d := time.Since(start); d != 0 {
			t.Fatalf("the call waited %v, want an immediate refusal", d)
		}
		f.wantExhausted(rec, 61*time.Second)
		l.want(t, "a1")
		end := callEndWithStop(t, f, contract.CallStopAdmissionFull)
		if end.Message != "" || end.Reason != contract.ReasonNoSources || end.Code != "no_sources" || end.RetryAfter != 61*time.Second {
			t.Fatalf("call record %+v, want the default message and no_sources with a retry of 61s", end)
		}
		skips := skipsOf(end, contract.SkipRPM)
		if len(skips) != 1 || skips[0].Account != "a1" || skips[0].Cause != "" || !skips[0].Until.IsZero() {
			t.Fatalf("skips %+v, want one rpm skip for a1 with no cause and no until", end.Skips)
		}
		if len(end.Attempts) != 0 {
			t.Fatalf("attempts %+v, want none", end.Attempts)
		}
		noRPMWait(t, end)
		logs := rejections(t, f)
		if len(logs) != 1 {
			t.Fatalf("%d rejection logs, want 1", len(logs))
		}
		wantDeadlineLeft(t, logs[0], 10*time.Second)
	})
}

func TestRPMDeadlineFallsBackToAnotherModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("online", fallbackOnline()), fallbackModels, func(f *fx) {
			f.accounts = []account.Account{
				{ID: "a1", Adapter: "up", Models: []string{"m"}, Limits: admission.Limits{MaxRPM: 1}},
				{ID: "b1", Adapter: "up", Models: []string{"b"}},
			}
		}, scripted(&l, holding(nil)))
		defer f.stop()
		f.serveReq(f.policyReq("online"))
		r := f.policyReq("online")
		r.Header.Set(contract.HeaderDeadline, "10")
		rec := f.serveReq(r)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200 from the fallback account", rec.Code)
		}
		l.want(t, "a1", "b1")
		end := lastCallEnd(t, f)
		skips := skipsOf(end, contract.SkipRPM)
		if len(skips) != 1 || skips[0].Account != "a1" {
			t.Fatalf("skips %+v, want one rpm skip for a1", end.Skips)
		}
		if len(end.Attempts) != 1 || end.Attempts[0].Account != "b1" {
			t.Fatalf("attempts %+v, want b1 alone", end.Attempts)
		}
		noRPMWait(t, end)
		logs := f.logs.String()
		rejAt := strings.Index(logs, admissionRejectedLog)
		fbAt := strings.Index(logs, "an attempt uses a fallback model")
		if rejAt < 0 || fbAt < 0 || rejAt > fbAt {
			t.Fatalf("the refusal of a1 did not come before the attempt on b1:\n%s", logs)
		}
	})
}

func TestRPMDeadlineLaneMateStillGivesWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, limitedAccounts(admission.Limits{MaxRPM: 1}, admission.Limits{}), scripted(&l, holding(nil)))
		defer f.stop()
		f.serve(false)
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderDeadline, "10")
		rec := f.serveReq(r)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200 from the free account of the same model", rec.Code)
		}
		l.want(t, "a1", "a2")
		end := lastCallEnd(t, f)
		if skips := skipsOf(end, contract.SkipRPM); len(skips) != 0 {
			t.Fatalf("skips %+v, want none: a1 gave way before admission", end.Skips)
		}
		if n := f.count(SlotEngine, "", EventAdmissionRejected); n != 0 {
			t.Fatalf("%s counted %d times, want none", EventAdmissionRejected, n)
		}
	})
}

func TestRPMDeadlineOnFullWaitEnds(t *testing.T) {
	t.Run("the composite wait is over the round limit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, withPolicy("wait", contract.PolicyTable{
				OnFull:       policyPtr(contract.FullWait),
				BackoffBase:  policyPtr(500 * time.Millisecond),
				RoundWaitMax: policyPtr(contract.WaitLimit(5 * time.Second)),
			}), limitedAccounts(admission.Limits{MaxRPM: 1}), scripted(&l, holding(nil)))
			defer f.stop()
			f.serveReq(f.policyReq("wait"))
			r := f.policyReq("wait")
			r.Header.Set(contract.HeaderDeadline, "10")
			rec := f.serveReq(r)
			f.wantExhausted(rec, 61*time.Second)
			end := callEndWithStop(t, f, contract.CallStopWaitTooLong)
			if end.Message != "" {
				t.Fatalf("message %q, want the default, not the bounded-wait one", end.Message)
			}
			noDeadlineWait(t, f)
			noRPMWait(t, end)
			if n := f.count(SlotEngine, "", EventRoundWait); n != 0 {
				t.Fatalf("%s counted %d times, want none", EventRoundWait, n)
			}
		})
	})

	t.Run("experiment: the composite wait is over its own round limit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, withPolicy("experiment", executionExperiment()), scripted(&l, holding(nil)))
			defer f.stop()
			f.coolUntil("a1", 40*time.Minute)
			r := f.policyReq("experiment")
			r.Header.Set(contract.HeaderDeadline, "10")
			start := time.Now()
			rec := f.serveReq(r)
			if d := time.Since(start); d != 0 {
				t.Fatalf("the call waited %v, want an immediate refusal", d)
			}
			f.wantExhausted(rec, 40*time.Minute)
			end := callEndWithStop(t, f, contract.CallStopWaitTooLong)
			if end.Message != "" {
				t.Fatalf("message %q, want the default, not the bounded-wait one", end.Message)
			}
			noDeadlineWait(t, f)
			noRoundWait(t, end)
			l.want(t)
			if n := f.count(SlotEngine, "", EventRoundWaitTooLong); n != 1 {
				t.Fatalf("%s counted %d times, want 1", EventRoundWaitTooLong, n)
			}
		})
	})

	t.Run("no candidate will come back", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withPolicy("experiment", executionExperiment()))
			defer f.stop()
			locked := &contract.Failure{Category: contract.SourceDead, Cooldown: &contract.Cooldown{Scope: contract.CooldownUntilCredentialChange}}
			if err := f.acct.Fail("a1", 1, "m", locked, false, time.Now()); err != nil {
				t.Fatal(err)
			}
			r := f.policyReq("experiment")
			r.Header.Set(contract.HeaderDeadline, "10")
			rec := f.serveReq(r)
			if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || o.Kind != contract.OutcomeExhausted ||
				o.Reason != contract.ReasonNoSources || o.RetryAfter != 0 || o.Message != "" {
				t.Fatalf("status %d, outcome %+v; want 503, exhausted/no_sources with no retry and the default message", rec.Code, o)
			}
			callEndWithStop(t, f, contract.CallStopNoCandidates)
			noDeadlineWait(t, f)
		})
	})

	t.Run("the composite wait would cross the deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, withPolicy("experiment", executionExperiment()), limitedAccounts(admission.Limits{MaxRPM: 1}), scripted(&l, holding(nil)))
			defer f.stop()
			f.serveReq(f.policyReq("experiment"))
			r := f.policyReq("experiment")
			r.Header.Set(contract.HeaderDeadline, "10")
			rec := f.serveReq(r)
			end := wantDeadlineWait(t, f, rec, 61*time.Second, 61*time.Second, 10*time.Second, "experiment")
			noRoundWait(t, end)
			noRPMWait(t, end)
			if skips := skipsOf(end, contract.SkipRPM); len(skips) != 1 {
				t.Fatalf("skips %+v, want one rpm skip", end.Skips)
			}
			l.want(t, "a1")
		})
	})
}

func TestRPMDeadlineExperimentWithoutDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withPolicy("experiment", executionExperiment()), limitedAccounts(admission.Limits{MaxRPM: 1}), scripted(&l, holding(nil)))
		defer f.stop()
		f.serveReq(f.policyReq("experiment"))
		start := time.Now()
		rec := f.serveReq(f.policyReq("experiment"))
		if rec.Code != http.StatusOK || time.Since(start) != 61*time.Second {
			t.Fatalf("status %d after %v, want 200 after the accepted wait of 61s", rec.Code, time.Since(start))
		}
		l.want(t, "a1", "a1")
		if logs := rejections(t, f); len(logs) != 0 {
			t.Fatalf("rejections %v, want none without a deadline", logs)
		}
	})
}

func TestRPMDeadlineReadsTheCallScopeNotTheSubAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var subErr error
		f := newFx(t, limitedAccounts(admission.Limits{MaxRPM: 1}), func(f *fx) {
			f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
				child, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Hour)
				defer cancel()
				_, subErr = sub.SubAttempt(child, reqIR{Model: "m"})
				return contract.Answer{}, subErr //nolint:wrapcheck
			}
		}, scripted(&l, holding(nil)))
		defer f.stop()
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderDeadline, "10")
		start := time.Now()
		rec := f.serveReq(r)
		if d := time.Since(start); d != 0 {
			t.Fatalf("the sub-attempt waited %v, want an immediate refusal judged by the call deadline", d)
		}
		var failure *contract.Failure
		if !errors.As(subErr, &failure) {
			t.Fatalf("the sub-attempt returned %v, want a failure", subErr)
		}
		f.wantExhausted(rec, 61*time.Second)
		l.want(t, "a1")
		logs := rejections(t, f)
		if len(logs) != 1 {
			t.Fatalf("%d rejection logs, want 1", len(logs))
		}
		wantDeadlineLeft(t, logs[0], 10*time.Second)
	})
}

func TestRPMDeadlineLogField(t *testing.T) {
	t.Run("the wait limit refusal has no deadline_left", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, limitedAccounts(admission.Limits{MaxRPM: 1, QueueWait: 5 * time.Second}), scripted(&l, holding(nil)))
			defer f.stop()
			f.serve(false)
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "10")
			f.wantExhausted(f.serveReq(r), 61*time.Second)
			logs := rejections(t, f)
			if len(logs) != 1 {
				t.Fatalf("%d rejection logs, want 1", len(logs))
			}
			wantDeadlineLeft(t, logs[0], 0)
		})
	})

	t.Run("a call without a deadline has no deadline_left", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, limitedAccounts(admission.Limits{MaxRPM: 1, QueueWait: 5 * time.Second}), scripted(&l, holding(nil)))
			defer f.stop()
			f.serve(false)
			f.wantExhausted(f.serve(false), 61*time.Second)
			logs := rejections(t, f)
			if len(logs) != 1 {
				t.Fatalf("%d rejection logs, want 1", len(logs))
			}
			wantDeadlineLeft(t, logs[0], 0)
		})
	})

	t.Run("a queue wait timeout has no deadline_left", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			hold := make(chan struct{})
			f := newFx(t, limitedAccounts(admission.Limits{MaxConcurrency: 1, QueueWait: 2 * time.Second}), scripted(&l, holding(map[int]chan struct{}{1: hold})))
			defer f.stop()
			var wg sync.WaitGroup
			f.callFor(&wg, "m")
			synctest.Wait()
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "10")
			start := time.Now()
			f.wantExhausted(f.serveReq(r), time.Second)
			if d := time.Since(start); d != 2*time.Second {
				t.Fatalf("the call ended after %v, want the queue wait of 2s", d)
			}
			logs := rejections(t, f)
			if len(logs) != 1 {
				t.Fatalf("%d rejection logs, want 1", len(logs))
			}
			if reason := logs[0]["reason"]; reason != "queue_wait" {
				t.Fatalf("reason %v, want queue_wait", reason)
			}
			wantDeadlineLeft(t, logs[0], 0)
			close(hold)
			wg.Wait()
		})
	})

	t.Run("a full queue has no deadline_left", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			hold := make(chan struct{})
			f := newFx(t, limitedAccounts(admission.Limits{MaxConcurrency: 1, QueueLimit: 1}), scripted(&l, holding(map[int]chan struct{}{1: hold})))
			defer f.stop()
			var wg sync.WaitGroup
			f.callFor(&wg, "m")
			synctest.Wait()
			f.callFor(&wg, "m")
			synctest.Wait()
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "10")
			f.wantExhausted(f.serveReq(r), time.Second)
			logs := rejections(t, f)
			if len(logs) != 1 {
				t.Fatalf("%d rejection logs, want 1", len(logs))
			}
			if reason := logs[0]["reason"]; reason != "queue_full" {
				t.Fatalf("reason %v, want queue_full", reason)
			}
			wantDeadlineLeft(t, logs[0], 0)
			close(hold)
			wg.Wait()
		})
	})
}

type mixedCase struct {
	name       string
	onFull     contract.FullAction
	queueFirst bool
	after      time.Duration
	bounded    bool
	waits      uint64
}

func TestRPMDeadlineMixedRejections(t *testing.T) {
	for _, tc := range []mixedCase{
		{name: "end: the deadline refusal then a full queue", onFull: contract.FullEnd, after: time.Second},
		{name: "end: a full queue then the deadline refusal", onFull: contract.FullEnd, queueFirst: true, after: 61 * time.Second},
		{name: "wait: the deadline refusal then a full queue", onFull: contract.FullWait, after: time.Second, bounded: true, waits: 9},
		{name: "wait: a full queue then the deadline refusal", onFull: contract.FullWait, queueFirst: true, after: 61 * time.Second, bounded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				hold := make(chan struct{})
				a2 := account.Account{ID: "a2", Adapter: "up", Models: []string{"m", "oa2"}, Limits: admission.Limits{MaxConcurrency: 1, QueueLimit: 1}}
				if tc.queueFirst {
					a2.Priority = 10
				}
				f := newFx(t, withPolicy("wait500", contract.PolicyTable{
					OnFull:       policyPtr(contract.FullWait),
					BackoffBase:  policyPtr(500 * time.Millisecond),
					BackoffMax:   policyPtr(500 * time.Millisecond),
					RoundWaitMax: policyPtr(contract.WaitLimit(120 * time.Second)),
				}), func(f *fx) {
					f.accounts = []account.Account{
						{ID: "a1", Adapter: "up", Models: []string{"m"}, Limits: admission.Limits{MaxRPM: 1}},
						a2,
					}
				}, scripted(&l, holding(map[int]chan struct{}{1: hold})))
				defer f.stop()
				occupyMinute(t, f, "a1")
				var wg sync.WaitGroup
				f.callFor(&wg, "oa2")
				synctest.Wait()
				f.callFor(&wg, "oa2")
				synctest.Wait()
				if f.eng.admit.Ready("a1", admission.Limits{MaxRPM: 1}) || f.eng.admit.Ready("a2", a2.Limits) {
					t.Fatal("premise: neither candidate is ready")
				}
				r := f.req(body("m", false))
				if tc.onFull == contract.FullWait {
					r = f.policyReq("wait500")
				}
				r.Header.Set(contract.HeaderDeadline, "10")
				rec := f.serveReq(r)
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("status %d, want 503", rec.Code)
				}
				close(hold)
				wg.Wait()
				l.want(t, "a2", "a2")
				var end *contract.CallRecord
				if tc.bounded {
					left := 10 * time.Second
					if tc.waits > 0 {
						left = time.Second
					}
					end = wantDeadlineWait(t, f, rec, tc.after, tc.after, left, "wait500")
				} else {
					f.wantExhausted(rec, tc.after)
					end = callEndWithStop(t, f, contract.CallStopAdmissionFull)
					if end.Message != "" {
						t.Fatalf("message %q, want the default", end.Message)
					}
				}
				if n := f.count(SlotEngine, "", EventRoundWait); n != tc.waits {
					t.Fatalf("%s counted %d times, want %d", EventRoundWait, n, tc.waits)
				}
				rpm, full := skipsOf(end, contract.SkipRPM), skipsOf(end, contract.SkipQueueFull)
				if len(rpm) == 0 || len(full) == 0 {
					t.Fatalf("skips %+v, want both rpm and queue_full", end.Skips)
				}
				firstRPM, firstFull := -1, -1
				for i, s := range end.Skips {
					if s.Reason == contract.SkipRPM && firstRPM < 0 {
						firstRPM = i
					}
					if s.Reason == contract.SkipQueueFull && firstFull < 0 {
						firstFull = i
					}
				}
				if tc.queueFirst && firstFull > firstRPM || !tc.queueFirst && firstRPM > firstFull {
					t.Fatalf("skips %+v, want the processing order to follow the candidate order (queue first: %t)", end.Skips, tc.queueFirst)
				}
				if tc.waits > 0 {
					waits := roundWaits(end)
					if uint64(len(waits)) != tc.waits {
						t.Fatalf("round waits %v, want %d of them", waits, tc.waits)
					}
					for _, d := range waits {
						if d != time.Second {
							t.Fatalf("round waits %v, want each of one second: the full queue's own retry, not d0", waits)
						}
					}
				}
			})
		})
	}
}

func TestRPMDeadlineMixedRejectionsCleared(t *testing.T) {
	for _, tc := range []string{"unusable", "breaker"} {
		t.Run(tc, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, withPolicy("waitfb", contract.PolicyTable{
					OnFull:       policyPtr(contract.FullWait),
					Fallback:     policyPtr(true),
					BackoffBase:  policyPtr(500 * time.Millisecond),
					BackoffMax:   policyPtr(500 * time.Millisecond),
					RoundWaitMax: policyPtr(contract.WaitLimit(120 * time.Second)),
				}), func(f *fx) {
					f.opts.Models = map[string]ModelPolicy{"m": {Policy: "waitfb", Fallback: []string{"b"}}}
					f.accounts = []account.Account{
						{ID: "a1", Adapter: "up", Models: []string{"m"}, Limits: admission.Limits{MaxRPM: 1}},
						{ID: "b1", Adapter: "up", Models: []string{"b"}, Limits: admission.Limits{MaxRPM: 1}},
					}
				}, scripted(&l, holding(nil)))
				defer f.stop()
				occupyMinute(t, f, "b1")
				time.Sleep(55 * time.Second)
				occupyMinute(t, f, "a1")
				r := f.policyReq("waitfb")
				r.Header.Set(contract.HeaderDeadline, "10")
				var wg sync.WaitGroup
				var rec *httptest.ResponseRecorder
				wg.Go(func() { rec = f.serveReq(r) })
				synctest.Wait()
				time.Sleep(time.Second)
				if tc == "unusable" {
					changed := account.Account{ID: "b1", Adapter: "up", Models: []string{"b"}, Limits: admission.Limits{MaxRPM: 1}, Credential: contract.NewCredential([]byte("ck-b-2"))}
					if err := f.eng.Reload(t.Context(), PutAccount(changed)); err != nil {
						t.Fatal(err)
					}
				} else {
					f.openBreaker("b1")
				}
				wg.Wait()
				end := lastCallEnd(t, f)
				if skips := skipsOf(end, contract.SkipRPM); len(skips) == 0 {
					t.Fatalf("skips %+v, want the rpm refusal of a1", end.Skips)
				}
				fullWait := f.count(SlotEngine, "", EventFullWait)
				waits := roundWaits(end)
				if len(waits) != 1 || waits[0] < 400*time.Millisecond || waits[0] > 600*time.Millisecond {
					t.Fatalf("round waits %v, want one backoff of 0.4 to 0.6 seconds, not d0", waits)
				}
				if tc == "unusable" {
					if fullWait != 0 {
						t.Fatalf("%s counted %d times, want none: the last rejection was cleared and b1 answered in the next round", EventFullWait, fullWait)
					}
					f.wantUnusable("changed")
					if rec.Code != http.StatusOK {
						t.Fatalf("status %d, want 200 from b1 in the next round", rec.Code)
					}
					l.want(t, "b1")
				} else {
					if fullWait != 1 {
						t.Fatalf("%s counted %d times, want 1: only the second round ends on a1's own refusal; the cleared round counted none", EventFullWait, fullWait)
					}
					if skips := skipsOf(end, contract.SkipBreakerGate); len(skips) != 1 || skips[0].Account != "b1" {
						t.Fatalf("skips %+v, want one breaker gate skip for b1", end.Skips)
					}
					if o := f.outcomeWritten(); rec.Code != http.StatusServiceUnavailable || o.Kind != contract.OutcomeExhausted ||
						o.Message != deadlineWaitMessage {
						t.Fatalf("status %d, outcome %+v; want 503 with the bounded-wait message", rec.Code, o)
					}
					if end.Stop != contract.CallStopWaitTooLong {
						t.Fatalf("stop %s, want wait_too_long", end.Stop)
					}
				}
			})
		})
	}
}
