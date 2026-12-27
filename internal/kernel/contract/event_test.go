package contract_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestEventClassProperties(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		class                        contract.EventClass
		watchdog, content, resumable bool
	}{
		{contract.EventContent, true, true, true},
		{contract.EventIrreversible, true, true, false},
		{contract.EventThinking, true, false, true},
		{contract.EventMetadata, false, false, true},
		{contract.EventUsage, false, false, false},
		{contract.EventEnd, false, false, false},
		{contract.EventError, false, false, false},
	} {
		if got := tc.class.RefreshesWatchdog(); got != tc.watchdog {
			t.Errorf("%s.RefreshesWatchdog() = %v, want %v", tc.class, got, tc.watchdog)
		}
		if got := tc.class.CountsAsContent(); got != tc.content {
			t.Errorf("%s.CountsAsContent() = %v, want %v", tc.class, got, tc.content)
		}
		if got := tc.class.Resumable(); got != tc.resumable {
			t.Errorf("%s.Resumable() = %v, want %v", tc.class, got, tc.resumable)
		}
	}
}

type sliceStream struct {
	events []contract.Event
	err    error
	quota  *contract.QuotaSignal
	closed bool
}

var _ contract.EventStream = (*sliceStream)(nil)

func (s *sliceStream) Next() (contract.Event, error) {
	if len(s.events) == 0 {
		if s.err != nil {
			return contract.Event{}, s.err
		}
		return contract.Event{}, io.EOF
	}
	ev := s.events[0]
	s.events = s.events[1:]
	return ev, nil
}

func (s *sliceStream) Quota() *contract.QuotaSignal { return s.quota }

func (s *sliceStream) Close() error {
	s.closed = true
	return nil
}

func drain(t *testing.T, s contract.EventStream) []contract.Event {
	t.Helper()
	var out []contract.Event
	for range 100 {
		ev, err := s.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("Next() = %v", err)
		}
		out = append(out, ev)
	}
	t.Fatal("stream did not end")
	return nil
}

func classes(evs []contract.Event) []contract.EventClass {
	out := make([]contract.EventClass, len(evs))
	for i, ev := range evs {
		out[i] = ev.Class
	}
	return out
}

func usage(in float64) contract.Usage {
	return contract.Usage{"input_tokens": {Value: in, Source: contract.SourceMeasured}}
}

func outUsage(out float64) contract.Usage {
	return contract.Usage{"output_tokens": {Value: out, Source: contract.SourceMeasured}}
}

func TestCheckStreamPassesValidSequence(t *testing.T) {
	t.Parallel()
	in := []contract.Event{
		{Class: contract.EventMetadata},
		{Class: contract.EventContent, Payload: "hi"},
		{Class: contract.EventUsage, Usage: usage(1)},
		{Class: contract.EventUsage, Usage: usage(2)},
		{Class: contract.EventEnd, FinishReason: "stop"},
	}
	got := drain(t, contract.CheckStream(&sliceStream{events: append([]contract.Event(nil), in...)}))
	if len(got) != len(in) {
		t.Fatalf("got %v, want %v", classes(got), classes(in))
	}
	for i := range in {
		if got[i].Class != in[i].Class || got[i].FinishReason != in[i].FinishReason {
			t.Errorf("event %d = %+v, want %+v", i, got[i], in[i])
		}
	}
}

func wantLastError(t *testing.T, got []contract.Event, internal bool) {
	t.Helper()
	if len(got) == 0 {
		t.Fatal("no events")
	}
	last := got[len(got)-1]
	if last.Class != contract.EventError {
		t.Fatalf("last event is %s, want error; all: %v", last.Class, classes(got))
	}
	var ie *contract.InternalError
	var f *contract.Failure
	switch {
	case internal && !errors.As(last.Err, &ie):
		t.Errorf("error event carries %v, want an *InternalError", last.Err)
	case !internal && (!errors.As(last.Err, &f) || f.Category != contract.Transient):
		t.Errorf("error event carries %v, want a Transient *Failure", last.Err)
	}
	for _, ev := range got[:len(got)-1] {
		if ev.Class == contract.EventEnd || ev.Class == contract.EventError {
			t.Errorf("a %s event before the last: %v", ev.Class, classes(got))
		}
	}
}

func TestCheckStreamViolations(t *testing.T) {
	t.Parallel()
	transient := &contract.Failure{Category: contract.Transient}
	for name, in := range map[string][]contract.Event{
		"unknown class":             {{Class: "bogus"}},
		"error event with no error": {{Class: contract.EventError}},

		"usage on a content event":       {{Class: contract.EventContent, Usage: usage(1)}},
		"usage on a thinking event":      {{Class: contract.EventThinking, Usage: usage(1)}},
		"usage on an irreversible event": {{Class: contract.EventIrreversible, Usage: usage(1)}},
		"usage on an end event": {
			{Class: contract.EventContent}, {Class: contract.EventEnd, Usage: usage(1)},
		},

		"failure on a content event":  {{Class: contract.EventContent, Err: transient}},
		"failure on a usage event":    {{Class: contract.EventUsage, Err: transient}},
		"failure on a metadata event": {{Class: contract.EventMetadata, Err: transient}},

		"nil failure in an error event": {
			{Class: contract.EventError, Err: (*contract.Failure)(nil)},
		},
		"usage in the failure of an error event": {
			{Class: contract.EventContent},
			{Class: contract.EventError, Err: &contract.Failure{Category: contract.Transient, Usage: outUsage(5)}},
		},
		"usage in a wrapped failure of an error event": {
			{Class: contract.EventContent},
			{Class: contract.EventError, Err: fmt.Errorf("upstream: %w", &contract.Failure{Category: contract.Transient, Usage: outUsage(5)})},
		},

		"usage on the head, a failure on content, usage on the end": {
			{Class: contract.EventMetadata, Usage: usage(100)},
			{Class: contract.EventContent, Err: transient},
			{Class: contract.EventEnd, Usage: outUsage(7)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := drain(t, contract.CheckStream(&sliceStream{events: in}))
			wantLastError(t, got, true)
		})
	}
}

func TestCheckStreamPassesUsageOnMetadataAndBeforeError(t *testing.T) {
	t.Parallel()
	for name, in := range map[string][]contract.Event{
		"usage on the head": {
			{Class: contract.EventMetadata, Usage: usage(100)},
			{Class: contract.EventContent},
			{Class: contract.EventUsage, Usage: outUsage(7)},
			{Class: contract.EventEnd, FinishReason: "stop"},
		},
		"usage before the error event": {
			{Class: contract.EventContent},
			{Class: contract.EventUsage, Usage: outUsage(5)},
			{Class: contract.EventError, Err: &contract.Failure{Category: contract.Transient}},
		},

		"a head and an end": {
			{Class: contract.EventMetadata},
			{Class: contract.EventEnd, FinishReason: "stop"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := drain(t, contract.CheckStream(&sliceStream{events: append([]contract.Event(nil), in...)}))
			if len(got) != len(in) {
				t.Fatalf("got %v, want %v", classes(got), classes(in))
			}
			for i := range in {
				if got[i].Class != in[i].Class || !maps.Equal(got[i].Usage, in[i].Usage) {
					t.Errorf("event %d = %+v, want %+v", i, got[i], in[i])
				}
			}
		})
	}
}

func TestCheckStreamNextErrorIsInternal(t *testing.T) {
	t.Parallel()
	s := &sliceStream{events: []contract.Event{{Class: contract.EventContent}}, err: errors.New("read failed")}
	wantLastError(t, drain(t, contract.CheckStream(s)), true)
}

func TestCheckStreamWithoutEndIsTransient(t *testing.T) {
	t.Parallel()
	s := &sliceStream{events: []contract.Event{{Class: contract.EventContent}, {Class: contract.EventUsage}}}
	got := drain(t, contract.CheckStream(s))
	wantLastError(t, got, false)
	if len(got) != 3 {
		t.Errorf("got %v, want content, usage, error", classes(got))
	}
}

func TestCheckStreamCloseClosesInner(t *testing.T) {
	t.Parallel()
	inner := &sliceStream{quota: &contract.QuotaSignal{Complete: true}}
	s := contract.CheckStream(inner)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if !inner.closed {
		t.Error("closing the checker left the inner stream open")
	}
	if s.Quota() != inner.quota {
		t.Error("the checker hides the inner stream's quota signal")
	}
}

func TestCheckStreamPassesContextErrors(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		events []contract.Event
		err    error
		want   error
	}{
		"cancelled mid-stream": {
			[]contract.Event{{Class: contract.EventContent}}, context.Canceled, context.Canceled,
		},
		"deadline, wrapped": {
			[]contract.Event{{Class: contract.EventContent}}, fmt.Errorf("read body: %w", context.DeadlineExceeded), context.DeadlineExceeded,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := contract.CheckStream(&sliceStream{events: tc.events, err: tc.err})
			if ev, err := s.Next(); err != nil || ev.Class != contract.EventContent {
				t.Fatalf("first Next = %+v, %v", ev, err)
			}
			ev, err := s.Next()
			if !errors.Is(err, tc.want) {
				t.Fatalf("Next = %+v, %v; want the context error", ev, err)
			}
			var ie *contract.InternalError
			if errors.As(err, &ie) {
				t.Errorf("the context error became an internal error: %v", err)
			}
			if _, err := s.Next(); !errors.Is(err, io.EOF) {
				t.Errorf("Next after the context error = %v, want io.EOF", err)
			}
		})
	}
}

func TestCheckStreamReadsNothingAfterClose(t *testing.T) {
	t.Parallel()
	inner := &sliceStream{events: []contract.Event{{Class: contract.EventContent}, {Class: contract.EventEnd}}}
	s := contract.CheckStream(inner)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if ev, err := s.Next(); !errors.Is(err, io.EOF) {
			t.Fatalf("Next after Close = %+v, %v; want io.EOF", ev, err)
		}
	}
	if len(inner.events) != 2 {
		t.Errorf("the checker read the inner stream after Close: %d events left", len(inner.events))
	}
}

type blockingStream struct {
	events    []contract.Event
	closedErr error

	entered   chan struct{}
	enterOnce sync.Once
	released  chan struct{}
	closeOnce sync.Once
}

func newBlockingStream(closedErr error, events ...contract.Event) *blockingStream {
	return &blockingStream{events: events, closedErr: closedErr, entered: make(chan struct{}), released: make(chan struct{})}
}

func (s *blockingStream) Next() (contract.Event, error) {
	if len(s.events) > 0 {
		ev := s.events[0]
		s.events = s.events[1:]
		return ev, nil
	}
	s.enterOnce.Do(func() { close(s.entered) })
	<-s.released
	if s.closedErr != nil {
		return contract.Event{}, s.closedErr
	}
	return contract.Event{}, io.EOF
}

func (*blockingStream) Quota() *contract.QuotaSignal { return nil }

func (s *blockingStream) Close() error {
	s.closeOnce.Do(func() { close(s.released) })
	return nil
}

func nextAsync(s contract.EventStream) <-chan struct {
	ev  contract.Event
	err error
} {
	got := make(chan struct {
		ev  contract.Event
		err error
	}, 1)
	go func() {
		ev, err := s.Next()
		got <- struct {
			ev  contract.Event
			err error
		}{ev, err}
	}()
	return got
}

func TestCheckStreamCloseDuringBlockedNext(t *testing.T) {
	t.Parallel()
	for name, closedErr := range map[string]error{"io.EOF": nil, "read error": errors.New("read on closed body")} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inner := newBlockingStream(closedErr, contract.Event{Class: contract.EventContent})
			s := contract.CheckStream(inner)
			if _, err := s.Next(); err != nil {
				t.Fatal(err)
			}
			got := nextAsync(s)
			<-inner.entered
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case r := <-got:
				if !errors.Is(r.err, io.EOF) {
					t.Errorf("Next = %+v, %v; want io.EOF", r.ev, r.err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Next did not return after Close")
			}
		})
	}
}

type overreadStream struct {
	events   []contract.Event
	overread bool
	closed   bool
}

var _ contract.EventStream = (*overreadStream)(nil)

func (s *overreadStream) Next() (contract.Event, error) {
	if len(s.events) == 0 {
		s.overread = true
		return contract.Event{}, io.EOF
	}
	ev := s.events[0]
	s.events = s.events[1:]
	return ev, nil
}

func (*overreadStream) Quota() *contract.QuotaSignal { return nil }

func (s *overreadStream) Close() error {
	s.closed = true
	return nil
}

func TestCheckStreamDeliversLastEventWithoutReadingOn(t *testing.T) {
	t.Parallel()
	for name, last := range map[string]contract.Event{
		"end":   {Class: contract.EventEnd, FinishReason: "stop"},
		"error": {Class: contract.EventError, Err: &contract.Failure{Category: contract.Transient}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inner := &overreadStream{events: []contract.Event{{Class: contract.EventContent}, last}}
			s := contract.CheckStream(inner)
			if ev, err := s.Next(); err != nil || ev.Class != contract.EventContent {
				t.Fatalf("first Next = %+v, %v", ev, err)
			}
			ev, err := s.Next()
			if err != nil || ev.Class != last.Class {
				t.Fatalf("Next = %+v, %v; want the %s event", ev, err, last.Class)
			}
			if inner.overread {
				t.Fatalf("the checker read the stream on before it gave the %s event", last.Class)
			}
			for range 2 {
				if _, err := s.Next(); !errors.Is(err, io.EOF) {
					t.Errorf("Next after the %s event = %v, want io.EOF", last.Class, err)
				}
			}
			if inner.overread {
				t.Errorf("the checker read the stream after the %s event", last.Class)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if !inner.closed {
				t.Error("Close on the checker left the inner stream open")
			}
		})
	}
}

type lastWithEOFStream struct {
	events []contract.Event
	last   contract.Event
}

var _ contract.EventStream = (*lastWithEOFStream)(nil)

func (s *lastWithEOFStream) Next() (contract.Event, error) {
	if len(s.events) == 0 {
		return s.last, io.EOF
	}
	ev := s.events[0]
	s.events = s.events[1:]
	return ev, nil
}

func (*lastWithEOFStream) Quota() *contract.QuotaSignal { return nil }
func (*lastWithEOFStream) Close() error                 { return nil }

func TestCheckStreamEventWithEOFIsInternal(t *testing.T) {
	t.Parallel()
	for name, last := range map[string]contract.Event{
		"end event":   {Class: contract.EventEnd, FinishReason: "stop"},
		"error event": {Class: contract.EventError, Err: &contract.Failure{Category: contract.Transient}},
		"content":     {Class: contract.EventContent, Raw: []byte("x")},
		"usage":       {Class: contract.EventUsage, Usage: outUsage(5)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &lastWithEOFStream{events: []contract.Event{{Class: contract.EventContent}, {Class: contract.EventUsage, Usage: outUsage(2)}}, last: last}
			got := drain(t, contract.CheckStream(s))
			wantLastError(t, got, true)
			if want := []contract.EventClass{contract.EventContent, contract.EventUsage, contract.EventError}; !slices.Equal(classes(got), want) {
				t.Errorf("events = %v, want %v", classes(got), want)
			}
		})
	}
}
