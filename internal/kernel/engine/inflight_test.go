package engine

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func startCall(t *testing.T, f *fx) <-chan struct{} {
	t.Helper()
	set, release := f.rt.Acquire()
	in, ok := set.Ingress(contract.Route{Method: http.MethodPost, Path: callPath})
	if !ok {
		t.Fatal("missing ingress")
	}
	c := newRun(f.eng, set, in, httptest.NewRecorder(), f.req(body("m", false)))
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer release()
		c.serve()
	}()
	return done
}

func flightSize(e *Engine) int {
	e.flight.mu.Lock()
	defer e.flight.mu.Unlock()
	return len(e.flight.calls)
}

func inflightDetails(t *testing.T, f *fx) []ledgerapi.AdminCallDetail {
	t.Helper()
	out, err := f.eng.AdminCallDetails(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func unitRun(limit int, observed bool) *run {
	c := summaryRun(limit, observed)
	c.e = &Engine{}
	c.id = "unit"
	c.started = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return c
}

func TestInflightCallsAreReadableWhileHeldAndGoneAfterwards(t *testing.T) {
	for _, observed := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			var sent attemptLog
			hold := make(chan struct{})
			var ended atomic.Int64
			ended.Store(-1)
			f := newFx(t, scripted(&sent, holding(map[int]chan struct{}{1: hold})), func(f *fx) {
				f.noObserver = !observed
				f.obs.onRecord = func(rec contract.Record) {
					if rec.Kind == contract.RecordCallEnd {
						ended.Store(int64(flightSize(f.eng)))
					}
				}
			})
			done := startCall(t, f)
			synctest.Wait()
			details := inflightDetails(t, f)
			if len(details) != 1 {
				t.Fatalf("%d calls", len(details))
			}
			d := details[0]
			call := d.Call
			if call.ID == "" || call.Attempts != 1 || call.Account != "a1" || call.Phase != ledgerapi.PhaseAttempting || call.Stats == nil || call.Usage == nil || call.Model != "m" {
				t.Fatalf("%+v", call)
			}
			if d.Detail != observed {
				t.Fatalf("detail %v with observed %v", d.Detail, observed)
			}
			if observed {
				if len(d.Attempts) != 1 || d.Attempts[0].Next != nil || d.Attempts[0].Marks == nil || d.Attempts[0].Usage == nil || d.Waits == nil || d.Skips == nil || d.Summaries != nil {
					t.Fatalf("%+v", d)
				}
			} else if d.Attempts != nil || d.Waits != nil || d.Skips != nil {
				t.Fatalf("a call without observers carries lists: %+v", d)
			}
			calls, err := f.eng.AdminCalls(t.Context(), time.Now())
			if err != nil || len(calls) != 1 || calls[0].ID != call.ID {
				t.Fatalf("%v %+v", err, calls)
			}
			close(hold)
			<-done
			synctest.Wait()
			if left, err := f.eng.AdminCalls(t.Context(), time.Now()); err != nil || left == nil || len(left) != 0 {
				t.Fatalf("%v %#v", err, left)
			}
			if observed && ended.Load() != 0 {
				t.Fatalf("%d calls were still registered when call_end went out", ended.Load())
			}
		})
	}
}

func TestInflightRegistryEmptiesWhenUpstreamOrEnginePanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		f.panicAt("up.Send")
		f.serve(false)
		if n := flightSize(f.eng); n != 0 {
			t.Fatalf("%d calls left after an adapter panic", n)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.logWrap = func(h slog.Handler) slog.Handler { return panicHandler{Handler: h, msg: "ingress write failed"} }
			f.in.eventErr = func(ev contract.Event) error {
				if ev.Class == contract.EventContent {
					return errors.New("write failed")
				}
				return nil
			}
		})
		func() {
			defer func() { _ = recover() }()
			f.serve(true)
		}()
		if n := f.count(SlotEngine, "", EventEnginePanic); n != 1 {
			t.Fatalf("engine panics counted %d", n)
		}
		if n := flightSize(f.eng); n != 0 {
			t.Fatalf("%d calls left after an engine panic", n)
		}
	})
}

func TestInflightSummaryAgreesWithAndWithoutObservers(t *testing.T) {
	transient, rejected := failedVerdict(contract.Transient), failedVerdict(contract.RequestRejected)
	ok := okVerdict()
	type step struct {
		first  hook.Verdict
		second *hook.Verdict
	}
	for name, steps := range map[string][]step{
		"plain failures":                  {{first: transient}, {first: rejected}, {first: ok}},
		"complete rewrites success":       {{first: ok, second: &rejected}},
		"complete rewrite then undone":    {{first: ok, second: &rejected}, {first: ok}},
		"complete rewrites a failure":     {{first: transient}, {first: ok, second: &rejected}},
		"complete reverts to the earlier": {{first: transient}, {first: rejected, second: &ok}},
		"internal verdicts":               {{first: internalVerdict()}, {first: attemptStoppedVerdict(contract.StopWatchdog, contract.Transient)}},
	} {
		var views [2][]ledgerapi.AdminCall
		for i, observed := range []bool{true, false} {
			c := unitRun(64, observed)
			c.upstreamKey = contract.NewCredential([]byte(poolKey))
			c.authRecord(&contract.Caller{Tags: map[string]string{contract.TagProject: "work"}}, hook.Verdict{KeyID: "key-1", DeclaredProject: "declared"})
			c.setSession("session-1")
			c.setModel("m", true)
			c.setKind(kindName)
			c.setProtocol(protoIn)
			for n, s := range steps {
				at := beginAttempt(c, n+1, "a"+strconv.Itoa(n%2), "up", "m")
				at.finishRecord(s.first, contract.Record{Usage: use(float64(n+1), float64(2*(n+1))), FirstEvent: time.Millisecond})
				views[i] = append(views[i], c.adminCall())
				if s.second != nil {
					at.recordVerdict(*s.second)
					views[i] = append(views[i], c.adminCall())
				}
			}
			for j := range views[i] {
				if f := views[i][j].LastFailure; f != nil {
					f.At = time.Time{}
				}
			}
			if !observed {
				continue
			}
			last := views[i][len(views[i])-1]
			end := c.callEndRecord(contract.Outcome{Kind: contract.OutcomeSuccess}, time.Now(), len(steps), nil, "", false)
			if len(last.Usage) == 0 || last.Project != "work" || last.KeyID != "key-1" || last.Session != "session-1" || !last.Stream || !last.DirectKey || last.CallKind != kindName || last.Protocol != protoIn {
				t.Errorf("%s: the request facts are missing: %+v", name, last)
			}
			ended := *end.Call.Stats
			ended.BlockedFailures = 0
			if !reflect.DeepEqual(&ended, last.Stats) || !reflect.DeepEqual(end.Usage, last.Usage) {
				t.Errorf("%s: the live view and call_end disagree:\n%+v %+v\n%+v %+v", name, last.Stats, last.Usage, end.Call.Stats, end.Usage)
			}
			if end.Call.Project != last.Project || end.Call.KeyID != last.KeyID || end.Call.Session != last.Session || end.Call.Protocol != last.Protocol || end.Call.CallKind != last.CallKind {
				t.Errorf("%s: call_end facts differ from the live view: %+v", name, end.Call)
			}
		}
		if !reflect.DeepEqual(views[0], views[1]) {
			t.Errorf("%s: observed and unobserved summaries differ:\n%+v\n%+v", name, views[0], views[1])
		}
	}
	c := unitRun(64, true)
	first := beginAttempt(c, 1, "a1", "up", "m")
	endAttempt(first, failedVerdict(contract.Transient), 0)
	second := beginAttempt(c, 2, "a2", "up", "m")
	endAttempt(second, failedVerdict(contract.RequestRejected), 0)
	if lf := c.adminCall().LastFailure; lf == nil || lf.Account != "a2" || lf.Category != contract.RequestRejected {
		t.Fatalf("%+v", lf)
	}
	second.recordVerdict(okVerdict())
	if lf := c.adminCall().LastFailure; lf == nil || lf.Account != "a1" || lf.Category != contract.Transient {
		t.Fatalf("the earlier failure did not come back: %+v", lf)
	}
	first.recordVerdict(okVerdict())
	if lf := c.adminCall().LastFailure; lf != nil {
		t.Fatalf("%+v", lf)
	}
}

func TestInflightQueuedWaitIsLiveThenSettledOnce(t *testing.T) {
	lims := admission.Limits{MaxConcurrency: 1, QueueWait: 5 * time.Second}
	for _, observed := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			var sent attemptLog
			hold := make(chan struct{})
			f := newFx(t, noRetries, limitedAccounts(lims), scripted(&sent, holding(map[int]chan struct{}{1: hold})), func(f *fx) { f.noObserver = !observed })
			p, err := f.eng.admit.Admit(t.Context(), "a1", lims)
			if err != nil {
				t.Fatal(err)
			}
			done := startCall(t, f)
			time.Sleep(300 * time.Millisecond)
			synctest.Wait()
			now := time.Now()
			d := inflightDetails(t, f)[0]
			if d.Call.Phase != ledgerapi.PhaseQueued || d.Call.Stage != contract.WaitAdmission || d.Call.Account != "a1" || d.Call.Attempts != 0 {
				t.Fatalf("%+v", d.Call)
			}
			if d.Call.Stats.QueuedNS != 0 || d.Call.QueuedNS(now) != int64(300*time.Millisecond) || d.Call.QueuedMS(now) != 300 || d.Call.WaitedNS(now) != 0 {
				t.Fatalf("stats %+v queued %d", d.Call.Stats, d.Call.QueuedNS(now))
			}
			if observed {
				if len(d.Waits) != 1 || d.Waits[0].Duration != nil || d.Waits[0].Seq != 0 || d.Waits[0].Stage != contract.WaitAdmission {
					t.Fatalf("%+v", d.Waits)
				}
			}
			time.Sleep(200 * time.Millisecond)
			if later := inflightDetails(t, f)[0].Call; later.QueuedNS(time.Now()) != int64(500*time.Millisecond) {
				t.Fatalf("the live wait did not grow: %d", later.QueuedNS(time.Now()))
			}
			p.Release()
			synctest.Wait()
			d = inflightDetails(t, f)[0]
			if d.Call.Phase != ledgerapi.PhaseAttempting || d.Call.Stats.QueuedNS != int64(500*time.Millisecond) || d.Call.QueuedNS(time.Now()) != int64(500*time.Millisecond) {
				t.Fatalf("%+v stats %+v", d.Call, d.Call.Stats)
			}
			if observed {
				w := d.Waits
				if len(w) != 1 || w[0].Duration == nil || *w[0].Duration != 500*time.Millisecond || w[0].Seq != 1 || w[0].Stage != contract.WaitAdmission {
					t.Fatalf("%+v", w)
				}
			}
			close(hold)
			<-done
		})
	}
}

func TestInflightRoundWaitShowsWhenTheNextAttemptComes(t *testing.T) {
	for _, observed := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			var sent attemptLog
			f := newFx(t, accountsFor("a1"), scripted(&sent, func(n int, _ string) error {
				if n == 1 {
					return fail()
				}
				return nil
			}), func(f *fx) { f.noObserver = !observed })
			done := startCall(t, f)
			synctest.Wait()
			now := time.Now()
			d := inflightDetails(t, f)[0]
			call := d.Call
			if call.Phase != ledgerapi.PhaseWaiting || call.Stage != contract.WaitRound || !call.NextAttemptAt.After(now) || call.Attempts != 1 {
				t.Fatalf("%+v", call)
			}
			if call.WaitedNS(now) != 0 || call.Stats.WaitedNS != 0 || call.Stats.FailedAttempts != 1 || call.Stats.QueuedNS != 0 {
				t.Fatalf("%+v", call.Stats)
			}
			if lf := call.LastFailure; lf == nil || lf.Account != "a1" || lf.Category != contract.Transient || lf.Status != http.StatusServiceUnavailable || lf.Marks == nil {
				t.Fatalf("%+v", lf)
			}
			if call.CallKind != kindName || call.Protocol != protoIn || call.Ingress == "" || call.Model != "m" || call.DeadlineSource == "" || call.Policy == "" || call.PolicySource == "" {
				t.Fatalf("the request facts differ: %+v", call)
			}
			if observed {
				if len(d.Attempts) != 1 || d.Attempts[0].Next == nil || *d.Attempts[0].Next != contract.NextRound {
					t.Fatalf("%+v", d.Attempts)
				}
				if last := d.Waits[len(d.Waits)-1]; last.Duration != nil || last.Stage != contract.WaitRound {
					t.Fatalf("%+v", d.Waits)
				}
			}
			<-done
			synctest.Wait()
			if observed {
				stats := endRecord(t, f).Call.Stats
				if stats.FailedAttempts != 1 || stats.WaitedNS <= 0 {
					t.Fatalf("%+v", stats)
				}
			}
		})
	}
}

func TestInflightRPMWaitIsLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent attemptLog
		f := newFx(t, limitedAccounts(admission.Limits{MaxRPM: 1, QueueWait: 2 * time.Minute}), scripted(&sent, holding(nil)))
		f.serve(false)
		done := startCall(t, f)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		now := time.Now()
		d := inflightDetails(t, f)[0]
		if d.Call.Phase != ledgerapi.PhaseQueued || d.Call.Stage != contract.WaitRPM || d.Call.Account != "a1" || d.Call.QueuedNS(now) != int64(2*time.Second) {
			t.Fatalf("%+v queued %d", d.Call, d.Call.QueuedNS(now))
		}
		if last := d.Waits[len(d.Waits)-1]; last.Duration != nil || last.Stage != contract.WaitRPM || last.Seq != 0 {
			t.Fatalf("%+v", d.Waits)
		}
		<-done
	})
}

func TestInflightQueueThenRPMSwitchesLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lims := admission.Limits{MaxConcurrency: 1, MaxRPM: 1, QueueWait: 3 * time.Minute}
		var sent attemptLog
		hold := make(chan struct{})
		f := newFx(t, noRetries, limitedAccounts(lims), scripted(&sent, holding(map[int]chan struct{}{1: hold})))
		first, err := f.eng.admit.Admit(t.Context(), "a1", lims)
		if err != nil {
			t.Fatal(err)
		}
		done := startCall(t, f)
		time.Sleep(200 * time.Millisecond)
		synctest.Wait()
		if d := inflightDetails(t, f)[0]; d.Call.Stage != contract.WaitAdmission {
			t.Fatalf("%+v", d.Call)
		}
		first.Release()
		synctest.Wait()
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		d := inflightDetails(t, f)[0]
		if d.Call.Stage != contract.WaitRPM || d.Call.Phase != ledgerapi.PhaseQueued || d.Call.Stats.QueuedNS != int64(200*time.Millisecond) {
			t.Fatalf("%+v stats %+v", d.Call, d.Call.Stats)
		}
		if len(d.Waits) != 2 || d.Waits[0].Stage != contract.WaitAdmission || d.Waits[0].Duration == nil || d.Waits[1].Stage != contract.WaitRPM || d.Waits[1].Duration != nil {
			t.Fatalf("%+v", d.Waits)
		}
		close(hold)
		<-done
		synctest.Wait()
		waits := endRecord(t, f).Call.Waits
		if len(waits) != 2 || waits[0].Seq != 1 || waits[1].Seq != 1 {
			t.Fatalf("%+v", waits)
		}
	})
}

func TestInflightQuotaRestoreWaitIsLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hold := make(chan struct{})
		p := &restoreProbe{restore: func(context.Context, contract.UpstreamAccount, contract.RestoreCause) (contract.RestoreResult, error) {
			<-hold
			q := querySignal(5)
			return contract.RestoreResult{Restored: true, Quota: &q}, nil
		}}
		f := newRestoreFx(t, p)
		coolFor(t, f, "a1", 7*24*time.Hour)
		done := startCall(t, f)
		synctest.Wait()
		d := inflightDetails(t, f)[0]
		if d.Call.Phase != ledgerapi.PhaseWaiting || d.Call.Stage != contract.WaitQuotaRestore || d.Call.Account != "a1" {
			t.Fatalf("%+v", d.Call)
		}
		if last := d.Waits[len(d.Waits)-1]; last.Duration != nil || last.Stage != contract.WaitQuotaRestore {
			t.Fatalf("%+v", d.Waits)
		}
		close(hold)
		<-done
	})
}

func TestInflightDetailLimitIgnoresTheLiveWait(t *testing.T) {
	for n := 1; n <= 3; n++ {
		c := unitRun(2, true)
		for i := range n {
			c.recordWaitFor(contract.WaitAdmission, "a"+strconv.Itoa(i), i+1, time.Now(), time.Second)
		}
		c.enterWait(contract.WaitRound, "", time.Now(), time.Now().Add(time.Second))
		d := c.adminDetail()
		if want := min(n, 2) + 1; len(d.Waits) != want || d.OmittedWaits != max(n-2, 0) || (d.Summaries != nil) != (n > 2) {
			t.Fatalf("%d waits: %d listed (want %d) omitted %d summaries %v", n, len(d.Waits), want, d.OmittedWaits, d.Summaries != nil)
		}
		if last := d.Waits[len(d.Waits)-1]; last.Duration != nil || last.Stage != contract.WaitRound {
			t.Fatalf("%+v", last)
		}
	}
	c := unitRun(2, true)
	for i := 1; i <= 3; i++ {
		endAttempt(beginAttempt(c, i, "a", "up", "m"), okVerdict(), 0)
	}
	if d := c.adminDetail(); len(d.Attempts) != 2 || d.OmittedAttempts != 1 || d.Summaries == nil {
		t.Fatalf("%+v", d)
	}
}

func TestInflightListsAreOrderedFilteredAndCancellable(t *testing.T) {
	f := newFx(t)
	base := time.Now()
	for id, off := range map[string]time.Duration{"b": 0, "a": 0, "c": -time.Second, "late": time.Hour} {
		f.eng.flight.add(&run{e: f.eng, id: id, started: base.Add(off)})
	}
	calls, err := f.eng.AdminCalls(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range calls {
		ids = append(ids, c.ID)
	}
	if !slices.Equal(ids, []string{"c", "a", "b"}) {
		t.Fatalf("%v", ids)
	}
	details, err := f.eng.AdminCallDetails(t.Context(), base)
	if err != nil || len(details) != 3 {
		t.Fatalf("%v %d", err, len(details))
	}
	if none, err := f.eng.AdminCalls(t.Context(), base.Add(-time.Hour)); err != nil || none == nil || len(none) != 0 {
		t.Fatalf("%v %#v", err, none)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for name, read := range map[string]func() (any, error){
		"calls":   func() (any, error) { return f.eng.AdminCalls(cancelled, base) },
		"details": func() (any, error) { return f.eng.AdminCallDetails(cancelled, base) },
	} {
		if out, err := read(); !errors.Is(err, context.Canceled) || !reflect.ValueOf(out).IsNil() {
			t.Errorf("%s: %v %#v", name, err, out)
		}
	}
	mid, stop := context.WithCancel(t.Context())
	built := 0
	out, err := collectFlight(mid, f.eng, base, func(*run) int {
		built++
		stop()
		return built
	})
	if !errors.Is(err, context.Canceled) || out != nil || built != 1 {
		t.Fatalf("%v %v built %d", err, out, built)
	}
}

func tamper(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			tamper(v.Elem())
		}
	case reflect.Interface:
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Field(i).CanSet() {
				tamper(v.Field(i))
			}
		}
	case reflect.Slice:
		for i := range v.Len() {
			tamper(v.Index(i))
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			elem := reflect.New(v.Type().Elem()).Elem()
			elem.Set(v.MapIndex(k))
			tamper(elem)
			v.SetMapIndex(k, elem)
		}
	case reflect.String:
		v.SetString(v.String() + "!")
	case reflect.Int, reflect.Int64:
		v.SetInt(v.Int() + 7)
	case reflect.Uint, reflect.Uint64:
		v.SetUint(v.Uint() + 7)
	case reflect.Float64:
		v.SetFloat(v.Float() + 7)
	case reflect.Bool:
		v.SetBool(!v.Bool())
	}
}

func TestInflightReadsShareNothingWithTheRun(t *testing.T) {
	c := unitRun(2, true)
	c.live.usage = contract.Usage{"in": {Value: 3}}
	for i := 1; i <= 40; i++ {
		at := beginAttempt(c, i, "a"+strconv.Itoa(i), "up", "m")
		if i == 1 || i == 40 || i%2 == 1 {
			endAttempt(at, failedVerdict(contract.Transient), time.Duration(i)*time.Millisecond)
		} else {
			endAttempt(at, attemptStoppedVerdict(contract.StopWatchdog, contract.Transient), 0)
		}
		at.noteTrigger()
		c.trace.last.Marks = []contract.FailureMark{contract.MarkPushback}
		c.trace.last.Cooled = &contract.Cooldown{Scope: contract.CooldownAccount, Until: time.Now()}
		c.trace.last.Usage = contract.Usage{"out": {Value: float64(i)}}
		c.recordWaitFor(contract.WaitAdmission, "w"+strconv.Itoa(i), i, time.Now(), time.Duration(i)*time.Second)
		c.addSkip(contract.SkipRecord{Account: "s" + strconv.Itoa(i), Cause: "c"}, 1)
	}
	c.live.last.marks = []contract.FailureMark{contract.MarkPushback, contract.MarkUnreached}
	c.enterWait(contract.WaitRound, "a40", time.Now(), time.Now().Add(time.Second))
	want, err := json.Marshal(c.adminDetail())
	if err != nil {
		t.Fatal(err)
	}
	read := c.adminDetail()
	if read.Summaries == nil || len(read.Summaries.Waits.Overflow.Stages) == 0 || len(read.Summaries.Attempts.Triggers) == 0 || len(read.Summaries.Attempts.Watchdog) == 0 || len(read.Summaries.Attempts.Slowest) == 0 || len(read.Call.LastFailure.Marks) != 2 || len(read.Attempts) != 2 || read.Call.LastFailure == nil || read.Call.LastFailure.Marks == nil || read.Attempts[0].Cooled == nil || read.Attempts[0].FirstEvent == nil {
		t.Fatalf("the fixture is too thin: %+v", read)
	}
	tamper(reflect.ValueOf(&read))
	again, err := json.Marshal(c.adminDetail())
	if err != nil || string(again) != string(want) {
		t.Fatalf("a read result shares storage with the run:\n%s\n%s", want, again)
	}
	call := c.adminCall()
	tamper(reflect.ValueOf(&call))
	if after, _ := json.Marshal(c.adminDetail()); string(after) != string(want) {
		t.Fatal("a call read shares storage with the run")
	}
}

func TestCallEndRecordDoesNotDisturbTheLiveTrace(t *testing.T) {
	c := unitRun(8, true)
	at := beginAttempt(c, 1, "a1", "up", "m")
	endAttempt(at, okVerdict(), 0)
	before := c.trace.last.Next
	rec := c.callEndRecord(contract.Outcome{Kind: contract.OutcomeSuccess}, time.Now(), 1, nil, "", false)
	if got := rec.Call.Attempts[len(rec.Call.Attempts)-1].Next; got != contract.NextAnswered {
		t.Fatalf("the record says %q", got)
	}
	if c.trace.last.Next != before {
		t.Fatalf("the live attempt changed from %q to %q", before, c.trace.last.Next)
	}
	rec.Call.Attempts[0].Marks = append(rec.Call.Attempts[0].Marks, contract.MarkPushback)
	rec.Call.Attempts[0].Account = "changed"
	d := c.adminDetail()
	if d.Attempts[0].Account != "a1" || len(d.Attempts[0].Marks) != 0 || d.Attempts[0].Next != nil {
		t.Fatalf("%+v", d.Attempts[0])
	}
}

func TestAdminMeasuresAreCopiedAndIsolatedFromPanics(t *testing.T) {
	f := newFx(t, func(f *fx) {
		f.kind.measures = []contract.Measure{{Name: "in", Unit: contract.UnitCount}, {Name: "out", Unit: contract.UnitCount}}
	})
	out := f.eng.AdminMeasures()
	if len(out) != 1 || out[0].CallKind != kindName || len(out[0].Measures) != 2 {
		t.Fatalf("%+v", out)
	}
	out[0].Measures[0].Name = "changed"
	if again := f.eng.AdminMeasures(); again[0].Measures[0].Name != "in" {
		t.Fatalf("%+v", again)
	}
	f.panicAt("kind.Measures")
	left := f.eng.AdminMeasures()
	if left == nil || len(left) != 0 {
		t.Fatalf("%#v", left)
	}
	var panics uint64
	for key, n := range f.g.Counts() {
		if key.Slot == hook.SlotKind && key.Event == hook.EventPanic {
			panics += n
		}
	}
	if panics != 1 {
		t.Fatalf("the kind panic was counted %d times: %v", panics, f.g.Counts())
	}
}

func TestHostEvidenceSumsObserverDrops(t *testing.T) {
	f := newFx(t)
	if got := f.eng.HostEvidence(); got != (ledgerapi.HostEvidence{}) {
		t.Fatalf("%+v", got)
	}
	f.g.Add(hook.Key{Slot: hook.SlotObserver, PluginID: "p1", Event: hook.EventRecordDropped}, 2)
	f.g.Add(hook.Key{Slot: hook.SlotObserver, PluginID: "p2", Event: hook.EventRecordDropped}, 3)
	f.g.Add(hook.Key{Slot: hook.SlotObserver, PluginID: "p1", Event: hook.EventRecordStopDropped}, 4)
	f.g.Add(hook.Key{Slot: hook.SlotIngress, PluginID: "p1", Event: hook.EventRecordDropped}, 100)
	want := ledgerapi.HostEvidence{ObserverRecordsDropped: true, RecordDropped: 5, RecordStopDropped: 4}
	if got := f.eng.HostEvidence(); got != want {
		t.Fatalf("%+v want %+v", got, want)
	}
	if !f.eng.ProcessStart().Equal(f.eng.processStart) || f.eng.ProcessStart().IsZero() {
		t.Fatalf("%v", f.eng.ProcessStart())
	}
}

func TestInflightReadsRaceWithRunningCalls(t *testing.T) {
	f := newFx(t, noRetries)
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 2 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, err := f.eng.AdminCallDetails(t.Context(), time.Now()); err != nil {
					t.Error(err)
					return
				}
				if _, err := f.eng.AdminCalls(t.Context(), time.Now()); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	var calls sync.WaitGroup
	for range 20 {
		f.callFor(&calls, "m")
	}
	calls.Wait()
	close(stop)
	readers.Wait()
	if n := flightSize(f.eng); n != 0 {
		t.Fatalf("%d calls left", n)
	}

	c := unitRun(4, true)
	var wg sync.WaitGroup
	end := make(chan struct{})
	wg.Go(func() {
		defer close(end)
		for i := 1; i <= 200; i++ {
			c.seq = i
			at := &attempt{c: c, acct: contract.UpstreamAccount{ID: "a" + strconv.Itoa(i%3)}, up: hook.Part[contract.Upstream]{PluginID: "up"}}
			at.candidateModel, at.model = "m", "m"
			at.begin(false)
			c.enterWait(contract.WaitRound, "a", time.Now(), time.Now())
			endAttempt(at, failedVerdict(contract.Transient), time.Millisecond)
			c.recordWaitFor(contract.WaitRound, "a", i, time.Now(), time.Millisecond)
			c.addSkip(contract.SkipRecord{Account: "s"}, 1)
			c.setKind("k")
			c.setDeadline(time.Second, contract.DeadlineFromHeader)
			c.setProtocol("p")
			c.setSession("s")
			c.setModel("m", false)
			c.setPolicy("pol", contract.PolicyFromHeader)
			c.recordStop(contract.CallStopFinalFailure)
			c.setUnsupportedMessage("u")
			c.useUnsupportedMessage()
			c.setLastFailureMessage("l")
			c.releaseRecord()
			at.markSent()
			at.setCooled(&contract.Cooldown{Scope: contract.CooldownAccount})
			at.setBreaker(contract.TransitionBreakerOpened)
			at.addReask()
			at.noteTrigger()
			c.noteKeepalive()
			c.noteRoundNext()
			c.recordWaitFor(contract.WaitContinuation, "a", i, time.Now(), time.Millisecond)
			c.clearContinuationSeq()
			c.authRecord(&contract.Caller{Tags: map[string]string{contract.TagProject: "p"}}, hook.Verdict{KeyID: "k", DeclaredProject: "d"})
			c.noteSafetyMessage(i%2 == 0)
			c.setTraceMessage("m")
			if c.beginSubAttempt() {
				c.endSubAttempt()
			}
			at.recordVerdict(okVerdict())
		}
	})
	wg.Go(func() {
		for {
			select {
			case <-end:
				return
			default:
				c.adminDetail()
				c.adminCall()
				c.callEndRecord(contract.Outcome{Kind: contract.OutcomeSuccess}, time.Now(), 1, nil, "", false)
			}
		}
	})
	wg.Wait()
}
