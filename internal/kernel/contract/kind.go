package contract

import (
	"context"
	"time"
)

type Capabilities struct {
	Streamable bool
}

type GovernanceDefaults struct {
	Retries int

	BackoffBase time.Duration

	BackoffMax time.Duration

	FirstEventTimeout time.Duration
	EventGapTimeout   time.Duration

	RoundWaitMax time.Duration

	Deadline time.Duration
}

type Answer struct {
	Result *Result
	Events []Event
}

type Kind interface {
	Capabilities() Capabilities

	Measures() []Measure

	Defaults() GovernanceDefaults

	Estimate(ctx context.Context, call *Call) (Usage, error)

	Complete(ctx context.Context, call *Call, ans Answer, sub SubAttempter) (Answer, error)
}

type CacheableKind interface {
	Kind

	CacheKey(ctx context.Context, call *Call) (string, error)

	Storable(ctx context.Context, call *Call, ans Answer) (bool, error)

	Summarize(ctx context.Context, call *Call, events []Event) (*Result, error)

	Replay(ctx context.Context, call *Call, cached *Result) (Reply, error)
}

type EventFilter func(ev Event) ([]Event, error)

type ContinuableKind interface {
	Kind

	Continue(ctx context.Context, call *Call, forwarded []Event) (ir any, filter EventFilter, err error)
}
