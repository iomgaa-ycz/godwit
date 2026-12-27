package contract

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sync"
	"sync/atomic"
)

type EventClass string

const (
	EventContent      EventClass = "content"
	EventIrreversible EventClass = "irreversible"
	EventThinking     EventClass = "thinking"
	EventMetadata     EventClass = "metadata"
	EventUsage        EventClass = "usage"

	EventEnd   EventClass = "end"
	EventError EventClass = "error"
)

func (c EventClass) valid() bool {
	switch c {
	case EventContent, EventIrreversible, EventThinking, EventMetadata, EventUsage, EventEnd, EventError:
		return true
	}
	return false
}

func (c EventClass) RefreshesWatchdog() bool {
	switch c {
	case EventContent, EventIrreversible, EventThinking:
		return true
	}

	return false
}

func (c EventClass) CountsAsContent() bool {
	switch c {
	case EventContent, EventIrreversible:
		return true
	}

	return false
}

func (c EventClass) Resumable() bool {
	switch c {
	case EventContent, EventThinking, EventMetadata:
		return true
	}

	return false
}

type Event struct {
	Class EventClass

	Raw []byte

	Protocol string

	Payload any

	Usage Usage

	FinishReason string

	Err error
}

type EventStream interface {
	Next() (Event, error)

	Quota() *QuotaSignal

	Close() error
}

type Result struct {
	Raw []byte

	Protocol string

	Payload any

	Usage Usage

	FinishReason string

	Quota *QuotaSignal
}

type Reply struct {
	Result *Result
	Stream EventStream

	Header http.Header
}

var errStreamRule = errors.New("event stream rule broken")

func CheckStream(s EventStream) EventStream { return &checkedStream{inner: s} }

type checkedStream struct {
	inner EventStream
	done  bool

	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

func stopped(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (c *checkedStream) Next() (Event, error) {
	if c.done || c.closed.Load() {
		return Event{}, io.EOF
	}
	ev, err := c.inner.Next()
	if c.closed.Load() {
		c.done = true
		return Event{}, io.EOF
	}
	if errors.Is(err, io.EOF) {

		if !reflect.ValueOf(ev).IsZero() {
			return c.fail(fmt.Errorf("%w: Next returned an event of class %q together with io.EOF", errStreamRule, ev.Class))
		}
		c.done = true
		return Event{Class: EventError, Err: &Failure{
			Category: Transient,
			Message:  "upstream stream ended with neither an end nor an error event",
		}}, nil
	}
	if stopped(err) {
		c.done = true
		return Event{}, fmt.Errorf("event stream stopped: %w", err)
	}
	if bad := c.violation(ev, err); bad != nil {
		return c.fail(bad)
	}
	if ev.Class == EventEnd || ev.Class == EventError {
		c.done = true
	}
	return ev, nil
}

func (*checkedStream) violation(ev Event, err error) error {
	switch {
	case err != nil:
		return fmt.Errorf("%w: Next returned an error instead of an error event: %w", errStreamRule, err)
	case !ev.Class.valid():
		return fmt.Errorf("%w: event of unknown class %q", errStreamRule, ev.Class)
	case ev.Class == EventError && ev.Err == nil:
		return fmt.Errorf("%w: error event without an error", errStreamRule)
	case len(ev.Usage) > 0 && ev.Class != EventMetadata && ev.Class != EventUsage:
		return fmt.Errorf("%w: usage on a %s event, which only metadata and usage events may carry", errStreamRule, ev.Class)
	case ev.Err != nil && ev.Class != EventError:
		return fmt.Errorf("%w: a failure on a %s event, which only the error event may carry", errStreamRule, ev.Class)
	}
	var f *Failure
	if ev.Class == EventError && errors.As(ev.Err, &f) {

		if f == nil {
			return fmt.Errorf("%w: the error event carries a nil *Failure", errStreamRule)
		}
		if len(f.Usage) > 0 {
			return fmt.Errorf("%w: the failure of an error event carries usage, which belongs in usage events before it", errStreamRule)
		}
	}
	return nil
}

func (c *checkedStream) fail(err error) (Event, error) {
	c.done = true
	return Event{Class: EventError, Err: &InternalError{Message: "upstream adapter", Err: err}}, nil
}

func (c *checkedStream) Quota() *QuotaSignal { return c.inner.Quota() }

func (c *checkedStream) Close() error {
	c.closed.Store(true)
	c.closeOnce.Do(func() {
		if err := c.inner.Close(); err != nil {
			c.closeErr = fmt.Errorf("close the checked stream: %w", err)
		}
	})
	return c.closeErr
}
