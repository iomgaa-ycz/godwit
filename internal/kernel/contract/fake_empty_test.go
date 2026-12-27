package contract_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type replyRule int

const (
	emptyIsNoAnswer replyRule = iota

	alwaysCounted
)

type upstreamScript struct {
	headUsage contract.Usage
	think     string
	text      string
	tool      string
	usage     contract.Usage
	finish    string
}

type judgingUpstream struct {
	streamUpstream
	rule   replyRule
	script upstreamScript
}

var _ contract.Upstream = (*judgingUpstream)(nil)

func (u *judgingUpstream) Send(_ context.Context, call *contract.Call, _ *contract.Attempt, _ contract.UpstreamAccount) (contract.Reply, error) {
	if !call.Stream {
		return contract.Reply{}, &contract.InternalError{Message: "the judging fake only streams"}
	}
	sc := u.script

	said := sc.text != "" || sc.tool != ""

	answersNothing := sc.finish != "length" && sc.finish != "filter"
	var empty bool
	switch u.rule {
	case emptyIsNoAnswer:
		empty = !said && answersNothing
	case alwaysCounted:
		empty = !said && !contract.Counted(contract.MergeUsage(sc.headUsage, sc.usage)) && answersNothing
	}

	evs := []contract.Event{headEvent(sc.headUsage)}
	if sc.think != "" {
		evs = append(evs, streamFrame(contract.EventThinking, streamDelta{Type: "think", Text: sc.think}))
	}
	if sc.text != "" {
		evs = append(evs, textEvent(sc.text))
	}
	if sc.tool != "" {
		evs = append(evs, streamFrame(contract.EventIrreversible, streamDelta{Type: "tool_start", Text: sc.tool}))
	}
	if len(sc.usage) > 0 {
		evs = append(evs, usageEvent(sc.usage))
	}
	if empty {
		evs = append(evs, errorEvent(&contract.Failure{
			Category: contract.Transient, EmptyReply: true, Message: "the reply says nothing",
		}))
	} else {
		evs = append(evs, endEvent(sc.finish))
	}
	return contract.Reply{Stream: &sliceStream{events: evs}}, nil
}

type countingKind struct {
	*streamKind
	completes int
}

func (k *countingKind) Complete(ctx context.Context, call *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
	k.completes++
	return k.streamKind.Complete(ctx, call, ans, sub)
}

func inOut(in, out float64) contract.Usage {
	return contract.Usage{
		"input_tokens":  {Value: in, Source: contract.SourceMeasured},
		"output_tokens": {Value: out, Source: contract.SourceMeasured},
	}
}

func TestUpstreamJudgesEmptyReply(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		rule      replyRule
		script    upstreamScript
		wantEmpty bool
		wantClass []contract.EventClass
	}{
		{
			name:      "no-answer protocol, only thinking, stop, usage counted",
			rule:      emptyIsNoAnswer,
			script:    upstreamScript{think: "plan", usage: inOut(12, 30), finish: "stop"},
			wantEmpty: true,
			wantClass: []contract.EventClass{contract.EventMetadata, contract.EventThinking, contract.EventUsage, contract.EventError},
		},
		{
			name:      "counted protocol, only a head, stop, no usage",
			rule:      alwaysCounted,
			script:    upstreamScript{finish: "stop"},
			wantEmpty: true,
			wantClass: []contract.EventClass{contract.EventMetadata, contract.EventError},
		},
		{
			name:      "counted protocol, head with usage 0 and 0, stop",
			rule:      alwaysCounted,
			script:    upstreamScript{headUsage: inOut(0, 0), finish: "stop"},
			wantEmpty: true,
			wantClass: []contract.EventClass{contract.EventMetadata, contract.EventError},
		},
		{
			name:      "counted protocol, no text, input 12 counted, stop: an answer",
			rule:      alwaysCounted,
			script:    upstreamScript{usage: contract.Usage{"input_tokens": {Value: 12, Source: contract.SourceMeasured}}, finish: "stop"},
			wantClass: []contract.EventClass{contract.EventMetadata, contract.EventUsage, contract.EventEnd},
		},
		{
			name:      "no-answer protocol, text, stop",
			rule:      emptyIsNoAnswer,
			script:    upstreamScript{text: "hi", usage: inOut(1, 1), finish: "stop"},
			wantClass: []contract.EventClass{contract.EventMetadata, contract.EventContent, contract.EventUsage, contract.EventEnd},
		},
		{
			name:      "no-answer protocol, a tool call and no text",
			rule:      emptyIsNoAnswer,
			script:    upstreamScript{tool: "lookup", finish: "stop"},
			wantClass: []contract.EventClass{contract.EventMetadata, contract.EventIrreversible, contract.EventEnd},
		},
		{
			name:      "counted protocol, a tool call, no text and no usage",
			rule:      alwaysCounted,
			script:    upstreamScript{tool: "lookup", finish: "stop"},
			wantClass: []contract.EventClass{contract.EventMetadata, contract.EventIrreversible, contract.EventEnd},
		},
		{
			name:      "no-answer protocol, nothing said, cut by length",
			rule:      emptyIsNoAnswer,
			script:    upstreamScript{think: "plan", finish: "length"},
			wantClass: []contract.EventClass{contract.EventMetadata, contract.EventThinking, contract.EventEnd},
		},
		{
			name:      "counted protocol, nothing said, no usage, cut by length",
			rule:      alwaysCounted,
			script:    upstreamScript{finish: "length"},
			wantClass: []contract.EventClass{contract.EventMetadata, contract.EventEnd},
		},
		{
			name:      "counted protocol, nothing said, stopped by a content filter",
			rule:      alwaysCounted,
			script:    upstreamScript{finish: "filter"},
			wantClass: []contract.EventClass{contract.EventMetadata, contract.EventEnd},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			up := &judgingUpstream{rule: tc.rule, script: tc.script}
			reply, err := up.Send(t.Context(), &contract.Call{Stream: true}, &contract.Attempt{}, account)
			if err != nil || reply.Stream == nil {
				t.Fatalf("Send = %+v, %v; want a stream", reply, err)
			}
			got := drain(t, contract.CheckStream(reply.Stream))
			if !slices.Equal(classes(got), tc.wantClass) {
				t.Fatalf("events %v, want %v", classes(got), tc.wantClass)
			}
			last := got[len(got)-1]
			if !tc.wantEmpty {
				if last.Class != contract.EventEnd || last.FinishReason != tc.script.finish {
					t.Errorf("last event %+v, want the end with finish reason %q", last, tc.script.finish)
				}
				return
			}
			var f *contract.Failure
			if !errors.As(last.Err, &f) || f.Category != contract.Transient || !f.EmptyReply || f.Validate() != nil {
				t.Errorf("last event carries %v, want a valid Transient failure marked EmptyReply", last.Err)
			}
		})
	}
}

func TestEmptyReplyEndsAttemptWithoutCompletion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		rule      replyRule
		script    upstreamScript
		wantUsage contract.Usage
	}{
		{"only thinking, usage counted", emptyIsNoAnswer, upstreamScript{think: "plan", usage: inOut(12, 30), finish: "stop"}, inOut(12, 30)},
		{"head only, no usage", alwaysCounted, upstreamScript{finish: "stop"}, nil},
		{"head with usage 0 and 0", alwaysCounted, upstreamScript{headUsage: inOut(0, 0), finish: "stop"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k := streamKernel()
			kind := &countingKind{streamKind: &streamKind{}}
			k.kind = kind
			k.up = &judgingUpstream{rule: tc.rule, script: tc.script}
			out := k.serve(t, post(t, `{"model":"m","stream":true,"prompt":"p"}`, "caller-key"))
			if out.outcome.Kind != contract.OutcomeExhausted || out.outcome.Reason != contract.ReasonNoSources {
				t.Fatalf("outcome %+v, want exhausted, no_sources; body %s", out.outcome, out.w.Body)
			}
			if kind.completes != 0 {
				t.Errorf("Complete was called %d times for a reply judged empty", kind.completes)
			}
			body := out.w.Body.String()
			if strings.Contains(body, "[DONE]") || strings.Contains(body, `"type":"stop"`) {
				t.Errorf("the caller got an end marker for an empty reply: %q", body)
			}
			m := k.meter.(*ledgerMeter)
			if got := m.recorded["call-1/1"]; !maps.Equal(got, tc.wantUsage) {
				t.Errorf("recorded %v, want %v", got, tc.wantUsage)
			}
			wantClosedBy(t, m, "call-1", tc.wantUsage != nil)
			if s, ok := m.settled["call-1"]; ok && s.Outcome != contract.OutcomeExhausted {
				t.Errorf("settled with %+v, want the outcome exhausted", s)
			}
		})
	}
}

func TestToolCallWithoutTextIsNotAnEmptyReply(t *testing.T) {
	t.Parallel()
	k := streamKernel()
	kind := &countingKind{streamKind: &streamKind{}}
	k.kind = kind
	k.up = &judgingUpstream{rule: alwaysCounted, script: upstreamScript{tool: "lookup", usage: inOut(3, 2), finish: "stop"}}
	out := k.serve(t, post(t, `{"model":"m","stream":true,"prompt":"p"}`, "caller-key"))
	if out.outcome.Kind != contract.OutcomeSuccess || kind.completes != 1 {
		t.Errorf("outcome %+v after %d completions; body %s", out.outcome, kind.completes, out.w.Body)
	}
}
