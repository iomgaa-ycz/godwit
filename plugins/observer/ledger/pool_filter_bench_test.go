package ledger

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const filterPageKey = "fake-page-admin-key"

type filterPageBackend struct {
	admin.Backend
	proc time.Time
}

func (filterPageBackend) AdminCallDetails(context.Context, time.Time) ([]ledgerapi.AdminCallDetail, error) {
	return []ledgerapi.AdminCallDetail{}, nil
}

func (filterPageBackend) AdminMeasures() []ledgerapi.AdminCallKindMeasures { return nil }

func (b filterPageBackend) ProcessStart() time.Time { return b.proc }

func (filterPageBackend) HostEvidence() ledgerapi.HostEvidence { return ledgerapi.HostEvidence{} }

func filterPageServe(h http.Handler, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), "GET", path, nil)
	req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
	req.Header.Set("Authorization", "Bearer "+filterPageKey)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func filterPageTotal(b *testing.B, h http.Handler, path string) int {
	b.Helper()
	rec := filterPageServe(h, path)
	var body struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 {
		b.Fatalf("%s answered %d: %v", path, rec.Code, err)
	}
	return body.Total
}

func filterPageOnce(b *testing.B, h http.Handler, paths []string) time.Duration {
	b.Helper()
	codes := make([]int, len(paths))
	var wg sync.WaitGroup
	began := time.Now()
	for i, p := range paths {
		wg.Go(func() { codes[i] = filterPageServe(h, p).Code })
	}
	wg.Wait()
	took := time.Since(began)
	for i, code := range codes {
		if code != 200 {
			b.Fatalf("%s answered %d", paths[i], code)
		}
	}
	return took
}

func filterPagePaths(window, event string, dedup bool) []string {
	add := func(q string) string {
		if event == "" {
			return q
		}
		return q + "&event=" + url.QueryEscape(event)
	}
	out := []string{
		add("/admin/v1/calls?" + window + "&limit=100"),
		add("/admin/v1/calls?segment=running&limit=1"),
		add("/admin/v1/calls/stats?" + window),
		add("/admin/v1/calls/stats?" + window),
		add("/admin/v1/calls/stats?" + window + "&segment=not_recovered&dimension=code"),
	}
	if dedup {
		out = slices.Delete(out, 3, 4)
	}
	return out
}

func filterMedian(d []time.Duration) time.Duration {
	s := slices.Clone(d)
	slices.Sort(s)
	return s[len(s)/2]
}

func filterRatios(a, b []time.Duration) (float64, []float64) {
	r := make([]float64, len(a))
	for i := range a {
		r[i] = float64(a[i]) / float64(b[i])
	}
	s := slices.Clone(r)
	slices.Sort(s)
	return s[len(s)/2], r
}

func BenchmarkPoolFilterPage(b *testing.B) {
	for _, shape := range []struct {
		name string
		span float64
	}{{"tenth", 0.1}, {"all", 1.2}} {
		for _, size := range []struct {
			name   string
			total  int
			rounds int
		}{{"100k", 100_000, 7}, {"1000k", 1_000_000, 3}} {
			b.Run(shape.name+"/"+size.name, func(b *testing.B) {
				filterPageRun(b, shape.name, shape.span, size.total, size.rounds)
			})
		}
	}
}

func filterPageRun(b *testing.B, shape string, span float64, total, rounds int) {
	proc, gap := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), 6*time.Second*100_000/time.Duration(total)
	cool := contract.Record{Kind: contract.RecordAccountChange, At: proc.Add(time.Minute), AccountID: "acct-0", ProcessStart: proc, AccountChange: &contract.AccountChange{
		Transition: contract.TransitionCooldown, Reason: "quota", Until: proc.Add(time.Duration(float64(time.Duration(total)*gap) * span)),
	}}
	w := poolBenchWorld(b, total, benchDists[0], gap, cool)
	mem, err := new(store).deriveMembership(b.Context(), &w.snap, w.poolQctx())
	if err != nil {
		b.Fatal(err)
	}
	var id string
	for _, e := range mem.events {
		if e.Kind != ledgerapi.PoolEventQuota || !slices.Contains(e.Accounts, "acct-0") {
			continue
		}
		if id != "" {
			b.Fatal("more than one event on acct-0")
		}
		id = e.ID
	}
	if id == "" {
		b.Fatal("no event on acct-0")
	}
	members := len(mem.endedRefs()[id])
	s, _, err := acquire(config{Dir: b.TempDir(), RetentionDays: 30, IndexMaxCalls: 1_000_000})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { release(s) })
	log := slog.New(slog.DiscardHandler)
	h := admin.New(filterPageKey, false, filterPageBackend{proc: w.proc}, nil, nil, hook.NewGuard(log), log,
		admin.CallsConfig{Location: time.UTC, Ledger: s.Query}, admin.ReadConfig{Events: ledgerapi.DefaultEventConfig})
	b.Cleanup(h.Close)
	window := "start_time=" + url.QueryEscape(w.proc.Format(time.RFC3339Nano)) + "&end_time=" + url.QueryEscape(w.end.Add(time.Nanosecond).Format(time.RFC3339Nano))
	filterInstall(s, w.snap)
	got := filterPageTotal(b, h, "/admin/v1/calls?"+window+"&limit=1&event="+url.QueryEscape(id))
	if got == 0 || math.Abs(float64(got-members)) > float64(members)/100 {
		b.Fatalf("the event lists %d calls, the derivation counted %d members", got, members)
	}
	if all := filterPageTotal(b, h, "/admin/v1/calls?"+window+"&limit=1"); all != total {
		b.Fatalf("the unfiltered list holds %d calls of %d", all, total)
	}
	b.Logf("SHAPE %s rows=%d blocks=%d event=%s members=%d listed=%d cpus=%d load_before=%s", shape, total, len(w.snap.blocks), id, members, got, runtime.NumCPU(), poolLoadAverage())
	for _, dedup := range []bool{false, true} {
		pages, name := 5, "literal"
		if dedup {
			pages, name = 4, "deduplicated"
		}
		var cold, warm, event, none []time.Duration
		for range rounds {
			filterInstall(s, w.snap)
			cold = append(cold, filterPageOnce(b, h, filterPagePaths(window, "", dedup)))
			warm = append(warm, filterPageOnce(b, h, filterPagePaths(window, "", dedup)))
			event = append(event, filterPageOnce(b, h, filterPagePaths(window, id, dedup)))
			none = append(none, filterPageOnce(b, h, filterPagePaths(window, "none", dedup)))
		}
		viaCold, perRound := filterRatios(event, cold)
		noneCold, _ := filterRatios(none, cold)
		viaWarm, _ := filterRatios(event, warm)
		b.Logf("PAGE %s %s requests=%d cold=%v warm=%v event=%v none=%v", shape, name, pages, filterMedian(cold), filterMedian(warm), filterMedian(event), filterMedian(none))
		b.Logf("RATIO %s %s event/cold median=%.3f per-round=%.3f none/cold median=%.3f event/warm median=%.3f", shape, name, viaCold, perRound, noneCold, viaWarm)
		b.Logf("RAW %s %s cold=%v warm=%v event=%v none=%v", shape, name, cold, warm, event, none)
		if shape == "tenth" && total == 100_000 && viaCold > 1.1 && filterMedian(event) > 1500*time.Millisecond {
			b.Errorf("%s page (%s): event page %v is %.3f of the cold baseline %v, over both 1.1x and 1.5 s", shape, name, filterMedian(event), viaCold, filterMedian(cold))
		}
	}
	b.Logf("load_after=%s", poolLoadAverage())
}
