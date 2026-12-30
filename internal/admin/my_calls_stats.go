package admin

import (
	"net/http"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type myStatsWait struct {
	Count    int64  `json:"count"`
	TotalMS  int64  `json:"total_ms"`
	MedianMS *int64 `json:"median_ms"`
	P95MS    *int64 `json:"p95_ms"`
	MaxMS    int64  `json:"max_ms"`
}

type myStatsMetrics struct {
	Calls             int                     `json:"calls"`
	Segments          map[string]int          `json:"segments"`
	Outcomes          map[string]int          `json:"outcomes"`
	Codes             map[string]int          `json:"codes"`
	Attempts          int                     `json:"attempts"`
	FailedAttempts    int                     `json:"failed_attempts"`
	BlockedFailures   int                     `json:"blocked_failures"`
	BlockedByCategory map[string]int          `json:"blocked_by_category"`
	Switches          int                     `json:"switches"`
	SwitchedCalls     int                     `json:"switched_calls"`
	QueuedCalls       int                     `json:"queued_calls"`
	WaitedCalls       int                     `json:"waited_calls"`
	CallHours         float64                 `json:"call_hours"`
	Sessions          int                     `json:"sessions"`
	Usage             map[string]myUsage      `json:"usage"`
	ListCostMicros    *int64                  `json:"list_cost_micros"`
	ListUnpricedCalls *int                    `json:"list_unpriced_calls"`
	CostMissingCalls  *int                    `json:"cost_missing_calls"`
	Waits             *map[string]myStatsWait `json:"waits,omitempty"`
	WaitsPartial      bool                    `json:"waits_partial"`
	LastCallAt        *string                 `json:"last_call_at"`
}

type myStatsBucket struct {
	From           string         `json:"from"`
	To             string         `json:"to"`
	Calls          int            `json:"calls"`
	Segments       map[string]int `json:"segments"`
	ListCostMicros *int64         `json:"list_cost_micros"`
}

type myStatsGroup struct {
	Key *string `json:"key"`
	myStatsMetrics
	Buckets []myStatsBucket `json:"buckets"`
}

type myCallsStatsAnswer struct {
	SnapshotAt string `json:"snapshot_at"`
	currencyJSON
	Window   myWindow        `json:"window"`
	BucketMS int64           `json:"bucket_ms"`
	Total    myStatsMetrics  `json:"total"`
	Groups   *[]myStatsGroup `json:"groups,omitempty"`
	Buckets  []myStatsBucket `json:"buckets"`
}

func myMetricsOf(m statsMetrics) myStatsMetrics {
	out := myStatsMetrics{
		Calls: m.Calls, Segments: m.Segments, Outcomes: m.Outcomes, Codes: m.Codes, Attempts: m.Attempts, FailedAttempts: m.FailedAttempts,
		BlockedFailures: m.BlockedFailures, BlockedByCategory: m.BlockedByCategory, Switches: m.Switches, SwitchedCalls: m.SwitchedCalls,
		QueuedCalls: m.QueuedCalls, WaitedCalls: m.WaitedCalls, CallHours: m.CallHours, Sessions: m.Sessions, Usage: myUsageOf(m.Usage),
		ListCostMicros: m.ListCostMicros, ListUnpricedCalls: m.ListUnpricedCalls, CostMissingCalls: m.CostMissingCalls,
		WaitsPartial: m.WaitsPartial, LastCallAt: m.LastCallAt,
	}
	if m.Waits != nil {
		waits := make(map[string]myStatsWait, len(*m.Waits))
		for stage, w := range *m.Waits {
			waits[stage] = myStatsWait(w)
		}
		out.Waits = &waits
	}
	return out
}

func myBucketsOf(in []statsBucketJSON) []myStatsBucket {
	out := make([]myStatsBucket, len(in))
	for i, b := range in {
		out[i] = myStatsBucket{From: b.From, To: b.To, Calls: b.Calls, Segments: b.Segments, ListCostMicros: b.ListCostMicros}
	}
	return out
}

func (h *Handler) readMyCallStats(w http.ResponseWriter, r *http.Request, args routeArgs) {
	now, ctx := h.now(), r.Context()
	q, ok := parseStatsQuery(args.query, now, h.location())
	if !ok {
		writeError(w, 400, "bad_request")
		return
	}
	display, ok := h.displayFor(w, q.filter, "", now)
	if !ok {
		return
	}
	filter, err := h.ownCalls(ctx, args.who, q.filter, now)
	if err != nil {
		h.refuseOwnCalls(ctx, w, err, now)
		return
	}
	result, err := h.queryLedger(ctx, ledgerapi.Request{
		Kind: "stats", Window: ledgerapi.Window{From: q.window.from, Until: q.window.until}, UntilGiven: true, Filter: filter, Dimension: q.dimension, Currency: display.Currency,
	})
	if err != nil {
		h.ledgerError(ctx, w, err, false, now)
		return
	}
	b, ok := h.rowBuilder(ctx, now, display)
	if !ok {
		return
	}
	answer := myCallsStatsAnswer{
		SnapshotAt: snapshotTime(now), currencyJSON: currencyOf(display), Window: myWindowOf(q.window.answer(result.Window.From, result.Window.Until, now)), BucketMS: millis(result.BucketWidth),
		Total: myMetricsOf(b.metrics(result.Overall, true)), Buckets: myBucketsOf(statsBuckets(result.Overall.Buckets, result.BucketWidth)),
	}
	if q.dimension != "" {
		groups := make([]myStatsGroup, len(result.Groups))
		for i, g := range result.Groups {
			view := b.group(g, result.BucketWidth, q.dimension != "category")
			groups[i] = myStatsGroup{Key: view.Key, myStatsMetrics: myMetricsOf(view.statsMetrics), Buckets: myBucketsOf(view.Buckets)}
		}
		answer.Groups = &groups
	}
	writeJSONUnlessCancelled(ctx, w, 200, answer)
}
