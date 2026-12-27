package ledgerapi

import (
	"errors"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

var (
	ErrNotReady      = errors.New("ledger: index is not ready")
	ErrRecordRemoved = errors.New("ledger: record was removed")
)

type Phase string

const (
	PhaseAttempting Phase = "attempting"
	PhaseQueued     Phase = "queued"
	PhaseWaiting    Phase = "waiting"
)

func PhaseOf(stage contract.WaitStage) Phase {
	switch stage {
	case contract.WaitAdmission, contract.WaitRPM, contract.WaitProject:
		return PhaseQueued
	case contract.WaitRound, contract.WaitQuotaRestore, contract.WaitContinuation:
		return PhaseWaiting
	}
	return PhaseAttempting
}

type AdminLastFailure struct {
	Account  string
	Model    string
	Status   int
	Category contract.Category
	Marks    []contract.FailureMark
	At       time.Time
}

type AdminCall struct {
	ID             string
	ProcessStart   time.Time
	Start          time.Time
	Ingress        string
	CallKind       string
	DirectKey      bool
	Stream         bool
	Deadline       time.Duration
	DeadlineSource contract.DeadlineSource
	Project        string
	KeyID          string
	Protocol       string
	Session        string
	Model          string
	ServedModel    string
	Account        string
	Policy         string
	PolicySource   contract.PolicySource
	Phase          Phase
	Stage          contract.WaitStage
	PhaseStart     time.Time
	NextAttemptAt  time.Time
	Attempts       int
	Usage          contract.Usage
	LastFailure    *AdminLastFailure
	Stats          *contract.CallStats
}

func (c AdminCall) currentWait(now time.Time) (queued, waited int64) {
	if c.PhaseStart.IsZero() {
		return 0, 0
	}
	d := max(int64(now.Sub(c.PhaseStart)), 0)
	switch c.Stage {
	case contract.WaitAdmission, contract.WaitRPM, contract.WaitProject:
		return d, 0
	case contract.WaitRound, contract.WaitQuotaRestore, contract.WaitContinuation:
		return 0, d
	}
	return 0, 0
}

func (c AdminCall) QueuedNS(now time.Time) int64 {
	queued, _ := c.currentWait(now)
	if c.Stats != nil {
		queued += c.Stats.QueuedNS
	}
	return queued
}

func (c AdminCall) WaitedNS(now time.Time) int64 {
	_, waited := c.currentWait(now)
	if c.Stats != nil {
		waited += c.Stats.WaitedNS
	}
	return waited
}

func (c AdminCall) QueuedMS(now time.Time) int64 {
	return c.QueuedNS(now) / int64(time.Millisecond)
}

func (c AdminCall) WaitedMS(now time.Time) int64 {
	return c.WaitedNS(now) / int64(time.Millisecond)
}

type AdminAttempt struct {
	Seq           int
	Round         int
	Continues     int
	Reasks        int
	Sub           bool
	Sent          bool
	Probe         bool
	Account       string
	Adapter       string
	Model         string
	UpstreamModel string
	Admission     contract.AdmissionMode
	StopReason    contract.StopReason
	Category      contract.Category
	Breaker       contract.BreakerChange
	Judge         string
	Status        int
	Start         time.Time
	End           contract.AttemptEnd
	Next          *contract.NextStep
	Marks         []contract.FailureMark
	Cooled        *contract.Cooldown
	Usage         contract.Usage
	AdmissionWait time.Duration
	FirstEvent    *time.Duration
	Generation    time.Duration
}

type AdminWait struct {
	Stage    contract.WaitStage
	Account  string
	Seq      int
	Start    time.Time
	Duration *time.Duration
}

type AdminSkip struct {
	Round   int
	Account string
	Model   string
	Reason  contract.SkipReason
	Cause   string
	Until   time.Time
}

type AdminCallDetail struct {
	Call            AdminCall
	Detail          bool
	Attempts        []AdminAttempt
	Waits           []AdminWait
	Skips           []AdminSkip
	OmittedAttempts int
	OmittedWaits    int
	OmittedSkips    int
	Summaries       *contract.CallSummaries
}

type AdminCallKindMeasures struct {
	CallKind string
	Measures []contract.Measure
}

type HostEvidence struct {
	ObserverRecordsDropped bool
	RecordDropped          uint64
	RecordStopDropped      uint64
}

type InflightSnapshot struct {
	Calls []AdminCallDetail
}
