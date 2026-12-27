package engine

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestUnknownKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withMeter("m1"))
		defer f.stop()
		r := f.req(body("m", false))
		r.Header.Set("X-Key", "stranger")
		if rec := f.serveReq(r); rec.Code != http.StatusUnauthorized {
			t.Fatalf("status %d, want 401", rec.Code)
		}
		if f.j.count("m1.Reserve") != 0 || f.j.count("up.Send") != 0 {
			t.Fatalf("reserved or sent: %v", f.j.all())
		}
		f.wantOutcome(contract.OutcomeRefused, http.StatusUnauthorized)
	})
}

func TestRequestRewriteRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.transforms = []*fakeTransform{
				{f: f, id: "rw1", req: func([]byte) ([]byte, error) {
					return nil, &contract.Reject{Status: http.StatusUnavailableForLegalReasons, Message: "no"}
				}},
				{f: f, id: "rw2", req: func(b []byte) ([]byte, error) { return b, nil }},
			}
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusUnavailableForLegalReasons {
			t.Fatalf("status %d, want 451", rec.Code)
		}
		if f.j.count("rw2.RewriteRequest") != 0 || f.j.count("ingress.Decode") != 0 {
			t.Fatalf("went on after the refusal: %v", f.j.all())
		}
	})
}

func TestReceiveAndDecodeRefuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		defer f.stop()
		r := f.req(body("m", false))
		r.Header.Set(contract.HeaderDeadline, "soon")
		if rec := f.serveReq(r); rec.Code != http.StatusBadRequest {
			t.Fatalf("bad control header: %d, want 400", rec.Code)
		}
		if rec := f.serveReq(f.req("{not json")); rec.Code != http.StatusBadRequest {
			t.Fatalf("body that does not decode: %d, want 400", rec.Code)
		}
		outcomes, _, _, _, _ := f.in.written()
		if len(outcomes) != 2 || outcomes[0].Kind != contract.OutcomeRefused || outcomes[1].Kind != contract.OutcomeRefused {
			t.Fatalf("outcomes written: %+v", outcomes)
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		rec := f.serveReq(f.req(body("m", false)).WithContext(ctx))
		if after, _, _, _, _ := f.in.written(); len(after) != 2 || rec.Body.Len() != 0 || len(rec.Header()) != 0 {
			t.Fatalf("something was written to a caller gone: %+v, body %q", after, rec.Body.String())
		}
		fails := recordsOf(f.records(), contract.RecordCallFailure)
		if len(fails) != 3 || fails[2].Outcome != contract.OutcomeCanceled || fails[2].Status != 499 {
			t.Fatalf("records: %+v", fails)
		}
	})
}

func TestKindMissing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) { f.in.kind = "nope" })
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusInternalServerError {
			t.Fatalf("status %d, want 500", rec.Code)
		}
		if n := f.count(SlotEngine, "", EventKindMissing); n != 1 {
			t.Fatalf("counted %d", n)
		}
	})
}

func TestDeadline(t *testing.T) {
	for _, tc := range []struct {
		name   string
		header string
		kind   time.Duration
		want   time.Duration
	}{
		{"caller", "2.5", 7 * time.Second, 2500 * time.Millisecond},
		{"kind default", "", 7 * time.Second, 7 * time.Second},
		{"none", "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var got time.Time
				var hasCtx bool
				f := newFx(t, func(f *fx) {
					f.kind.deadline = tc.kind
					f.ups[0].send = func(ctx context.Context, call *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						got = call.Deadline
						_, hasCtx = ctx.Deadline()
						return contract.Reply{Result: defaultResult()}, nil
					}
				})
				defer f.stop()
				start := time.Now()
				r := f.req(body("m", false))
				if tc.header != "" {
					r.Header.Set(contract.HeaderDeadline, tc.header)
				}
				if rec := f.serveReq(r); rec.Code != http.StatusOK {
					t.Fatalf("status %d", rec.Code)
				}
				if tc.want == 0 {
					if !got.IsZero() || hasCtx {
						t.Fatalf("deadline %v (on the context: %v), want none", got, hasCtx)
					}
					return
				}
				if !got.Equal(start.Add(tc.want)) || !hasCtx {
					t.Fatalf("deadline %v (on the context: %v), want %v", got.Sub(start), hasCtx, tc.want)
				}
			})
		})
	}

	t.Run("runs out", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withMeter("m1"), func(f *fx) {
				f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
					<-ctx.Done()
					return contract.Reply{}, ctx.Err()
				}
			})
			defer f.stop()
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "3")
			start := time.Now()
			if rec := f.serveReq(r); rec.Code != http.StatusGatewayTimeout {
				t.Fatalf("status %d, want 504", rec.Code)
			}
			if d := time.Since(start); d != 3*time.Second {
				t.Fatalf("took %v, want 3s", d)
			}

			if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 1 {
				t.Fatal("the account was cooled for the deadline")
			}
			if f.closes("m1") != 1 || f.j.count("m1.Refund") != 1 {
				t.Fatalf("meter: %v", f.j.all())
			}
			f.wantOutcome(contract.OutcomeDeadline, http.StatusGatewayTimeout)
		})
	})
}

func TestStreamForKindThatCannotStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) { f.kind.caps.Streamable = false })
		defer f.stop()
		if rec := f.serve(true); rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400", rec.Code)
		}
		if f.j.count("up.Send") != 0 {
			t.Fatal("sent")
		}
	})
}

func TestInvalidEstimate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withMeter("m1"), func(f *fx) {
			f.kind.estimate = contract.Usage{"pages": {Value: 1, Source: contract.SourceEstimated}}
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusInternalServerError {
			t.Fatalf("status %d, want 500", rec.Code)
		}
		if f.j.count("m1.Reserve") != 0 || f.closes("m1") != 0 {
			t.Fatalf("meter touched: %v", f.j.all())
		}
		if n := f.count(hook.SlotKind, "kind", hook.EventInternal); n != 1 {
			t.Fatalf("kind internal errors counted %d", n)
		}
	})
}

func TestMeterRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withMeter("m1", "m2", "m3"), func(f *fx) {
			f.meters[1].reserveErr = &contract.Reject{Status: http.StatusPaymentRequired, Message: "out of balance"}
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusPaymentRequired {
			t.Fatalf("status %d, want 402", rec.Code)
		}
		if f.j.count("up.Send") != 0 {
			t.Fatal("sent")
		}
		if f.j.count("m1.Refund") != 1 || f.closes("m1") != 1 || f.closes("m2") != 0 || f.j.count("m3.Reserve") != 0 {
			t.Fatalf("meters: %v", f.j.all())
		}
		if n := f.count(hook.SlotMeter, "", hook.EventEndTwice); n != 0 {
			t.Fatalf("session ended twice: %d", n)
		}
	})
}

func TestNoMeter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("non-streamed: %d", rec.Code)
		}
		if rec := f.serve(true); rec.Code != http.StatusOK {
			t.Fatalf("streamed: %d", rec.Code)
		}
		for _, event := range []string{hook.EventSessionMisuse, hook.EventEndTwice} {
			if n := f.count(hook.SlotMeter, "", event); n != 0 {
				t.Fatalf("%s counted %d", event, n)
			}
		}
	})
}

var errPlugin = errors.New("plugin error")

func TestStreamingRequestForIngressThatCannotStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withMeter("m1"), func(f *fx) { f.noStream = true })
		defer f.stop()

		rec := f.serve(true)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400", rec.Code)
		}
		if f.j.count("up.Send") != 0 || f.j.count("m1.Reserve") != 0 || f.j.count("ingress.OpenStream") != 0 {
			t.Fatalf("went on after the refusal: %v", f.j.all())
		}
		outcomes, _, _, _, started := f.in.written()
		if started != 0 || len(outcomes) != 1 || outcomes[0].Kind != contract.OutcomeRefused || outcomes[0].StatusCode() != http.StatusBadRequest {
			t.Fatalf("started %d, outcomes %+v; want one refusal of 400", started, outcomes)
		}

		if rec := f.serve(false); rec.Code != http.StatusOK || rec.Body.String() != "hello" {
			t.Fatalf("a request that does not stream: %d %q", rec.Code, rec.Body.String())
		}

		if fails := recordsOf(f.records(), contract.RecordCallFailure); len(fails) != 1 ||
			fails[0].Outcome != contract.OutcomeRefused || fails[0].Status != http.StatusBadRequest {
			t.Fatalf("call failure records: %+v", fails)
		}
	})
}

func TestReserveTransientFailureIsInternalError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withMeter("m1"), func(f *fx) {
			f.meters[0].reserveErr = &contract.Failure{Category: contract.Transient, Message: "busy", RetryAfter: time.Second}
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusInternalServerError {
			t.Fatalf("status %d, want 500", rec.Code)
		}
		if f.j.count("m1.Reserve") != 1 || f.j.count("up.Send") != 0 || f.closes("m1") != 0 {
			t.Fatalf("journal %v", f.j.all())
		}
		f.wantOutcome(contract.OutcomeInternal, http.StatusInternalServerError)
		if n := f.count(hook.SlotMeter, "m1", hook.EventInternal); n != 1 {
			t.Fatalf("internal error counted %d times under the meter, want 1", n)
		}
	})
}

func TestAuthGivingInvalidTagsIsInternalError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withMeter("m1"), func(f *fx) {
			f.auth.caller = &contract.Caller{KeyID: "key-1", Tags: map[string]string{"bad key": "v"}}
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusInternalServerError {
			t.Fatalf("status %d, want 500", rec.Code)
		}
		if f.j.count("m1.Reserve") != 0 || f.j.count("up.Send") != 0 || f.j.count("ingress.Decode") != 0 {
			t.Fatalf("went on after the auth plugin broke the contract: %v", f.j.all())
		}
		f.wantOutcome(contract.OutcomeInternal, http.StatusInternalServerError)
		if n := f.count(hook.SlotAuth, "auth", hook.EventInternal); n != 1 {
			t.Fatalf("internal error counted %d times under the auth plugin, want 1; counts %v", n, f.g.Counts())
		}
	})
}
