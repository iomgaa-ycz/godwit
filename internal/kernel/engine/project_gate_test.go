package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func gated(lim admission.Limits, policy string) func(*fx) {
	return withProject("eval", &Project{Policy: policy, Limits: lim, Written: LimitFields{MaxConcurrency: true}})
}

func heldUpstream(release <-chan struct{}) func(*fx) {
	return func(f *fx) {
		f.ups[0].send = func(ctx context.Context, call *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
			select {
			case <-release:
				if call.Stream {
					return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
				}
				return contract.Reply{Result: defaultResult()}, nil
			case <-ctx.Done():
				return contract.Reply{}, ctx.Err()
			}
		}
	}
}

func serveAsync(f *fx, r *http.Request) <-chan *httptest.ResponseRecorder {
	ch := make(chan *httptest.ResponseRecorder, 1)
	go func() { ch <- f.serveReq(r) }()
	synctest.Wait()
	return ch
}

func ended[T any](ch <-chan T) (T, bool) {
	select {
	case v := <-ch:
		return v, true
	default:
		var zero T
		return zero, false
	}
}

func finished[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	synctest.Wait()
	v, done := ended(ch)
	if !done {
		t.Fatalf("%s did not end", what)
	}
	return v
}

func letOne(t *testing.T, release chan<- struct{}) {
	t.Helper()
	synctest.Wait()
	select {
	case release <- struct{}{}:
	default:
		t.Fatal("no upstream call is waiting to be let through")
	}
	synctest.Wait()
}

func gateReq(f *fx, stream bool) *http.Request {
	return f.req(body("m", stream)).WithContext(f.t.Context())
}

func callEnds(f *fx) []contract.Record {
	return recordsOf(f.records(), contract.RecordCallEnd)
}

func queuedRun(f *fx) *run {
	for _, c := range f.eng.flight.runs(time.Now()) {
		c.itemMu.Lock()
		stage := c.live.stage
		c.itemMu.Unlock()
		if stage == contract.WaitProject {
			return c
		}
	}
	return nil
}

func projectWaits(rec contract.Record) []contract.WaitRecord {
	var out []contract.WaitRecord
	for _, w := range rec.Call.Waits {
		if w.Stage == contract.WaitProject {
			out = append(out, w)
		}
	}
	return out
}

func reserves(f *fx) int {
	f.meters[0].mu.Lock()
	defer f.meters[0].mu.Unlock()
	return len(f.meters[0].reserved)
}

func heldBody(f *fx) (<-chan *httptest.ResponseRecorder, func()) {
	pr, pw := io.Pipe()
	r := f.req("").WithContext(f.t.Context())
	r.Body = pr
	ch := serveAsync(f, r)
	return ch, func() {
		go func() {
			_, _ = pw.Write([]byte(body("m", false)))
			_ = pw.Close()
		}()
		synctest.Wait()
	}
}

func TestProjectGateQueuesInOrderAndRefusesAFullQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		f := newFx(t, withPolicy("pp", contract.PolicyTable{}), gated(admission.Limits{MaxConcurrency: 1, QueueLimit: 2}, "pp"), heldUpstream(release), withMeter("m1"))
		t.Cleanup(f.stop)
		defer close(release)
		holder := serveAsync(f, gateReq(f, false))
		first := serveAsync(f, gateReq(f, false))
		second := serveAsync(f, gateReq(f, false))
		if f.eng.gov.Busy("eval") != 1 || f.eng.gov.Waiting("eval") != 2 || reserves(f) != 1 {
			t.Fatalf("busy %d waiting %d reserves %d", f.eng.gov.Busy("eval"), f.eng.gov.Waiting("eval"), reserves(f))
		}
		w := finished(t, serveAsync(f, gateReq(f, false)), "the call over the queue limit")
		o := f.outcomeWritten()
		if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "1" || o.Code != "project_full" || o.Message != `project "eval" is at its concurrency limit and its queue is full` {
			t.Fatalf("status %d retry %q code %q message %q", w.Code, w.Header().Get("Retry-After"), o.Code, o.Message)
		}
		for _, h := range []string{"X-Godwit-Call-Id", "X-Godwit-Outcome", "X-Godwit-Policy", "X-Godwit-Project"} {
			if w.Header().Get(h) == "" {
				t.Errorf("header %s missing: %v", h, w.Header())
			}
		}
		for _, h := range []string{"X-Godwit-Model", "X-Godwit-Account", "X-Godwit-Upstream-Model"} {
			if w.Header().Get(h) != "" {
				t.Errorf("header %s present: %v", h, w.Header())
			}
		}
		letOne(t, release)
		if _, done := ended(holder); !done {
			t.Fatal("the holder did not end")
		}
		letOne(t, release)
		if _, done := ended(first); !done {
			t.Fatal("the first in line did not go first")
		}
		if _, done := ended(second); done {
			t.Fatal("the second in line overtook the first")
		}
		letOne(t, release)
		if _, done := ended(second); !done {
			t.Fatal("the second in line did not end")
		}
		ends := callEnds(f)
		refused := ends[0]
		if len(ends) != 4 || refused.Call.Stop != contract.CallStopRefused || refused.Call.Code != "project_full" || refused.Status != http.StatusTooManyRequests || refused.Call.RetryAfter != time.Second || refused.Call.Policy != "pp" || refused.Call.PolicySource != contract.PolicyFromProject || len(refused.Call.Attempts) != 0 || len(refused.Call.Waits) != 0 {
			t.Fatalf("refused record %+v", refused)
		}
		if len(projectWaits(ends[1])) != 0 {
			t.Fatalf("the holder queued: %+v", ends[1].Call.Waits)
		}
		for _, rec := range ends[2:] {
			waits := projectWaits(rec)
			if len(waits) != 1 || waits[0].Account != "" || waits[0].Seq != 0 || waits[0].Full != nil || waits[0].FullTruncated || rec.Call.Stop != contract.CallStopAnswered {
				t.Fatalf("queued call record %+v", rec.Call)
			}
		}
		if f.eng.gov.Busy("eval") != 0 || f.eng.gov.Waiting("eval") != 0 {
			t.Fatalf("lane left busy %d waiting %d", f.eng.gov.Busy("eval"), f.eng.gov.Waiting("eval"))
		}
	})
}

func TestProjectGateQueueWaitRefusesAndDeadlineWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		f := newFx(t, withPolicy("pp", contract.PolicyTable{}), gated(admission.Limits{MaxConcurrency: 1, QueueWait: 3 * time.Second}, "pp"), heldUpstream(release))
		t.Cleanup(f.stop)
		defer close(release)
		holder := serveAsync(f, gateReq(f, false))
		queued := serveAsync(f, gateReq(f, false))
		short := gateReq(f, false)
		short.Header.Set(contract.HeaderDeadline, "2")
		late := serveAsync(f, short)
		ctx, cancel := context.WithCancel(t.Context())
		gone := serveAsync(f, gateReq(f, false).WithContext(ctx))
		cancel()
		synctest.Wait()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		w, done := ended(late)
		if !done || w.Code != http.StatusGatewayTimeout {
			t.Fatalf("the call past its deadline: done %v", done)
		}
		if _, done := ended(gone); !done {
			t.Fatal("the call whose caller left still waits")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		w, done = ended(queued)
		if !done || w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "1" {
			t.Fatalf("the call past queue_wait: done %v", done)
		}
		letOne(t, release)
		finished(t, holder, "the holder")
		stops := map[contract.CallStop]int{}
		for _, rec := range callEnds(f) {
			stops[rec.Call.Stop]++
			if waits := projectWaits(rec); len(waits) != 1 && rec.Call.Stop != contract.CallStopAnswered {
				t.Fatalf("waits %+v", rec.Call.Waits)
			}
			if rec.Call.Stop == contract.CallStopRefused && (rec.Call.Code != "project_full" || !strings.Contains(rec.Call.Message, "waited past queue_wait")) {
				t.Fatalf("refused record %+v", rec.Call)
			}
		}
		if stops[contract.CallStopDeadline] != 1 || stops[contract.CallStopCallerGone] != 1 || stops[contract.CallStopRefused] != 1 {
			t.Fatalf("stops %v", stops)
		}
		if f.eng.gov.Busy("eval") != 0 || f.eng.gov.Waiting("eval") != 0 {
			t.Fatalf("lane left busy %d waiting %d", f.eng.gov.Busy("eval"), f.eng.gov.Waiting("eval"))
		}
	})
}

func TestProjectGateRefusalYieldsToAScopeThatEndedAtTheSameMoment(t *testing.T) {
	for _, tc := range []struct {
		name     string
		deadline string
		status   int
		stop     contract.CallStop
	}{
		{"caller left", "", 0, contract.CallStopCallerGone},
		{"deadline", "3", http.StatusGatewayTimeout, contract.CallStopDeadline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wall := time.After(10 * time.Second)
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				f := newFx(t, withPolicy("pp", contract.PolicyTable{}), gated(admission.Limits{MaxConcurrency: 1, QueueWait: 3 * time.Second}, "pp"), heldUpstream(release))
				t.Cleanup(f.stop)
				defer close(release)
				holder := serveAsync(f, gateReq(f, false))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				r := gateReq(f, false).WithContext(ctx)
				if tc.deadline != "" {
					r.Header.Set(contract.HeaderDeadline, tc.deadline)
				}
				queued := serveAsync(f, r)
				c := queuedRun(f)
				if c == nil {
					t.Fatal("no call waits in the project line")
				}
				c.itemMu.Lock()
				time.Sleep(3 * time.Second)
				for f.eng.gov.Waiting("eval") != 0 {
					select {
					case <-wall:
						c.itemMu.Unlock()
						t.Fatal("the queued call did not leave the project line")
					default:
						runtime.Gosched()
					}
				}
				if tc.deadline == "" {
					cancel()
				}
				select {
				case <-c.scope.Ctx().Done():
				case <-wall:
				}
				over := c.scope.Ctx().Err() != nil
				c.itemMu.Unlock()
				if !over {
					t.Fatal("the scope of the queued call did not end")
				}
				w := finished(t, queued, "the queued call")
				letOne(t, release)
				finished(t, holder, "the holder")
				ends := callEnds(f)
				if len(ends) != 2 || ends[0].Call.Stop != tc.stop || ends[0].Call.Code == "project_full" || (tc.status != 0 && w.Code != tc.status) {
					t.Fatalf("status %d records %+v", w.Code, ends)
				}
			})
		})
	}
}

func TestProjectGateKeepaliveCommitsBeforeARefusal(t *testing.T) {
	for _, tc := range []struct {
		name   string
		wait   time.Duration
		limit  int
		stream bool
	}{
		{"refused at once", 0, 1, true},
		{"refused after twenty seconds in line", 20 * time.Second, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				f := newFx(t, streamDefaults, withPolicy("pp", contract.PolicyTable{}), gated(admission.Limits{MaxConcurrency: 1, QueueLimit: tc.limit, QueueWait: tc.wait}, "pp"), heldUpstream(release))
				t.Cleanup(f.stop)
				defer close(release)
				others := []<-chan *httptest.ResponseRecorder{serveAsync(f, gateReq(f, true))}
				if tc.limit > 0 {
					others = append(others, serveAsync(f, gateReq(f, true)))
				}
				probe := serveAsync(f, gateReq(f, true))
				time.Sleep(tc.wait)
				synctest.Wait()
				w, done := ended(probe)
				if !done {
					t.Fatal("the probe still waits")
				}
				_, streamErrs, _, _, _ := f.in.written()
				switch tc.wait {
				case 0:
					if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "1" || len(streamErrs) != 0 {
						t.Fatalf("status %d retry %q stream errors %v", w.Code, w.Header().Get("Retry-After"), streamErrs)
					}
				default:
					if w.Code != http.StatusOK || w.Header().Get("Retry-After") != "" || len(streamErrs) != 1 || streamErrs[0].Code != "project_full" {
						t.Fatalf("status %d retry %q stream errors %v", w.Code, w.Header().Get("Retry-After"), streamErrs)
					}
				}
				for _, ch := range others {
					letOne(t, release)
					finished(t, ch, "a call ahead of the probe")
				}
				if refused := callEnds(f); len(refused) != len(others)+1 || refused[0].Call.Code != "project_full" {
					t.Fatalf("records %+v", refused)
				}
			})
		})
	}
}

func TestProjectGateExperimentKeepsItsPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		f := newFx(t, withPolicy("ex", contract.PolicyTable{OnFull: policyPtr(contract.FullWait), BackoffBase: policyPtr(time.Second)}), withPolicy("pp", contract.PolicyTable{}), gated(admission.Limits{MaxConcurrency: 1, QueueLimit: 1, QueueWait: time.Second}, "ex"), heldUpstream(release))
		t.Cleanup(f.stop)
		defer close(release)
		serveAsync(f, gateReq(f, false))
		var line []<-chan *httptest.ResponseRecorder
		for range 3 {
			line = append(line, serveAsync(f, gateReq(f, false)))
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		for i, ch := range line {
			if _, done := ended(ch); done {
				t.Fatalf("experiment call %d left the line", i)
			}
		}
		standard := gateReq(f, false)
		standard.Header.Set(contract.HeaderPolicy, "pp")
		if w := finished(t, serveAsync(f, standard), "the standard call"); w.Code != http.StatusTooManyRequests {
			t.Fatalf("a standard call behind experiments got %d", w.Code)
		}
		for i := range 4 {
			letOne(t, release)
			if i == 0 {
				continue
			}
			if w, done := ended(line[i-1]); !done || w.Code != http.StatusOK {
				t.Fatalf("experiment call %d did not finish in order", i-1)
			}
		}
		synctest.Wait()
		var waits []int
		for _, rec := range recordsOf(f.records(), contract.RecordCallEnd) {
			waits = append(waits, len(projectWaits(rec)))
		}
		slices.Sort(waits)
		if !slices.Equal(waits, []int{0, 0, 1, 1, 1}) {
			t.Fatalf("project waits per call %v, want one for each experiment call in the line", waits)
		}
	})
}

func TestProjectGateLeavesFailuresCooldownsAndStallAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		f := newFx(t, withPolicy("pp", contract.PolicyTable{StallWindow: policyPtr(5 * time.Second)}), gated(admission.Limits{MaxConcurrency: 1}, "pp"), heldUpstream(release))
		t.Cleanup(f.stop)
		defer close(release)
		serveAsync(f, gateReq(f, false))
		queued := serveAsync(f, gateReq(f, false))
		time.Sleep(time.Minute)
		synctest.Wait()
		if _, done := ended(queued); done {
			t.Fatal("the queued call stalled")
		}
		letOne(t, release)
		letOne(t, release)
		w, done := ended(queued)
		if !done || w.Code != http.StatusOK {
			t.Fatal("the queued call did not succeed")
		}
		rec := callEnds(f)[1]
		if rec.Call.Stop != contract.CallStopAnswered || len(rec.Call.Attempts) != 1 || rec.Call.Stats.FailedAttempts != 0 || len(rec.Call.Skips) != 0 {
			t.Fatalf("record %+v", rec.Call)
		}
		if st, ok := f.brk("a1"); !ok || st.State != breaker.Closed || st.Failures != 0 {
			t.Fatalf("breaker %+v", st)
		}
	})
}

func TestProjectGateHoldsOneSlotThroughSubAttemptsAndContinuations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, gated(admission.Limits{MaxConcurrency: 1}, ""), func(f *fx) {
			f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
				if try.Sub {
					return contract.Reply{Result: &contract.Result{Raw: []byte("sub"), Usage: use(1, 1)}}, nil
				}
				return contract.Reply{Result: defaultResult()}, nil
			}
			f.kind.complete = func(ctx context.Context, _ *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
				for i := range 2 {
					if _, err := sub.SubAttempt(ctx, reqIR{Model: "m", Text: fmt.Sprint(i)}); err != nil {
						return contract.Answer{}, fmt.Errorf("sub-attempt: %w", err)
					}
				}
				return ans, nil
			}
		})
		t.Cleanup(f.stop)
		if w := finished(t, serveAsync(f, gateReq(f, false)), "the call"); w.Code != http.StatusOK || f.eng.gov.Busy("eval") != 0 {
			t.Fatalf("status %d busy %d", w.Code, f.eng.gov.Busy("eval"))
		}
	})
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, continuationFixture, gated(admission.Limits{MaxConcurrency: 1}, ""), func(f *fx) {
			f.ups[1].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				if at.Seq < 3 {
					return contract.Reply{Stream: f.stream(content("x"), errEv(fail()))}, nil
				}
				return contract.Reply{Stream: f.stream(content("y"), endEv())}, nil
			}
		})
		t.Cleanup(f.stop)
		ch := serveAsync(f, gateReq(f, true))
		time.Sleep(time.Hour)
		w := finished(t, ch, "the continued call")
		_, tries, _ := f.ups[1].sent()
		if w.Code != http.StatusOK || len(tries) != 3 || f.eng.gov.Busy("eval") != 0 {
			t.Fatalf("status %d tries %d busy %d", w.Code, len(tries), f.eng.gov.Busy("eval"))
		}
	})
}

func TestProjectGateGivesTheSlotBackOnce(t *testing.T) {
	for _, tc := range []struct {
		name string
		mod  func(*fx)
		req  func(*fx) *http.Request
		stop contract.CallStop
	}{
		{"answered", nil, nil, contract.CallStopAnswered},
		{"caller gone", slowUpstream(time.Hour), func(f *fx) *http.Request {
			ctx, cancel := context.WithCancel(f.t.Context())
			time.AfterFunc(3*time.Second, cancel)
			return gateReq(f, false).WithContext(ctx)
		}, contract.CallStopCallerGone},
		{"watchdog", func(f *fx) {
			streamDefaults(f)
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				if at.Seq == 1 {
					return contract.Reply{Stream: timed(ctx, nil)}, nil
				}
				return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
			}
		}, func(f *fx) *http.Request { return gateReq(f, true) }, contract.CallStopAnswered},
		{"final failure", sendErr(&contract.Failure{Category: contract.RequestRejected, Status: 400}), nil, contract.CallStopFinalFailure},
		{"meter refuses", func(f *fx) {
			withMeter("m1")(f)
			f.meters[0].reserveErr = &contract.Reject{Status: http.StatusPaymentRequired, Code: "budget"}
		}, nil, contract.CallStopRefused},
		{"plugin panic", func(f *fx) { f.panicAt("up.Send") }, nil, contract.CallStopInternal},
		{"deadline", slowUpstream(time.Hour), func(f *fx) *http.Request {
			r := gateReq(f, false)
			r.Header.Set(contract.HeaderDeadline, "3")
			return r
		}, contract.CallStopDeadline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				mods := []func(*fx){withPolicy("pp", contract.PolicyTable{}), gated(admission.Limits{MaxConcurrency: 2}, "pp")}
				if tc.mod != nil {
					mods = append(mods, tc.mod)
				}
				f := newFx(t, mods...)
				t.Cleanup(f.stop)
				held, err := f.eng.gov.AdmitConfigured(t.Context(), "eval", false)
				if err != nil || held == nil {
					t.Fatalf("holding the lane: %v", err)
				}
				r := gateReq(f, false)
				if tc.req != nil {
					r = tc.req(f)
				}
				ch := serveAsync(f, r)
				time.Sleep(time.Hour)
				finished(t, ch, tc.name)
				if f.eng.gov.Busy("eval") != 1 {
					t.Fatalf("busy %d with the holder still in, want 1", f.eng.gov.Busy("eval"))
				}
				held.Release()
				if f.eng.gov.Busy("eval") != 0 {
					t.Fatalf("busy %d after all ended", f.eng.gov.Busy("eval"))
				}
				if tc.name == "watchdog" && f.count(SlotEngine, "", EventWatchdog) != 1 {
					t.Fatal("the watchdog did not fire")
				}
				if got := callEnds(f); len(got) != 1 || got[0].Call.Stop != tc.stop {
					t.Fatalf("records %+v", got)
				}
			})
		})
	}
}

func TestProjectGateGivesTheSlotBackWhenTheEnginePanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, gated(admission.Limits{MaxConcurrency: 1}, ""), func(f *fx) {
			f.logWrap = func(h slog.Handler) slog.Handler { return panicHandler{Handler: h, msg: "ingress write failed"} }
			f.in.eventErr = func(ev contract.Event) error {
				if ev.Class == contract.EventContent {
					return errors.New("write failed")
				}
				return nil
			}
		})
		t.Cleanup(f.stop)
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			f.serveReq(gateReq(f, true))
		}()
		if recovered == nil || f.count(SlotEngine, "", EventEnginePanic) != 1 {
			t.Fatalf("the engine did not panic: %v", recovered)
		}
		if busy, waiting := f.eng.gov.Busy("eval"), f.eng.gov.Waiting("eval"); busy != 0 || waiting != 0 {
			t.Fatalf("busy %d waiting %d after the engine panicked", busy, waiting)
		}
	})
}

func TestProjectGateSkipsUpstreamKeysAndCacheHits(t *testing.T) {
	for _, tc := range []struct {
		name string
		mods []func(*fx)
		req  func(*fx) *http.Request
	}{
		{"upstream key", []func(*fx){withDirect}, func(f *fx) *http.Request { return f.directReq("m", false) }},
		{"cache hit", []func(*fx){withCache(defaultResult())}, func(f *fx) *http.Request { return gateReq(f, false) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, append(tc.mods, withPolicy("pp", contract.PolicyTable{}), gated(admission.Limits{MaxConcurrency: 1, QueueLimit: 1}, "pp"))...)
				t.Cleanup(f.stop)
				held, err := f.eng.gov.AdmitConfigured(t.Context(), "eval", false)
				if err != nil || held == nil {
					t.Fatalf("holding the lane: %v", err)
				}
				defer held.Release()
				if w := finished(t, serveAsync(f, tc.req(f)), tc.name); w.Code != http.StatusOK {
					t.Fatalf("status %d", w.Code)
				}
				if f.eng.gov.Busy("eval") != 1 || f.eng.gov.Waiting("eval") != 0 || len(projectWaits(endRecord(t, f))) != 0 {
					t.Fatalf("busy %d waiting %d", f.eng.gov.Busy("eval"), f.eng.gov.Waiting("eval"))
				}
			})
		})
	}
}

func TestProjectGateFollowsReloadedLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		f := newFx(t, withPolicy("pp", contract.PolicyTable{}), gated(admission.Limits{MaxConcurrency: 1}, "pp"), heldUpstream(release), func(f *fx) {
			f.accounts = []account.Account{{ID: "a1", Adapter: "up", Models: []string{"m"}}}
		})
		t.Cleanup(f.stop)
		defer close(release)
		var calls []<-chan *httptest.ResponseRecorder
		for range 3 {
			calls = append(calls, serveAsync(f, gateReq(f, false)))
		}
		next := f.opts
		next.Projects = nil
		if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, next)); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if busy, waiting := f.eng.gov.Busy("eval"), f.eng.gov.Waiting("eval"); busy != 3 || waiting != 0 {
			t.Fatalf("busy %d waiting %d", busy, waiting)
		}
		for range calls {
			letOne(t, release)
		}
		for _, ch := range calls {
			finished(t, ch, "a call released by the reload")
		}
		for _, rec := range callEnds(f) {
			if rec.Call.PolicySource != contract.PolicyFromProject {
				t.Fatalf("a call released by the reload lost its snapshot: %+v", rec.Call)
			}
		}
		if f.eng.gov.Busy("eval") != 0 || f.eng.gov.Waiting("eval") != 0 {
			t.Fatalf("lane left busy %d waiting %d", f.eng.gov.Busy("eval"), f.eng.gov.Waiting("eval"))
		}
	})
}

func TestAccountWaitsNameTheFullProjects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		f := newFx(t, heldUpstream(release), func(f *fx) {
			f.accounts = []account.Account{{ID: "a1", Adapter: "up", Models: []string{"m"}, Limits: admission.Limits{MaxConcurrency: 3}}}
			one := Project{Limits: admission.Limits{MaxConcurrency: 1}, Written: LimitFields{MaxConcurrency: true}}
			f.opts.Projects = map[string]Project{"a": one, "project/a": one, "A": one, strings.Repeat("z", 509): one}
		})
		t.Cleanup(f.stop)
		defer close(release)
		as := func(project string) *http.Request {
			r := gateReq(f, false)
			r.Header.Set(contract.HeaderProject, project)
			return r
		}
		f.auth.caller = &contract.Caller{KeyID: "key-1"}
		tagged := func(project string) <-chan *httptest.ResponseRecorder {
			f.auth.caller = &contract.Caller{KeyID: "key-1", Tags: map[string]string{contract.TagProject: project}}
			return serveAsync(f, as(project))
		}
		tagged("a")
		tagged("project/a")
		tagged("A")
		tagged(strings.Repeat("z", 509))
		if got := f.eng.gov.Full(); !slices.Equal(got, []string{"A", "a", "project/a", strings.Repeat("z", 509)}) {
			t.Fatalf("Full %q", got)
		}
		other := tagged("c")
		for range 5 {
			letOne(t, release)
		}
		finished(t, other, "the call of project c")
		seen := 0
		for _, rec := range callEnds(f) {
			if rec.Call.Project != "c" {
				continue
			}
			seen++
			if len(rec.Call.Waits) != 1 || rec.Call.Waits[0].Stage != contract.WaitAdmission || !slices.Equal(rec.Call.Waits[0].Full, []string{"A", "a", "project/a"}) || !rec.Call.Waits[0].FullTruncated {
				t.Fatalf("waits %+v", rec.Call.Waits)
			}
		}
		if seen != 1 {
			t.Fatalf("%d records of project c", seen)
		}
	})
}

func TestFullIsBoundedInBytes(t *testing.T) {
	names := func(n, size int) []string {
		var out []string
		for i := range n {
			out = append(out, strings.Repeat("<", size-1)+string(rune('A'+i)))
		}
		return out
	}
	short := sampleFull(names(40, 24))
	if text, _ := jsonSize(short.names); text > 512 || !short.truncated || len(short.names) == 0 || !slices.Equal(short.names, names(40, 24)[:len(short.names)]) {
		t.Fatalf("short names: %d kept, %d bytes, truncated %v", len(short.names), text, short.truncated)
	}
	long := sampleFull(names(40, 512))
	if long.names != nil || !long.truncated {
		t.Fatalf("long names: %+v", long)
	}
	if exact := sampleFull([]string{strings.Repeat("x", 508)}); len(exact.names) != 1 || exact.truncated {
		t.Fatalf("a list of exactly 512 bytes: %+v", exact)
	}
	if over := sampleFull([]string{strings.Repeat("x", 509)}); over.names != nil || !over.truncated {
		t.Fatalf("a list of 513 bytes: %+v", over)
	}
	if empty := sampleFull(nil); empty.names != nil || empty.truncated {
		t.Fatalf("no full project: %+v", empty)
	}
}

func jsonSize(v any) (int, error) {
	text, err := json.Marshal(v)
	return len(text), err
}

func TestAdminViewShowsTheWrittenLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.opts.Projects = map[string]Project{
				"eval": {Limits: admission.Limits{MaxConcurrency: 4, QueueWait: 600 * time.Second}, Written: LimitFields{MaxConcurrency: true, QueueWait: true}},
				"zero": {Written: LimitFields{MaxConcurrency: true}},
			}
		})
		t.Cleanup(f.stop)
		view := f.eng.AdminView()
		defer view.Release()
		got := view.Projects()
		value := func(p *int) string {
			if p == nil {
				return "null"
			}
			return fmt.Sprint(*p)
		}
		var text []string
		for _, p := range got {
			text = append(text, p.Name+":"+value(p.MaxConcurrency)+","+value(p.QueueLimit)+","+value(p.QueueWaitS))
		}
		if want := []string{"eval:4,null,600", "zero:0,null,null"}; !slices.Equal(text, want) {
			t.Fatalf("projects %q, want %q", text, want)
		}
	})
}

func TestInflightProjectQueueIsQueuedWithoutAnAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, gated(admission.Limits{MaxConcurrency: 1}, ""))
		held, err := f.eng.gov.AdmitConfigured(t.Context(), "eval", false)
		if err != nil || held == nil {
			t.Fatalf("holding the lane: %v", err)
		}
		defer held.Release()
		done := startCall(t, f)
		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		d := inflightDetails(t, f)[0]
		if d.Call.Phase != ledgerapi.PhaseQueued || d.Call.Stage != contract.WaitProject || d.Call.Account != "" || d.Call.QueuedNS(time.Now()) != int64(300*time.Millisecond) || !d.Call.NextAttemptAt.IsZero() {
			t.Fatalf("%+v", d.Call)
		}
		if len(d.Waits) != 1 || d.Waits[0].Stage != contract.WaitProject || d.Waits[0].Seq != 0 || d.Waits[0].Account != "" || d.Waits[0].Duration != nil {
			t.Fatalf("%+v", d.Waits)
		}
		held.Release()
		finished(t, done, "the queued call")
		rec := endRecord(t, f)
		if rec.Call.Stats.QueuedNS != int64(300*time.Millisecond) || len(projectWaits(rec)) != 1 {
			t.Fatalf("stats %+v waits %+v", rec.Call.Stats, rec.Call.Waits)
		}
	})
}

func TestProjectGateReadsTheLimitsInForceWhenTheCallArrives(t *testing.T) {
	limited := func(lim admission.Limits) map[string]Project {
		return map[string]Project{"eval": {Policy: "pp", Limits: lim, Written: LimitFields{MaxConcurrency: true}}}
	}
	for _, tc := range []struct {
		name          string
		old, next     admission.Limits
		deleted       bool
		added         bool
		queued        int
		busy, waiting int
		refused       bool
		after         time.Duration
	}{
		{name: "max_concurrency raised", old: admission.Limits{MaxConcurrency: 1}, next: admission.Limits{MaxConcurrency: 2}, busy: 2},
		{name: "queue_limit lowered", old: admission.Limits{MaxConcurrency: 1}, next: admission.Limits{MaxConcurrency: 1, QueueLimit: 1}, queued: 1, busy: 1, waiting: 1, refused: true},
		{name: "queue_limit raised", old: admission.Limits{MaxConcurrency: 1, QueueLimit: 1}, next: admission.Limits{MaxConcurrency: 1, QueueLimit: 2}, queued: 1, busy: 1, waiting: 2},
		{name: "queue_wait set", old: admission.Limits{MaxConcurrency: 1}, next: admission.Limits{MaxConcurrency: 1, QueueWait: 2 * time.Second}, busy: 1, waiting: 1, refused: true, after: 2 * time.Second},
		{name: "project deleted", old: admission.Limits{MaxConcurrency: 1}, deleted: true, busy: 1},
		{name: "max_concurrency raised from 0", old: admission.Limits{}, next: admission.Limits{MaxConcurrency: 1}, busy: 1},
		{name: "project added", next: admission.Limits{MaxConcurrency: 1}, added: true, busy: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				mods := []func(*fx){withPolicy("pp", contract.PolicyTable{}), heldUpstream(release), gated(tc.old, "pp")}
				if tc.added {
					mods[2] = withProject("eval", nil)
				}
				f := newFx(t, mods...)
				t.Cleanup(f.stop)
				defer close(release)
				others := []<-chan *httptest.ResponseRecorder{serveAsync(f, gateReq(f, false))}
				for range tc.queued {
					others = append(others, serveAsync(f, gateReq(f, false)))
				}
				probe, arrive := heldBody(f)
				next := f.opts
				next.Projects = limited(tc.next)
				if tc.deleted {
					next.Projects = nil
				}
				if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, next)); err != nil {
					t.Fatal(err)
				}
				arrive()
				if busy, waiting := f.eng.gov.Busy("eval"), f.eng.gov.Waiting("eval"); busy != tc.busy || waiting != tc.waiting {
					t.Fatalf("busy %d waiting %d, want %d %d", busy, waiting, tc.busy, tc.waiting)
				}
				if tc.refused {
					time.Sleep(tc.after)
					synctest.Wait()
					if w, done := ended(probe); !done || w.Code != http.StatusTooManyRequests {
						t.Fatalf("the call that arrived after the reload: done %v", done)
					}
				} else {
					others = append(others, probe)
				}
				for range others {
					letOne(t, release)
				}
				for _, ch := range others {
					finished(t, ch, "a call let through")
				}
				for _, rec := range callEnds(f) {
					if (rec.Call.PolicySource == contract.PolicyFromProject) == tc.added {
						t.Fatalf("a call lost the snapshot it started with: %+v", rec.Call)
					}
				}
			})
		})
	}
}

func TestAccountWaitsTakeTheFullListWhenTheyBegin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		limit := func(n int) map[string]Project {
			return map[string]Project{"x": {Limits: admission.Limits{MaxConcurrency: n}, Written: LimitFields{MaxConcurrency: true}}}
		}
		f := newFx(t, heldUpstream(release), func(f *fx) {
			f.accounts = []account.Account{{ID: "a1", Adapter: "up", Models: []string{"m"}, Limits: admission.Limits{MaxConcurrency: 1}}}
			f.opts.Projects = limit(1)
		})
		t.Cleanup(f.stop)
		defer close(release)
		tagged := func(project string) <-chan *httptest.ResponseRecorder {
			f.auth.caller = &contract.Caller{KeyID: "key-1", Tags: map[string]string{contract.TagProject: project}}
			return serveAsync(f, gateReq(f, false))
		}
		tagged("x")
		began := tagged("c")
		next := f.opts
		next.Projects = limit(2)
		if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, next)); err != nil {
			t.Fatal(err)
		}
		letOne(t, release)
		letOne(t, release)
		finished(t, began, "the first call of project c")
		tagged("c")
		quiet := tagged("c")
		tagged("x")
		tagged("x")
		if got := f.eng.gov.Full(); !slices.Equal(got, []string{"x"}) {
			t.Fatalf("Full %q while the second wait goes on", got)
		}
		for range 4 {
			letOne(t, release)
		}
		finished(t, quiet, "the second call of project c")
		var lists [][]string
		for _, rec := range callEnds(f) {
			if rec.Call.Project == "c" && len(rec.Call.Waits) == 1 {
				lists = append(lists, rec.Call.Waits[0].Full)
			}
		}
		if len(lists) != 2 || !slices.Equal(lists[0], []string{"x"}) || lists[1] != nil {
			t.Fatalf("Full of the two account waits %q, want [x] then nil", lists)
		}
	})
}

func TestRPMWaitsTakeTheFullListWhenTheyBegin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		limits := admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: 3 * time.Minute}
		f := newFx(t, heldUpstream(release), func(f *fx) {
			f.accounts = []account.Account{{ID: "a1", Adapter: "up", Models: []string{"m"}, Limits: limits}}
			f.opts.Projects = map[string]Project{"x": {Limits: admission.Limits{MaxConcurrency: 1}, Written: LimitFields{MaxConcurrency: true}}}
		})
		t.Cleanup(f.stop)
		defer close(release)
		tagged := func(project string) <-chan *httptest.ResponseRecorder {
			f.auth.caller = &contract.Caller{KeyID: "key-1", Tags: map[string]string{contract.TagProject: project}}
			return serveAsync(f, gateReq(f, false))
		}
		held, err := f.eng.admit.Admit(t.Context(), "a1", limits)
		if err != nil {
			t.Fatal(err)
		}
		other := tagged("c")
		filler := tagged("x")
		if got := f.eng.gov.Full(); !slices.Equal(got, []string{"x"}) {
			t.Fatalf("Full %q before the rpm wait of project c", got)
		}
		held.Release()
		for _, ch := range []<-chan *httptest.ResponseRecorder{other, filler} {
			time.Sleep(2 * time.Minute)
			letOne(t, release)
			finished(t, ch, "a call")
		}
		seen := 0
		for _, rec := range callEnds(f) {
			if rec.Call.Project != "c" {
				continue
			}
			seen++
			w := rec.Call.Waits
			if len(w) != 2 || w[0].Stage != contract.WaitAdmission || w[0].Full != nil || w[1].Stage != contract.WaitRPM || !slices.Equal(w[1].Full, []string{"x"}) || w[1].FullTruncated {
				t.Fatalf("waits %+v", w)
			}
		}
		if seen != 1 {
			t.Fatalf("%d records of project c", seen)
		}
	})
}

func TestProjectGateIsNotBlamedForAnAccountQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		f := newFx(t, streamDefaults, withPolicy("pp", contract.PolicyTable{}), gated(admission.Limits{MaxConcurrency: 2}, "pp"), heldUpstream(release), func(f *fx) {
			f.accounts = []account.Account{{ID: "a1", Adapter: "up", Models: []string{"m"}, Limits: admission.Limits{MaxConcurrency: 1, QueueWait: 20 * time.Second}}}
		})
		t.Cleanup(f.stop)
		defer close(release)
		holder := serveAsync(f, gateReq(f, true))
		probe := serveAsync(f, gateReq(f, true))
		time.Sleep(20 * time.Second)
		synctest.Wait()
		w, done := ended(probe)
		if !done || w.Code != http.StatusOK {
			t.Fatalf("the probe: done %v", done)
		}
		_, streamErrs, _, _, _ := f.in.written()
		letOne(t, release)
		finished(t, holder, "the holder")
		rec := callEnds(f)[0]
		if len(streamErrs) != 1 || streamErrs[0].Code == "project_full" || rec.Call.Code == "project_full" || rec.Call.Stop != contract.CallStopAdmissionFull || len(rec.Call.Skips) == 0 || rec.Call.Skips[0].Reason != contract.SkipQueueWait {
			t.Fatalf("stream errors %v record %+v", streamErrs, rec.Call)
		}
	})
}

func TestProjectDeletedWhileACallHoldsItsSlotBeforeAnswering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		open := sync.OnceFunc(func() { close(hold) })
		f := newFx(t, withPolicy("pp", contract.PolicyTable{}), gated(admission.Limits{MaxConcurrency: 1}, "pp"), withMeter("m1"), func(f *fx) { f.meters[0].hold = hold })
		t.Cleanup(f.stop)
		defer open()
		held := serveAsync(f, gateReq(f, false))
		if f.eng.gov.Busy("eval") != 1 || f.j.count("m1.Reserve") != 1 {
			t.Fatalf("busy %d reserve calls %d", f.eng.gov.Busy("eval"), f.j.count("m1.Reserve"))
		}
		next := f.opts
		next.Projects = nil
		if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, next)); err != nil {
			t.Fatal(err)
		}
		open()
		if w := finished(t, held, "the call that held its slot"); w.Code != http.StatusOK || f.eng.gov.Busy("eval") != 0 {
			t.Fatalf("status %d busy %d", w.Code, f.eng.gov.Busy("eval"))
		}
		if rec := endRecord(t, f); rec.Call.PolicySource != contract.PolicyFromProject {
			t.Fatalf("record %+v", rec.Call)
		}
	})
}

func TestProjectGateReleasedCallKeepsItsModelList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		mods := onlineFallbackTo([]string{"b"}, account.Account{ID: "a1", Adapter: "up", Models: []string{"m"}}, account.Account{ID: "b1", Adapter: "up", Models: []string{"b"}})
		f := newFx(t, append(mods, withProject("eval", &Project{Models: []string{"m"}, Limits: admission.Limits{MaxConcurrency: 1}, Written: LimitFields{MaxConcurrency: true}}), scripted(&l, func(_ int, acct string) error {
			if acct == "a1" {
				return &contract.Failure{Category: contract.SourceDead}
			}
			return nil
		}))...)
		t.Cleanup(f.stop)
		held, err := f.eng.gov.AdmitConfigured(t.Context(), "eval", false)
		if err != nil || held == nil {
			t.Fatalf("holding the lane: %v", err)
		}
		defer held.Release()
		queued := serveAsync(f, gateReq(f, false))
		if f.eng.gov.Waiting("eval") != 1 {
			t.Fatalf("waiting %d, want 1", f.eng.gov.Waiting("eval"))
		}
		next := f.opts
		next.Projects = nil
		if err := f.eng.Reload(t.Context(), ReplaceConfig(f.entries, next)); err != nil {
			t.Fatal(err)
		}
		if w := finished(t, queued, "the released call"); w.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d, want 503 with the fallback left out by the old list", w.Code)
		}
		l.want(t, "a1")
	})
}
