package admin

import (
	"bytes"
	"context"
	"fmt"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type headerWitness struct {
	*httptest.ResponseRecorder
	headers int
}

func (w *headerWitness) WriteHeader(status int) {
	w.headers++
	w.ResponseRecorder.WriteHeader(status)
}

func bigStatsLedger(groups int) func(context.Context, ledgerapi.QueryContext, ledgerapi.Request) (ledgerapi.Result, error) {
	return func(_ context.Context, _ ledgerapi.QueryContext, req ledgerapi.Request) (ledgerapi.Result, error) {
		out := statsFromSummaries(codePair(), req)
		template := out.Groups[1]
		out.Groups = make([]ledgerapi.Group, groups)
		for i := range out.Groups {
			out.Groups[i] = template
			out.Groups[i].Key = fmt.Sprintf("group-%05d", i)
		}
		return out, nil
	}
}

func encodingStats(buf []byte) bool {
	n := runtime.Stack(buf, true)
	for _, stack := range bytes.Split(buf[:n], []byte("\n\n")) {
		if bytes.Contains(stack, []byte("encoding/json.Marshal(")) && bytes.Contains(stack, []byte(".(*Handler).readCallStats(")) {
			return true
		}
	}
	return false
}

func TestCallsStatsCancelledWhileEncodingWritesNothing(t *testing.T) {
	const attempts = 5
	buf := make([]byte, 1<<22)
	for range attempts {
		r := statsRig(t, "")
		r.ledger = bigStatsLedger(20000)
		ctx, cancel := context.WithCancel(t.Context())
		req := httptest.NewRequestWithContext(ctx, "GET", "/admin/v1/calls/stats?dimension=code", nil)
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
		req.Header.Set("Authorization", "Bearer "+r.key)
		w := &headerWitness{ResponseRecorder: httptest.NewRecorder()}
		done := make(chan struct{})
		go func() {
			defer close(done)
			r.h.ServeHTTP(w, req)
		}()
		cancelled := false
		for !cancelled {
			select {
			case <-done:
				cancel()
				goto missed
			default:
			}
			if encodingStats(buf) {
				cancel()
				if !encodingStats(buf) {
					<-done
					goto missed
				}
				cancelled = true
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
}
