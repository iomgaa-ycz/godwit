package ledgerapi

import (
	"errors"
	"time"
)

const (
	KindPoolEvents  = "pool_events"
	KindEventImpact = "event_impact"
	KindCallEvents  = "call_events"
)

const (
	PoolEventQuota     = "quota_exhausted"
	PoolEventRateLimit = "rate_limited"
	PoolEventDown      = "upstream_down"
	PoolEventLocked    = "credential_locked"
	PoolEventSlow      = "slow_first_token"
)

const (
	ChannelCooldown   = "cooldown"
	ChannelBreaker    = "breaker"
	ChannelCredential = "credential"
)

const (
	ImpactAbsorbed     = "absorbed"
	ImpactWaited       = "waited"
	ImpactUnsaved      = "unsaved"
	ImpactOther        = "other"
	ImpactMoved        = "moved"
	ImpactStillWaiting = "still_waiting"
)

const (
	RecoveryOver   = "over"
	RecoveryOpen   = "open"
	RecoveryPerson = "person"
)

func PoolEventKinds() []string {
	return []string{PoolEventQuota, PoolEventRateLimit, PoolEventDown, PoolEventLocked, PoolEventSlow}
}

var (
	ErrEventNotFound = errors.New("ledger: event not found")
	ErrBadEventID    = errors.New("ledger: malformed event id")
	ErrBadKind       = errors.New("ledger: unsupported event kind filter")
)

type AccountSpan struct {
	Account, Channel string
	Start, End       time.Time
}

type PoolEvent struct {
	ID, Kind           string
	Start, End         time.Time
	Accounts, Models   []string
	Policies, Projects []string
	AccountSpans       []AccountSpan
	AffectedCalls      int
	Recovery           string
	RecoversAt         time.Time
}

type ImpactGroup struct {
	Project, Impact, Code, Policy string
	Calls                         int
}

type EventImpact struct {
	Event    PoolEvent
	Groups   []ImpactGroup
	Finished map[string]int
	Running  map[string]int
}

type CallKey struct {
	ProcessStart time.Time
	CallID       string
}

type CallEvent struct {
	ID, Impact string
}

type CallEvents struct {
	Key          CallKey
	Events       []CallEvent
	Undetermined bool
}

type EventQuery struct {
	ID       string
	Kinds    []string
	Ongoing  *bool
	CallKeys []CallKey
}
