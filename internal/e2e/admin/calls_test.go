package admin_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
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
	callsCallerKey = "fake-calls-caller-key"
)

type callsWorld struct {
	adminKey string
	server   *httptest.Server
	arrived  chan struct{}
	release  chan struct{}
	once     sync.Once
}

func (w *callsWorld) open() { w.once.Do(func() { close(w.release) }) }

func newCallsWorld(t *testing.T, withLedger bool, seed ...func(dir string)) *callsWorld {
	t.Helper()
	w := &callsWorld{arrived: make(chan struct{}, 8), release: make(chan struct{})}
	up := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.arrived <- struct{}{}
		select {
		case <-w.release:
		case <-r.Context().Done():
			return
		}
		rw.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(rw, `{"id":"x","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(up.Close)
	log := slog.New(slog.DiscardHandler)
	g := hook.NewGuard(log)
	rt, err := pluginrt.NewWithHost(contract.Registered(), g, log, pluginrt.Host{Reads: []string{ledgerapi.ServiceName}, Provides: pricingtest.Services()})
	if err != nil {
		t.Fatal(err)
	}
	entries := []pluginrt.Entry{{ID: "openai-chat"}, {ID: "chat"}, {ID: "openai-compat"}, {ID: "static-keys", Config: json.RawMessage(fmt.Sprintf(`{"keys":[{"id":"test","key":%q}]}`, callsCallerKey))}}
	if withLedger {
		dir := t.TempDir()
		for _, fn := range seed {
			fn(dir)
		}
		raw, err := json.Marshal(map[string]string{"dir": dir})
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, pluginrt.Entry{ID: "ledger", Config: raw})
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
	table, err := account.New([]account.Account{{ID: "a", Adapter: "openai-compat", Models: []string{"m"}, Credential: contract.NewCredential([]byte("fake-calls-upstream")), Settings: settings}})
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
	handler := admin.New(identities, false, eng, nil, nil, g, log, admin.CallsConfig{Ledger: func(ctx context.Context, qctx ledgerapi.QueryContext, q ledgerapi.Request) (ledgerapi.Result, error) {
		set, release := rt.Acquire()
		defer release()
		service, ok := set.Service(ledgerapi.ServiceName)
		typed, isService := service.(ledgerapi.Service)
		if !ok || !isService {
			return ledgerapi.Result{}, admin.ErrLedgerUnavailable
		}
		return typed.Query(ctx, qctx, q)
	}}, admin.ReadConfig{Events: ledgerapi.DefaultEventConfig})
	w.server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/admin/") {
			handler.ServeHTTP(rw, r)
			return
		}
		eng.ServeHTTP(rw, r)
	}))
	t.Cleanup(func() {
		w.open()
		w.server.Close()
		handler.Close()
		eng.ProcessRecord(contract.ProcessStopped, "test", true)
	})
	return w
}

func (w *callsWorld) get(t *testing.T, path string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, w.server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+w.adminKey)
	res, err := w.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, rerr := io.ReadAll(res.Body)
	if cerr := res.Body.Close(); rerr != nil || cerr != nil {
		t.Fatal(rerr, cerr)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("%s: %v %s", path, err, raw)
	}
	return res.StatusCode, body
}

func (w *callsWorld) startCall(t *testing.T) <-chan int {
	t.Helper()
	done := make(chan int, 1)
	go func() {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, w.server.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
		if err != nil {
			t.Error(err)
			done <- 0
			return
		}
		req.Header.Set("Authorization", "Bearer "+callsCallerKey)
		res, err := w.server.Client().Do(req)
		if err != nil {
			t.Error(err)
			done <- 0
			return
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		done <- res.StatusCode
	}()
	select {
	case <-w.arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("the call never reached the upstream")
	}
	return done
}

func (w *callsWorld) finish(t *testing.T, done <-chan int) {
	t.Helper()
	w.open()
	select {
	case status := <-done:
		if status != 200 {
			t.Fatalf("call finished with %d", status)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call did not finish")
	}
}

func oneRow(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	rows, ok := body["rows"].([]any)
	if !ok || len(rows) != 1 {
		t.Fatalf("rows %v", body["rows"])
	}
	row, ok := rows[0].(map[string]any)
	if !ok {
		t.Fatalf("row %v", rows[0])
	}
	return row
}

func TestCallsShowTheInFlightCallThenTheRecordedOne(t *testing.T) {
	w := newCallsWorld(t, true)
	done := w.startCall(t)
	status, body := w.get(t, "/admin/v1/calls?segment=running")
	if status != 200 {
		t.Fatal(status, body)
	}
	row := oneRow(t, body)
	id, _ := row["id"].(string)
	start, _ := row["process_start"].(string)
	if id == "" || start == "" || row["phase"] != "attempting" || row["segment"] != nil {
		t.Fatalf("running row %v", row)
	}
	path := listAt(t, row["attempt_path"])
	if len(path) != 1 {
		t.Fatalf("attempt_path %v", path)
	}
	if item := objectAt(t, path[0]); item["kind"] != "attempt" || item["account"] != "a" || item["model"] != "m" || item["count"] != float64(1) || item["status"] != nil {
		t.Fatalf("attempt_path item %v", item)
	}
	_, narrowed := w.get(t, "/admin/v1/calls?segment=running&model=m&call_id="+url.QueryEscape(id))
	if again := oneRow(t, narrowed); fmt.Sprint(again["attempt_path"]) != fmt.Sprint(row["attempt_path"]) {
		t.Fatalf("attempt_path changed with a filter: %v vs %v", again["attempt_path"], row["attempt_path"])
	}
	for _, ref := range []string{id, id + "@" + start} {
		status, detail := w.get(t, "/admin/v1/calls/"+url.PathEscape(ref))
		if status != 200 || detail["id"] != id || detail["phase"] != "attempting" || detail["detail_available"] != true || len(listAt(t, detail["attempt_records"])) != 1 || fmt.Sprint(detail["attempt_path"]) != fmt.Sprint(row["attempt_path"]) {
			t.Fatalf("running detail %s: %d %v", ref, status, detail)
		}
	}
	w.finish(t, done)
	deadline := time.Now().Add(20 * time.Second)
	for {
		status, body = w.get(t, "/admin/v1/calls?period=all&call_id="+url.QueryEscape(id))
		if status == 200 {
			if rows, _ := body["rows"].([]any); len(rows) == 1 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the ended call never reached the ledger: %d %v", status, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	ended := oneRow(t, body)
	if ended["id"] != id || ended["segment"] != "first_try" || ended["outcome"] != "success" {
		t.Fatalf("ended row %v", ended)
	}
	status, detail := w.get(t, "/admin/v1/calls/"+id)
	records, _ := detail["attempt_records"].([]any)
	if status != 200 || len(records) == 0 || detail["stats"] == nil {
		t.Fatalf("ended detail %d %v", status, detail)
	}
}

func TestCallsReportAnUnknownCall(t *testing.T) {
	w := newCallsWorld(t, true)
	status, body := w.get(t, "/admin/v1/calls/999999999")
	apiError, _ := body["error"].(map[string]any)
	if status != 404 || apiError["code"] != "call_not_found" {
		t.Fatalf("%d %v", status, body)
	}
}

func TestCallsWithoutALedgerKeepTheInFlightView(t *testing.T) {
	w := newCallsWorld(t, false)
	done := w.startCall(t)
	status, body := w.get(t, "/admin/v1/calls?segment=running")
	if status != 200 {
		t.Fatal(status, body)
	}
	row := oneRow(t, body)
	if row["phase"] != "attempting" || row["attempt_path"] != nil {
		t.Fatalf("running row without observers %v", row)
	}
	id, _ := row["id"].(string)
	status, detail := w.get(t, "/admin/v1/calls/"+id)
	if status != 200 || detail["id"] != id || detail["detail_available"] != false || detail["attempt_records"] != nil || detail["attempt_path"] != nil || detail["stats"] == nil {
		t.Fatalf("running detail without observers %d %v", status, detail)
	}
	status, body = w.get(t, "/admin/v1/calls?period=all")
	apiError, _ := body["error"].(map[string]any)
	if status != 503 || apiError["code"] != "ledger_unavailable" {
		t.Fatalf("%d %v", status, body)
	}
	w.finish(t, done)
}

func objectAt(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("not an object: %v", v)
	}
	return m
}

func listAt(t *testing.T, v any) []any {
	t.Helper()
	l, ok := v.([]any)
	if !ok {
		t.Fatalf("not a list: %v", v)
	}
	return l
}

func TestCallsWindowsAgainstTheRealLedger(t *testing.T) {
	w := newCallsWorld(t, true)
	done := w.startCall(t)
	w.finish(t, done)
	deadline := time.Now().Add(20 * time.Second)
	for {
		if status, body := w.get(t, "/admin/v1/calls?period=all"); status == 200 && body["total"] == float64(1) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the ended call never reached the ledger")
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, end := range []string{"0001-01-01T00:00:00Z", "0001-01-01T01:00:00%2B01:00", "0001-01-01T00:00:00.000000001Z"} {
		status, body := w.get(t, "/admin/v1/calls?start_time=0000-12-31T00:00:00Z&end_time="+end)
		if status != 200 || body["total"] != float64(0) || len(listAt(t, body["rows"])) != 0 {
			t.Fatalf("end_time=%s read recorded calls: %d %v", end, status, body)
		}
	}
	status, body := w.get(t, "/admin/v1/calls")
	window := objectAt(t, body["window"])
	if status != 200 || window["requested_from"] != nil || window["clipped"] != true || body["total"] != float64(1) {
		t.Fatalf("default window %d %v", status, body)
	}
	if _, all := w.get(t, "/admin/v1/calls?period=all"); objectAt(t, all["window"])["clipped"] != false {
		t.Fatalf("period=all clipped: %v", all["window"])
	}
}
