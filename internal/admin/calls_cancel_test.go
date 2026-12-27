package admin

import (
	"bytes"
	"context"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func encodingIn(buf []byte, method string) bool {
	n := runtime.Stack(buf, true)
	for _, stack := range bytes.Split(buf[:n], []byte("\n\n")) {
		if bytes.Contains(stack, []byte("encoding/json.Marshal(")) && bytes.Contains(stack, []byte(".(*Handler)."+method+"(")) {
			return true
		}
	}
	return false
}

func endedBulkLedger(rows int) LedgerQuery {
	return func(_ context.Context, _ ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		if req.Kind == "status" {
			return ledgerapi.Result{Status: ledgerapi.Status{Ready: true}}, nil
		}
		calls := make([]ledgerapi.Summary, rows)
		for i := range calls {
			calls[i] = recoveredSummary()
		}
		return ledgerapi.Result{Calls: calls, Total: rows}, nil
	}
}

func TestCallsCancelledWhileEncodingWritesNothing(t *testing.T) {
	cases := []struct {
		name, path, method string
		rig                func(t *testing.T) *callsRig
	}{
		{"ended list", "/admin/v1/calls", "readCalls", func(t *testing.T) *callsRig {
			r := newCallsRig(t, callsNow)
			r.ledger = endedBulkLedger(4000)
			return r
		}},
		{"running list", "/admin/v1/calls?segment=running&limit=500", "readRunningCalls", func(t *testing.T) *callsRig {
			r := newCallsRig(t, callsNow)
			d := runningDetails()[0]
			for range 200 {
				d.Attempts = append(d.Attempts, d.Attempts[0])
			}
			r.be.details = make([]ledgerapi.AdminCallDetail, 500)
			for i := range r.be.details {
				r.be.details[i] = d
			}
			return r
		}},
		{"running detail", "/admin/v1/calls/21", "readCall", func(t *testing.T) *callsRig {
			r := newCallsRig(t, callsNow)
			d := runningDetails()[0]
			for range 40000 {
				d.Attempts = append(d.Attempts, d.Attempts[0])
			}
			r.be.details = []ledgerapi.AdminCallDetail{d}
			return r
		}},
		{"ended detail", "/admin/v1/calls/17", "readCall", func(t *testing.T) *callsRig {
			r := newCallsRig(t, callsNow)
			s := recoveredSummary()
			call := *s.Record.Call
			for range 40000 {
				call.Attempts = append(call.Attempts, call.Attempts[0])
			}
			s.Record.Call = &call
			r.ledger = callsLedger([]ledgerapi.Summary{s})
			return r
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			const attempts = 5
			buf := make([]byte, 1<<22)
			for range attempts {
				r := c.rig(t)
				ctx, cancel := context.WithCancel(t.Context())
				req := httptest.NewRequestWithContext(ctx, "GET", c.path, nil)
				req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
				req.Header.Set("Authorization", "Bearer "+r.key)
				w := &headerWitness{ResponseRecorder: httptest.NewRecorder()}
				done := make(chan struct{})
				go func() {
					defer close(done)
					r.h.ServeHTTP(w, req)
				}()
				hit := false
				for !hit {
					select {
					case <-done:
						cancel()
						goto missed
					default:
					}
					if encodingIn(buf, c.method) {
						cancel()
						if !encodingIn(buf, c.method) {
							<-done
							goto missed
						}
						hit = true
					}
					runtime.Gosched()
				}
				<-done
				cancel()
				if w.headers != 0 || w.Body.Len() != 0 {
					t.Fatalf("a request cancelled while its answer was encoded still wrote %d header(s) and %d body bytes", w.headers, w.Body.Len())
				}
				if r.count("ledger_failed") != 0 {
					t.Fatalf("cancellation counted as a ledger failure")
				}
				return
			missed:
			}
			t.Fatalf("the encoding window was not confirmed before and after cancel in %d attempts", attempts)
		})
	}
}
