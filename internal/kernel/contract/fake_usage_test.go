package contract_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func headEvent(u contract.Usage) contract.Event {
	ev := streamFrame(contract.EventMetadata, streamDelta{Type: "start"})
	ev.Usage = u
	return ev
}

func textEvent(text string) contract.Event {
	return streamFrame(contract.EventContent, streamDelta{Type: "text", Text: text})
}

func usageEvent(u contract.Usage) contract.Event {
	ev := streamFrame(contract.EventUsage, streamDelta{Type: "usage"})
	ev.Usage = u
	return ev
}

func endEvent(reason string) contract.Event {
	ev := streamFrame(contract.EventEnd, streamDelta{Type: "stop"})
	ev.FinishReason = reason
	return ev
}

func errorEvent(f *contract.Failure) contract.Event {
	return contract.Event{Class: contract.EventError, Err: f}
}

func serveStream(t *testing.T, events []contract.Event) (*miniKernel, served) {
	t.Helper()
	k := streamKernel()
	k.up = &streamUpstream{events: events}
	return k, k.serve(t, post(t, `{"model":"m","stream":true,"prompt":"p"}`, "caller-key"))
}

func TestStreamUsageOnHeadAndUsageEventMerged(t *testing.T) {
	t.Parallel()
	k, out := serveStream(t, []contract.Event{
		headEvent(usage(100)), textEvent("hi"), usageEvent(outUsage(7)), endEvent("stop"),
	})
	if out.outcome.Kind != contract.OutcomeSuccess {
		t.Fatalf("outcome %+v; body %s", out.outcome, out.w.Body)
	}
	want := contract.Usage{
		"input_tokens":  {Value: 100, Source: contract.SourceMeasured},
		"output_tokens": {Value: 7, Source: contract.SourceMeasured},
	}
	if got := k.meter.(*ledgerMeter).recorded["call-1/1"]; !maps.Equal(got, want) {
		t.Errorf("recorded %v, want %v", got, want)
	}
}

func TestStreamUsageBeforeErrorEventIsRecorded(t *testing.T) {
	t.Parallel()
	k, out := serveStream(t, []contract.Event{
		textEvent("hi"), usageEvent(outUsage(5)),
		errorEvent(&contract.Failure{Category: contract.Transient, Message: "cut"}),
	})
	if out.outcome.Kind != contract.OutcomeExhausted {
		t.Fatalf("outcome %+v; body %s", out.outcome, out.w.Body)
	}
	want := contract.Usage{"output_tokens": {Value: 5, Source: contract.SourceMeasured}}
	if got := k.meter.(*ledgerMeter).recorded["call-1/1"]; !maps.Equal(got, want) {
		t.Errorf("recorded %v, want %v", got, want)
	}
}

func TestStreamUndeclaredMeasureOnHeadIsInternal(t *testing.T) {
	t.Parallel()
	bad := contract.Usage{"pages": {Value: 1, Source: contract.SourceMeasured}}
	k, out := serveStream(t, []contract.Event{
		headEvent(bad), textEvent("hi"), endEvent("stop"),
	})
	if out.outcome.Kind != contract.OutcomeInternal {
		t.Fatalf("outcome %+v, want internal_error; body %s", out.outcome, out.w.Body)
	}
	if !strings.Contains(out.w.Body.String(), "internal_error") {
		t.Errorf("the caller was not told of the error: %q", out.w.Body)
	}
	if got := k.meter.(*ledgerMeter).recorded["call-1/1"]; len(got) != 0 {
		t.Errorf("recorded %v, want nothing from an invalid usage", got)
	}
}

func TestSummarizeMergesHeadAndUsageEvents(t *testing.T) {
	t.Parallel()
	res, err := (&streamKind{}).Summarize(t.Context(), &contract.Call{}, []contract.Event{
		headEvent(usage(100)), textEvent("hi"), usageEvent(outUsage(7)), endEvent("stop"),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := contract.Usage{
		"input_tokens":  {Value: 100, Source: contract.SourceMeasured},
		"output_tokens": {Value: 7, Source: contract.SourceMeasured},
	}
	if !maps.Equal(res.Usage, want) {
		t.Errorf("summary usage %v, want %v", res.Usage, want)
	}
}
