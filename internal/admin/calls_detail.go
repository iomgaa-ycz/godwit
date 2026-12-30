package admin

import (
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type statsJSON struct {
	FailedAttempts  int   `json:"failed_attempts"`
	BlockedFailures *int  `json:"blocked_failures"`
	Switches        int   `json:"switches"`
	QueuedMS        int64 `json:"queued_ms"`
	WaitedMS        int64 `json:"waited_ms"`
}

type attemptRecordJSON struct {
	Seq             int                  `json:"seq"`
	Round           int                  `json:"round"`
	Continues       int                  `json:"continues"`
	Reasks          int                  `json:"reasks"`
	Sub             bool                 `json:"sub"`
	Sent            bool                 `json:"sent"`
	Probe           bool                 `json:"probe"`
	Account         *string              `json:"account"`
	Adapter         *string              `json:"adapter"`
	Model           *string              `json:"model"`
	UpstreamModel   *string              `json:"upstream_model"`
	Admission       *string              `json:"admission"`
	StopReason      *string              `json:"stop_reason"`
	Category        *string              `json:"category"`
	Breaker         *string              `json:"breaker"`
	Judge           *string              `json:"judge"`
	Status          *int                 `json:"status"`
	Start           *string              `json:"start"`
	End             *string              `json:"end"`
	Next            *string              `json:"next"`
	Marks           []string             `json:"marks"`
	Cooled          *cooldownJSON        `json:"cooled"`
	Usage           map[string]usageJSON `json:"usage"`
	CostMicros      *int64               `json:"cost_micros"`
	ListCostMicros  *int64               `json:"list_cost_micros"`
	PriceSource     *string              `json:"price_source"`
	AdmissionWaitMS int64                `json:"admission_wait_ms"`
	FirstEventMS    *int64               `json:"first_event_ms"`
	GenerationMS    int64                `json:"generation_ms"`
	Error           *string              `json:"error"`
	RequestID       *string              `json:"request_id"`
}

type waitRecordJSON struct {
	Stage      string  `json:"stage"`
	Account    *string `json:"account"`
	Seq        int     `json:"seq"`
	Start      *string `json:"start"`
	DurationMS *int64  `json:"duration_ms"`
}

type skipRecordJSON struct {
	Round   int     `json:"round"`
	Account *string `json:"account"`
	Model   *string `json:"model"`
	Reason  *string `json:"reason"`
	Cause   *string `json:"cause"`
	Until   *string `json:"until"`
}

type callDetail struct {
	SnapshotAt string `json:"snapshot_at"`
	currencyJSON
	callRow
	PriceVersion      *string             `json:"price_version"`
	Message           *string             `json:"message"`
	UpstreamErrorBody *bool               `json:"upstream_error_body"`
	SentHeaders       map[string]string   `json:"sent_headers"`
	ReleasedAt        *string             `json:"released_at"`
	Keepalives        *int                `json:"keepalives"`
	RetryAfterS       *int64              `json:"retry_after_s"`
	AttemptRecords    []attemptRecordJSON `json:"attempt_records"`
	Waits             []waitRecordJSON    `json:"waits"`
	Skips             []skipRecordJSON    `json:"skips"`
	OmittedAttempts   *int                `json:"omitted_attempts"`
	OmittedWaits      *int                `json:"omitted_waits"`
	OmittedSkips      *int                `json:"omitted_skips"`
	DetailAvailable   bool                `json:"detail_available"`
	Stats             *statsJSON          `json:"stats"`
	Summaries         *summariesJSON      `json:"summaries"`
}

func firstEvent(d time.Duration) *int64 {
	if d <= 0 {
		return nil
	}
	ms := millis(d)
	return &ms
}

func (b rowBuilder) endedAttempt(kind string, a contract.AttemptRecord) attemptRecordJSON {
	return attemptRecordJSON{
		Seq: a.Seq, Round: a.Round, Continues: a.Continues, Reasks: a.Reasks, Sub: a.Sub, Sent: a.Sent, Probe: a.Probe,
		Account: textOrNull(a.Account), Adapter: textOrNull(a.Adapter), Model: textOrNull(a.Model), UpstreamModel: textOrNull(a.UpstreamModel),
		Admission: textOrNull(string(a.Admission)), StopReason: textOrNull(string(a.StopReason)), Category: textOrNull(string(a.Category)),
		Breaker: textOrNull(string(a.Breaker)), Judge: textOrNull(a.Judge), Status: intOrNull(a.Status), Start: recordTime(a.Start),
		End: textOrNull(string(a.End)), Next: textOrNull(string(a.Next)), Marks: marksOf(a.Marks), Cooled: cooldownOf(a.Cooled), Usage: b.usage(kind, a.Usage),
		AdmissionWaitMS: millis(a.AdmissionWait), FirstEventMS: firstEvent(a.FirstEvent), GenerationMS: millis(a.Generation),
		Error: textOrNull(a.Error), RequestID: textOrNull(a.RequestID),
	}
}

func (b rowBuilder) runningAttempt(kind string, a ledgerapi.AdminAttempt) attemptRecordJSON {
	out := attemptRecordJSON{
		Seq: a.Seq, Round: a.Round, Continues: a.Continues, Reasks: a.Reasks, Sub: a.Sub, Sent: a.Sent, Probe: a.Probe,
		Account: textOrNull(a.Account), Adapter: textOrNull(a.Adapter), Model: textOrNull(a.Model), UpstreamModel: textOrNull(a.UpstreamModel),
		Admission: textOrNull(string(a.Admission)), StopReason: textOrNull(string(a.StopReason)), Category: textOrNull(string(a.Category)),
		Breaker: textOrNull(string(a.Breaker)), Judge: textOrNull(a.Judge), Status: intOrNull(a.Status), Start: recordTime(a.Start),
		End: textOrNull(string(a.End)), Marks: marksOf(a.Marks), Cooled: cooldownOf(a.Cooled), Usage: b.usage(kind, a.Usage),
		AdmissionWaitMS: millis(a.AdmissionWait), GenerationMS: millis(a.Generation),
	}
	if a.Next != nil {
		out.Next = textOrNull(string(*a.Next))
	}
	if a.FirstEvent != nil {
		ms := millis(*a.FirstEvent)
		out.FirstEventMS = &ms
	}
	return out
}

func waitMS(d *time.Duration) *int64 {
	if d == nil {
		return nil
	}
	ms := millis(*d)
	return &ms
}

func (b rowBuilder) endedDetail(s ledgerapi.Summary) callDetail {
	c := s.Record.Call
	facts, cost := b.priced(s)
	out := callDetail{SnapshotAt: snapshotTime(b.now), currencyJSON: currencyOf(b.display), callRow: b.endedRow(s, cost), PriceVersion: textOrNull(cost.PriceVersion), DetailAvailable: true}
	out.Message, out.UpstreamErrorBody = textOrNull(c.Message), &c.UpstreamErrorBody
	out.SentHeaders = map[string]string{}
	for k, v := range c.SentHeaders {
		out.SentHeaders[k] = v
	}
	keepalives := c.Keepalives
	out.ReleasedAt, out.Keepalives, out.RetryAfterS = recordTime(c.Released), &keepalives, ceilSeconds(c.RetryAfter)
	out.AttemptRecords = make([]attemptRecordJSON, len(c.Attempts))
	for i, a := range c.Attempts {
		out.AttemptRecords[i] = b.endedAttempt(c.CallKind, a)
		amount, list, source := cost.Attempt(facts.Attempts[i])
		out.AttemptRecords[i].CostMicros, out.AttemptRecords[i].ListCostMicros, out.AttemptRecords[i].PriceSource = amount.Pointer(), list.Pointer(), textOrNull(source)
	}
	out.Waits = make([]waitRecordJSON, len(c.Waits))
	for i, w := range c.Waits {
		d := w.Duration
		out.Waits[i] = waitRecordJSON{Stage: string(w.Stage), Account: textOrNull(w.Account), Seq: w.Seq, Start: recordTime(w.Start), DurationMS: waitMS(&d)}
	}
	out.Skips = make([]skipRecordJSON, len(c.Skips))
	for i, k := range c.Skips {
		out.Skips[i] = skipRecordJSON{Round: k.Round, Account: textOrNull(k.Account), Model: textOrNull(k.Model), Reason: textOrNull(string(k.Reason)), Cause: textOrNull(k.Cause), Until: recordTime(k.Until)}
	}
	omittedAttempts, omittedWaits, omittedSkips := c.OmittedAttempts, c.OmittedWaits, c.OmittedSkips
	out.OmittedAttempts, out.OmittedWaits, out.OmittedSkips = &omittedAttempts, &omittedWaits, &omittedSkips
	if s.Exact {
		blocked := s.BlockedFailures
		out.Stats = &statsJSON{FailedAttempts: s.FailedAttempts, BlockedFailures: &blocked, Switches: s.Switches, QueuedMS: out.QueuedMS, WaitedMS: out.WaitedMS}
		out.Summaries = summariesOf(c.Summaries)
	}
	return out
}

func (b rowBuilder) runningDetail(d ledgerapi.AdminCallDetail, events []callEvent) callDetail {
	row := b.running(d)
	row.Events = events
	out := callDetail{SnapshotAt: snapshotTime(b.now), currencyJSON: currencyOf(b.display), callRow: row, DetailAvailable: d.Detail}
	if c := d.Call; c.Stats != nil && c.Stats.Version == 1 {
		out.Stats = &statsJSON{FailedAttempts: c.Stats.FailedAttempts, Switches: c.Stats.Switches, QueuedMS: row.QueuedMS, WaitedMS: row.WaitedMS}
	}
	if !d.Detail {
		return out
	}
	out.AttemptRecords = make([]attemptRecordJSON, len(d.Attempts))
	for i, a := range d.Attempts {
		out.AttemptRecords[i] = b.runningAttempt(d.Call.CallKind, a)
	}
	out.Waits = make([]waitRecordJSON, len(d.Waits))
	for i, w := range d.Waits {
		out.Waits[i] = waitRecordJSON{Stage: string(w.Stage), Account: textOrNull(w.Account), Seq: w.Seq, Start: recordTime(w.Start), DurationMS: waitMS(w.Duration)}
	}
	out.Skips = make([]skipRecordJSON, len(d.Skips))
	for i, k := range d.Skips {
		out.Skips[i] = skipRecordJSON{Round: k.Round, Account: textOrNull(k.Account), Model: textOrNull(k.Model), Reason: textOrNull(string(k.Reason)), Cause: textOrNull(k.Cause), Until: recordTime(k.Until)}
	}
	out.OmittedAttempts, out.OmittedWaits, out.OmittedSkips = &d.OmittedAttempts, &d.OmittedWaits, &d.OmittedSkips
	out.Summaries = summariesOf(d.Summaries)
	return out
}
