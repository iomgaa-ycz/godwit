package admin

type myUsage struct {
	Value  float64 `json:"value"`
	Unit   *string `json:"unit"`
	Source string  `json:"source"`
}

func myUsageOf(in map[string]usageJSON) map[string]myUsage {
	out := make(map[string]myUsage, len(in))
	for name, u := range in {
		out[name] = myUsage(u)
	}
	return out
}

type myLastFailure struct {
	Account  *string  `json:"account"`
	Model    *string  `json:"model"`
	Status   *int     `json:"status"`
	Category *string  `json:"category"`
	Marks    []string `json:"marks"`
	At       *string  `json:"at"`
}

type myCallRow struct {
	ID              string             `json:"id"`
	ProcessStart    string             `json:"process_start"`
	StartedAt       *string            `json:"started_at"`
	EndedAt         *string            `json:"ended_at"`
	Project         *string            `json:"project"`
	DeclaredProject *string            `json:"declared_project"`
	KeyID           *string            `json:"key_id"`
	Session         *string            `json:"session"`
	CallKind        *string            `json:"call_kind"`
	Protocol        *string            `json:"protocol"`
	Ingress         *string            `json:"ingress"`
	Stream          bool               `json:"stream"`
	CacheHit        bool               `json:"cache_hit"`
	DirectKey       bool               `json:"direct_key"`
	Model           *string            `json:"model"`
	ServedModel     *string            `json:"served_model"`
	Policy          *string            `json:"policy"`
	PolicySource    *string            `json:"policy_source"`
	DeadlineS       *int64             `json:"deadline_s"`
	DeadlineSource  *string            `json:"deadline_source"`
	Outcome         *string            `json:"outcome"`
	Reason          *string            `json:"reason"`
	Code            *string            `json:"code"`
	Stop            *string            `json:"stop"`
	Status          *int               `json:"status"`
	Segment         *string            `json:"segment"`
	Attempts        int                `json:"attempts"`
	FailedAttempts  int                `json:"failed_attempts"`
	BlockedFailures *int               `json:"blocked_failures"`
	Switches        int                `json:"switches"`
	QueuedMS        int64              `json:"queued_ms"`
	WaitedMS        int64              `json:"waited_ms"`
	DurationMS      int64              `json:"duration_ms"`
	Usage           map[string]myUsage `json:"usage"`
	ListCostMicros  *int64             `json:"list_cost_micros"`
	ListUnpriced    *bool              `json:"list_unpriced"`
	Phase           *string            `json:"phase"`
	Stage           *string            `json:"stage"`
	PhaseMS         *int64             `json:"phase_ms"`
	NextAttemptAt   *string            `json:"next_attempt_at"`
	Account         *string            `json:"account"`
	LastFailure     *myLastFailure     `json:"last_failure"`
}

func (s memberScope) callRow(r callRow) myCallRow {
	out := myCallRow{
		ID: r.ID, ProcessStart: r.ProcessStart, StartedAt: r.StartedAt, EndedAt: r.EndedAt, Project: r.Project, DeclaredProject: r.DeclaredProject,
		KeyID: r.KeyID, Session: r.Session, CallKind: r.CallKind, Protocol: r.Protocol, Ingress: r.Ingress, Stream: r.Stream, CacheHit: r.CacheHit, DirectKey: r.DirectKey,
		Model: r.Model, ServedModel: r.ServedModel, Policy: r.Policy, PolicySource: r.PolicySource, DeadlineS: r.DeadlineS, DeadlineSource: r.DeadlineSource,
		Outcome: r.Outcome, Reason: r.Reason, Code: r.Code, Stop: r.Stop, Status: r.Status, Segment: r.Segment,
		Attempts: r.Attempts, FailedAttempts: r.FailedAttempts, BlockedFailures: r.BlockedFailures, Switches: r.Switches,
		QueuedMS: r.QueuedMS, WaitedMS: r.WaitedMS, DurationMS: r.DurationMS, Usage: myUsageOf(r.Usage), ListCostMicros: r.ListCostMicros, ListUnpriced: r.ListUnpriced,
		Phase: r.Phase, Stage: r.Stage, PhaseMS: r.PhaseMS, NextAttemptAt: r.NextAttemptAt, Account: s.account(r.Account),
	}
	if f := r.LastFailure; f != nil {
		out.LastFailure = &myLastFailure{Account: s.account(f.Account), Model: f.Model, Status: f.Status, Category: f.Category, Marks: f.Marks, At: f.At}
	}
	return out
}

type myCallStats struct {
	FailedAttempts  int   `json:"failed_attempts"`
	BlockedFailures *int  `json:"blocked_failures"`
	Switches        int   `json:"switches"`
	QueuedMS        int64 `json:"queued_ms"`
	WaitedMS        int64 `json:"waited_ms"`
}

type myCooldown struct {
	Scope  string  `json:"scope"`
	Model  *string `json:"model"`
	Reason *string `json:"reason"`
	Until  *string `json:"until"`
}

type myAttemptRecord struct {
	Seq             int                `json:"seq"`
	Round           int                `json:"round"`
	Continues       int                `json:"continues"`
	Reasks          int                `json:"reasks"`
	Sub             bool               `json:"sub"`
	Sent            bool               `json:"sent"`
	Probe           bool               `json:"probe"`
	Account         *string            `json:"account"`
	Model           *string            `json:"model"`
	UpstreamModel   *string            `json:"upstream_model"`
	Admission       *string            `json:"admission"`
	StopReason      *string            `json:"stop_reason"`
	Category        *string            `json:"category"`
	Breaker         *string            `json:"breaker"`
	Judge           *string            `json:"judge"`
	Status          *int               `json:"status"`
	Start           *string            `json:"start"`
	End             *string            `json:"end"`
	Next            *string            `json:"next"`
	Marks           []string           `json:"marks"`
	Cooled          *myCooldown        `json:"cooled"`
	Usage           map[string]myUsage `json:"usage"`
	ListCostMicros  *int64             `json:"list_cost_micros"`
	AdmissionWaitMS int64              `json:"admission_wait_ms"`
	FirstEventMS    *int64             `json:"first_event_ms"`
	GenerationMS    int64              `json:"generation_ms"`
}

type myWaitRecord struct {
	Stage      string  `json:"stage"`
	Account    *string `json:"account"`
	Seq        int     `json:"seq"`
	Start      *string `json:"start"`
	DurationMS *int64  `json:"duration_ms"`
}

type myCallDetail struct {
	SnapshotAt string `json:"snapshot_at"`
	currencyJSON
	myCallRow
	SentHeaders     map[string]string `json:"sent_headers"`
	ReleasedAt      *string           `json:"released_at"`
	Keepalives      *int              `json:"keepalives"`
	RetryAfterS     *int64            `json:"retry_after_s"`
	AttemptRecords  []myAttemptRecord `json:"attempt_records"`
	Waits           []myWaitRecord    `json:"waits"`
	OmittedAttempts *int              `json:"omitted_attempts"`
	OmittedWaits    *int              `json:"omitted_waits"`
	DetailAvailable bool              `json:"detail_available"`
	Stats           *myCallStats      `json:"stats"`
}

const sentAccountHeader = "X-Godwit-Account"

var mySentHeaders = []string{"X-Godwit-Call-Id", "X-Godwit-Outcome", "X-Godwit-Policy", "X-Godwit-Model", "X-Godwit-Upstream-Model", "X-Godwit-Project"}

func (s memberScope) callDetail(d callDetail) myCallDetail {
	out := myCallDetail{
		SnapshotAt: d.SnapshotAt, currencyJSON: d.currencyJSON, myCallRow: s.callRow(d.callRow), SentHeaders: s.sentHeaders(d.SentHeaders), ReleasedAt: d.ReleasedAt, Keepalives: d.Keepalives,
		RetryAfterS: d.RetryAfterS, OmittedAttempts: d.OmittedAttempts, OmittedWaits: d.OmittedWaits, DetailAvailable: d.DetailAvailable,
	}
	if d.Stats != nil {
		out.Stats = &myCallStats{FailedAttempts: d.Stats.FailedAttempts, BlockedFailures: d.Stats.BlockedFailures, Switches: d.Stats.Switches, QueuedMS: d.Stats.QueuedMS, WaitedMS: d.Stats.WaitedMS}
	}
	if d.AttemptRecords != nil {
		out.AttemptRecords = make([]myAttemptRecord, len(d.AttemptRecords))
		for i, a := range d.AttemptRecords {
			out.AttemptRecords[i] = s.attempt(d.CallKind, a)
		}
	}
	if d.Waits != nil {
		out.Waits = make([]myWaitRecord, len(d.Waits))
		for i, w := range d.Waits {
			out.Waits[i] = myWaitRecord{Stage: w.Stage, Account: s.account(w.Account), Seq: w.Seq, Start: w.Start, DurationMS: w.DurationMS}
		}
	}
	return out
}

func memberJudge(callKind *string, a attemptRecordJSON) *string {
	if a.Judge == nil || callKind == nil || *a.Judge != *callKind {
		return nil
	}
	return a.Judge
}

func (s memberScope) attempt(callKind *string, a attemptRecordJSON) myAttemptRecord {
	out := myAttemptRecord{
		Seq: a.Seq, Round: a.Round, Continues: a.Continues, Reasks: a.Reasks, Sub: a.Sub, Sent: a.Sent, Probe: a.Probe, Account: s.account(a.Account),
		Model: a.Model, UpstreamModel: a.UpstreamModel, Admission: a.Admission, StopReason: a.StopReason, Category: a.Category, Breaker: a.Breaker, Judge: memberJudge(callKind, a),
		Status: a.Status, Start: a.Start, End: a.End, Next: a.Next, Marks: a.Marks, Usage: myUsageOf(a.Usage), ListCostMicros: a.ListCostMicros,
		AdmissionWaitMS: a.AdmissionWaitMS, FirstEventMS: a.FirstEventMS, GenerationMS: a.GenerationMS,
	}
	if a.Cooled != nil {
		out.Cooled = &myCooldown{Scope: a.Cooled.Scope, Model: a.Cooled.Model, Reason: a.Cooled.Reason, Until: a.Cooled.Until}
	}
	return out
}

func (s memberScope) sentHeaders(sent map[string]string) map[string]string {
	if sent == nil {
		return nil
	}
	out := map[string]string{}
	for _, name := range mySentHeaders {
		if value, ok := sent[name]; ok {
			out[name] = value
		}
	}
	if id, ok := sent[sentAccountHeader]; ok && s.sees(id) {
		out[sentAccountHeader] = id
	}
	return out
}
