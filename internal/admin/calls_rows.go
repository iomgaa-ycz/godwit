package admin

import (
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

const recordLayout = "2006-01-02T15:04:05.000Z"

func recordTime(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.UTC().Format(recordLayout)
	return &s
}

func textOrNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func intOrNull(n int) *int {
	if n < 100 || n > 599 {
		return nil
	}
	return &n
}

func millis(d time.Duration) int64 { return int64(d / time.Millisecond) }

func ceilSeconds(d time.Duration) *int64 {
	if d <= 0 {
		return nil
	}
	n := int64(d / time.Second)
	if d%time.Second != 0 {
		n++
	}
	return &n
}

type usageJSON struct {
	Value  float64 `json:"value"`
	Unit   *string `json:"unit"`
	Source string  `json:"source"`
}

type callEvent struct {
	ID     string `json:"id"`
	Impact string `json:"impact"`
}

type lastFailureJSON struct {
	Account  *string  `json:"account"`
	Model    *string  `json:"model"`
	Status   *int     `json:"status"`
	Category *string  `json:"category"`
	Marks    []string `json:"marks"`
	At       *string  `json:"at"`
}

type callCostJSON struct {
	CostMicros        *int64  `json:"cost_micros"`
	ListCostMicros    *int64  `json:"list_cost_micros"`
	FailedCostMicros  *int64  `json:"failed_cost_micros"`
	BlockedCostMicros *int64  `json:"blocked_cost_micros"`
	PricingStatus     *string `json:"pricing_status"`
	ListUnpriced      *bool   `json:"list_unpriced"`
}

func callCostOf(e pricingapi.Evaluation) callCostJSON {
	return callCostJSON{
		CostMicros: e.Cost.Pointer(), ListCostMicros: e.ListCost.Pointer(), FailedCostMicros: e.FailedCost.Pointer(), BlockedCostMicros: e.BlockedCost.Pointer(),
		PricingStatus: textOrNull(e.Status), ListUnpriced: e.ListUnpricedFlag(),
	}
}

type callRow struct {
	ID              string               `json:"id"`
	ProcessStart    string               `json:"process_start"`
	StartedAt       *string              `json:"started_at"`
	EndedAt         *string              `json:"ended_at"`
	Project         *string              `json:"project"`
	DeclaredProject *string              `json:"declared_project"`
	KeyID           *string              `json:"key_id"`
	Session         *string              `json:"session"`
	CallKind        *string              `json:"call_kind"`
	Protocol        *string              `json:"protocol"`
	Ingress         *string              `json:"ingress"`
	Stream          bool                 `json:"stream"`
	CacheHit        bool                 `json:"cache_hit"`
	DirectKey       bool                 `json:"direct_key"`
	Model           *string              `json:"model"`
	ServedModel     *string              `json:"served_model"`
	Policy          *string              `json:"policy"`
	PolicySource    *string              `json:"policy_source"`
	DeadlineS       *int64               `json:"deadline_s"`
	DeadlineSource  *string              `json:"deadline_source"`
	Outcome         *string              `json:"outcome"`
	Reason          *string              `json:"reason"`
	Code            *string              `json:"code"`
	Stop            *string              `json:"stop"`
	Status          *int                 `json:"status"`
	Segment         *string              `json:"segment"`
	Attempts        int                  `json:"attempts"`
	FailedAttempts  int                  `json:"failed_attempts"`
	BlockedFailures *int                 `json:"blocked_failures"`
	Switches        int                  `json:"switches"`
	QueuedMS        int64                `json:"queued_ms"`
	WaitedMS        int64                `json:"waited_ms"`
	DurationMS      int64                `json:"duration_ms"`
	Usage           map[string]usageJSON `json:"usage"`
	callCostJSON
	AttemptPath   []any            `json:"attempt_path"`
	Account       *string          `json:"account"`
	Events        []callEvent      `json:"events"`
	Phase         *string          `json:"phase"`
	Stage         *string          `json:"stage"`
	PhaseMS       *int64           `json:"phase_ms"`
	NextAttemptAt *string          `json:"next_attempt_at"`
	LastFailure   *lastFailureJSON `json:"last_failure"`
}

type rowBuilder struct {
	now     time.Time
	units   map[string]map[string]string
	display pricingapi.Display
}

func newRowBuilder(now time.Time, kinds []ledgerapi.AdminCallKindMeasures) rowBuilder {
	units := make(map[string]map[string]string, len(kinds))
	for _, k := range kinds {
		m := make(map[string]string, len(k.Measures))
		for _, measure := range k.Measures {
			m[measure.Name] = string(measure.Unit)
		}
		units[k.CallKind] = m
	}
	return rowBuilder{now: now, units: units}
}

func (b rowBuilder) usage(kind string, u contract.Usage) map[string]usageJSON {
	out := make(map[string]usageJSON, len(u))
	for name, q := range u {
		var unit *string
		if v, ok := b.units[kind][name]; ok {
			unit = &v
		}
		out[name] = usageJSON{Value: q.Value, Unit: unit, Source: string(q.Source)}
	}
	return out
}

func (b rowBuilder) priced(s ledgerapi.Summary) (pricingapi.CallFacts, pricingapi.Evaluation) {
	facts := pricingapi.FactsOf(s.Record, s.Cost)
	return facts, pricingapi.Evaluate(b.display.Currency, facts, pricingapi.Subset{})
}

func (b rowBuilder) ended(s ledgerapi.Summary) callRow {
	_, cost := b.priced(s)
	return b.endedRow(s, cost)
}

func (b rowBuilder) endedRow(s ledgerapi.Summary, cost pricingapi.Evaluation) callRow {
	rec := s.Record
	c := rec.Call
	if c == nil {
		c = &contract.CallRecord{}
	}
	segment := ledgerapi.SegmentOf(s)
	blocked := s.BlockedFailures
	servedModel := ""
	if rec.AccountID != "" {
		for i := len(c.Attempts) - 1; i >= 0; i-- {
			if c.Attempts[i].Account == rec.AccountID {
				servedModel = c.Attempts[i].Model
				break
			}
		}
	}
	return callRow{
		ID: rec.CallID, ProcessStart: snapshotTime(rec.ProcessStart), StartedAt: recordTime(c.Start), EndedAt: recordTime(rec.At),
		Project: textOrNull(c.Project), DeclaredProject: textOrNull(c.DeclaredProject), KeyID: textOrNull(c.KeyID), Session: textOrNull(c.Session),
		CallKind: textOrNull(c.CallKind), Protocol: textOrNull(c.Protocol), Ingress: textOrNull(c.Ingress),
		Stream: c.Stream, CacheHit: c.CacheHit, DirectKey: rec.DirectKey, Model: textOrNull(c.Model), ServedModel: textOrNull(servedModel),
		Policy: textOrNull(c.Policy), PolicySource: textOrNull(string(c.PolicySource)), DeadlineS: ceilSeconds(c.Deadline), DeadlineSource: textOrNull(string(c.DeadlineSource)),
		Outcome: textOrNull(string(rec.Outcome)), Reason: textOrNull(string(c.Reason)), Code: textOrNull(c.Code), Stop: textOrNull(string(c.Stop)),
		Status: intOrNull(rec.Status), Segment: &segment, Attempts: s.Attempts, FailedAttempts: s.FailedAttempts, BlockedFailures: &blocked, Switches: s.Switches,
		QueuedMS: millis(time.Duration(s.QueuedNS)), WaitedMS: millis(time.Duration(s.WaitedNS)), DurationMS: millis(max(rec.At.Sub(c.Start), 0)),
		Usage: b.usage(c.CallKind, rec.Usage), callCostJSON: callCostOf(cost), AttemptPath: endedPath(c), Account: textOrNull(rec.AccountID),
	}
}

func (b rowBuilder) running(d ledgerapi.AdminCallDetail) callRow {
	c := d.Call
	cache := false
	phase := string(c.Phase)
	var phaseMS int64
	if !c.PhaseStart.IsZero() {
		phaseMS = millis(max(b.now.Sub(c.PhaseStart), 0))
	}
	row := callRow{
		ID: c.ID, ProcessStart: snapshotTime(c.ProcessStart), StartedAt: recordTime(c.Start),
		Project: textOrNull(c.Project), KeyID: textOrNull(c.KeyID), Session: textOrNull(c.Session), CallKind: textOrNull(c.CallKind),
		Protocol: textOrNull(c.Protocol), Ingress: textOrNull(c.Ingress), Stream: c.Stream, CacheHit: cache, DirectKey: c.DirectKey,
		Model: textOrNull(c.Model), ServedModel: textOrNull(c.ServedModel), Policy: textOrNull(c.Policy), PolicySource: textOrNull(string(c.PolicySource)),
		DeadlineS: ceilSeconds(c.Deadline), DeadlineSource: textOrNull(string(c.DeadlineSource)), Attempts: c.Attempts,
		QueuedMS: millis(time.Duration(c.QueuedNS(b.now))), WaitedMS: millis(time.Duration(c.WaitedNS(b.now))), DurationMS: millis(max(b.now.Sub(c.Start), 0)),
		Usage: b.usage(c.CallKind, c.Usage), Account: textOrNull(c.Account), Phase: &phase, Stage: textOrNull(string(c.Stage)), PhaseMS: &phaseMS,
		NextAttemptAt: recordTime(c.NextAttemptAt),
	}
	if c.Stats != nil && c.Stats.Version == 1 {
		row.FailedAttempts, row.Switches = c.Stats.FailedAttempts, c.Stats.Switches
	}
	if f := c.LastFailure; f != nil {
		marks := make([]string, len(f.Marks))
		for i, m := range f.Marks {
			marks[i] = string(m)
		}
		row.LastFailure = &lastFailureJSON{Account: textOrNull(f.Account), Model: textOrNull(f.Model), Status: intOrNull(f.Status), Category: textOrNull(string(f.Category)), Marks: marks, At: recordTime(f.At)}
	}
	if d.Detail {
		row.AttemptPath = runningPath(d)
	}
	return row
}

func callEventsOf(item *ledgerapi.CallEvents) []callEvent {
	if item == nil || item.Undetermined {
		return nil
	}
	out := make([]callEvent, len(item.Events))
	for i, e := range item.Events {
		out[i] = callEvent{ID: e.ID, Impact: e.Impact}
	}
	return out
}
