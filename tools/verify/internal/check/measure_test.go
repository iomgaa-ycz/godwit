package check

import (
	"testing"
	"time"
)

func TestQuantilesUseNearestRank(t *testing.T) {
	q := quantiles([]float64{10, 9, 8, 7, 6, 5, 4, 3, 2, 1})
	if q["n"] != 10 || q["p50"] != 5.0 || q["p90"] != 9.0 || q["p99"] != 10.0 || q["max"] != 10.0 {
		t.Fatalf("ten samples: %v", q)
	}
	if q := quantiles([]float64{3, 1, 2}); q["p50"] != 2.0 || q["p90"] != 3.0 {
		t.Fatalf("three samples: %v", q)
	}
	if q := quantiles(nil); q["n"] != 0 || len(q) != 1 {
		t.Fatalf("no samples: %v", q)
	}
	if Round2(1.234) != 1.23 || Round2(2.345678) != 2.35 {
		t.Fatalf("rounding: %v %v", Round2(1.234), Round2(2.345678))
	}
}

func TestWaitsKeepQueueStagesApart(t *testing.T) {
	f, r := base()
	f.wait(r[0], "project", "", time.Second, 500*ms)
	f.wait(r[1], "admission", "a2", 4*time.Second, 200*ms)
	f.wait(r[2], "rpm", "a1", 7*time.Second, 100*ms)
	f.wait(r[2], "round", "", 7100*ms, 300*ms)
	v := build(f.in).waits().Values
	want := map[string]float64{"queue/project": 500, "queue/admission": 200, "queue/rpm": 100, "other/round": 300}
	for k, d := range want {
		q, ok := v[k].(map[string]any)
		if !ok || q["n"] != 1 || q["max"] != d {
			t.Fatalf("%s: %v", k, v)
		}
	}
	if len(v) != len(want) {
		t.Fatalf("groups %v", v)
	}
}

func TestOverheadKeepsColdStartsApart(t *testing.T) {
	f, r := base()
	responses := func(x ref) {
		f.in.Intents[x.cl].Ingress, f.cl(x).Ingress, f.lc(x).Ingress = "responses", "responses", "openai-responses"
	}
	late := f.call(spec{job: "k", project: "q", account: "a3", from: 5 * time.Second, to: 6 * time.Second})
	for _, x := range []ref{r[1], r[3], late} {
		responses(x)
	}
	f.wait(r[2], "round", "", 7*time.Second, 100*ms)
	v := build(f.in).overhead().Values
	for series, n := range map[string]int{"steady": 2, "cold_start": 2} {
		first, ok1 := v["first_content/"+series].(map[string]any)
		whole, ok2 := v["whole_answer/"+series].(map[string]any)
		if !ok1 || !ok2 || first["n"] != n || first["p50"] != 52.0 || whole["n"] != n || whole["p50"] != 3.0 {
			t.Fatalf("%s: %v", series, v)
		}
	}
}
