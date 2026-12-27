package contract

import "time"

const StandardPolicy = "standard"

type Limit int

const Unlimited Limit = -1

type WaitLimit time.Duration

const WaitForStall WaitLimit = -1

type FullAction string

const (
	FullEnd FullAction = "end"

	FullWait FullAction = "wait"
)

type FailureRule struct {
	Retry       bool
	Count       bool
	MaxFailures Limit
}

type PolicyTable struct {
	RetryBudget  *Limit
	MaxRounds    *Limit
	BackoffBase  *time.Duration
	BackoffMax   *time.Duration
	RoundWaitMax *WaitLimit

	StallWindow *time.Duration

	Deadline *time.Duration
	Fallback *bool
	OnFull   *FullAction

	Pushback        *FailureRule
	Unreached       *FailureRule
	Transient       *FailureRule
	SourceDead      *FailureRule
	RequestRejected *FailureRule
}

type Policy interface {
	Table() (PolicyTable, error)
}
