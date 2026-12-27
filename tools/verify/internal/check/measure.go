package check

import (
	"math"
	"sort"
)

const QuantileConvention = "nearest rank: the ceil(q*n)-th smallest sample"

var queueStages = map[string]bool{"project": true, "admission": true, "rpm": true}

func Round2(x float64) float64 { return math.Round(x*100) / 100 }

func quantiles(xs []float64) map[string]any {
	if len(xs) == 0 {
		return map[string]any{"n": 0}
	}
	xs = append([]float64(nil), xs...)
	sort.Float64s(xs)
	at := func(q float64) float64 {
		k := int(math.Ceil(q*float64(len(xs)))) - 1
		return xs[min(len(xs)-1, max(0, k))]
	}
	return map[string]any{"n": len(xs), "p50": Round2(at(0.5)), "p90": Round2(at(0.9)), "p99": Round2(at(0.99)), "max": Round2(xs[len(xs)-1])}
}

func (w *world) waits() Result {
	by := map[string][]float64{}
	for _, id := range w.order {
		for _, wt := range w.calls[id].lc.Waits {
			group := "other"
			if queueStages[wt.Stage] {
				group = "queue"
			}
			by[group+"/"+wt.Stage] = append(by[group+"/"+wt.Stage], float64(wt.Duration)/1e6)
		}
	}
	values := map[string]any{}
	for k, xs := range by {
		values[k] = quantiles(xs)
	}
	return Result{Name: "queue_waits_ms", Status: Info, Detail: "ledger waits: queue = project, admission, rpm; other = round, continuation, quota_restore; " + QuantileConvention, Values: values}
}

func (w *world) overhead() Result {
	first, whole := map[string][]float64{}, map[string][]float64{}
	earliest := map[string]int64{}
	for _, u := range w.in.Upstream {
		if t, ok := earliest[u.Account]; !ok || u.ArriveNS < t {
			earliest[u.Account] = u.ArriveNS
		}
	}
	for _, id := range w.order {
		c := w.calls[id]
		cl := c.client
		if cl == nil || cl.Terminal != "done" || len(c.lc.Attempts) != 1 || len(c.lc.Waits) != 0 || cl.FirstContentNS == 0 {
			continue
		}
		u := w.upstreamOf(c, 0)
		if u == nil || u.FirstNS == 0 || u.LastNS == 0 {
			continue
		}
		series := "steady"
		if cl.Ingress == "responses" && u.ArriveNS == earliest[u.Account] {
			series = "cold_start"
		}
		first[series] = append(first[series], float64((cl.FirstContentNS-cl.StartNS)-(u.FirstNS-u.ArriveNS))/1e6)
		whole[series] = append(whole[series], float64((cl.EndNS-cl.StartNS)-(u.EndNS-u.ArriveNS))/1e6)
	}
	values := map[string]any{}
	for _, s := range []string{"steady", "cold_start"} {
		if len(first[s]) > 0 || s == "steady" {
			values["first_content/"+s] = quantiles(first[s])
			values["whole_answer/"+s] = quantiles(whole[s])
		}
	}
	return Result{Name: "gateway_overhead_ms", Status: Info, Detail: "client time minus upstream time for single-attempt calls without waits, paired first-content and whole-answer; cold-start Responses calls kept apart; " + QuantileConvention, Values: values}
}
