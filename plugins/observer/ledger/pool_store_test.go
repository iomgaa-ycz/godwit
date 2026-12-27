package ledger

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func poolStoreRecords(now time.Time) []contract.Record {
	proc := now.Add(-time.Hour)
	call := recordAt("c1", now.Add(-5*time.Minute))
	call.ProcessStart = proc
	call.Call.Start = now.Add(-25 * time.Minute)
	call.Call.Attempts = []contract.AttemptRecord{{Seq: 1, Account: "a1", Model: "m1", Start: now.Add(-20 * time.Minute), End: contract.AttemptSuccess, FirstEvent: time.Second}}
	return []contract.Record{
		processAt(proc, proc, contract.ProcessStarted),
		{Kind: contract.RecordAccountChange, At: now.Add(-30 * time.Minute), AccountID: "a1", ProcessStart: proc, AccountChange: &contract.AccountChange{Transition: contract.TransitionCooldown, Order: 1, Reason: "quota", Until: now.Add(-10 * time.Minute)}},
		call,
	}
}

func poolStoreContext(now time.Time) ledgerapi.QueryContext {
	cfg := ledgerapi.DefaultEventConfig()
	return ledgerapi.QueryContext{Now: now, Inflight: &ledgerapi.InflightSnapshot{}, EventConfig: &cfg, ProcessStart: now.Add(-time.Hour)}
}

func TestPoolQueryThroughTheStoreSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir, 1000)
	now := time.Now().Truncate(time.Second)
	if _, err := s.Query(t.Context(), poolStoreContext(now), ledgerapi.Request{Kind: ledgerapi.KindPoolEvents}); !errors.Is(err, ledgerapi.ErrNotReady) {
		t.Fatalf("before the index is ready: %v", err)
	}
	for _, r := range poolStoreRecords(now) {
		s.ObserveRecord(t.Context(), r)
	}
	ready(t, s)
	first, err := s.Query(t.Context(), poolStoreContext(now), ledgerapi.Request{Kind: ledgerapi.KindPoolEvents})
	if err != nil || len(first.PoolEvents) != 1 || first.PoolEvents[0].AffectedCalls != 1 || first.Partial {
		t.Fatalf("online: %v %+v", err, first)
	}
	detail, err := s.Query(t.Context(), poolStoreContext(now), ledgerapi.Request{Kind: ledgerapi.KindEventImpact, Event: &ledgerapi.EventQuery{ID: first.PoolEvents[0].ID}})
	if err != nil || detail.EventImpact == nil || detail.EventImpact.Finished["waited"] != 1 {
		t.Fatalf("detail: %v %+v", err, detail.EventImpact)
	}
	if _, err := s.Query(t.Context(), poolStoreContext(now), ledgerapi.Request{Kind: ledgerapi.KindPoolEvents, Event: &ledgerapi.EventQuery{Kinds: []string{"x"}}}); !errors.Is(err, ledgerapi.ErrBadKind) {
		t.Fatalf("bad kind: %v", err)
	}
	if _, err := s.Query(t.Context(), ledgerapi.QueryContext{}, ledgerapi.Request{Kind: ledgerapi.KindPoolEvents}); err == nil {
		t.Fatal("a query without an event configuration must fail")
	}
	release(s)
	again := newStore(t, dir, 1000)
	ready(t, again)
	replayed, err := again.Query(t.Context(), poolStoreContext(now), ledgerapi.Request{Kind: ledgerapi.KindPoolEvents})
	if err != nil || len(replayed.PoolEvents) != 1 || replayed.PoolEvents[0].ID != first.PoolEvents[0].ID || replayed.PoolEvents[0].AffectedCalls != 1 {
		t.Fatalf("replayed: %v %+v", err, replayed.PoolEvents)
	}
}

func TestPoolQueryLeavesTheOtherKindsUntouched(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	now := time.Now().Truncate(time.Second)
	for _, r := range poolStoreRecords(now) {
		s.ObserveRecord(t.Context(), r)
	}
	ready(t, s)
	for _, req := range []ledgerapi.Request{{Kind: "calls"}, {Kind: "stats", Dimension: "project"}, {Kind: "events"}, {Kind: "status"}, {Kind: "call", CallID: "c1"}} {
		for _, qctx := range []ledgerapi.QueryContext{{}, poolStoreContext(now)} {
			out, err := s.Query(t.Context(), qctx, req)
			if err != nil {
				t.Fatalf("%s: %v", req.Kind, err)
			}
			if out.PoolEvents != nil || out.EventImpact != nil || out.CallEvents != nil || out.Partial || out.Clipped {
				t.Fatalf("%s carries event fields: %+v", req.Kind, out)
			}
		}
	}
}

func TestPoolQueriesWaitAtTheBarrierWithoutASlot(t *testing.T) {
	s := newStore(t, t.TempDir(), 1000)
	now := time.Now().Truncate(time.Second)
	for _, r := range poolStoreRecords(now) {
		s.ObserveRecord(t.Context(), r)
	}
	ready(t, s)
	s.gate = make(chan struct{}, 1)
	for _, q := range []ledgerapi.Request{{Kind: ledgerapi.KindPoolEvents}, {Kind: "calls", WithEvents: true, Limit: 100}} {
		func() {
			hold := make(chan struct{})
			release := sync.OnceFunc(func() { close(hold) })
			defer release()
			s.pipe.qmu.Lock()
			s.pipe.gate = func() { <-hold }
			s.pipe.qmu.Unlock()
			s.ObserveRecord(t.Context(), recordAt("late-"+q.Kind, now.Add(time.Minute)))
			done := make(chan error, 1)
			go func() {
				_, err := s.Query(t.Context(), poolStoreContext(now), q)
				done <- err
			}()
			for waiting, _ := s.waiterCounts(); waiting == 0; waiting, _ = s.waiterCounts() {
				time.Sleep(time.Millisecond)
			}
			leave, ok := s.spare()
			if !ok {
				t.Errorf("%s: the only slot is taken while the query waits at the barrier", q.Kind)
				release()
				if err := <-done; err != nil {
					t.Errorf("%s: %v", q.Kind, err)
				}
				return
			}
			release()
			select {
			case err := <-done:
				leave()
				t.Errorf("%s: finished past the barrier without a slot: %v", q.Kind, err)
				return
			case <-time.After(200 * time.Millisecond):
			}
			leave()
			if err := <-done; err != nil {
				t.Errorf("%s: %v", q.Kind, err)
			}
		}()
	}
}

func TestPoolProcessStartKeepsTheZeroInstantAndTheUnixEpochApart(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	epoch, low := time.Unix(0, 0), time.Unix(0, math.MinInt64+1)
	for _, c := range []struct {
		name                 string
		event, call, current time.Time
		key                  time.Time
		member, zeroFirst    bool
	}{
		{"same epoch process", epoch, epoch, epoch, epoch, true, false},
		{"zero instant against the epoch", epoch, time.Time{}, epoch, time.Time{}, false, false},
		{"zero instant first in the same block", epoch, epoch, epoch, epoch, true, true},
		{"before 1677 reads as the lower end", time.Date(1600, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(1650, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(1600, 1, 1, 0, 0, 0, 0, time.UTC), low, true, false},
	} {
		s := newStore(t, t.TempDir(), 1000)
		records := []contract.Record{
			processAt(now.Add(-2*time.Hour), c.event, contract.ProcessStarted),
			{Kind: contract.RecordAccountChange, At: now.Add(-30 * time.Minute), AccountID: "a1", ProcessStart: c.event, AccountChange: &contract.AccountChange{Transition: contract.TransitionCooldown, Order: 1, Reason: "quota", Until: now.Add(-10 * time.Minute)}},
		}
		for _, id := range []string{"c0", "c1"} {
			call := recordAt(id, now.Add(-5*time.Minute))
			call.ProcessStart = c.call
			if id == "c0" {
				call.ProcessStart = time.Time{}
			}
			call.Call.Start = now.Add(-25 * time.Minute)
			call.Call.Attempts = []contract.AttemptRecord{{Seq: 1, Account: "a1", Model: "m1", Start: now.Add(-20 * time.Minute), End: contract.AttemptSuccess, FirstEvent: time.Second}}
			if id == "c1" || c.zeroFirst {
				records = append(records, call)
			}
		}
		for _, r := range records {
			s.ObserveRecord(t.Context(), r)
		}
		ready(t, s)
		qctx := poolStoreContext(now)
		qctx.ProcessStart = c.current
		res, err := s.Query(t.Context(), qctx, ledgerapi.Request{Kind: "calls", WithEvents: true, Limit: 10})
		i := slices.IndexFunc(res.CallEvents, func(e ledgerapi.CallEvents) bool { return e.Key.CallID == "c1" })
		if err != nil || i < 0 {
			t.Fatalf("%s: %v, %d rows", c.name, err, len(res.CallEvents))
		}
		if got := res.CallEvents[i]; !got.Key.ProcessStart.Equal(c.key) || got.Key.ProcessStart.IsZero() != c.key.IsZero() || (len(got.Events) == 1) != c.member {
			t.Errorf("%s: key %v with %d events", c.name, got.Key.ProcessStart, len(got.Events))
		}
		evs, err := s.Query(t.Context(), qctx, ledgerapi.Request{Kind: ledgerapi.KindPoolEvents})
		if err != nil || len(evs.PoolEvents) != 1 {
			t.Fatalf("%s: %v, %d events", c.name, err, len(evs.PoolEvents))
		}
		start, process := now.Add(-30*time.Minute).UTC(), c.event.UTC()
		if c.event.Before(low) {
			process = low.UTC()
		}
		const layout = "2006-01-02T15:04:05.000000000Z"
		sum := sha256.Sum256(fmt.Appendf(nil, "%s|%s|a1|%s|%s||", ledgerapi.PoolEventQuota, ledgerapi.ChannelCooldown, start.Format(layout), process.Format(layout)))
		if want := fmt.Sprintf("ev-%s-%013d-%s", ledgerapi.PoolEventQuota, start.UnixMilli(), hex.EncodeToString(sum[:16])); evs.PoolEvents[0].ID != want {
			t.Errorf("%s: event %s, want %s", c.name, evs.PoolEvents[0].ID, want)
		}
		release(s)
	}
}

func TestPoolChangeOnAProcessRecordKeepsItsOrder(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	proc := now.Add(-3 * time.Hour)
	s := newStore(t, t.TempDir(), 1000)
	for _, r := range []contract.Record{
		processAt(now.Add(-2*time.Hour), proc, contract.ProcessStarted),
		{Kind: contract.RecordAccountChange, At: now.Add(-time.Hour), AccountID: "a1", ProcessStart: proc, AccountChange: &contract.AccountChange{Transition: contract.TransitionCooldown, Order: 1, Reason: "quota", Until: now.Add(30 * time.Minute)}},
		{Kind: contract.RecordProcess, At: now.Add(-40 * time.Minute), AccountID: "a1", ProcessStart: proc, Process: &contract.ProcessRecord{Phase: "odd"}, AccountChange: &contract.AccountChange{Transition: contract.TransitionCooldownCleared, Order: 2}},
	} {
		s.ObserveRecord(t.Context(), r)
	}
	ready(t, s)
	qctx := poolStoreContext(now)
	qctx.ProcessStart = proc
	out, err := s.Query(t.Context(), qctx, ledgerapi.Request{Kind: ledgerapi.KindPoolEvents})
	if err != nil || len(out.PoolEvents) != 1 || out.PoolEvents[0].Recovery != "over" {
		t.Fatalf("%v %+v", err, out.PoolEvents)
	}
}
