package chat_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const body500 = `{"error":{"message":"The server had an error while processing your request","type":"server_error"}}`

const waitUp = 5 * time.Second

func TestRuleCallerGoneStream(t *testing.T) {
	fs := glmFrames(t)
	head, tail := fs[:len(fs)-2], fs[len(fs)-2:]
	release, upGone := make(chan struct{}), make(chan struct{})
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		sse(w, head...)
		select {
		case <-r.Context().Done():
			close(upGone)
		case <-release:
		}
		<-release
		writeFrames(w, tail...)
	})
	w := worldOn(t, u, options{})
	ctx, cancel := context.WithCancel(context.Background())
	res := w.post(ctx, request(true, ""))
	readUntil(t, bufio.NewReader(res.Body), `"content":"好"`)
	cancel()
	if err := res.Body.Close(); err != nil {
		t.Log(err)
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
	if strings.Contains(w.wrote.String(), "[DONE]") {
		t.Fatal("[DONE] was written after the caller went")
	}
	w.refundedOnce()
}

func TestRuleCallerGoneNonStream(t *testing.T) {
	sample := readSample(t, "glm_nonstream.json")
	half := len(sample) / 2
	got, release, upGone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		writeFrames(w, string(sample[:half]))
		close(got)
		select {
		case <-r.Context().Done():
			close(upGone)
		case <-release:
		}
		<-release
		writeFrames(w, string(sample[half:]))
	})
	w := worldOn(t, u, options{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		res, err := w.do(ctx, request(false, ""))
		if err == nil {
			err = res.Body.Close()
		}
		done <- err
	}()
	if !waitFor(got, waitUp) {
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

type panicUp struct{ contract.Upstream }

func (u panicUp) Send(ctx context.Context, call *contract.Call, try *contract.Attempt, a contract.UpstreamAccount) (contract.Reply, error) {
	r, err := u.Upstream.Send(ctx, call, try, a)
	if r.Stream != nil {
		r.Stream = &panicStream{EventStream: r.Stream}
	}
	return r, err //nolint:wrapcheck
}

type panicStream struct {
	contract.EventStream
	sawUsage bool
}

func (s *panicStream) Next() (contract.Event, error) {
	if s.sawUsage {
		panic("e2e: the adapter panics mid-stream, after its first usage")
	}
	ev, err := s.EventStream.Next()
	if err == nil && contract.Counted(ev.Usage) {
		s.sawUsage = true
	}
	return ev, err //nolint:wrapcheck
}

func TestRuleAdapterPanicsMidStream(t *testing.T) {
	sample := readSample(t, "glm_stream.sse")
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, frames(sample)...) })
	w := worldOn(t, u, options{wrapUp: func(up contract.Upstream) contract.Upstream { return panicUp{up} }})
	r := w.call(request(true, ""))
	if r.status != http.StatusOK || strings.Contains(string(r.body), "[DONE]") {
		t.Fatalf("status %d, body ends %q; want 200 (head already out) and no [DONE]", r.status, tailOf(r.body))
	}
	fails := w.wantFailures(contract.OutcomeInternal)
	if fails[0].Status != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", fails[0].Status)
	}
	wantTokens(t, w.settledOnce(), tokens{in: 17, out: 94})
	if m := w.m.snapshot(); len(m.settled) != 1 || m.settled[0].Outcome != contract.OutcomeInternal {
		t.Fatalf("settlement %+v, want internal error", m.settled)
	}
}

type wrongSettings struct{ contract.Upstream }

func (wrongSettings) ParseAccount(json.RawMessage) (any, error) {
	return "settings of no adapter", nil
}

func tailOf(b []byte) string {
	if len(b) > 200 {
		return string(b[len(b)-200:])
	}
	return string(b)
}

func TestRuleMeterCloses(t *testing.T) {
	glm := readSample(t, "glm_stream.sse")
	nonStream := readSample(t, "glm_nonstream.json")
	fs := glmFrames(t)
	usageThenError := []string{
		fs[0], fs[len(fs)-3],
		`data: {"id":"x","created":1792929702,"object":"chat.completion.chunk","model":"glm-5.3-flash","choices":[],"usage":{"prompt_tokens":17,"completion_tokens":40,"total_tokens":57}}` + "\n\n",
		`data: {"error":{"message":"The server had an error while processing your request","type":"server_error"}}` + "\n\n",
	}
	for _, tc := range []struct {
		name    string
		stream  bool
		reply   func(w http.ResponseWriter)
		badAcct bool
		outcome contract.OutcomeKind
		settle  *tokens
	}{
		{
			name: "stream success", stream: true,
			reply:   func(w http.ResponseWriter) { sse(w, frames(glm)...) },
			outcome: contract.OutcomeSuccess, settle: &tokens{in: 17, out: 94},
		},
		{
			name: "stream fails after usage", stream: true,
			reply:   func(w http.ResponseWriter) { sse(w, usageThenError...) },
			outcome: contract.OutcomeExhausted, settle: &tokens{in: 17, out: 40},
		},
		{
			name: "stream 500 before the stream", stream: true,
			reply:   func(w http.ResponseWriter) { jsonReply(w, http.StatusInternalServerError, body500) },
			outcome: contract.OutcomeExhausted,
		},
		{
			name: "non-stream success", reply: func(w http.ResponseWriter) { jsonReply(w, http.StatusOK, string(nonStream)) },
			outcome: contract.OutcomeSuccess, settle: &tokens{in: 17, out: 61},
		},
		{
			name: "non-stream 500", reply: func(w http.ResponseWriter) { jsonReply(w, http.StatusInternalServerError, body500) },
			outcome: contract.OutcomeExhausted,
		},
		{
			name: "non-stream internal error", badAcct: true, outcome: contract.OutcomeInternal,
			reply: func(w http.ResponseWriter) { jsonReply(w, http.StatusOK, string(nonStream)) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { tc.reply(w) })
			var o options
			if tc.badAcct {
				o.wrapUp = func(up contract.Upstream) contract.Upstream { return wrongSettings{up} }
			}
			w := worldOn(t, u, o)
			w.call(request(tc.stream, ""))
			if tc.badAcct && u.count() != 0 {
				t.Fatalf("the upstream got %d requests from an adapter with settings of the wrong type, want 0", u.count())
			}
			fails := w.failures()
			for _, f := range fails {
				t.Logf("call ended %s, status %d", f.Outcome, f.Status)
			}
			switch {
			case tc.outcome == contract.OutcomeSuccess && len(fails) != 0:
				t.Fatalf("failures %+v, want success", fails)
			case tc.outcome != contract.OutcomeSuccess && len(fails) != 1:
				t.Fatalf("%d failure records, want 1", len(fails))
			case tc.outcome != contract.OutcomeSuccess && fails[0].Outcome != tc.outcome:
				t.Fatalf("outcome %s, want %s", fails[0].Outcome, tc.outcome)
			}
			if tc.settle == nil {
				w.refundedOnce()
				return
			}
			wantTokens(t, w.settledOnce(), *tc.settle)
			want := contract.OutcomeSuccess
			if len(fails) == 1 {
				want = fails[0].Outcome
			}
			if s := w.m.snapshot().settled[0]; s.Outcome != want {
				t.Fatalf("settled as %s, the call ended %s", s.Outcome, want)
			}
		})
	}
}
