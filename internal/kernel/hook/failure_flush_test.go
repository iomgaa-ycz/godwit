package hook_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type replyFlushWriter struct {
	*httptest.ResponseRecorder
	flushes, failAt int
}

func (w *replyFlushWriter) FlushError() error {
	w.flushes++
	if w.flushes == w.failAt {
		return errWrite
	}
	return nil
}

type forwardReply struct{}

func (forwardReply) WrapReply(_ context.Context, _ *contract.Call, w http.ResponseWriter) (http.ResponseWriter, func()) {
	return w, nil
}

func flushFailureReply(w http.ResponseWriter) error {
	if err := http.NewResponseController(w).Flush(); err != nil {
		return fmt.Errorf("flush failure reply: %w", err)
	}
	return nil
}

type flushIngress struct{ *concurrentIngress }

func (in flushIngress) WriteOutcome(ctx context.Context, w http.ResponseWriter, o contract.Outcome) error {
	if err := in.concurrentIngress.WriteOutcome(ctx, w, o); err != nil {
		return err
	}
	return flushFailureReply(w)
}

func (in flushIngress) OpenStream(ctx context.Context, w http.ResponseWriter, c *contract.Call) (contract.StreamWriter, error) {
	if _, err := in.concurrentIngress.OpenStream(ctx, w, c); err != nil {
		return nil, err
	}
	if err := flushFailureReply(w); err != nil {
		return nil, err
	}
	return flushStream{concurrentStream{in.concurrentIngress}}, nil
}

type flushStream struct{ concurrentStream }

func (s flushStream) Fail(ctx context.Context, o contract.Outcome) error {
	if err := s.concurrentStream.Fail(ctx, o); err != nil {
		return err
	}
	return flushFailureReply(s.in.w)
}

func TestFailureWrittenRejectsReplyFlushError(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, fails := range []bool{false, true} {
			g, _ := newGuard()
			scope := newScope(t)
			rec := &replyFlushWriter{ResponseRecorder: httptest.NewRecorder()}
			if fails {
				rec.failAt = 1
				if stream {
					rec.failAt = 2
				}
			}
			wrapped, done := g.WrapReply(scope, []hook.Part[contract.ReplyRewriter]{{PluginID: "forward", Impl: forwardReply{}}}, &contract.Call{}, rec)
			in := flushIngress{&concurrentIngress{fakeIngress: &fakeIngress{}}}
			w := g.NewWriter(scope, hook.Part[contract.Ingress]{PluginID: "in", Impl: in}, wrapped, &contract.Call{}, done, nil)
			if stream {
				if v := w.OpenStream(); v.Kind != hook.VerdictOK {
					t.Fatal(v)
				}
			}
			w.Fail(contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Protocol: "proto", Raw: []byte(`{"error":"synthetic"}`)}, nil)
			count := cnt(g, hook.SlotTransform, "forward", hook.EventFlushFailed)
			if w.FailureWritten() == fails || (count == 1) != fails {
				t.Errorf("stream %v, flush fails %v: written %v, failures %d", stream, fails, w.FailureWritten(), count)
			}
		}
	}
}
