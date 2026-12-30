package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin"
	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
	_ "github.com/iomgaa-ycz/godwit/plugins/all"
)

const (
	eventsCallerKey = "fake-events-caller-key"
)

type eventsWorld struct {
	adminKey string
	server   *httptest.Server
	rt       *pluginrt.Runtime
	eng      *engine.Engine
	hits     chan struct{}
	freed    chan struct{}
	stop     context.CancelFunc
	wg       sync.WaitGroup
}

func newEventsWorld(t *testing.T) *eventsWorld {
	t.Helper()
	w := &eventsWorld{hits: make(chan struct{}, 64), freed: make(chan struct{})}
	var seen atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		first := seen.Add(1) == 1
		select {
		case w.hits <- struct{}{}:
		default:
		}
		if !first {
			select {
			case <-w.freed:
			case <-r.Context().Done():
			}
		}
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(rw, `{"error":{"message":"rate limited","type":"rate_limit_error"}}`)
	}))
	t.Cleanup(up.Close)
	log := slog.New(slog.DiscardHandler)
	g := hook.NewGuard(log)
	rt, err := pluginrt.NewWithHost(contract.Registered(), g, log, pluginrt.Host{Reads: []string{ledgerapi.ServiceName}, Provides: pricingtest.Services()})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]string{"dir": t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	entries := []pluginrt.Entry{
		{ID: "openai-chat"},
		{ID: "chat"},
		{ID: "openai-compat"},
		{ID: "ledger", Config: raw},
		{ID: "static-keys", Config: json.RawMessage(fmt.Sprintf(`{"keys":[{"id":"test","key":%q}]}`, eventsCallerKey))},
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := rt.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	if err := rt.Reconcile(entries); err != nil {
		t.Fatal(err)
	}
	if err := rt.CheckActive(entries); err != nil {
		t.Fatal(err)
	}
	settings, err := json.Marshal(map[string]string{"base_url": up.URL})
	if err != nil {
		t.Fatal(err)
	}
	table, err := account.New([]account.Account{
		{ID: "a", Adapter: "openai-compat", Models: []string{"m"}, Credential: contract.NewCredential([]byte("fake-events-upstream")), Settings: settings},
		{ID: "b", Adapter: "openai-compat", Models: []string{"m"}, Credential: contract.NewCredential([]byte("fake-events-upstream")), Settings: settings},
	})
	if err != nil {
		t.Fatal(err)
	}
	eng, err := engine.New(rt, table, persist.NewSaver(rt, table, g, log), g, log, engine.Options{AllowMemoryOnlyState: true}, entries)
	if err != nil {
		t.Fatal(err)
	}
	eng.ProcessRecord(contract.ProcessStarted, "test", false)
	identities, token := memoryAdmin(t)
	w.adminKey = token
	handler := admin.New(identities, false, eng, nil, nil, g, log,
		admin.CallsConfig{Ledger: func(ctx context.Context, qctx ledgerapi.QueryContext, q ledgerapi.Request) (ledgerapi.Result, error) {
			set, release := rt.Acquire()
			defer release()
			service, ok := set.Service(ledgerapi.ServiceName)
			typed, isService := service.(ledgerapi.Service)
			if !ok || !isService {
				return ledgerapi.Result{}, admin.ErrLedgerUnavailable
			}
			return typed.Query(ctx, qctx, q)
		}},
		admin.ReadConfig{Events: ledgerapi.DefaultEventConfig},
	)
	w.server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/admin/") {
			handler.ServeHTTP(rw, r)
			return
		}
		eng.ServeHTTP(rw, r)
	}))
	w.rt, w.eng = rt, eng
	ctx, stop := context.WithCancel(context.Background())
	w.stop = stop
	t.Cleanup(func() {
		close(w.freed)
		stop()
		w.wg.Wait()
		w.server.Close()
		handler.Close()
		eng.ProcessRecord(contract.ProcessStopped, "test", true)
	})
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.server.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
		if err != nil {
			t.Error(err)
			return
		}
		req.Header.Set("Authorization", "Bearer "+eventsCallerKey)
		res, err := w.server.Client().Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
		}
	}()
	for range 2 {
		select {
		case <-w.hits:
		case <-time.After(10 * time.Second):
			t.Fatal("the call never reached the upstream twice")
		}
	}
	return w
}

func (w *eventsWorld) fetch(ctx context.Context, path string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.server.URL+path, nil)
	if err != nil {
		return 0, nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+w.adminKey)
	res, err := w.server.Client().Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("send request: %w", err)
	}
	raw, rerr := io.ReadAll(res.Body)
	if cerr := res.Body.Close(); rerr != nil || cerr != nil {
		return 0, nil, errors.Join(rerr, cerr)
	}
	return res.StatusCode, raw, nil
}

func (w *eventsWorld) get(t *testing.T, path string) (int, []byte) {
	t.Helper()
	status, raw, err := w.fetch(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	return status, raw
}

type eventsAnswer struct {
	Window struct {
		From string `json:"from"`
	} `json:"window"`
	EventsConfig json.RawMessage `json:"events_config"`
	Events       []struct {
		ID        string   `json:"id"`
		Kind      string   `json:"kind"`
		StartedAt string   `json:"started_at"`
		Accounts  []string `json:"accounts"`
	} `json:"events"`
	Event struct {
		StartedAt string `json:"started_at"`
	} `json:"event"`
	Totals struct {
		AffectedCalls int `json:"affected_calls"`
	} `json:"totals"`
}

func (w *eventsWorld) rateLimitedEvent(t *testing.T) (string, string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		status, raw := w.get(t, "/admin/v1/events?period=all")
		var answer eventsAnswer
		if status == 200 && json.Unmarshal(raw, &answer) == nil {
			for _, e := range answer.Events {
				if e.Kind == "rate_limited" && len(e.Accounts) == 1 {
					if string(answer.EventsConfig) != eventsDefault {
						t.Fatalf("events_config %s", answer.EventsConfig)
					}
					return e.ID, e.StartedAt
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no rate_limited event for the account: %d %s", status, raw)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestEventsAgainstTheRealLedger(t *testing.T) {
	w := newEventsWorld(t)
	id, startedAt := w.rateLimitedEvent(t)
	status, raw := w.get(t, "/admin/v1/events/"+id)
	var detail eventsAnswer
	if status != 200 || json.Unmarshal(raw, &detail) != nil {
		t.Fatalf("detail %d %s", status, raw)
	}
	from, err := time.Parse(time.RFC3339Nano, detail.Window.From)
	if err != nil || from.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z") != startedAt || detail.Event.StartedAt != startedAt {
		t.Fatalf("window.from %q started_at %q: %v", detail.Window.From, startedAt, err)
	}
	if detail.Totals.AffectedCalls < 1 || string(detail.EventsConfig) != eventsDefault {
		t.Fatalf("totals %+v config %s", detail.Totals, detail.EventsConfig)
	}
}

func TestEventsServeConcurrentReadersWhileACallIsInFlight(t *testing.T) {
	w := newEventsWorld(t)
	w.rateLimitedEvent(t)
	details, err := w.eng.AdminCallDetails(t.Context(), time.Now())
	if err != nil || len(details) == 0 {
		t.Fatalf("no call in flight: %d %v", len(details), err)
	}
	var wg sync.WaitGroup
	failures := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 5 {
				status, raw, err := w.fetch(t.Context(), "/admin/v1/events")
				if err != nil || status != 200 {
					failures <- fmt.Sprintf("%d %s %v", status, raw, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(failures)
	for failure := range failures {
		t.Error(failure)
	}
}

func TestEventIDGrammarMatchesTheLedger(t *testing.T) {
	w := newEventsWorld(t)
	set, release := w.rt.Acquire()
	defer release()
	service, ok := set.Service(ledgerapi.ServiceName)
	typed, isService := service.(ledgerapi.Service)
	if !ok || !isService {
		t.Fatal("ledger service missing")
	}
	hex := strings.Repeat("0123456789abcdef", 2)
	qctx := ledgerapi.QueryContext{
		Now: time.Now(), Inflight: &ledgerapi.InflightSnapshot{Calls: []ledgerapi.AdminCallDetail{}}, EventConfig: ptrConfig(), ProcessStart: w.eng.ProcessStart(),
	}
	rejected := []string{
		"ev-rate_limited-1767308400000", "ev-rate_limited-176730840000-" + hex, "ev-rate_limited-1767308400000-" + hex[:31],
		"ev-rate_limited-1767308400000-" + strings.ToUpper(hex), "ev-quota-1767308400000-" + hex, "ev-Rate_limited-1767308400000-" + hex,
		"xx-rate_limited-1767308400000-" + hex, "ev-rate_limited-1767308400000-" + hex + "0",
	}
	for _, id := range rejected {
		status, _ := w.get(t, "/admin/v1/events/"+id)
		_, err := typed.Query(t.Context(), qctx, ledgerapi.Request{Kind: ledgerapi.KindEventImpact, Event: &ledgerapi.EventQuery{ID: id}})
		if status != 400 || !errors.Is(err, ledgerapi.ErrBadEventID) {
			t.Fatalf("%s: HTTP %d, ledger %v", id, status, err)
		}
	}
	for _, kind := range ledgerapi.PoolEventKinds() {
		id := "ev-" + kind + "-1767308400000-" + hex
		status, raw := w.get(t, "/admin/v1/events/"+id)
		_, err := typed.Query(t.Context(), qctx, ledgerapi.Request{Kind: ledgerapi.KindEventImpact, Event: &ledgerapi.EventQuery{ID: id}})
		if status != 404 || !strings.Contains(string(raw), `"event_not_found"`) || !errors.Is(err, ledgerapi.ErrEventNotFound) {
			t.Fatalf("%s: HTTP %d %s, ledger %v", id, status, raw, err)
		}
	}
}

func ptrConfig() *ledgerapi.EventConfig {
	cfg := ledgerapi.DefaultEventConfig()
	return &cfg
}
