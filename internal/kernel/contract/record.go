package contract

import "time"

type RecordKind string

const (
	RecordAttempt RecordKind = "attempt"

	RecordCacheHit RecordKind = "cache_hit"

	RecordCallFailure RecordKind = "call_failure"

	RecordCallEnd       RecordKind = "call_end"
	RecordAccountChange RecordKind = "account_change"
	RecordProcess       RecordKind = "process"
)

type Record struct {
	Kind RecordKind

	At time.Time

	CallID string

	Seq int

	AccountID string

	DirectKey bool

	Category Category

	Outcome OutcomeKind

	Status int

	FirstEvent time.Duration

	Generation time.Duration

	Usage         Usage
	ProcessStart  time.Time
	Call          *CallRecord
	AccountChange *AccountChange
	Process       *ProcessRecord
}

type CallRecord struct {
	Start             time.Time
	Project           string
	DeclaredProject   string
	KeyID             string
	Session           string
	Model             string
	CallKind          string
	Protocol          string
	Ingress           string
	Stream            bool
	CacheHit          bool
	Policy            string
	PolicySource      PolicySource
	Deadline          time.Duration
	DeadlineSource    DeadlineSource
	Reason            ExhaustedReason
	Code              string
	Message           string
	RetryAfter        time.Duration
	UpstreamErrorBody bool
	SentHeaders       map[string]string
	Stop              CallStop
	Released          time.Time
	Keepalives        int
	Attempts          []AttemptRecord
	Waits             []WaitRecord
	Skips             []SkipRecord
	OmittedAttempts   int
	OmittedWaits      int
	OmittedSkips      int
	Stats             *CallStats
	Summaries         *CallSummaries
}
type CallStats struct {
	Version         int
	FailedAttempts  int
	BlockedFailures int
	Switches        int
	QueuedNS        int64
	WaitedNS        int64
}
type CallSummaries struct {
	Version  int
	Attempts AttemptSummary
	Skips    SkipSummary
	Waits    WaitSummary
}
type AttemptSummary struct {
	Buckets             []AttemptBucket
	Overflow            AttemptOverflow
	Triggers            []TriggerRef
	TriggerOverflow     int
	Slowest             []SlowCandidate
	SlowestOverflow     int
	SlowestDroppedMaxNS int64
	Watchdog            []SlowCandidate
	WatchdogOverflow    int
}
type AttemptBucket struct {
	Account, Adapter, Model string
	Category                Category
	Admission               AdmissionMode
	End                     AttemptEnd
	StopReason              StopReason
	Marks                   uint8
	Status                  int
	Count                   int
	FirstSeq, LastSeq       int
	FirstAt, LastAt         time.Time
	Truncated               bool
}
type AttemptOverflow struct {
	Count, Failed int
	FirstAt       time.Time
	LastAt        time.Time
}
type TriggerRef struct {
	Seq       int
	Account   string
	Model     string
	Start     time.Time
	Truncated bool
}
type SlowCandidate struct {
	Seq          int
	Account      string
	Model        string
	Start        time.Time
	Truncated    bool
	FirstEventNS int64
	End          AttemptEnd
	StopReason   StopReason
}
type SkipSummary struct {
	Buckets  []SkipBucket
	Overflow SkipOverflow
}
type SkipBucket struct {
	Round              int
	Account            string
	Reason             SkipReason
	Cause              string
	Count              int
	UntilMin, UntilMax time.Time
	Truncated          bool
}
type SkipOverflow struct {
	Count              int
	UntilMin, UntilMax time.Time
}
type WaitSummary struct {
	Buckets  []WaitBucket
	Overflow WaitOverflow
}
type WaitBucket struct {
	Stage     WaitStage
	Account   string
	Count     int
	TotalNS   int64
	MaxNS     int64
	FirstAt   time.Time
	LastAt    time.Time
	Truncated bool
}
type WaitOverflow struct {
	Stages []WaitStageTotal
}
type WaitStageTotal struct {
	Stage   WaitStage
	Count   int
	TotalNS int64
	MaxNS   int64
}
type AttemptRecord struct {
	Seq           int
	Round         int
	Sub           bool
	Continues     int
	Account       string
	Adapter       string
	Model         string
	UpstreamModel string
	Admission     AdmissionMode
	AdmissionWait time.Duration
	Start         time.Time
	Sent          bool
	FirstEvent    time.Duration
	Generation    time.Duration
	Reasks        int
	End           AttemptEnd
	StopReason    StopReason
	Status        int
	Category      Category
	Marks         []FailureMark
	Cooled        *Cooldown
	Probe         bool
	Breaker       BreakerChange
	Next          NextStep
	Judge         string
	RequestID     string
	Usage         Usage
	Error         string
}
type WaitRecord struct {
	Stage         WaitStage
	Account       string
	Seq           int
	Start         time.Time
	Duration      time.Duration
	Full          []string
	FullTruncated bool
}
type SkipRecord struct {
	Round   int
	Account string
	Model   string
	Reason  SkipReason
	Cause   string
	Until   time.Time
}
type AccountChange struct {
	Transition Transition
	Order      uint64
	Model      string
	Until      time.Time
	Reason     string
	Cause      ChangeCause
	Generation uint64
}
type ProcessRecord struct {
	Phase   ProcessPhase
	Version string
	Drained bool
}

type PolicySource string

const (
	PolicyFromHeader   PolicySource = "header"
	PolicyFromModel    PolicySource = "model"
	PolicyFromStandard PolicySource = "standard"
	PolicyFromProject  PolicySource = "project"
)

type DeadlineSource string

const (
	DeadlineFromHeader  DeadlineSource = "header"
	DeadlineFromPolicy  DeadlineSource = "policy"
	DeadlineFromKind    DeadlineSource = "kind"
	DeadlineFromProject DeadlineSource = "project"
)

type CallStop string

const (
	CallStopAnswered      CallStop = "answered"
	CallStopCacheHit      CallStop = "cache_hit"
	CallStopRefused       CallStop = "refused"
	CallStopFinalFailure  CallStop = "final_failure"
	CallStopFailureLimit  CallStop = "failure_limit"
	CallStopRetryBudget   CallStop = "retry_budget"
	CallStopRoundLimit    CallStop = "round_limit"
	CallStopAdmissionFull CallStop = "admission_full"
	CallStopAdapterFull   CallStop = "adapter_full"
	CallStopWaitTooLong   CallStop = "wait_too_long"
	CallStopNoCandidates  CallStop = "no_candidates"
	CallStopUnsupported   CallStop = "unsupported"
	CallStopDeadline      CallStop = "deadline"
	CallStopStalled       CallStop = "stalled"
	CallStopCallerGone    CallStop = "caller_gone"
	CallStopInternal      CallStop = "internal_error"
)

type AdmissionMode string

const (
	AdmissionImmediate AdmissionMode = "immediate"
	AdmissionQueued    AdmissionMode = "queued"
	AdmissionRPM       AdmissionMode = "rpm"
	AdmissionNone      AdmissionMode = "none"
)

type AttemptEnd string

const (
	AttemptSuccess     AttemptEnd = "success"
	AttemptFailure     AttemptEnd = "failure"
	AttemptStopped     AttemptEnd = "stopped"
	AttemptInternal    AttemptEnd = "internal_error"
	AttemptUnsupported AttemptEnd = "unsupported"
)

type FailureMark string

const (
	MarkPushback    FailureMark = "pushback"
	MarkUnreached   FailureMark = "unreached"
	MarkSkipAdapter FailureMark = "skip_adapter"
	MarkEmptyReply  FailureMark = "empty_reply"
	MarkRefused     FailureMark = "refused"
)

const (
	MarkBitPushback uint8 = 1 << iota
	MarkBitUnreached
	MarkBitSkipAdapter
	MarkBitEmptyReply
	MarkBitRefused
)

type BreakerChange string

const (
	BreakerOpened        BreakerChange = "opened"
	BreakerClosed        BreakerChange = "closed"
	BreakerProbeReturned BreakerChange = "probe_returned"
)

type NextStep string

const (
	NextAnswered   NextStep = "answered"
	NextSubAttempt NextStep = "sub_attempt"
	NextContinued  NextStep = "continued"
	NextCandidate  NextStep = "next_candidate"
	NextRound      NextStep = "new_round"
	NextEnded      NextStep = "ended"
)

type WaitStage string

const (
	WaitAdmission    WaitStage = "admission"
	WaitRPM          WaitStage = "rpm"
	WaitRound        WaitStage = "round"
	WaitQuotaRestore WaitStage = "quota_restore"
	WaitContinuation WaitStage = "continuation"
	WaitProject      WaitStage = "project"
)

type SkipReason string

const (
	SkipCooling           SkipReason = "cooling"
	SkipModelCooling      SkipReason = "model_cooling"
	SkipCredentialLocked  SkipReason = "credential_locked" //nolint:gosec
	SkipBreakerOpen       SkipReason = "breaker_open"
	SkipBreakerProbing    SkipReason = "breaker_probing"
	SkipAdapterSkipped    SkipReason = "adapter_skipped"
	SkipAdapterMissing    SkipReason = "adapter_missing"
	SkipAdapterFailed     SkipReason = "adapter_failed"
	SkipTranslatorMissing SkipReason = "translator_missing"
	SkipQueueFull         SkipReason = "queue_full"
	SkipQueueWait         SkipReason = "queue_wait"
	SkipRPM               SkipReason = "rpm"
	SkipRemoved           SkipReason = "removed"
	SkipUnusable          SkipReason = "unusable"
	SkipBreakerGate       SkipReason = "breaker_gate"
)

type Transition string

const (
	TransitionCooldown             Transition = "cooldown"
	TransitionCooldownCleared      Transition = "cooldown_cleared"
	TransitionModelCooldown        Transition = "model_cooldown"
	TransitionModelCooldownCleared Transition = "model_cooldown_cleared"
	TransitionCredentialLocked     Transition = "credential_locked"   //nolint:gosec
	TransitionCredentialUnlocked   Transition = "credential_unlocked" //nolint:gosec
	TransitionBreakerOpened        Transition = "breaker_opened"
	TransitionBreakerHalfOpen      Transition = "breaker_half_open"
	TransitionBreakerProbeReturned Transition = "breaker_probe_returned"
	TransitionBreakerClosed        Transition = "breaker_closed"
	TransitionAccountAdded         Transition = "account_added"
	TransitionAccountChanged       Transition = "account_changed"
	TransitionAccountRemoved       Transition = "account_removed"
)

type ChangeCause string

const (
	CauseAttempt          ChangeCause = "attempt"
	CauseRestoreCall      ChangeCause = "restore_call"
	CauseRestoreScheduled ChangeCause = "restore_scheduled"
	CauseRestoreManual    ChangeCause = "restore_manual"
	CauseManualClear      ChangeCause = "manual_clear"
	CauseReload           ChangeCause = "reload"
	CauseRestored         ChangeCause = "restored"
	CauseDiscovery        ChangeCause = "discovery"
)

type ProcessPhase string

const (
	ProcessStarted ProcessPhase = "start"
	ProcessStopped ProcessPhase = "stop"
)
