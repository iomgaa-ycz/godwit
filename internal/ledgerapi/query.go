package ledgerapi

import (
	"context"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const ServiceName = "ledger.query"

const (
	SortCost     = "cost"
	SortListCost = "list_cost"
)

type Service interface {
	Query(ctx context.Context, qctx QueryContext, req Request) (Result, error)
}

type QueryContext struct {
	Now          time.Time
	Inflight     *InflightSnapshot
	EventConfig  *EventConfig
	ProcessStart time.Time
	Evidence     HostEvidence
}

func (q QueryContext) Bypass() bool { return q.Inflight != nil || q.EventConfig != nil }

type Window struct{ From, Until time.Time }

type Filter struct {
	Project, DeclaredProject, KeyID, Session, Model, Policy, PolicySource   string
	CallKind, Protocol, Ingress, Outcome, Reason, Code, Stop                string
	Account, Adapter, CandidateModel, Category, Mark, Admission, SkipReason string
	Status, UpstreamStatus                                                  int
	Stream, CacheHit, DirectKey, FailedAttempts, Switched                   *bool
	CodeMissing, Queued, Waited                                             *bool
	ProjectNone, DeclaredProjectNone                                        bool
	Segment, CallID, DeadlineSource                                         string
	Event, EventImpact                                                      string
	WhileFull                                                               string
	KeyIDs                                                                  *[]string
	PricingStatus                                                           string
	CostMissing, ListUnpriced                                               *bool
}

type Request struct {
	Kind          string
	Window        Window
	Filter        Filter
	CallID        string
	ProcessStart  time.Time
	ProcessGiven  bool
	UntilGiven    bool
	Sort          string
	Desc          bool
	Offset, Limit int
	Dimension     string
	Measure       string
	Event         *EventQuery
	WithEvents    bool
	Currency      string
}

type Record = contract.Record

type Summary struct {
	Record                    Record
	Day                       string
	Offset                    int64
	Segment                   int
	DayGeneration             uint64
	Attempts, BlockedFailures int
	Switched                  bool
	Exact                     bool
	UnknownVersion            bool
	FailedAttempts            int
	Switches                  int
	QueuedNS                  int64
	WaitedNS                  int64
	Cost                      *pricingapi.CallCost `json:",omitempty"`
}

type WaitStats struct {
	Count, Samples          int
	Total, Median, P95, Max time.Duration
}

type Group struct {
	Key                                                                  string
	KeyNull                                                              bool
	Calls, Attempts, FailedAttempts, BlockedFailures, Switches, Sessions int
	SwitchedCalls, QueuedCalls, WaitedCalls                              int
	Segments, Outcomes, Codes, BlockedByCategory                         map[string]int
	CallHours                                                            float64
	Usage                                                                contract.Usage
	UsageKinds                                                           map[string][]string
	AttemptUsage                                                         map[string]float64
	Waits                                                                map[string]WaitStats
	WaitsPartial                                                         bool
	LastCallAt                                                           time.Time
	Buckets                                                              []Bucket
	Cost                                                                 *pricingapi.Totals
}

type Bucket struct {
	At       time.Time
	Calls    int
	Segments map[string]int
	Cost     pricingapi.Amount
	ListCost pricingapi.Amount
}

type Status struct {
	Ready                                            bool
	FirstDay, LastDay                                string
	Earliest                                         time.Time
	WriteFailures, MaintenanceFailures, SkippedLines uint64
	Calls, Events                                    int
	IndexBytes                                       int
	CallsTrimmed                                     bool
	CallsTrimmedCount                                uint64
	EventsTrimmed                                    bool
	EventsTrimmedCount                               uint64
	EventIndexBytes                                  int64
	EventFloor                                       time.Time
}

type Result struct {
	Window      Window
	Calls       []Summary
	Total       int
	Record      *Record
	Cost        *pricingapi.CallCost
	Overall     Group
	Groups      []Group
	BucketWidth time.Duration
	Events      []Record
	Status      Status
	PoolEvents  []PoolEvent
	EventImpact *EventImpact
	CallEvents  []CallEvents
	Partial     bool
	Clipped     bool
}
