package engine

import (
	"context"
	"maps"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func onlyLiveCall(t *testing.T, f *fx, shot LiveSnapshot) LiveCall {
	t.Helper()
	calls, err := f.eng.AdminCalls(t.Context(), time.Now())
	if err != nil || len(calls) != 1 || len(shot.Calls) != 1 {
		t.Fatalf("%v: %d calls listed, %d live", err, len(calls), len(shot.Calls))
	}
	got, want := shot.Calls[0], calls[0]
	if got.ID != want.ID || got.Phase != want.Phase || got.Account != want.Account || got.Project != want.Project || got.KeyID != want.KeyID || got.Model != want.Model {
		t.Fatalf("live %+v, listed %+v", got, want)
	}
	return got
}

func TestLiveSnapshotFollowsACallThroughItsPhases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lims := admission.Limits{MaxConcurrency: 1, QueueWait: 5 * time.Second}
		f := newFx(t, limitedAccounts(lims, admission.Limits{}), withVerdict("proj", nil, nil), func(f *fx) {
			f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
				time.Sleep(time.Second)
				if try.Target.AccountID == "a1" {
					return contract.Reply{}, fail()
				}
				s := f.stream(defaultEvents()...)
				s.delays = []time.Duration{0, time.Second, 0, time.Second}
				return contract.Reply{Stream: s}, nil
			}
		})
		watch := f.eng.WatchLive()
		if empty := watch.Snapshot(); len(empty.Calls) != 0 || len(empty.Ends) != 0 {
			t.Fatalf("%+v", empty)
		}
		p, err := f.eng.admit.Admit(t.Context(), "a1", lims)
		if err != nil {
			t.Fatal(err)
		}
		f.coolUntil("a2", 100*time.Millisecond)
		done := make(chan struct{})
		go func() {
			defer close(done)
			f.serveReq(f.req(body("m", true)))
		}()
		time.Sleep(200 * time.Millisecond)
		call := onlyLiveCall(t, f, watch.Snapshot())
		if call.Phase != ledgerapi.PhaseQueued || call.Account != "a1" || call.Released || call.Failed != 0 {
			t.Fatalf("queued: %+v", call)
		}
		p.Release()
		time.Sleep(100 * time.Millisecond)
		call = onlyLiveCall(t, f, watch.Snapshot())
		if call.Phase != ledgerapi.PhaseAttempting || call.Account != "a1" || call.Project != "proj" || call.KeyID == "" || call.Model != "m" {
			t.Fatalf("first attempt: %+v", call)
		}
		time.Sleep(time.Second)
		call = onlyLiveCall(t, f, watch.Snapshot())
		if call.Phase != ledgerapi.PhaseWaiting || call.Account != "" || call.Failed != 1 || call.Switches != 0 {
			t.Fatalf("between two rounds: %+v", call)
		}
		for deadline := time.Now().Add(time.Minute); call.Account != "a2" && time.Now().Before(deadline); {
			time.Sleep(50 * time.Millisecond)
			call = onlyLiveCall(t, f, watch.Snapshot())
		}
		if call.Phase != ledgerapi.PhaseAttempting || call.Failed != 2 || call.Switches != 1 || call.Released {
			t.Fatalf("on the other account: %+v", call)
		}
		time.Sleep(2 * time.Second)
		if call = onlyLiveCall(t, f, watch.Snapshot()); !call.Released || call.Phase != ledgerapi.PhaseAttempting {
			t.Fatalf("answering: %+v", call)
		}
		<-done
		synctest.Wait()
		shot := watch.Snapshot()
		want := map[LiveRoute]LiveEnds{{Project: "proj", KeyID: call.KeyID, Model: "m", Account: "a2"}: {Ended: 1, Recovered: 1}}
		if len(shot.Calls) != 0 || !maps.Equal(shot.Ends, want) {
			t.Fatalf("%+v, want ends %+v", shot, want)
		}
		if again := watch.Snapshot(); len(again.Ends) != 0 {
			t.Fatalf("an end was handed out twice: %+v", again)
		}
	})
}

func TestLiveEndsAgreeWithTheCallEndRecords(t *testing.T) {
	failing := func(until int) func(int, string) error {
		return func(n int, _ string) error {
			if n <= until {
				return fail()
			}
			return nil
		}
	}
	for name, tc := range map[string]struct {
		mods []func(*fx)
		want LiveEnds
	}{
		"first try":     {[]func(*fx){scripted(&attemptLog{}, failing(0))}, LiveEnds{Ended: 1}},
		"recovered":     {[]func(*fx){scripted(&attemptLog{}, failing(1))}, LiveEnds{Ended: 1, Recovered: 1}},
		"not recovered": {[]func(*fx){noRetries, scripted(&attemptLog{}, failing(99))}, LiveEnds{Ended: 1, NotRecovered: 1}},
		"rejected": {[]func(*fx){scripted(&attemptLog{}, func(int, string) error {
			return &contract.Failure{Category: contract.RequestRejected, Status: 422}
		})}, LiveEnds{Ended: 1}},
		"refused": {[]func(*fx){withVerdict("proj", nil, []string{"other"})}, LiveEnds{}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, append([]func(*fx){accountsFor("a1", "a2")}, tc.mods...)...)
				watch := f.eng.WatchLive()
				defer watch.Close()
				f.serveReq(f.req(body("m", false)))
				var got LiveEnds
				for route, n := range watch.Snapshot().Ends {
					if route.Account == "" || route.Model != "m" {
						t.Fatalf("an ended call lost its route: %+v", route)
					}
					got = n
				}
				if got != tc.want {
					t.Fatalf("got %+v, want %+v", got, tc.want)
				}
				ends := recordsOf(f.records(), contract.RecordCallEnd)
				if len(ends) != 1 {
					t.Fatalf("%d call_end records", len(ends))
				}
				segment := ledgerapi.SegmentOf(ledgerapi.Summary{
					Record: ends[0], Exact: true, BlockedFailures: ends[0].Call.Stats.BlockedFailures, FailedAttempts: ends[0].Call.Stats.FailedAttempts,
				})
				if (segment == ledgerapi.SegmentRecovered) != (got.Recovered == 1) || (segment == ledgerapi.SegmentNotRecovered) != (got.NotRecovered == 1) {
					t.Fatalf("the ledger says %s, the live count %+v", segment, got)
				}
			})
		})
	}
}

func TestLiveEndsAreCountedOnlyWhileWatched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		old := f.eng.WatchLive()
		next := f.eng.WatchLive()
		old.Close()
		f.serve(false)
		if n := len(old.Snapshot().Ends); n != 0 {
			t.Fatalf("a replaced watch counted %d ends", n)
		}
		if n := len(next.Snapshot().Ends); n != 1 {
			t.Fatalf("closing the old watch stopped the new one: %d ends", n)
		}
		next.Close()
		f.serve(false)
		if n := len(next.Snapshot().Ends); n != 0 || f.eng.watch.Load() != nil {
			t.Fatalf("%d ends counted with nobody watching", n)
		}
		c := unitRun(4, false)
		if n := testing.AllocsPerRun(100, func() { c.noteEnd(contract.OutcomeSuccess) }); n != 0 {
			t.Fatalf("an unwatched end allocates %v times", n)
		}
	})
}

func TestLiveSnapshotsRaceWithRunningCalls(t *testing.T) {
	f := newFx(t, noRetries)
	watch := f.eng.WatchLive()
	stop := make(chan struct{})
	ended := 0
	var reader, calls sync.WaitGroup
	reader.Go(func() {
		for {
			for _, n := range watch.Snapshot().Ends {
				ended += n.Ended
			}
			select {
			case <-stop:
				return
			default:
			}
		}
	})
	for range 50 {
		calls.Go(func() { f.eng.ServeHTTP(httptest.NewRecorder(), f.req(body("m", true))) })
	}
	calls.Wait()
	close(stop)
	reader.Wait()
	for _, n := range watch.Snapshot().Ends {
		ended += n.Ended
	}
	if ended != 50 {
		t.Fatalf("%d of 50 ends counted", ended)
	}
}
