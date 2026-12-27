package hook_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestFailureWrittenRequiresSuccessfulWrite(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, panics := range []bool{false, true} {
			name := "whole/error"
			if stream {
				name = "stream/error"
			}
			if panics {
				name += "/panic"
			}
			t.Run(name, func(t *testing.T) {
				f := newWriteFixture(t)
				f.in.only = "WriteOutcome"
				if stream {
					f.open(t)
					f.in.only = "Fail"
				}
				f.in.err, f.in.panics = errWrite, panics
				f.w.Fail(contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: 400, Protocol: "proto", Raw: []byte(`{"error":"synthetic"}`)}, nil)
				if f.w.FailureWritten() || !f.w.Broken() || f.count(hook.EventOutcomeWrite) != 1 {
					t.Fatalf("written %v, broken %v, counters %v", f.w.FailureWritten(), f.w.Broken(), f.g.Counts())
				}
			})
		}
	}
}

func TestFailureWrittenRequiresSuccessfulReplyFlush(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, donePanics := range []bool{false, true} {
			g, _ := newGuard()
			scope := newScope(t)
			rec := httptest.NewRecorder()
			var order []string
			rewrite := &tagRewrite{tag: "rewrite", donePanics: donePanics, order: &order}
			wrapped, done := g.WrapReply(scope, []hook.Part[contract.ReplyRewriter]{{PluginID: "rewrite", Impl: rewrite}}, &contract.Call{}, rec)
			in := &concurrentIngress{fakeIngress: &fakeIngress{}}
			w := g.NewWriter(scope, hook.Part[contract.Ingress]{PluginID: "in", Impl: in}, wrapped, &contract.Call{}, done, nil)
			if stream {
				if v := w.OpenStream(); v.Kind != hook.VerdictOK {
					t.Fatal(v)
				}
			}
			w.Fail(contract.Outcome{Kind: contract.OutcomeRequestRejected, Status: http.StatusBadRequest}, nil)
			if w.FailureWritten() == donePanics || w.Broken() != donePanics || len(order) != 1 {
				t.Fatalf("stream %v, flush panic %v: written %v, broken %v, flushes %d", stream, donePanics, w.FailureWritten(), w.Broken(), len(order))
			}
			want := "whole\nrewrite"
			if stream {
				want = "fail\nrewrite"
			}
			if rec.Body.String() != want {
				t.Fatalf("caller body %q, want %q", rec.Body.String(), want)
			}
		}
	}
}
