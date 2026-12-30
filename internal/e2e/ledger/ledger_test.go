package ledger_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi"
	"github.com/iomgaa-ycz/godwit/internal/pricingapi/pricingtest"
	_ "github.com/iomgaa-ycz/godwit/plugins/all"
)

type (
	command struct {
		Stop  bool
		Query ledgerapi.Request
	}
	reply struct {
		Addr   string
		Result ledgerapi.Result
		Error  string
	}
)

type fakeMeter struct{ costs pricingapi.CostsWriter }

func (fakeMeter) Reserve(context.Context, *contract.Call) error { return nil }

func (m fakeMeter) Record(_ context.Context, call *contract.Call, try *contract.Attempt, u contract.Usage) error {
	if contract.Counted(u) {
		cost, list := int64(7), int64(9)
		m.costs.Put(call.ID, "USD", "e2e-prices", pricingapi.AttemptCost{Seq: try.Seq, Account: try.Target.AccountID, Adapter: try.Target.Adapter, CostMicros: &cost, ListCostMicros: &list, PriceSource: pricingapi.PriceCatalog})
	}
	return nil
}

func (m fakeMeter) Settle(_ context.Context, call *contract.Call, _ contract.Settlement) error {
	m.costs.Seal(call.ID)
	return nil
}

func (m fakeMeter) Refund(_ context.Context, call *contract.Call) error {
	m.costs.Seal(call.ID)
	return nil
}

func fakeMeterManifest() contract.Manifest {
	return contract.Manifest{ID: "fake-meter", Slots: []string{"meter"}, Requires: []string{pricingapi.ServiceCostsWriter}, Apply: func(ctx contract.Ctx) error {
		service, _ := ctx.Service(pricingapi.ServiceCostsWriter)
		undo, err := ctx.Registry().Meter("fake-meter", fakeMeter{costs: service.(pricingapi.CostsWriter)})
		if err != nil {
			return fmt.Errorf("fake-meter: %w", err)
		}
		ctx.OnDispose(undo)
		return nil
	}}
}

func TestLedgerProcess(t *testing.T) {
	if os.Getenv("GODWIT_LEDGER_E2E_CHILD") == "yes" {
		serveChild(t)
		return
	}
	sample := `{"choices":[{"finish_reason":"stop","index":0,"message":{"content":"ok","role":"assistant"}}],"created":1,"id":"local","model":"ledger-model","object":"chat.completion","usage":{"completion_tokens":1,"prompt_tokens":2,"total_tokens":3}}`
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "Bearer fake-ledger-limited" {
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(429)
			if _, err := io.WriteString(w, `{"error":{"message":"rate limit","type":"requests","code":"rate_limit_exceeded"}}`); err != nil {
				t.Error(err)
			}
			return
		}
		if _, err := io.WriteString(w, sample); err != nil {
			t.Error(err)
		}
	}))
	defer up.Close()
	dir := t.TempDir()
	first := launch(t, dir, up.URL)
	checkLockInProcess(t, dir, false)
	for _, tc := range []struct {
		key    string
		status int
	}{{"fake-ledger-caller", 200}, {"fake-ledger-caller", 200}, {"fake-ledger-denied", 401}} {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, first.addr+"/v1/chat/completions", strings.NewReader(`{"model":"ledger-model","messages":[{"role":"user","content":"local test"}]}`))
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tc.key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		_, rerr := io.Copy(io.Discard, resp.Body)
		cerr := resp.Body.Close()
		cancel()
		if rerr != nil || cerr != nil || resp.StatusCode != tc.status {
			t.Fatalf("call status %d expected %d read %v close %v", resp.StatusCode, tc.status, rerr, cerr)
		}
	}
	before := first.waitCalls(t, 3)
	var cooled, skipped, failed bool
	events := first.ask(t, ledgerapi.Request{Kind: "events"})
	for _, r := range events.Events {
		if r.AccountChange != nil && (r.AccountChange.Transition == contract.TransitionCooldown || r.AccountChange.Transition == contract.TransitionModelCooldown) {
			cooled = true
		}
	}
	for _, r := range before.Calls {
		if r.Record.Outcome != contract.OutcomeSuccess {
			failed = true
		}
		if len(r.Record.Call.Skips) > 0 {
			skipped = true
		}
	}
	if !cooled || !skipped || !failed {
		t.Fatalf("coverage cooldown=%t skip=%t failure=%t", cooled, skipped, failed)
	}
	first.stop(t)
	checkLockInProcess(t, dir, true)
	second := launch(t, dir, up.URL)
	after := second.waitCalls(t, 3)
	if !reflect.DeepEqual(before.Calls, after.Calls) {
		t.Fatal("calls changed across process restart")
	}
	phases := second.waitProcessRecords(t, 3)
	if len(phases) != 3 || phases[0].Process.Phase != contract.ProcessStarted || phases[1].Process.Phase != contract.ProcessStopped || phases[2].Process.Phase != contract.ProcessStarted || !phases[1].Process.Drained || phases[0].ProcessStart.Equal(phases[2].ProcessStart) || phases[2].At.Before(phases[1].At) {
		t.Fatalf("restart phases %+v", phases)
	}
	for _, row := range after.Calls {
		full := second.ask(t, ledgerapi.Request{Kind: "call", CallID: row.Record.CallID, ProcessStart: row.Record.ProcessStart})
		if full.Record == nil || full.Record.CallID != row.Record.CallID {
			t.Fatal("full record missing after restart")
		}
		answered := row.Record.Outcome == contract.OutcomeSuccess
		if (row.Cost != nil) != answered || !reflect.DeepEqual(full.Cost, row.Cost) {
			t.Fatalf("a call that answered %t lists cost %+v and reads back %+v", answered, row.Cost, full.Cost)
		}
		if answered && (len(row.Cost.Attempts) != 1 || row.Cost.Attempts[0].Account != "b-working" || row.Cost.Attempts[0].Adapter != "openai-compat") {
			t.Fatalf("cost attempts %+v", row.Cost.Attempts)
		}
	}
	stats := second.ask(t, ledgerapi.Request{Kind: "stats", Dimension: "account", Currency: "USD"})
	if c := stats.Overall.Cost; c == nil || c.Cost != pricingapi.Known(14) || c.ListCost != pricingapi.Known(18) || c.FailedCost != pricingapi.Known(0) || c.Missing != 0 {
		t.Fatalf("cost totals after restart %+v", c)
	}
	second.stop(t)
}

func serveChild(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	guard := hook.NewGuard(log)
	rt, err := pluginrt.NewWithHost(append(contract.Registered(), fakeMeterManifest()), guard, log, pluginrt.Host{Reads: []string{ledgerapi.ServiceName}, Provides: pricingtest.Services()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := rt.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	raw, err := json.Marshal(map[string]string{"dir": os.Getenv("GODWIT_LEDGER_E2E_DIR")})
	if err != nil {
		t.Fatal(err)
	}
	entries := []pluginrt.Entry{{ID: "openai-chat"}, {ID: "static-keys", Config: json.RawMessage(`{"keys":[{"id":"caller","key":"fake-ledger-caller"}]}`)}, {ID: "chat"}, {ID: "openai-compat"}, {ID: "fake-meter"}, {ID: "ledger", Config: raw}}
	if err := rt.Reconcile(entries); err != nil {
		t.Fatal(err)
	}
	if err := rt.CheckActive(entries); err != nil {
		t.Fatal(err)
	}
	settings, err := json.Marshal(map[string]string{"base_url": os.Getenv("GODWIT_LEDGER_E2E_UPSTREAM")})
	if err != nil {
		t.Fatal(err)
	}
	table, err := account.New([]account.Account{{ID: "a-limited", Adapter: "openai-compat", Models: []string{"ledger-model"}, Credential: contract.NewCredential([]byte("fake-ledger-limited")), Settings: settings}, {ID: "b-working", Adapter: "openai-compat", Models: []string{"ledger-model"}, Credential: contract.NewCredential([]byte("fake-ledger-working")), Settings: settings}})
	if err != nil {
		t.Fatal(err)
	}
	eng, err := engine.New(rt, table, persist.NewSaver(rt, table, guard, log), guard, log, engine.Options{AllowMemoryOnlyState: true}, entries)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(eng)
	defer srv.Close()
	eng.ProcessRecord(contract.ProcessStarted, "test", false)
	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(reply{Addr: srv.URL}); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(os.Stdin)
	for {
		var cmd command
		if err := dec.Decode(&cmd); err != nil {
			t.Fatal(err)
		}
		if cmd.Stop {
			srv.Close()
			eng.ProcessRecord(contract.ProcessStopped, "test", true)
			if err := rt.Stop(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := enc.Encode(reply{}); err != nil {
				t.Fatal(err)
			}
			return
		}
		set, release := rt.Acquire()
		value, ok := set.Service(ledgerapi.ServiceName)
		var out reply
		if !ok {
			out.Error = "missing ledger service"
		} else {
			var err error
			out.Result, err = value.(ledgerapi.Service).Query(context.Background(), ledgerapi.QueryContext{}, cmd.Query)
			if err != nil {
				out.Error = err.Error()
			}
		}
		release()
		if err := enc.Encode(out); err != nil {
			t.Fatal(err)
		}
	}
}

type process struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	enc     *json.Encoder
	dec     *json.Decoder
	addr    string
	stopped bool
}

func launch(t *testing.T, dir, upstream string) *process {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestLedgerProcess$") //nolint:gosec
	cmd.Env = append(os.Environ(), "GODWIT_LEDGER_E2E_CHILD=yes", "GODWIT_LEDGER_E2E_DIR="+dir, "GODWIT_LEDGER_E2E_UPSTREAM="+upstream, "GORACE=atexit_sleep_ms=0")
	cmd.Stderr = os.Stderr
	cmd.WaitDelay = 5 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &process{cmd: cmd, in: in, enc: json.NewEncoder(in), dec: json.NewDecoder(out)}
	t.Cleanup(func() {
		if !p.stopped {
			cancel()
			if err := in.Close(); err != nil {
				t.Log(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Log(err)
			}
		}
	})
	var initial reply
	if err := p.dec.Decode(&initial); err != nil {
		t.Fatal(err)
	}
	p.addr = initial.Addr
	return p
}

func (p *process) ask(t *testing.T, q ledgerapi.Request) ledgerapi.Result {
	t.Helper()
	out := p.exchange(t, command{Query: q})
	if out.Error != "" {
		t.Fatal(out.Error)
	}
	return out.Result
}

func (p *process) exchange(t *testing.T, c command) reply {
	t.Helper()
	if err := p.enc.Encode(c); err != nil {
		t.Fatal(err)
	}
	var out reply
	if err := p.dec.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (p *process) waitCalls(t *testing.T, n int) ledgerapi.Result {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		out := p.exchange(t, command{Query: ledgerapi.Request{Kind: "calls"}})
		if out.Error == "" && out.Result.Total == n {
			return out.Result
		}
		select {
		case <-deadline:
			t.Fatalf("calls not ready: %d %s", out.Result.Total, out.Error)
		case <-time.After(time.Millisecond):
		}
	}
}

func (p *process) waitProcessRecords(t *testing.T, n int) []contract.Record {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		out := p.exchange(t, command{Query: ledgerapi.Request{Kind: "events"}})
		var phases []contract.Record
		if out.Error == "" {
			for _, r := range out.Result.Events {
				if r.Process != nil {
					phases = append(phases, r)
				}
			}
			if len(phases) >= n {
				return phases
			}
		}
		select {
		case <-deadline:
			t.Fatalf("process records not ready: %d %s", len(phases), out.Error)
		case <-time.After(time.Millisecond):
		}
	}
}

func (p *process) stop(t *testing.T) {
	t.Helper()
	p.exchange(t, command{Stop: true})
	if err := p.in.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	p.stopped = true
}
