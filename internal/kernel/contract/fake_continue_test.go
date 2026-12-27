package contract_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func thinkingEvent(text string) contract.Event {
	return streamFrame(contract.EventThinking, streamDelta{Type: "think", Text: text})
}

func contentTexts(t *testing.T, evs []contract.Event) []string {
	t.Helper()
	var out []string
	for _, ev := range evs {
		if ev.Class != contract.EventContent {
			continue
		}
		d, ok := ev.Payload.(streamDelta)
		if !ok {
			t.Fatalf("content event with payload %T", ev.Payload)
		}
		out = append(out, d.Text)
	}
	return out
}

func TestOnlyTheStreamingKindContinues(t *testing.T) {
	t.Parallel()
	if _, ok := any(&shortKind{}).(contract.ContinuableKind); ok {
		t.Error("the non-streaming kind implements ContinuableKind")
	}
	if _, ok := any(&streamKind{}).(contract.ContinuableKind); !ok {
		t.Error("the streaming kind does not implement ContinuableKind")
	}
}

func TestContinueAddsAssistantMessageAndMarksResume(t *testing.T) {
	t.Parallel()
	orig := &streamIR{Model: "m", Prompt: "p"}
	call := &contract.Call{IR: orig, Stream: true}
	forwarded := []contract.Event{thinkingEvent("plan"), textEvent("Hello wor")}

	got, filter, err := (&streamKind{}).Continue(t.Context(), call, forwarded)
	if err != nil {
		t.Fatal(err)
	}
	ir, ok := got.(*streamIR)
	if !ok {
		t.Fatalf("Continue returned an IR of type %T", got)
	}
	if ir.Assistant == nil || ir.Assistant.Thinking != "plan" || ir.Assistant.Text != "Hello wor" {
		t.Errorf("assistant message = %+v, want thinking %q and text %q", ir.Assistant, "plan", "Hello wor")
	}
	if !ir.Resume || ir.Model != "m" || ir.Prompt != "p" {
		t.Errorf("continuation IR = %+v, want the request marked Resume", ir)
	}
	if orig.Assistant != nil || orig.Resume {
		t.Errorf("the call's own IR was changed: %+v", orig)
	}
	if filter == nil {
		t.Error("no filter was returned")
	}
}

func TestContinuationFilter(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		in        []contract.Event
		wantTexts []string
		wantOther []contract.EventClass
	}{
		{
			name:      "the echo is removed",
			in:        []contract.Event{thinkingEvent("plan"), textEvent("Hello"), textEvent(" wor"), textEvent("ld!")},
			wantTexts: []string{"ld!"},
		},
		{
			name: "different thinking is dropped",
			in:   []contract.Event{thinkingEvent("new idea")},
		},
		{
			name:      "text that is not an echo goes whole",
			in:        []contract.Event{textEvent("Hi")},
			wantTexts: []string{"Hi"},
		},
		{
			name:      "held text is let out when it turns out not to be an echo",
			in:        []contract.Event{textEvent("Hel"), textEvent("p!")},
			wantTexts: []string{"Help!"},
		},
		{
			name:      "held text at the end of the stream is dropped",
			in:        []contract.Event{textEvent("Hello"), endEvent("stop")},
			wantOther: []contract.EventClass{contract.EventEnd},
		},
		{
			name:      "the echo and more in one event",
			in:        []contract.Event{textEvent("Hello world")},
			wantTexts: []string{"ld"},
		},
		{
			name:      "after the echo, text that repeats its beginning goes whole",
			in:        []contract.Event{textEvent("Hello wor"), textEvent("Hello")},
			wantTexts: []string{"Hello"},
		},
		{
			name:      "other classes pass unchanged",
			in:        []contract.Event{headEvent(usage(3)), usageEvent(outUsage(2)), endEvent("stop")},
			wantOther: []contract.EventClass{contract.EventMetadata, contract.EventUsage, contract.EventEnd},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			call := &contract.Call{IR: &streamIR{Model: "m", Prompt: "p"}}
			_, filter, err := (&streamKind{}).Continue(t.Context(), call, []contract.Event{thinkingEvent("plan"), textEvent("Hello wor")})
			if err != nil {
				t.Fatal(err)
			}
			var out []contract.Event
			for _, ev := range tc.in {
				got, err := filter(ev)
				if err != nil {
					t.Fatalf("filter(%s) = %v", ev.Class, err)
				}
				for _, g := range got {
					if g.Class != ev.Class {
						t.Errorf("an event of class %s came out as %s", ev.Class, g.Class)
					}
				}
				out = append(out, got...)
			}
			if got := contentTexts(t, out); !slices.Equal(got, tc.wantTexts) {
				t.Errorf("content forwarded = %q, want %q", got, tc.wantTexts)
			}
			var other []contract.EventClass
			for _, ev := range out {
				if ev.Class != contract.EventContent {
					other = append(other, ev.Class)
				}
			}
			if !slices.Equal(other, tc.wantOther) {
				t.Errorf("other events forwarded = %v, want %v", other, tc.wantOther)
			}
		})
	}
}

func TestContinuationFilterErrorIsInternal(t *testing.T) {
	t.Parallel()
	_, filter, err := (&streamKind{}).Continue(t.Context(), &contract.Call{IR: &streamIR{Model: "m"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = filter(contract.Event{Class: contract.EventContent, Payload: 42})
	var ie *contract.InternalError
	if !errors.As(err, &ie) {
		t.Errorf("filter returned %v, want an *InternalError", err)
	}
}

func TestPrefillIsDecidedByTheModel(t *testing.T) {
	t.Parallel()
	u := &streamUpstream{}
	if !u.Prefill(account, "m-prefill") {
		t.Error("Prefill is false for the model that continues")
	}
	if u.Prefill(account, "m") {
		t.Error("Prefill is true for the model that does not continue")
	}
	if (&shortUpstream{}).Prefill(account, "m-prefill") {
		t.Error("the non-streaming adapter prefills")
	}
}

type captureUpstream struct {
	streamUpstream
	tries []contract.Attempt
}

func (u *captureUpstream) Send(ctx context.Context, call *contract.Call, try *contract.Attempt, account contract.UpstreamAccount) (contract.Reply, error) {
	u.tries = append(u.tries, *try)
	return u.streamUpstream.Send(ctx, call, try, account)
}

func TestContinuationAttemptCarriesTheMarkToTheAdapter(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	up := &captureUpstream{streamUpstream: streamUpstream{events: []contract.Event{
		thinkingEvent("another plan"), textEvent("Hello"), textEvent(" wor"), textEvent("ld!"),
		usageEvent(outUsage(3)), endEvent("stop"),
	}}}
	k.up = up
	k.seq = 1
	call := &contract.Call{ID: "call-1", Model: "m", Stream: true, IR: &streamIR{Model: "m", Prompt: "p"}}
	forwarded := []contract.Event{thinkingEvent("plan"), textEvent("Hello wor")}

	stream, filter, try, err := k.continueAttempt(t.Context(), call, forwarded)
	if err != nil {
		t.Fatal(err)
	}
	if try.Seq != 2 || try.Sub {
		t.Errorf("attempt %d (sub %v), want the call's second attempt and not a sub-attempt", try.Seq, try.Sub)
	}
	if len(up.tries) != 1 {
		t.Fatalf("the adapter was sent %d attempts, want 1", len(up.tries))
	}
	sent := up.tries[0]
	ir, ok := sent.Request.IR.(*streamIR)
	if !ok || !ir.Resume || ir.Assistant == nil || ir.Assistant.Text != "Hello wor" || ir.Assistant.Thinking != "plan" {
		t.Errorf("the adapter read IR %+v, want one marked Resume with the assistant message", sent.Request.IR)
	}
	if !bytes.Contains(sent.Request.Body, []byte(`"resume":true`)) {
		t.Errorf("the encoded body does not carry the mark: %s", sent.Request.Body)
	}
	if call.IR.(*streamIR).Resume {
		t.Error("the call's IR was marked")
	}

	var forwardedOn []contract.Event
	for _, ev := range drain(t, contract.CheckStream(stream)) {
		got, err := filter(ev)
		if err != nil {
			t.Fatal(err)
		}
		forwardedOn = append(forwardedOn, got...)
	}
	want := []contract.EventClass{contract.EventContent, contract.EventUsage, contract.EventEnd}
	if !slices.Equal(classes(forwardedOn), want) || strings.Join(contentTexts(t, forwardedOn), "") != "ld!" {
		t.Errorf("forwarded %v with text %q, want %v with %q", classes(forwardedOn), contentTexts(t, forwardedOn), want, "ld!")
	}
}

func TestContinuationNeedsAContinuableKind(t *testing.T) {
	t.Parallel()
	k := shortKernel(200)
	_, _, _, err := k.continueAttempt(t.Context(), &contract.Call{ID: "call-1"}, nil)
	var ie *contract.InternalError
	if !errors.As(err, &ie) {
		t.Errorf("continueAttempt = %v, want an *InternalError", err)
	}
}
