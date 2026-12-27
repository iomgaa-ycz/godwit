package chat_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/plugins/ingress/openaichat"
)

type forwardFailureReply struct{ hideFlush bool }

type nonFlushingFailureReply struct{ http.ResponseWriter }

func (r forwardFailureReply) WrapReply(_ context.Context, _ *contract.Call, w http.ResponseWriter) (http.ResponseWriter, func()) {
	if r.hideFlush {
		return nonFlushingFailureReply{w}, nil
	}
	return w, nil
}

type failedOutcomeFlush struct {
	*httptest.ResponseRecorder
	fails   bool
	flushes int
}

func (w *failedOutcomeFlush) FlushError() error {
	w.flushes++
	if w.fails {
		return errors.New("synthetic reply flush failure")
	}
	return nil
}

func TestCallEndDoesNotReportErrorBodyAfterReplyFlushFailure(t *testing.T) {
	for _, tc := range []struct {
		name             string
		fails, hideFlush bool
		flushes          int
	}{
		{"success", false, false, 1},
		{"flush error", true, false, 1},
		{"flush unsupported", false, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const raw = `{"error":{"message":"synthetic rejected request","type":"invalid_request_error"}}`
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				jsonReply(w, http.StatusBadRequest, raw)
			})
			world := worldOn(t, u, options{extra: []contract.Manifest{{ID: "forward-failure-reply", Slots: []string{"transform"}, Apply: func(c contract.Ctx) error {
				_, err := c.Registry().Transform("forward-failure-reply", contract.Transform{Reply: forwardFailureReply{hideFlush: tc.hideFlush}})
				return err //nolint:wrapcheck
			}}}})
			rec := &failedOutcomeFlush{ResponseRecorder: httptest.NewRecorder(), fails: tc.fails}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, openaichat.Path, strings.NewReader(request(false, "")))
			req.Header.Set("Authorization", "Bearer "+callerKey)
			req.Header.Set("Content-Type", "application/json")
			world.eng.ServeHTTP(rec, req)
			ends := 0
			for _, record := range world.records() {
				if record.Kind == contract.RecordCallEnd {
					ends++
					if record.Call.UpstreamErrorBody == tc.fails || record.Outcome != contract.OutcomeRequestRejected {
						t.Errorf("flush fails %v: call %+v", tc.fails, record.Call)
					}
				}
			}
			count := world.count(hook.SlotTransform, "forward-failure-reply", hook.EventFlushFailed)
			if ends != 1 || rec.flushes != tc.flushes || (count == 1) != (tc.fails || tc.hideFlush) || rec.Body.String() != raw {
				t.Fatalf("ends %d, flushes %d, flush failures %d, body %q", ends, rec.flushes, count, rec.Body.String())
			}
		})
	}
}
