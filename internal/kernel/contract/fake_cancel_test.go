package contract_test

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

var errConnectionReset = errors.New("write: connection reset by peer")

type breakingWriter struct {
	http.ResponseWriter
	failOn     string
	beforeFail func()
	afterWrite func(b []byte)
	broken     bool
}

func (w *breakingWriter) Write(b []byte) (int, error) {
	if !w.broken && w.failOn != "" && bytes.Contains(b, []byte(w.failOn)) {
		w.broken = true
		if w.beforeFail != nil {
			w.beforeFail()
		}
	}
	if w.broken {
		return 0, errConnectionReset
	}
	n, err := w.ResponseWriter.Write(b)
	if err != nil {
		return n, err //nolint:wrapcheck
	}
	if w.afterWrite != nil {
		w.afterWrite(b)
	}
	return n, nil
}

func wrapBy(failOn string, beforeFail func(), afterWrite func(b []byte)) func(*httptest.ResponseRecorder) http.ResponseWriter {
	return func(rec *httptest.ResponseRecorder) http.ResponseWriter {
		return &breakingWriter{ResponseWriter: rec, failOn: failOn, beforeFail: beforeFail, afterWrite: afterWrite}
	}
}

type countingIngress struct {
	contract.StreamIngress
	opens, closes, ends, results int

	calls []string
}

func (in *countingIngress) OpenStream(ctx context.Context, w http.ResponseWriter, call *contract.Call) (contract.StreamWriter, error) {
	sw, err := in.StreamIngress.OpenStream(ctx, w, call)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	in.opens++
	in.calls = append(in.calls, "OpenStream")
	return &countingWriter{StreamWriter: sw, in: in}, nil
}

func (in *countingIngress) WriteResult(ctx context.Context, w http.ResponseWriter, call *contract.Call, res *contract.Result) error {
	in.results++
	return in.StreamIngress.WriteResult(ctx, w, call, res) //nolint:wrapcheck
}

type countingWriter struct {
	contract.StreamWriter
	in *countingIngress
}

func (cw *countingWriter) Event(ctx context.Context, ev contract.Event) error {
	cw.in.calls = append(cw.in.calls, "Event")
	if ev.Class == contract.EventEnd {
		cw.in.ends++
	}
	return cw.StreamWriter.Event(ctx, ev) //nolint:wrapcheck
}

func (cw *countingWriter) KeepAlive(ctx context.Context) error {
	cw.in.calls = append(cw.in.calls, "KeepAlive")
	return cw.StreamWriter.KeepAlive(ctx) //nolint:wrapcheck
}

func (cw *countingWriter) Fail(ctx context.Context, o contract.Outcome) error {
	cw.in.calls = append(cw.in.calls, "Fail")
	return cw.StreamWriter.Fail(ctx, o) //nolint:wrapcheck
}

func (cw *countingWriter) Close() {
	cw.in.closes++
	cw.in.calls = append(cw.in.calls, "Close")
	cw.StreamWriter.Close()
}

func (in *countingIngress) wantClosedOnce(t *testing.T) {
	t.Helper()
	if in.opens != 1 || in.closes != 1 {
		t.Errorf("the ingress opened %d writers and closed %d, want 1 and 1 (calls %v)", in.opens, in.closes, in.calls)
	}
	if n := len(in.calls); n == 0 || in.calls[n-1] != "Close" {
		t.Errorf("Close was not the last call to the writer: %v", in.calls)
	}
}

const (
	usageFrame = `"type":"usage"`
	endFrame   = `"type":"stop"`
	endMarker  = "[DONE]"
	resultText = `"text":"hello"`
)

func TestCallerGoneBeforeTheEndEventIsCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	k := streamKernel()
	in := &countingIngress{StreamIngress: &streamIngress{kind: "fake-stream-kind"}}
	k.in = in
	k.up = &streamUpstream{events: []contract.Event{textEvent("hi"), usageEvent(outUsage(5)), endEvent("stop")}}
	out := k.serveVia(t, postCtx(ctx, t, `{"model":"m","stream":true,"prompt":"p"}`, "caller-key"),
		wrapBy("", nil, func(b []byte) {
			if bytes.Contains(b, []byte(usageFrame)) {
				cancel()
			}
		}))
	if out.outcome.Kind != contract.OutcomeCanceled || out.outcome.StatusCode() != 499 {
		t.Fatalf("outcome %+v, want canceled, 499; body %s", out.outcome, out.w.Body)
	}
	if in.ends != 0 {
		t.Errorf("the writer was given %d end events, want none", in.ends)
	}
	if body := out.w.Body.String(); strings.Contains(body, endFrame) || strings.Contains(body, endMarker) || strings.Contains(body, "error") {
		t.Errorf("the gone caller was written an ending: %q", body)
	}
	if k.writeFailures != 0 {
		t.Errorf("writeFailures = %d, want 0: no write failed", k.writeFailures)
	}
	m := k.meter.(*ledgerMeter)
	if got := m.recorded["call-1/1"]; !maps.Equal(got, outUsage(5)) {
		t.Errorf("recorded %v, want %v", got, outUsage(5))
	}
	wantClosedBy(t, m, "call-1", true)
	if got := m.settled["call-1"].Outcome; got != contract.OutcomeCanceled {
		t.Errorf("settled with outcome %s, want canceled", got)
	}
	in.wantClosedOnce(t)
}

func TestCallerGoneAfterTheEndMarkerIsSuccess(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	k := streamKernel()
	in := &countingIngress{StreamIngress: &streamIngress{kind: "fake-stream-kind"}}
	k.in = in
	k.up = &streamUpstream{events: []contract.Event{textEvent("hi"), usageEvent(outUsage(5)), endEvent("stop")}}
	out := k.serveVia(t, postCtx(ctx, t, `{"model":"m","stream":true,"prompt":"p"}`, "caller-key"),
		wrapBy("", nil, func(b []byte) {
			if bytes.Contains(b, []byte(endMarker)) {
				cancel()
			}
		}))
	if ctx.Err() == nil {
		t.Fatal("the caller never went away")
	}
	if out.outcome.Kind != contract.OutcomeSuccess || in.ends != 1 || k.writeFailures != 0 {
		t.Errorf("outcome %+v, end events %d, writeFailures %d; want success, 1, 0", out.outcome, in.ends, k.writeFailures)
	}
	if !strings.HasSuffix(out.w.Body.String(), "data: "+endMarker+"\n\n") {
		t.Errorf("the end marker is missing: %q", out.w.Body)
	}
	wantClosedBy(t, k.meter.(*ledgerMeter), "call-1", true)
	in.wantClosedOnce(t)
}

func TestWriteFailureOnTheEndEventWithLiveContextIsInternal(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	in := &countingIngress{StreamIngress: &streamIngress{kind: "fake-stream-kind"}}
	k.in = in
	k.up = &streamUpstream{events: []contract.Event{textEvent("hi"), usageEvent(outUsage(5)), endEvent("stop")}}
	out := k.serveVia(t, post(t, `{"model":"m","stream":true,"prompt":"p"}`, "caller-key"), wrapBy(endFrame, nil, nil))
	if out.outcome.Kind != contract.OutcomeInternal || k.writeFailures != 1 || in.ends != 1 {
		t.Fatalf("outcome %+v, writeFailures %d, end events %d; want internal, 1, 1", out.outcome, k.writeFailures, in.ends)
	}
	if body := out.w.Body.String(); strings.Contains(body, endFrame) || strings.Contains(body, "error") {
		t.Errorf("something was written after the failed write: %q", body)
	}
	m := k.meter.(*ledgerMeter)
	if got := m.recorded["call-1/1"]; !maps.Equal(got, outUsage(5)) {
		t.Errorf("recorded %v, want %v", got, outUsage(5))
	}
	wantClosedBy(t, m, "call-1", true)
	in.wantClosedOnce(t)
}

func TestWriteFailureWithTheCallerGoneIsCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	k := streamKernel()
	in := &countingIngress{StreamIngress: &streamIngress{kind: "fake-stream-kind"}}
	k.in = in
	k.up = &streamUpstream{events: []contract.Event{textEvent("hi"), usageEvent(outUsage(5)), endEvent("stop")}}
	out := k.serveVia(t, postCtx(ctx, t, `{"model":"m","stream":true,"prompt":"p"}`, "caller-key"),
		wrapBy(endFrame, cancel, nil))
	if out.outcome.Kind != contract.OutcomeCanceled || k.writeFailures != 1 {
		t.Fatalf("outcome %+v, writeFailures %d; want canceled, 1", out.outcome, k.writeFailures)
	}
	if body := out.w.Body.String(); strings.Contains(body, endFrame) || strings.Contains(body, "error") {
		t.Errorf("something was written after the failed write: %q", body)
	}
	wantClosedBy(t, k.meter.(*ledgerMeter), "call-1", true)
	in.wantClosedOnce(t)
}

func TestNonStreamedCallerGone(t *testing.T) {
	t.Parallel()
	const body = `{"model":"m","prompt":"p"}`

	t.Run("WriteResult returns nil and the caller leaves after", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		k := streamKernel()
		in := &countingIngress{StreamIngress: &streamIngress{kind: "fake-stream-kind"}}
		k.in = in
		out := k.serveVia(t, postCtx(ctx, t, body, "caller-key"), wrapBy("", nil, func([]byte) { cancel() }))
		if ctx.Err() == nil {
			t.Fatal("the caller never went away")
		}
		if out.outcome.Kind != contract.OutcomeSuccess || in.results != 1 || k.writeFailures != 0 {
			t.Errorf("outcome %+v, results %d, writeFailures %d; want success, 1, 0", out.outcome, in.results, k.writeFailures)
		}
		if !strings.Contains(out.w.Body.String(), resultText) {
			t.Errorf("the result was not written: %q", out.w.Body)
		}
	})
	t.Run("WriteResult fails with the context alive", func(t *testing.T) {
		t.Parallel()
		k := streamKernel()
		in := &countingIngress{StreamIngress: &streamIngress{kind: "fake-stream-kind"}}
		k.in = in
		out := k.serveVia(t, post(t, body, "caller-key"), wrapBy(resultText, nil, nil))
		if out.outcome.Kind != contract.OutcomeInternal || in.results != 1 || k.writeFailures != 1 {
			t.Fatalf("outcome %+v, results %d, writeFailures %d; want internal, 1, 1", out.outcome, in.results, k.writeFailures)
		}
		if out.w.Body.Len() != 0 {
			t.Errorf("something was written after the failed write: %q", out.w.Body)
		}
		wantClosedBy(t, k.meter.(*ledgerMeter), "call-1", true)
	})
	t.Run("WriteResult fails with the caller gone", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		k := streamKernel()
		out := k.serveVia(t, postCtx(ctx, t, body, "caller-key"), wrapBy(resultText, cancel, nil))
		if out.outcome.Kind != contract.OutcomeCanceled || k.writeFailures != 1 {
			t.Fatalf("outcome %+v, writeFailures %d; want canceled, 1", out.outcome, k.writeFailures)
		}
		if out.w.Body.Len() != 0 {
			t.Errorf("something was written after the failed write: %q", out.w.Body)
		}
	})
	t.Run("the caller is gone before the result is written", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		k := streamKernel()
		in := &countingIngress{StreamIngress: &streamIngress{kind: "fake-stream-kind"}}
		k.in = in
		k.up = cancelAfterSend{Upstream: &streamUpstream{}, cancel: cancel}
		out := k.serve(t, postCtx(ctx, t, body, "caller-key"))
		if out.outcome.Kind != contract.OutcomeCanceled || out.outcome.StatusCode() != 499 {
			t.Fatalf("outcome %+v, want canceled, 499", out.outcome)
		}
		if in.results != 0 || out.w.Body.Len() != 0 || k.writeFailures != 0 {
			t.Errorf("WriteResult was called %d times, body %q, writeFailures %d; want 0, empty, 0", in.results, out.w.Body, k.writeFailures)
		}
		wantClosedBy(t, k.meter.(*ledgerMeter), "call-1", true)
	})
}
