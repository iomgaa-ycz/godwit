package engine

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func cancelIn(cancel context.CancelFunc) func(*fx) {
	return func(f *fx) {
		f.kind.complete = func(_ context.Context, _ *contract.Call, ans contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
			cancel()
			return ans, nil
		}
	}
}

func TestCallerGoneBeforeDelivery(t *testing.T) {
	for _, stream := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := newFx(t, withMeter("m1"), cancelIn(cancel))
			defer f.stop()
			rec := f.serveReq(f.req(body("m", stream)).WithContext(ctx))
			if f.j.count("write:end") != 0 || f.j.count("ingress.WriteResult") != 0 || strings.Contains(rec.Body.String(), "end") {
				t.Fatalf("delivered to a caller gone: %v", f.j.all())
			}
			if _, streamErrs, _, _, _ := f.in.written(); len(streamErrs) != 0 {
				t.Fatalf("wrote an error to a caller gone: %+v", streamErrs)
			}

			if f.j.count("m1.Settle") != 1 || f.closes("m1") != 1 {
				t.Fatalf("meter: %v", f.j.all())
			}
			f.wantOutcome(contract.OutcomeCanceled, 499)
		})
	}
}

func TestPanicMidStreamRecordsUsage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s *fakeStream
		f := newFx(t, withMeter("m1"), func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				s = f.stream(usageEv(use(10, 0)), content("a"), content("b"), endEv())
				s.panicAt = 2
				return contract.Reply{Stream: s}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		if !reflect.DeepEqual(f.meters[0].recorded, []contract.Usage{use(10, 0)}) {
			t.Fatalf("recorded %v", f.meters[0].recorded)
		}
		if r, st := f.j.index("m1.Record"), f.j.index("m1.Settle"); r < 0 || st < r || f.closes("m1") != 1 {
			t.Fatalf("journal %v", f.j.all())
		}
		if _, streamErrs, _, _, _ := f.in.written(); len(streamErrs) != 1 || streamErrs[0].Kind != contract.OutcomeInternal {
			t.Fatalf("stream errors %+v", streamErrs)
		}
		f.wantOutcome(contract.OutcomeInternal, http.StatusInternalServerError)
	})
}

func TestSettleOrRefund(t *testing.T) {
	failWith := func(u contract.Usage) error { return &contract.Failure{Category: contract.Transient, Usage: u} }
	for _, tc := range []struct {
		name   string
		mod    func(f *fx, cancel context.CancelFunc)
		whole  func(f *fx)
		stream []contract.Event
		want   contract.OutcomeKind
		settle bool
	}{
		{name: "success", want: contract.OutcomeSuccess, settle: true},
		{
			name:  "failure with usage",
			whole: sendErr(failWith(use(2, 0))), stream: []contract.Event{usageEv(use(2, 0)), errEv(failWith(nil))},
			want: contract.OutcomeExhausted, settle: true,
		},
		{
			name:  "failure without usage",
			whole: sendErr(failWith(nil)), stream: []contract.Event{errEv(failWith(nil))},
			want: contract.OutcomeExhausted, settle: false,
		},
		{
			name: "caller gone", mod: func(f *fx, cancel context.CancelFunc) { cancelIn(cancel)(f) },
			want: contract.OutcomeCanceled, settle: true,
		},
		{
			name: "internal error", mod: func(f *fx, _ context.CancelFunc) { f.panicAt("kind.Complete") },
			want: contract.OutcomeInternal, settle: true,
		},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s stream=%t", tc.name, stream), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					f := newFx(t, withMeter("m1", "m2"), func(f *fx) {
						switch {
						case stream && tc.stream != nil:
							sendStream(nil, tc.stream...)(f)
						case !stream && tc.whole != nil:
							tc.whole(f)
						}
						if tc.mod != nil {
							tc.mod(f, cancel)
						}
					})
					defer f.stop()
					f.serveReq(f.req(body("m", stream)).WithContext(ctx))
					for _, m := range []string{"m1", "m2"} {
						settled, refunded := f.j.count(m+".Settle"), f.j.count(m+".Refund")
						if tc.settle && (settled != 1 || refunded != 0) || !tc.settle && (settled != 0 || refunded != 1) {
							t.Fatalf("%s settled %d, refunded %d; want settle %t", m, settled, refunded, tc.settle)
						}
					}
					if k, _ := f.outcome(); k != tc.want {
						t.Fatalf("outcome %s, want %s", k, tc.want)
					}
				})
			})
		}
	}
}

func TestSuccessWithoutUsageSettles(t *testing.T) {
	for _, stream := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withMeter("m1", "m2"), func(f *fx) {
				f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
					if stream {
						return contract.Reply{Stream: f.stream(content("a"), endEv())}, nil
					}
					whole := defaultResult()
					whole.Usage = nil
					return contract.Reply{Result: whole}, nil
				}
			})
			defer f.stop()
			f.serve(stream)
			for i, m := range f.meters {
				if len(m.recorded) != 0 || len(m.settled) != 1 || m.settled[0].Outcome != contract.OutcomeSuccess || f.j.count(m.id+".Refund") != 0 {
					t.Errorf("stream=%t meter %d: recorded %v, settled %+v, journal %v", stream, i, m.recorded, m.settled, f.j.all())
				}
			}
			if n := f.count(hook.SlotMeter, "", hook.EventNoUsage); n != 1 {
				t.Errorf("stream=%t: success_no_usage %d, want 1", stream, n)
			}
			f.wantOutcome(contract.OutcomeSuccess, http.StatusOK)
		})
	}
}

func TestEveryOutcomeClosesOnce(t *testing.T) {
	blockUntilDone := func(cancel context.CancelFunc) func(*fx) {
		return func(f *fx) {
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				if cancel != nil {
					cancel()
				}
				<-ctx.Done()
				return contract.Reply{}, ctx.Err()
			}
		}
	}
	for _, tc := range []struct {
		name     string
		mod      func(f *fx, cancel context.CancelFunc)
		deadline string
		want     contract.OutcomeKind
		status   int
	}{
		{name: "success", want: contract.OutcomeSuccess, status: 200},
		{
			name: "request rejected", want: contract.OutcomeRequestRejected, status: 404,
			mod: func(f *fx, _ context.CancelFunc) {
				sendErr(&contract.Failure{Category: contract.RequestRejected, Status: 404})(f)
			},
		},
		{
			name: "refused", want: contract.OutcomeRefused, status: 402,
			mod: func(f *fx, _ context.CancelFunc) {
				f.meters = append(f.meters, &fakeMeter{f: f, id: "m2", reserveErr: &contract.Reject{Status: 402}})
			},
		},
		{
			name: "result invalid", want: contract.OutcomeResultInvalid, status: 422,
			mod: func(f *fx, _ context.CancelFunc) {
				f.kind.complete = func(context.Context, *contract.Call, contract.Answer, contract.SubAttempter) (contract.Answer, error) {
					return contract.Answer{}, &contract.Failure{Category: contract.ResultInvalid}
				}
			},
		},
		{
			name: "exhausted", want: contract.OutcomeExhausted, status: 503,
			mod: func(f *fx, _ context.CancelFunc) { sendErr(&contract.Failure{Category: contract.SourceDead})(f) },
		},
		{
			name: "deadline", want: contract.OutcomeDeadline, status: 504, deadline: "1",
			mod: func(f *fx, _ context.CancelFunc) { blockUntilDone(nil)(f) },
		},
		{
			name: "canceled", want: contract.OutcomeCanceled, status: 499,
			mod: func(f *fx, cancel context.CancelFunc) { blockUntilDone(cancel)(f) },
		},
		{
			name: "internal", want: contract.OutcomeInternal, status: 500,
			mod: func(f *fx, _ context.CancelFunc) { f.panicAt("up.Send") },
		},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s stream=%t", tc.name, stream), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					f := newFx(t, withMeter("m1"), func(f *fx) {
						if tc.mod != nil {
							tc.mod(f, cancel)
						}
					})
					defer f.stop()
					r := f.req(body("m", stream)).WithContext(ctx)
					if tc.deadline != "" {
						r.Header.Set(contract.HeaderDeadline, tc.deadline)
					}
					f.serveReq(r)
					if n := f.closes("m1"); n != 1 {
						t.Fatalf("m1 closed %d times: %v", n, f.j.all())
					}
					f.wantOutcome(tc.want, tc.status)
					for _, event := range []string{hook.EventSessionMisuse, hook.EventEndTwice} {
						if n := f.count(hook.SlotMeter, "", event); n != 0 {
							t.Fatalf("%s counted %d", event, n)
						}
					}
				})
			})
		}
	}
}

func TestPanicAtEveryPoint(t *testing.T) {
	for _, tc := range []struct {
		point      string
		stream     bool
		translated bool
		status     int
		reserved   bool
		mod        func(*fx)
	}{
		{point: "ingress.Receive", status: 500},
		{point: "auth.Authenticate", status: 500},
		{point: "ingress.Protocol", status: 500},
		{point: "rw.RewriteRequest", status: 200, reserved: true},
		{point: "ingress.Decode", status: 500},
		{point: "kind.Defaults", status: 500},
		{point: "kind.Capabilities", status: 500},
		{point: "kind.Measures", status: 500},
		{point: "kind.Estimate", status: 500},
		{point: "rw.WrapReply", status: 200, reserved: true},
		{point: "m1.Reserve", status: 500},

		{point: "up.Protocol", status: 503, reserved: true},
		{point: "rw.RewriteTry", status: 200, reserved: true},
		{point: "up.Send", status: 500, reserved: true},
		{point: "up.Send", stream: true, status: 500, reserved: true},
		{point: "stream.Next", stream: true, status: 500, reserved: true},
		{point: "tr.Request", translated: true, status: 500, reserved: true},
		{point: "tr.Response", translated: true, status: 500, reserved: true},
		{point: "tr.Response", translated: true, stream: true, status: 500, reserved: true},
		{point: "tr.Result", translated: true, status: 500, reserved: true},
		{point: "tr.Event", translated: true, stream: true, status: 500, reserved: true},
		{point: "kind.Complete", status: 500, reserved: true},
		{point: "kind.Complete", stream: true, status: 500, reserved: true},
		{point: "ingress.WriteResult", status: 500, reserved: true},
		{point: "ingress.OpenStream", stream: true, status: 500, reserved: true},
		{point: "ingress.Event", stream: true, status: 500, reserved: true},
		{point: "ingress.Encode", status: 500, reserved: true, mod: reask},
		{point: "up.SubSend", status: 500, reserved: true, mod: reask},

		{point: "ingress.WriteOutcome", status: 503, reserved: true, mod: sendErr(&contract.Failure{Category: contract.SourceDead})},
		{
			point: "ingress.Fail", stream: true, status: 503, reserved: true,
			mod: sendStream(nil, content("a"), errEv(&contract.Failure{Category: contract.Transient})),
		},
	} {
		t.Run(fmt.Sprintf("%s stream=%t", tc.point, tc.stream), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withMeter("m1"), func(f *fx) {
					f.transforms = []*fakeTransform{{
						f: f, id: "rw", reply: true,
						req: func(b []byte) ([]byte, error) { return b, nil },
						try: func(b []byte) ([]byte, error) { return b, nil },
					}}
					if tc.translated {
						withTranslated(f)
					}
					if tc.mod != nil {
						tc.mod(f)
					}
				})
				defer f.stop()
				f.panicAt(tc.point)
				f.serve(tc.stream)
				if f.j.count(tc.point) == 0 {
					t.Fatalf("%s was never called: %v", tc.point, f.j.all())
				}
				want := 0
				if tc.reserved {
					want = 1
				}
				if n := f.closes("m1"); n != want {
					t.Fatalf("m1 closed %d times, want %d: %v", n, want, f.j.all())
				}
				var panics uint64
				for k, n := range f.g.Counts() {
					if k.Event == hook.EventPanic {
						panics += n
					}
				}
				if panics == 0 {
					t.Fatal("no panic counted")
				}
				if _, s := f.outcome(); s != tc.status {
					t.Fatalf("status %d, want %d", s, tc.status)
				}
			})
		})
	}
}

func TestRecords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				s := f.stream(defaultEvents()...)
				s.delays = []time.Duration{100 * time.Millisecond, 0, 0, 0, 400 * time.Millisecond}
				return contract.Reply{Stream: s}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		recs := f.records()
		atts := recordsOf(recs, contract.RecordAttempt)
		want := contract.Record{
			Kind: contract.RecordAttempt, CallID: atts[0].CallID, At: atts[0].At, Seq: 1, AccountID: "a1",
			FirstEvent: 100 * time.Millisecond, Generation: 400 * time.Millisecond, Usage: use(3, 5),
		}
		if len(atts) != 1 || !reflect.DeepEqual(atts[0], want) || atts[0].CallID == "" {
			t.Fatalf("attempt records %+v, want %+v", atts, want)
		}
		if n := len(recordsOf(recs, contract.RecordCallFailure)); n != 0 {
			t.Fatalf("%d call failure records for a success", n)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				time.Sleep(time.Second)
				return contract.Reply{}, &contract.Failure{Category: contract.RequestRejected, Status: 413, Usage: use(1, 0)}
			}
		})
		defer f.stop()
		f.serve(false)
		recs := f.records()
		atts, fails := recordsOf(recs, contract.RecordAttempt), recordsOf(recs, contract.RecordCallFailure)
		if len(atts) != 1 || atts[0].Category != contract.RequestRejected || atts[0].Status != 413 || atts[0].Seq != 1 ||
			atts[0].FirstEvent != 0 || !reflect.DeepEqual(atts[0].Usage, use(1, 0)) {
			t.Fatalf("attempt records %+v", atts)
		}
		if len(fails) != 1 || fails[0].Outcome != contract.OutcomeRequestRejected || fails[0].Status != 413 || fails[0].Seq != 1 ||
			fails[0].CallID != atts[0].CallID {
			t.Fatalf("call failure records %+v", fails)
		}
		kindAt := func(k contract.RecordKind) int {
			return slices.IndexFunc(recs, func(r contract.Record) bool { return r.Kind == k })
		}
		if kindAt(contract.RecordAttempt) > kindAt(contract.RecordCallFailure) {
			t.Fatal("the call failure was recorded before its attempt")
		}
	})
}
