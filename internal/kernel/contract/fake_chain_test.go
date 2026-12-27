package contract_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const meterTimeout = 5 * time.Second

type miniKernel struct {
	in      contract.Ingress
	kind    contract.Kind
	up      contract.Upstream
	auth    contract.Auth
	tr      contract.Transform
	meter   contract.Meter
	account contract.UpstreamAccount
	obs     *recordingObserver

	meterFailures int

	refusalFallbacks int

	writeFailures int

	recorded bool

	seq int
}

type served struct {
	w       *httptest.ResponseRecorder
	outcome contract.Outcome
	quota   *contract.QuotaSignal
	events  []contract.Event
}

func classify(ctx context.Context, err error) contract.Outcome {
	var stop *contract.Stopped
	var f *contract.Failure
	var ie *contract.InternalError
	switch {
	case errors.As(err, &stop) && ctx.Err() != nil:
		switch stop.Reason {
		case contract.StopDeadline:
			return contract.Outcome{Kind: contract.OutcomeDeadline}
		case contract.StopRetryBudget:
			return contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonRetryExhausted}
		case contract.StopCallerGone:

			return contract.Outcome{Kind: contract.OutcomeCanceled}
		}

		return contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}
	case errors.As(err, &stop), errors.As(err, &ie):
		return contract.Outcome{Kind: contract.OutcomeInternal}
	case errors.As(err, &f) && f.Validate() == nil:
		switch f.Category {
		case contract.RequestRejected:
			return contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: f.Status, Message: f.Message}
		case contract.ResultInvalid:
			return contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: f.Message}
		}

		return contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources, RetryAfter: f.RetryAfter}
	case errors.As(err, &f):
		return contract.Outcome{Kind: contract.OutcomeInternal}
	}
	return contract.Outcome{Kind: contract.OutcomeExhausted, Reason: contract.ReasonNoSources}
}

func (k *miniKernel) refuse(ctx context.Context, w http.ResponseWriter, o contract.Outcome) contract.Outcome {
	if err := k.in.WriteOutcome(ctx, w, o); err != nil {
		k.writeFailures++
	}
	return o
}

func closingContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), meterTimeout)
}

func (k *miniKernel) record(ctx context.Context, call *contract.Call, try *contract.Attempt, u contract.Usage) {
	if !contract.Counted(u) {
		return
	}
	k.recorded = true
	rctx, cancel := closingContext(ctx)
	defer cancel()
	if err := k.meter.Record(rctx, call, try, u); err != nil {
		k.meterFailures++
	}
}

func (k *miniKernel) settleOrRefund(ctx context.Context, call *contract.Call, o contract.Outcome) {
	cctx, cancel := closingContext(ctx)
	defer cancel()
	var err error
	if k.recorded {
		err = k.meter.Settle(cctx, call, contract.Settlement{Outcome: o.Kind})
	} else {
		err = k.meter.Refund(cctx, call)
	}
	if err != nil {
		k.meterFailures++
	}
}

func (k *miniKernel) serve(t *testing.T, r *http.Request) served {
	t.Helper()
	return k.serveVia(t, r, nil)
}

func (k *miniKernel) serveVia(t *testing.T, r *http.Request, wrap func(*httptest.ResponseRecorder) http.ResponseWriter) served {
	t.Helper()
	ctx := r.Context()
	rec := httptest.NewRecorder()
	out := served{w: rec}
	var dst http.ResponseWriter = rec
	if wrap != nil {
		dst = wrap(rec)
	}
	k.recorded = false

	refused := func(err error) bool {
		t.Helper()
		if err == nil {
			return false
		}
		var rej *contract.Reject
		if !errors.As(err, &rej) {
			t.Fatal(err)
		}
		if rej.Validate() != nil {
			k.refusalFallbacks++
		}
		out.outcome = k.refuse(ctx, dst, rej.Outcome())
		return true
	}
	env, err := k.in.Receive(ctx, r)
	if refused(err) {
		return out
	}
	verdict, err := k.auth.Authenticate(ctx, &env)
	switch {
	case err != nil:
		t.Fatal(err)
	case verdict.Reject != nil:
		refused(verdict.Reject)
		return out
	case verdict.Caller == nil:
		refused(&contract.Reject{Status: http.StatusUnauthorized, Message: "unknown key"})
		return out
	}
	body := env.Body
	if k.tr.Request != nil {
		info := contract.RequestInfo{Kind: env.Kind, Protocol: k.in.Protocol(), Caller: *verdict.Caller}
		rewritten, err := k.tr.Request.RewriteRequest(ctx, info, body)
		if refused(err) {
			return out
		}
		body = rewritten
	}
	dec, err := k.in.Decode(ctx, &env, body)
	if refused(err) {
		return out
	}
	call := &contract.Call{
		ID: "call-1", Caller: *verdict.Caller, Kind: env.Kind, Protocol: k.in.Protocol(),
		Model: dec.Model, Stream: dec.Stream, Session: dec.Session, Controls: env.Controls,
		Body: body, IR: dec.IR,
	}

	if _, canWrite := k.in.(contract.StreamIngress); call.Stream && (!k.kind.Capabilities().Streamable || !canWrite) {
		refused(&contract.Reject{Status: http.StatusBadRequest, Message: "cannot stream"})
		return out
	}
	call.Estimate, err = k.kind.Estimate(ctx, call)
	if err == nil {
		err = contract.ValidateUsage(k.kind.Measures(), call.Estimate)
	}
	if err != nil {

		out.outcome = k.refuse(ctx, dst, contract.Outcome{Kind: contract.OutcomeInternal})
		return out
	}
	if refused(k.meter.Reserve(ctx, call)) {
		return out
	}

	end := func(o contract.Outcome) {
		out.outcome = o
		k.settleOrRefund(ctx, call, o)
	}

	var sw contract.StreamWriter

	fail := func(o contract.Outcome, streamed bool) {
		end(o)
		if o.Kind == contract.OutcomeCanceled {
			return
		}
		var err error
		if streamed {
			err = sw.Fail(ctx, o)
		} else {
			err = k.in.WriteOutcome(ctx, dst, o)
		}
		if err != nil {
			k.writeFailures++
		}
	}

	writeFailed := func() {
		k.writeFailures++
		if ctx.Err() != nil {
			end(contract.Outcome{Kind: contract.OutcomeCanceled})
			return
		}
		end(contract.Outcome{Kind: contract.OutcomeInternal})
	}

	reply, try, err := k.attempt(ctx, call, call.IR, call.Body, false)
	if err != nil {
		var f *contract.Failure
		if errors.As(err, &f) {
			out.quota = f.Quota
			if f.Usage != nil && try != nil {
				if err := contract.ValidateUsage(k.kind.Measures(), f.Usage); err != nil {
					t.Fatalf("failure usage: %v", err)
				}
				k.record(ctx, call, try, f.Usage)
			}
		}
		fail(classify(ctx, err), false)
		return out
	}

	w := dst
	done := func() {}
	if k.tr.Reply != nil {
		w, done = k.tr.Reply.WrapReply(ctx, call, w)
	}
	defer done()

	if reply.Stream != nil {
		sin, ok := k.in.(contract.StreamIngress)
		if !ok {

			if err := reply.Stream.Close(); err != nil {
				t.Error(err)
			}
			end(contract.Outcome{Kind: contract.OutcomeInternal})
			return out
		}
		var openErr error
		sw, openErr = sin.OpenStream(ctx, w, call)
		if openErr == nil {
			defer sw.Close()
		}
		var werr error
		out.events, out.quota, werr = k.stream(ctx, t, call, try, sw, openErr, reply.Stream)
		var used contract.Usage

		for _, ev := range out.events {
			if ev.Class == contract.EventMetadata || ev.Class == contract.EventUsage {
				used = contract.MergeUsage(used, ev.Usage)
			}
		}
		k.record(ctx, call, try, used)
		if werr != nil {
			writeFailed()
			return out
		}
		last := out.events[len(out.events)-1]
		err := last.Err
		if last.Class != contract.EventError {
			_, err = k.kind.Complete(ctx, call, contract.Answer{Events: out.events}, nil)
		}
		if err != nil {
			fail(classify(ctx, err), true)
			return out
		}

		if ctx.Err() != nil {
			end(contract.Outcome{Kind: contract.OutcomeCanceled})
			return out
		}
		if err := sw.Event(ctx, last); err != nil {
			writeFailed()
			return out
		}
		end(contract.Outcome{Kind: contract.OutcomeSuccess})
		return out
	}

	res := reply.Result
	out.quota = res.Quota
	if err := contract.ValidateUsage(k.kind.Measures(), res.Usage); err != nil {
		t.Fatalf("result usage: %v", err)
	}
	k.record(ctx, call, try, res.Usage)
	ans, err := k.kind.Complete(ctx, call, contract.Answer{Result: res}, subAttempter{k: k, call: call})
	if err != nil {
		fail(classify(ctx, err), false)
		return out
	}
	if ctx.Err() != nil {
		end(contract.Outcome{Kind: contract.OutcomeCanceled})
		return out
	}
	if err := k.in.WriteResult(ctx, w, call, ans.Result); err != nil {
		writeFailed()
		return out
	}
	end(contract.Outcome{Kind: contract.OutcomeSuccess})
	return out
}

func (k *miniKernel) attempt(ctx context.Context, call *contract.Call, ir any, body []byte, sub bool) (contract.Reply, *contract.Attempt, error) {
	k.seq++
	target := contract.Target{AccountID: k.account.ID, Adapter: k.account.Adapter, Model: call.Model}
	if k.tr.Try != nil {
		var err error
		if body, err = k.tr.Try.RewriteTry(ctx, call, target, body); err != nil {
			return contract.Reply{}, nil, fmt.Errorf("try rewrite: %w", err)
		}
	}
	try := &contract.Attempt{
		CallID: call.ID, Seq: k.seq, Sub: sub, Target: target,
		Request: contract.AttemptRequest{Body: body, Protocol: k.up.Protocol(), IR: ir},
	}
	reply, err := k.up.Send(ctx, call, try, k.account)
	if err != nil {
		return contract.Reply{}, try, fmt.Errorf("send: %w", err)
	}
	if (reply.Result == nil) == (reply.Stream == nil) {
		return contract.Reply{}, try, &contract.InternalError{Message: "reply has not exactly one of result and stream"}
	}
	return reply, try, nil
}

func nextEvent(s contract.EventStream) (ev contract.Event, err error) {
	defer func() {
		if r := recover(); r != nil {
			ev, err = contract.Event{}, &contract.InternalError{
				Message: "upstream adapter", Err: fmt.Errorf("panic in Next: %v", r),
			}
		}
	}()
	ev, err = s.Next()
	if err != nil {
		return ev, fmt.Errorf("read the stream: %w", err)
	}
	return ev, nil
}

func (k *miniKernel) stream(ctx context.Context, t *testing.T, call *contract.Call, try *contract.Attempt, sw contract.StreamWriter, openErr error, s contract.EventStream) ([]contract.Event, *contract.QuotaSignal, error) {
	t.Helper()
	checked := contract.CheckStream(s)
	defer func() {
		if err := checked.Close(); err != nil {
			t.Error(err)
		}
	}()
	var evs []contract.Event
	werr := openErr
	for werr == nil {
		ev, err := nextEvent(checked)
		if errors.Is(err, io.EOF) {
			break
		}
		var ie *contract.InternalError
		if errors.As(err, &ie) {
			evs = append(evs, contract.Event{Class: contract.EventError, Err: err})
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if ev.Class == contract.EventMetadata || ev.Class == contract.EventUsage {
			if err := contract.ValidateUsage(k.kind.Measures(), ev.Usage); err != nil {
				evs = append(evs, contract.Event{Class: contract.EventError, Err: &contract.InternalError{
					Message: "upstream adapter", Err: fmt.Errorf("usage on a %s event: %w", ev.Class, err),
				}})
				break
			}
		}
		if k.obs != nil {
			k.obs.ObserveEvent(ctx, call, try, ev)
		}
		evs = append(evs, ev)
		if ev.Class == contract.EventError || ev.Class == contract.EventEnd {
			break
		}
		werr = sw.Event(ctx, ev)
	}

	if err := checked.Close(); err != nil {
		t.Fatal(err)
	}
	return evs, checked.Quota(), werr
}

func (k *miniKernel) continueAttempt(ctx context.Context, call *contract.Call, forwarded []contract.Event) (contract.EventStream, contract.EventFilter, *contract.Attempt, error) {
	ck, ok := k.kind.(contract.ContinuableKind)
	if !ok {
		return nil, nil, nil, &contract.InternalError{Message: "the kind cannot continue"}
	}
	ir, filter, err := ck.Continue(ctx, call, forwarded)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("continue: %w", err)
	}
	body, err := k.in.Encode(ctx, call, ir)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("encode the continuation: %w", err)
	}
	reply, try, err := k.attempt(ctx, call, ir, body, false)
	if err != nil {
		return nil, nil, nil, err
	}
	if reply.Stream == nil {
		return nil, nil, nil, &contract.InternalError{Message: "continuation got a result"}
	}
	return reply.Stream, filter, try, nil
}

type subAttempter struct {
	k    *miniKernel
	call *contract.Call
}

func (s subAttempter) SubAttempt(ctx context.Context, ir any) (*contract.Result, error) {
	if err := ctx.Err(); err != nil {
		reason := contract.StopCallerGone
		if errors.Is(err, context.DeadlineExceeded) {
			reason = contract.StopDeadline
		}
		return nil, &contract.Stopped{Reason: reason, Err: err}
	}
	body, err := s.k.in.Encode(ctx, s.call, ir)
	if err != nil {
		return nil, fmt.Errorf("encode the sub-attempt: %w", err)
	}
	reply, try, err := s.k.attempt(ctx, s.call, ir, body, true)
	if err != nil {
		return nil, err
	}
	if reply.Result == nil {
		return nil, &contract.InternalError{Message: "sub-attempt got a stream"}
	}
	s.k.record(ctx, s.call, try, reply.Result.Usage)
	return reply.Result, nil
}
