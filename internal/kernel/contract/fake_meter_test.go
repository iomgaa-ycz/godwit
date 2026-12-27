package contract_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func closedBy(m *ledgerMeter, id string) (settled, refunded bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, settled = m.settled[id]
	return settled, m.refunded[id] > 0
}

func wantClosedBy(t *testing.T, m *ledgerMeter, id string, wantSettle bool) {
	t.Helper()
	settled, refunded := closedBy(m, id)
	switch {
	case settled && refunded:
		t.Errorf("call %s was both settled and refunded", id)
	case !settled && !refunded:
		t.Errorf("call %s was neither settled nor refunded", id)
	case settled != wantSettle:
		t.Errorf("call %s settled=%v refunded=%v, want settled=%v", id, settled, refunded, wantSettle)
	}
}

type failsWith struct {
	shortUpstream
	err error
}

func (u *failsWith) Send(_ context.Context, _ *contract.Call, _ *contract.Attempt, _ contract.UpstreamAccount) (contract.Reply, error) {
	return contract.Reply{}, u.err
}

type panicStream struct{ *sliceStream }

func (s panicStream) Next() (contract.Event, error) {
	if len(s.events) == 0 {
		panic("adapter bug in the read loop")
	}
	return s.sliceStream.Next()
}

type panicUpstream struct {
	streamUpstream
	events []contract.Event
}

func (u *panicUpstream) Send(_ context.Context, _ *contract.Call, _ *contract.Attempt, _ contract.UpstreamAccount) (contract.Reply, error) {
	return contract.Reply{Stream: panicStream{&sliceStream{events: u.events}}}, nil
}

func contentWithUsage(text string, u contract.Usage) contract.Event {
	ev := textEvent(text)
	ev.Usage = u
	return ev
}

func TestSettleOrRefundFollowsUsage(t *testing.T) {
	t.Parallel()
	badFailure := &contract.Failure{Category: contract.RequestRejected, Pushback: true, Usage: usage(9)}
	for _, tc := range []struct {
		name       string
		run        func(t *testing.T) (*miniKernel, served)
		wantKind   contract.OutcomeKind
		wantUsage  contract.Usage
		wantSettle bool
	}{
		{
			name: "success with usage",
			run: func(t *testing.T) (*miniKernel, served) {
				return serveStream(t, []contract.Event{textEvent("hi"), usageEvent(outUsage(5)), endEvent("stop")})
			},
			wantKind: contract.OutcomeSuccess, wantUsage: outUsage(5), wantSettle: true,
		},
		{
			name: "internal error after the upstream answered",
			run: func(t *testing.T) (*miniKernel, served) {
				return serveStream(t, []contract.Event{
					textEvent("hi"), usageEvent(outUsage(5)), contentWithUsage("more", outUsage(1)),
				})
			},
			wantKind: contract.OutcomeInternal, wantUsage: outUsage(5), wantSettle: true,
		},
		{
			name: "stream cut after usage",
			run: func(t *testing.T) (*miniKernel, served) {
				return serveStream(t, []contract.Event{
					textEvent("hi"), usageEvent(outUsage(5)),
					errorEvent(&contract.Failure{Category: contract.Transient, Message: "cut"}),
				})
			},
			wantKind: contract.OutcomeExhausted, wantUsage: outUsage(5), wantSettle: true,
		},
		{
			name: "stream cut with nothing counted",
			run: func(t *testing.T) (*miniKernel, served) {
				return serveStream(t, []contract.Event{
					headEvent(nil), errorEvent(&contract.Failure{Category: contract.Transient, Message: "cut"}),
				})
			},
			wantKind: contract.OutcomeExhausted, wantSettle: false,
		},
		{
			name: "non-streamed transient failure with no usage",
			run: func(t *testing.T) (*miniKernel, served) {
				k := shortKernel(http.StatusInternalServerError)
				return k, k.serve(t, post(t, `{"model":"one"}`, "caller-key"))
			},
			wantKind: contract.OutcomeExhausted, wantSettle: false,
		},
		{
			name: "non-streamed request rejected with usage",
			run: func(t *testing.T) (*miniKernel, served) {
				k := shortKernel(http.StatusBadRequest)
				return k, k.serve(t, post(t, `{"model":"one"}`, "caller-key"))
			},
			wantKind: contract.OutcomeRequestRejected, wantUsage: usage(9), wantSettle: true,
		},
		{
			name: "internal error from an invalid failure with usage",
			run: func(t *testing.T) (*miniKernel, served) {
				k := shortKernel(http.StatusOK)
				k.up = &failsWith{err: badFailure}
				return k, k.serve(t, post(t, `{"model":"one"}`, "caller-key"))
			},
			wantKind: contract.OutcomeInternal, wantUsage: usage(9), wantSettle: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k, out := tc.run(t)
			if out.outcome.Kind != tc.wantKind {
				t.Fatalf("outcome %+v, want %s; body %s", out.outcome, tc.wantKind, out.w.Body)
			}
			m := k.meter.(*ledgerMeter)
			if got := m.recorded["call-1/1"]; !maps.Equal(got, tc.wantUsage) {
				t.Errorf("recorded %v, want %v", got, tc.wantUsage)
			}
			wantClosedBy(t, m, "call-1", tc.wantSettle)
		})
	}
}

func TestAdapterPanicAfterUsageIsRecordedAndSettled(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	k.up = &panicUpstream{events: []contract.Event{textEvent("hi"), usageEvent(outUsage(5))}}
	out := k.serve(t, post(t, `{"model":"m","stream":true,"prompt":"p"}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeInternal || out.w.Code != http.StatusOK {
		t.Fatalf("outcome %+v, code %d; body %s", out.outcome, out.w.Code, out.w.Body)
	}
	m := k.meter.(*ledgerMeter)
	if got := m.recorded["call-1/1"]; !maps.Equal(got, outUsage(5)) {
		t.Errorf("recorded %v, want %v", got, outUsage(5))
	}
	wantClosedBy(t, m, "call-1", true)
}

func TestLedgerSettleAndRefundAreExclusiveAndIdempotent(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	call := &contract.Call{ID: "c1", Caller: labCaller, Estimate: usage(10)}
	fresh := func(t *testing.T) *ledgerMeter {
		t.Helper()
		m := newLedger()
		if err := m.Reserve(ctx, call); err != nil {
			t.Fatal(err)
		}
		return m
	}

	t.Run("settle then refund", func(t *testing.T) {
		t.Parallel()
		m := fresh(t)
		if err := m.Settle(ctx, call, contract.Settlement{Outcome: contract.OutcomeSuccess}); err != nil {
			t.Fatal(err)
		}
		if err := m.Refund(ctx, call); err == nil {
			t.Error("a refund after a settlement returned no error")
		}
		wantClosedBy(t, m, "c1", true)
	})
	t.Run("refund then settle", func(t *testing.T) {
		t.Parallel()
		m := fresh(t)
		if err := m.Refund(ctx, call); err != nil {
			t.Fatal(err)
		}
		if err := m.Settle(ctx, call, contract.Settlement{Outcome: contract.OutcomeSuccess}); err == nil {
			t.Error("a settlement after a refund returned no error")
		}
		wantClosedBy(t, m, "c1", false)
	})
	t.Run("settle twice", func(t *testing.T) {
		t.Parallel()
		m := fresh(t)
		for _, o := range []contract.OutcomeKind{contract.OutcomeSuccess, contract.OutcomeInternal} {
			if err := m.Settle(ctx, call, contract.Settlement{Outcome: o}); err != nil {
				t.Fatalf("Settle(%s) = %v", o, err)
			}
		}

		if got := m.settled["c1"].Outcome; got != contract.OutcomeSuccess {
			t.Errorf("settled with %s, want the first, %s", got, contract.OutcomeSuccess)
		}
	})
	t.Run("refund twice", func(t *testing.T) {
		t.Parallel()
		m := fresh(t)
		for range 2 {
			if err := m.Refund(ctx, call); err != nil {
				t.Fatal(err)
			}
		}
		if got := m.refunded["c1"]; got != 1 {
			t.Errorf("the refund took effect %d times, want 1", got)
		}
		if _, left := m.reserved["c1"]; left {
			t.Error("the refund left the reservation")
		}
	})
}

type brokenMeter struct {
	*ledgerMeter
	record, settle, refund bool
}

var errStorageDown = errors.New("meter storage down")

func (m *brokenMeter) Record(ctx context.Context, call *contract.Call, try *contract.Attempt, u contract.Usage) error {
	if m.record {
		return errStorageDown
	}
	return m.ledgerMeter.Record(ctx, call, try, u)
}

func (m *brokenMeter) Settle(ctx context.Context, call *contract.Call, s contract.Settlement) error {
	if m.settle {
		return errStorageDown
	}
	return m.ledgerMeter.Settle(ctx, call, s)
}

func (m *brokenMeter) Refund(ctx context.Context, call *contract.Call) error {
	if m.refund {
		return errStorageDown
	}
	return m.ledgerMeter.Refund(ctx, call)
}

func TestClosingActionFailuresDegrade(t *testing.T) {
	t.Parallel()
	t.Run("Record fails on a successful call", func(t *testing.T) {
		t.Parallel()
		k := streamKernel()
		m := &brokenMeter{ledgerMeter: newLedger(), record: true}
		k.meter = m
		out := k.serve(t, post(t, `{"model":"m","stream":true,"prompt":"p"}`, "caller-key"))
		if out.outcome.Kind != contract.OutcomeSuccess || k.meterFailures != 1 {
			t.Errorf("outcome %+v, meterFailures %d; want success, 1", out.outcome, k.meterFailures)
		}
		wantClosedBy(t, m.ledgerMeter, "call-1", true)
	})
	t.Run("Settle fails on a successful call", func(t *testing.T) {
		t.Parallel()
		k := streamKernel()
		k.meter = &brokenMeter{ledgerMeter: newLedger(), settle: true}
		out := k.serve(t, post(t, `{"model":"m","stream":true,"prompt":"p"}`, "caller-key"))
		if out.outcome.Kind != contract.OutcomeSuccess || k.meterFailures != 1 {
			t.Errorf("outcome %+v, meterFailures %d; want success, 1", out.outcome, k.meterFailures)
		}
	})
	t.Run("Refund fails on a call with no usage", func(t *testing.T) {
		t.Parallel()
		k := shortKernel(http.StatusInternalServerError)
		k.meter = &brokenMeter{ledgerMeter: newLedger(), refund: true}
		out := k.serve(t, post(t, `{"model":"one"}`, "caller-key"))
		if out.outcome.Kind != contract.OutcomeExhausted || k.meterFailures != 1 {
			t.Errorf("outcome %+v, meterFailures %d; want exhausted, 1", out.outcome, k.meterFailures)
		}
	})
}

type probingMeter struct {
	*ledgerMeter
	record, settle probe
}

type probe struct {
	called, canceled, hasDeadline bool
}

func probeOf(ctx context.Context) probe {
	_, ok := ctx.Deadline()
	return probe{called: true, canceled: ctx.Err() != nil, hasDeadline: ok}
}

func (m *probingMeter) Record(ctx context.Context, call *contract.Call, try *contract.Attempt, u contract.Usage) error {
	m.record = probeOf(ctx)
	return m.ledgerMeter.Record(ctx, call, try, u)
}

func (m *probingMeter) Settle(ctx context.Context, call *contract.Call, s contract.Settlement) error {
	m.settle = probeOf(ctx)
	return m.ledgerMeter.Settle(ctx, call, s)
}

type cancelAfterSend struct {
	contract.Upstream
	cancel context.CancelFunc
}

func (u cancelAfterSend) Send(ctx context.Context, call *contract.Call, try *contract.Attempt, account contract.UpstreamAccount) (contract.Reply, error) {
	reply, err := u.Upstream.Send(ctx, call, try, account)
	u.cancel()
	if err != nil {
		return contract.Reply{}, fmt.Errorf("send: %w", err)
	}
	return reply, nil
}

func TestClosingActionsDoNotFollowTheRequestsCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	k := streamKernel()
	k.up = cancelAfterSend{Upstream: &streamUpstream{}, cancel: cancel}
	m := &probingMeter{ledgerMeter: newLedger()}
	k.meter = m
	out := k.serve(t, postCtx(ctx, t, `{"model":"m","prompt":"p"}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeCanceled {
		t.Fatalf("outcome %+v, want canceled; body %s", out.outcome, out.w.Body)
	}
	if ctx.Err() == nil {
		t.Fatal("the request's context was not cancelled")
	}
	for name, p := range map[string]probe{"Record": m.record, "Settle": m.settle} {
		if !p.called {
			t.Errorf("%s was not called", name)
			continue
		}
		if p.canceled {
			t.Errorf("%s got a context that the request's end had cancelled", name)
		}
		if !p.hasDeadline {
			t.Errorf("%s got a context without a deadline of its own", name)
		}
	}
	wantClosedBy(t, m.ledgerMeter, "call-1", true)
}
