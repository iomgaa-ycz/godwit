package contract_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const streamBody = `{"model":"m","stream":true,"prompt":"p"}`

func TestStreamWriterClosedOnceOnSuccess(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	in := &countingIngress{StreamIngress: &streamIngress{kind: "fake-stream-kind"}}
	k.in = in
	out := k.serve(t, post(t, streamBody, "caller-key"))
	if out.outcome.Kind != contract.OutcomeSuccess || k.writeFailures != 0 {
		t.Fatalf("outcome %+v, writeFailures %d; want success, 0", out.outcome, k.writeFailures)
	}
	want := []string{"OpenStream", "Event", "Event", "Event", "Event", "Event", "Event", "Close"}
	if !slices.Equal(in.calls, want) {
		t.Errorf("calls to the writer %v, want %v", in.calls, want)
	}
	in.wantClosedOnce(t)
	if in.ends != 1 {
		t.Errorf("the writer was given %d end events, want 1", in.ends)
	}
}

func TestStreamWriterClosedOnceAfterAnInStreamError(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	in := &countingIngress{StreamIngress: &streamIngress{kind: "fake-stream-kind"}}
	k.in = in
	k.up = &streamUpstream{reply: func(int) string { return "not json" }}
	out := k.serve(t, post(t, `{"model":"m","stream":true,"prompt":"p","structured":true}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeResultInvalid {
		t.Fatalf("outcome %+v, want result_invalid", out.outcome)
	}
	in.wantClosedOnce(t)
	n := len(in.calls)
	if n < 3 || in.calls[n-2] != "Fail" || slices.Contains(in.calls[:n-2], "Fail") {
		t.Errorf("calls to the writer %v, want exactly one Fail, the one just before Close", in.calls)
	}
	if in.ends != 0 {
		t.Errorf("the writer was given %d end events, want none: the answer failed completion", in.ends)
	}
}

func TestNoWriterIsOpenedWhenTheUpstreamFailsFirst(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	in := &countingIngress{StreamIngress: &streamIngress{kind: "fake-stream-kind"}}
	k.in = in
	k.up = &failsWith{err: &contract.Failure{Category: contract.RequestRejected, Status: http.StatusBadRequest, Message: "bad"}}
	out := k.serve(t, post(t, streamBody, "caller-key"))
	if out.outcome.Kind != contract.OutcomeRequestRejected || out.w.Code != http.StatusBadRequest {
		t.Fatalf("outcome %+v, code %d; want request_rejected, 400", out.outcome, out.w.Code)
	}
	if in.opens != 0 || in.closes != 0 || len(in.calls) != 0 {
		t.Errorf("the writer was opened %d times and closed %d, calls %v; want none of it", in.opens, in.closes, in.calls)
	}
}

type failingOpen struct {
	contract.StreamIngress
	err error
}

func (in failingOpen) OpenStream(context.Context, http.ResponseWriter, *contract.Call) (contract.StreamWriter, error) {
	return nil, in.err
}

func TestOpenStreamFailureLeavesNoWriterToClose(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	k.in = failingOpen{StreamIngress: &streamIngress{kind: "fake-stream-kind"}, err: errors.New("cannot write the head")}
	out := k.serve(t, post(t, streamBody, "caller-key"))
	if out.outcome.Kind != contract.OutcomeInternal || k.writeFailures != 1 {
		t.Errorf("outcome %+v, writeFailures %d; want internal_error, 1", out.outcome, k.writeFailures)
	}
	if out.w.Body.Len() != 0 {
		t.Errorf("something was written after the head failed: %q", out.w.Body)
	}
	wantClosedBy(t, k.meter.(*ledgerMeter), "call-1", false)
}

func TestIngressWithoutStreamingIsNotAStreamIngress(t *testing.T) {
	t.Parallel()
	if _, ok := any(&streamIngress{}).(contract.StreamIngress); !ok {
		t.Error("the streaming ingress does not implement StreamIngress")
	}
	if _, ok := any(&shortIngress{}).(contract.StreamIngress); ok {
		t.Error("the non-streaming ingress implements StreamIngress")
	}
}

type plainIngress struct{ contract.Ingress }

func TestStreamingRequestForAnIngressThatCannotStreamIsRefused(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	k.in = plainIngress{&streamIngress{kind: "fake-stream-kind"}}
	up := &captureUpstream{}
	k.up = up
	out := k.serve(t, post(t, streamBody, "caller-key"))
	if out.outcome.Kind != contract.OutcomeRefused || out.w.Code != http.StatusBadRequest {
		t.Fatalf("outcome %+v, code %d; want refused, 400", out.outcome, out.w.Code)
	}
	if k.refusalFallbacks != 0 {
		t.Errorf("refusalFallbacks = %d, want 0: the refusal gave its 400 itself", k.refusalFallbacks)
	}
	if len(up.tries) != 0 {
		t.Errorf("the upstream was sent %d attempts, want none", len(up.tries))
	}
	if m := k.meter.(*ledgerMeter); len(m.reserved) != 0 {
		t.Error("a refused call reserved")
	}

	plain := streamKernel()
	plain.in = plainIngress{&streamIngress{kind: "fake-stream-kind"}}
	got := plain.serve(t, post(t, `{"model":"m","prompt":"p"}`, "caller-key"))
	if got.outcome.Kind != contract.OutcomeSuccess {
		t.Errorf("a request that does not stream, through the same ingress: outcome %+v", got.outcome)
	}
}

func TestStreamWriterEventForms(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	sw, err := (&streamIngress{}).OpenStream(t.Context(), rec, &contract.Call{})
	if err != nil {
		t.Fatal(err)
	}
	defer sw.Close()
	for _, ev := range []contract.Event{
		{Class: contract.EventContent, Protocol: streamProto, Raw: []byte(`{"n":1}`)},
		{Class: contract.EventContent, Protocol: streamProto},
		{Class: contract.EventContent, Payload: streamDelta{Type: "text", Text: "x"}},
	} {
		if err := sw.Event(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	want := "data: {\"n\":1}\n\n" + "data: {\"type\":\"text\",\"text\":\"x\"}\n\n"
	if got := rec.Body.String(); got != want {
		t.Errorf("written %q, want %q", got, want)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("the head's content type is %q", ct)
	}

	before := rec.Body.Len()
	err = sw.Event(t.Context(), contract.Event{Class: contract.EventContent, Protocol: "fake-other", Raw: []byte(`{"n":2}`)})
	var ie *contract.InternalError
	if !errors.As(err, &ie) {
		t.Errorf("Event of another protocol = %v, want an *InternalError", err)
	}
	if rec.Body.Len() != before {
		t.Errorf("something was written for an event of another protocol: %q", rec.Body.String()[before:])
	}
}
