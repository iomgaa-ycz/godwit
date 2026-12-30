package admin

import (
	"net/http"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
)

var dimensionValues = []string{"project", "declared_project", "model", "key_id", "policy", "policy_source", "outcome", "code", "account", "adapter", "category"}

func callStatsParams() []queryParam {
	var out []queryParam
	for _, p := range callFilterParams() {
		switch p.Name {
		case "phase":
			continue
		case "segment":
			p = spec("segment", queryEnum, segmentValues[:len(segmentValues)-1]...)
		}
		out = append(out, p)
	}
	out = append(out, textParams("period", "start_time", "end_time")...)
	return append(out, spec("dimension", queryEnum, dimensionValues...), spec("while_full", queryString))
}

type statsQuery struct {
	window    timeWindow
	filter    ledgerapi.Filter
	dimension string
}

func parseStatsQuery(q queryValues, now time.Time, loc *time.Location) (statsQuery, bool) {
	var out statsQuery
	if !filterValid(q) || q["while_full"] == "none" {
		return out, false
	}
	var ok bool
	if out.window, ok = parseWindow(q, now, loc); !ok {
		return out, false
	}
	out.filter = fillFilter(ledgerapi.Filter{Segment: q["segment"], WhileFull: q["while_full"]}, q)
	out.dimension = q["dimension"]
	return out, true
}

type statsWaitJSON struct {
	Count    int64  `json:"count"`
	TotalMS  int64  `json:"total_ms"`
	MedianMS *int64 `json:"median_ms"`
	P95MS    *int64 `json:"p95_ms"`
	MaxMS    int64  `json:"max_ms"`
}

type statsMetrics struct {
	Calls             int                       `json:"calls"`
	Segments          map[string]int            `json:"segments"`
	Outcomes          map[string]int            `json:"outcomes"`
	Codes             map[string]int            `json:"codes"`
	Attempts          int                       `json:"attempts"`
	FailedAttempts    int                       `json:"failed_attempts"`
	BlockedFailures   int                       `json:"blocked_failures"`
	BlockedByCategory map[string]int            `json:"blocked_by_category"`
	Switches          int                       `json:"switches"`
	SwitchedCalls     int                       `json:"switched_calls"`
	QueuedCalls       int                       `json:"queued_calls"`
	WaitedCalls       int                       `json:"waited_calls"`
	CallHours         float64                   `json:"call_hours"`
	Sessions          int                       `json:"sessions"`
	Usage             map[string]usageJSON      `json:"usage"`
	CostMicros        *int64                    `json:"cost_micros"`
	ListCostMicros    *int64                    `json:"list_cost_micros"`
	FailedCostMicros  *int64                    `json:"failed_cost_micros"`
	BlockedCostMicros *int64                    `json:"blocked_cost_micros"`
	UnpricedCalls     *int                      `json:"unpriced_calls"`
	ListUnpricedCalls *int                      `json:"list_unpriced_calls"`
	CostMissingCalls  *int                      `json:"cost_missing_calls"`
	Waits             *map[string]statsWaitJSON `json:"waits,omitempty"`
	WaitsPartial      bool                      `json:"waits_partial"`
	LastCallAt        *string                   `json:"last_call_at"`
}

type statsBucketJSON struct {
	From           string         `json:"from"`
	To             string         `json:"to"`
	Calls          int            `json:"calls"`
	Segments       map[string]int `json:"segments"`
	CostMicros     *int64         `json:"cost_micros"`
	ListCostMicros *int64         `json:"list_cost_micros"`
}

type statsGroupJSON struct {
	Key *string `json:"key"`
	statsMetrics
	Buckets []statsBucketJSON `json:"buckets"`
}

type statsAnswer struct {
	SnapshotAt string `json:"snapshot_at"`
	currencyJSON
	Window   windowJSON        `json:"window"`
	BucketMS int64             `json:"bucket_ms"`
	Total    statsMetrics      `json:"total"`
	Groups   *[]statsGroupJSON `json:"groups,omitempty"`
	Buckets  []statsBucketJSON `json:"buckets"`
}

func (b rowBuilder) unit(name string, kinds []string) *string {
	var out *string
	for i, kind := range kinds {
		unit, ok := b.units[kind][name]
		switch {
		case i == 0:
			if ok {
				out = &unit
			}
		case ok != (out != nil), ok && unit != *out:
			return nil
		}
	}
	return out
}

func (b rowBuilder) summedUsage(g ledgerapi.Group) map[string]usageJSON {
	out := make(map[string]usageJSON, len(g.Usage))
	for name, q := range g.Usage {
		out[name] = usageJSON{Value: q.Value, Unit: b.unit(name, g.UsageKinds[name]), Source: string(q.Source)}
	}
	return out
}

func counted(m map[string]int) map[string]int {
	out := make(map[string]int, len(m))
	for name, n := range m {
		out[name] = n
	}
	return out
}

func segmented(m map[string]int) map[string]int {
	out := make(map[string]int, 5)
	for _, name := range ledgerapi.SegmentNames() {
		out[name] = m[name]
	}
	return out
}

func quantile(stats ledgerapi.WaitStats, value time.Duration) *int64 {
	if stats.Samples == 0 {
		return nil
	}
	n := millis(value)
	return &n
}

func (b rowBuilder) metrics(g ledgerapi.Group, withWaits bool) statsMetrics {
	waits := make(map[string]statsWaitJSON, len(g.Waits))
	for stage, s := range g.Waits {
		waits[stage] = statsWaitJSON{Count: int64(s.Count), TotalMS: millis(s.Total), MedianMS: quantile(s, s.Median), P95MS: quantile(s, s.P95), MaxMS: millis(s.Max)}
	}
	out := statsMetrics{
		Calls: g.Calls, Segments: segmented(g.Segments), Outcomes: counted(g.Outcomes), Codes: counted(g.Codes),
		Attempts: g.Attempts, FailedAttempts: g.FailedAttempts, BlockedFailures: g.BlockedFailures, BlockedByCategory: counted(g.BlockedByCategory),
		Switches: g.Switches, SwitchedCalls: g.SwitchedCalls, QueuedCalls: g.QueuedCalls, WaitedCalls: g.WaitedCalls,
		CallHours: g.CallHours, Sessions: g.Sessions, Usage: b.summedUsage(g), WaitsPartial: g.WaitsPartial,
		LastCallAt: recordTime(g.LastCallAt),
	}
	if withWaits {
		out.Waits = &waits
	}
	if b.display.Currency != "" {
		var cost pricingapi.Totals
		if g.Cost != nil {
			cost = *g.Cost
		}
		out.CostMicros, out.ListCostMicros, out.FailedCostMicros, out.BlockedCostMicros = cost.Cost.Pointer(), cost.ListCost.Pointer(), cost.FailedCost.Pointer(), cost.BlockedCost.Pointer()
		out.UnpricedCalls, out.ListUnpricedCalls, out.CostMissingCalls = &cost.Unpriced, &cost.ListUnpriced, &cost.Missing
	}
	return out
}

func statsBuckets(buckets []ledgerapi.Bucket, width time.Duration) []statsBucketJSON {
	out := make([]statsBucketJSON, len(buckets))
	for i, bucket := range buckets {
		out[i] = statsBucketJSON{From: snapshotTime(bucket.At), To: snapshotTime(bucket.At.Add(width)), Calls: bucket.Calls, Segments: segmented(bucket.Segments), CostMicros: bucket.Cost.Pointer(), ListCostMicros: bucket.ListCost.Pointer()}
	}
	return out
}

func (b rowBuilder) group(g ledgerapi.Group, width time.Duration, withWaits bool) statsGroupJSON {
	out := statsGroupJSON{statsMetrics: b.metrics(g, withWaits), Buckets: statsBuckets(g.Buckets, width)}
	if !g.KeyNull {
		key := g.Key
		out.Key = &key
	}
	return out
}

func (h *Handler) readCallStats(w http.ResponseWriter, r *http.Request, args routeArgs) {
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
	req := ledgerapi.Request{
		Kind: "stats", Window: ledgerapi.Window{From: q.window.from, Until: q.window.until}, UntilGiven: true, Filter: q.filter, Dimension: q.dimension, Currency: display.Currency,
	}
	derived := eventFiltered(q.filter)
	var result ledgerapi.Result
	var cfg ledgerapi.EventConfig
	if derived {
		req.WithEvents = true
		if result, cfg, ok = h.derive(ctx, w, now, h.liveCalls(ctx, now), req, h.ledgerFail(ctx, w, false, now)); !ok {
			return
		}
	} else {
		var err error
		if result, err = h.queryLedger(ctx, req); err != nil {
			h.ledgerError(ctx, w, err, false, now)
			return
		}
	}
	b, ok := h.rowBuilder(ctx, now, display)
	if !ok {
		return
	}
	width := result.BucketWidth
	answer := statsAnswer{
		SnapshotAt: snapshotTime(now), currencyJSON: currencyOf(display), Window: q.window.answer(result.Window.From, result.Window.Until, now), BucketMS: millis(width),
		Total: b.metrics(result.Overall, true), Buckets: statsBuckets(result.Overall.Buckets, width),
	}
	if q.dimension != "" {
		groups := make([]statsGroupJSON, len(result.Groups))
		for i, g := range result.Groups {
			groups[i] = b.group(g, width, q.dimension != "adapter" && q.dimension != "category")
		}
		answer.Groups = &groups
	}
	if derived {
		h.writeDerived(ctx, w, cfg, now, answer)
		return
	}
	writeJSONUnlessCancelled(ctx, w, 200, answer)
}
