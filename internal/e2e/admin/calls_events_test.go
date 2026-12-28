package admin_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type callEventItem struct {
	ID     string `json:"id"`
	Impact string `json:"impact"`
}

type callEventsDetail struct {
	ID           string          `json:"id"`
	ProcessStart string          `json:"process_start"`
	EndedAt      *string         `json:"ended_at"`
	Events       []callEventItem `json:"events"`
}

type callsEventsAnswer struct {
	Total int                `json:"total"`
	Rows  []callEventsDetail `json:"rows"`
}

type eventGroups struct {
	Impacts []struct {
		Impact string            `json:"impact"`
		Calls  int               `json:"calls"`
		Filter map[string]string `json:"filter"`
	} `json:"impacts"`
}

func decodeOK[T any](t *testing.T, status int, raw []byte) T {
	t.Helper()
	var out T
	if status != 200 || json.Unmarshal(raw, &out) != nil {
		t.Fatalf("%d %s", status, raw)
	}
	return out
}

func getAs[T any](t *testing.T, w *eventsWorld, path string) T {
	t.Helper()
	status, raw := w.get(t, path)
	return decodeOK[T](t, status, raw)
}

func hasEvent(events []callEventItem, id, impact string) bool {
	return slices.ContainsFunc(events, func(e callEventItem) bool {
		return e.ID == id && (impact == "" || e.Impact == impact)
	})
}

func (w *eventsWorld) recheckGroups(t *testing.T, id string) int {
	t.Helper()
	groups := getAs[eventGroups](t, w, "/admin/v1/events/"+id)
	sum := 0
	for _, g := range groups.Impacts {
		q := url.Values{}
		for k, v := range g.Filter {
			q.Set(k, v)
		}
		got := getAs[callsEventsAnswer](t, w, "/admin/v1/calls?"+q.Encode())
		if got.Total != g.Calls {
			t.Fatalf("group %s %v: calls total %d want %d", g.Impact, g.Filter, got.Total, g.Calls)
		}
		t.Logf("group impact=%s calls=%d filter=%v", g.Impact, g.Calls, g.Filter)
		sum += g.Calls
	}
	return sum
}

func TestCallsFollowEventsAgainstTheRealLedger(t *testing.T) {
	w := newEventsWorld(t)
	id, _ := w.rateLimitedEvent(t)
	esc := url.QueryEscape(id)

	running := getAs[callsEventsAnswer](t, w, "/admin/v1/calls?segment=running&event="+esc)
	if running.Total != 1 || len(running.Rows) != 1 || !hasEvent(running.Rows[0].Events, id, "moved") {
		t.Fatalf("running list %+v", running)
	}
	row := running.Rows[0]
	t.Logf("in flight: call %s@%s events %+v", row.ID, row.ProcessStart, row.Events)
	path := "/admin/v1/calls/" + url.PathEscape(row.ID+"@"+row.ProcessStart)
	detail := getAs[callEventsDetail](t, w, path)
	if detail.EndedAt != nil || !hasEvent(detail.Events, id, "moved") {
		t.Fatalf("running detail %+v", detail)
	}
	if moved := getAs[callsEventsAnswer](t, w, "/admin/v1/calls?segment=running&event="+esc+"&event_impact=still_waiting"); moved.Total != 0 {
		t.Fatalf("still_waiting listed %+v", moved)
	}
	if sum := w.recheckGroups(t, id); sum != 1 {
		t.Fatalf("in-flight groups sum %d", sum)
	}

	log := slog.New(slog.DiscardHandler)
	identities, token := memoryAdmin(t)
	off := admin.New(identities, false, w.eng, nil, nil, hook.NewGuard(log), log,
		admin.CallsConfig{Ledger: func(ctx context.Context, qctx ledgerapi.QueryContext, q ledgerapi.Request) (ledgerapi.Result, error) {
			set, release := w.rt.Acquire()
			defer release()
			typed, ok := set.Service(ledgerapi.ServiceName)
			service, isService := typed.(ledgerapi.Service)
			if !ok || !isService {
				return ledgerapi.Result{}, admin.ErrLedgerUnavailable
			}
			return service.Query(ctx, qctx, q)
		}},
		admin.ReadConfig{Events: func() ledgerapi.EventConfig {
			cfg := ledgerapi.DefaultEventConfig()
			cfg.InFlight = false
			return cfg
		}})
	t.Cleanup(off.Close)
	req := httptest.NewRequestWithContext(t.Context(), "GET", "/admin/v1/calls?segment=running&event="+esc, nil)
	req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	off.ServeHTTP(rec, req)
	if quiet := decodeOK[callsEventsAnswer](t, rec.Code, rec.Body.Bytes()); quiet.Total != 0 || len(quiet.Rows) != 0 {
		t.Fatalf("running=false listed %+v", quiet)
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 40 {
				p := "/admin/v1/calls?segment=running&event=" + esc
				if (g+i)%2 == 1 {
					p = path
				}
				status, raw, err := w.fetch(t.Context(), p)
				if err != nil {
					t.Error(err)
					return
				}
				var body struct {
					callEventsDetail
					Rows []callEventsDetail `json:"rows"`
				}
				if status != 200 || json.Unmarshal(raw, &body) != nil {
					t.Errorf("%s: %d %s", p, status, raw)
					return
				}
				events := body.Events
				if p != path {
					if len(body.Rows) != 1 {
						t.Errorf("%s: rows %d", p, len(body.Rows))
						return
					}
					events = body.Rows[0].Events
				}
				if !hasEvent(events, id, "moved") {
					t.Errorf("%s: events %+v", p, events)
					return
				}
			}
		})
	}
	wg.Wait()
	t.Log("concurrent: 8 goroutines x 40 requests answered 200 with the moved item")

	w.stop()
	deadline := time.Now().Add(20 * time.Second)
	for {
		ended := getAs[callsEventsAnswer](t, w, "/admin/v1/calls?period=all")
		if slices.ContainsFunc(ended.Rows, func(r callEventsDetail) bool {
			return r.ID == row.ID
		}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the call never ended in the ledger: %+v", ended)
		}
		time.Sleep(20 * time.Millisecond)
	}
	members := getAs[callsEventsAnswer](t, w, "/admin/v1/calls?period=all&event="+esc)
	if members.Total < 1 {
		t.Fatalf("the ended call left the event: %+v", members)
	}
	for _, r := range members.Rows {
		if r.EndedAt == nil || !hasEvent(r.Events, id, "") {
			t.Fatalf("ended row %+v", r)
		}
		t.Logf("ended: call %s events %+v", r.ID, r.Events)
	}
	if after := getAs[callsEventsAnswer](t, w, "/admin/v1/calls?segment=running&event="+esc); after.Total != 0 {
		t.Fatalf("still running %+v", after)
	}
	detail = getAs[callEventsDetail](t, w, path)
	if detail.EndedAt == nil || !hasEvent(detail.Events, id, "") {
		t.Fatalf("ended detail %+v", detail)
	}
	if sum := w.recheckGroups(t, id); sum != members.Total {
		t.Fatalf("ended groups sum %d want %d", sum, members.Total)
	}
	var stats struct {
		Total struct {
			Calls int `json:"calls"`
		} `json:"total"`
	}
	status, raw := w.get(t, "/admin/v1/calls/stats?period=all&event="+esc)
	if status != 200 || json.Unmarshal(raw, &stats) != nil {
		t.Fatalf("stats %d %s", status, raw)
	}
	if stats.Total.Calls != members.Total {
		t.Fatalf("stats %d want %d", stats.Total.Calls, members.Total)
	}
}
