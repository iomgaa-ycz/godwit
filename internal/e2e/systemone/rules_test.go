package systemone_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const waitUp = 5 * time.Second

func TestRuleCallerGone(t *testing.T) {
	sent := okReply(t)
	got, release, upGone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		close(got)
		select {
		case <-r.Context().Done():
			close(upGone)
		case <-release:
		}
		<-release
		jsonReply(w, http.StatusOK, sent)
	})
	w := worldOn(t, u)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		res, err := w.do(ctx, req{body: okRequest(t), key: callerKey})
		if err == nil {
			err = res.Body.Close()
		}
		done <- err
	}()
	if !waitFor(got, waitUp) {
		close(release)
		t.Fatal("the upstream got no request")
	}
	cancel()
	if err := <-done; err != nil {
		t.Logf("the caller's request ended: %v", err)
	}
	gone := waitFor(upGone, waitUp)
	close(release)
	if !gone {
		t.Errorf("the upstream request was not cancelled within %v of the caller going", waitUp)
	}
	fails := w.wantFailures(contract.OutcomeCanceled)
	if fails[0].Status != 499 {
		t.Fatalf("status %d, want 499", fails[0].Status)
	}
	if s := w.wrote.String(); s != "" {
		t.Fatalf("written after the caller went: %q", s)
	}
	w.refundedOnce()
}

type wrongSettings struct{ contract.Upstream }

func (wrongSettings) ParseAccount(json.RawMessage) (any, error) {
	return "settings of no adapter", nil
}

func TestRuleMeterCloses(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		status  int
		reply   string
		badAcct bool
		outcome contract.OutcomeKind
		settle  *tokens
	}{
		{
			name: "success", status: http.StatusOK,
			outcome: contract.OutcomeSuccess, settle: &tokens{in: 292, out: 20},
		},
		{
			name: "429 with usage", status: http.StatusTooManyRequests, reply: usage429,
			outcome: contract.OutcomeExhausted, settle: &tokens{in: 120, out: 2},
		},
		{
			name: "500 without usage", status: http.StatusInternalServerError, reply: body500,
			outcome: contract.OutcomeExhausted,
		},
		{
			name: "completion check fails, with usage", body: twoQuestions, status: http.StatusOK, reply: shortReply,
			outcome: contract.OutcomeResultInvalid, settle: &tokens{in: 300, out: 20},
		},
		{
			name: "internal error: settings of the wrong type", status: http.StatusOK, badAcct: true,
			outcome: contract.OutcomeInternal,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := []byte(tc.reply)
			if tc.reply == "" {
				reply = okReply(t)
			}
			body := []byte(tc.body)
			if tc.body == "" {
				body = okRequest(t)
			}
			u := replying(t, tc.status, reply)
			var o options
			if tc.badAcct {
				o.wrapUp = func(up contract.Upstream) contract.Upstream { return wrongSettings{up} }
			}
			w := worldOnWith(t, u, o)
			r := w.call(body)
			if tc.outcome == contract.OutcomeSuccess {
				if r.status != http.StatusOK {
					t.Fatalf("status %d, body %s; want 200", r.status, r.body)
				}
				w.wantFailures()
			} else {
				w.wantFailures(tc.outcome)
			}
			if tc.badAcct && u.count() != 0 {
				t.Fatalf("the upstream got %d requests from an adapter with settings of the wrong type, want 0", u.count())
			}
			if tc.settle == nil {
				w.refundedOnce()
				return
			}
			wantTokens(t, w.settledOnce(), *tc.settle)
			if s := w.m.snapshot().settled[0]; s.Outcome != tc.outcome {
				t.Fatalf("settled as %s, the call ended %s", s.Outcome, tc.outcome)
			}
		})
	}
}
