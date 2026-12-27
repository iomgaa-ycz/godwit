package engine

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

var invalidUsage = contract.Usage{"pages": {Value: 1, Source: contract.SourceMeasured}}

func TestReplayInvalidUsage(t *testing.T) {
	for _, stream := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withMeter("m1"), withCache(&contract.Result{Raw: []byte("cached"), Usage: invalidUsage}))
			defer f.stop()
			if rec := f.serve(stream); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			want := []contract.Settlement{{Outcome: contract.OutcomeSuccess, CacheHit: true}}
			if s := f.meters[0].settled; !reflect.DeepEqual(s, want) {
				t.Fatalf("settled %+v, want %+v", s, want)
			}
			if n := f.count(hook.SlotKind, "kind", hook.EventInternal); n != 1 {
				t.Fatalf("kind internal errors counted %d, want 1", n)
			}
		})
	}
}

func TestTranslatorKeepsClass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTranslated, func(f *fx) {
			f.translator.class = func(c contract.EventClass) contract.EventClass {
				if c == contract.EventContent {
					return contract.EventEnd
				}
				return c
			}
		})
		defer f.stop()
		f.serve(true)
		if f.j.count("write:end") != 0 || f.j.count("kind.Complete") != 0 {
			t.Fatalf("a changed class went out: %v", f.j.all())
		}
		if n := f.count(hook.SlotTranslate, "tr", hook.EventInternal); n != 1 {
			t.Fatalf("translator internal errors counted %d", n)
		}
		f.wantOutcome(contract.OutcomeInternal, http.StatusInternalServerError)
	})
}

func TestSubAttemptAfterCallEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var kept contract.SubAttempter
		f := newFx(t, withMeter("m1"), func(f *fx) {
			f.kind.complete = func(_ context.Context, _ *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
				kept = sub
				return ans, nil
			}
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		_, err := kept.SubAttempt(context.Background(), reqIR{Model: "m"})
		var ie *contract.InternalError
		if !errors.As(err, &ie) {
			t.Fatalf("late sub-attempt: %v, want an internal error", err)
		}
		if f.j.count("up.Send") != 1 || f.j.count("ingress.Encode") != 0 {
			t.Fatalf("late sub-attempt went on: %v", f.j.all())
		}
		if n := f.count(hook.SlotMeter, "", hook.EventSessionMisuse); n != 0 {
			t.Fatalf("session misuse %d", n)
		}
	})
}

func TestSendErrorClosesStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s *fakeStream
		f := newFx(t, func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				s = f.stream(endEv())
				return contract.Reply{Stream: s}, &contract.Failure{Category: contract.Transient}
			}
		})
		defer f.stop()
		if rec := f.serve(true); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d", rec.Code)
		}
		if s.closes != 1 {
			t.Fatalf("stream closed %d times, want 1", s.closes)
		}
	})
}

func TestSendFailureWithInvalidUsage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		q := &contract.QuotaSignal{ObservedAt: start, Windows: []contract.QuotaWindow{{Name: "5h", Used: 100}}}
		f := newFx(t, sendErr(&contract.Failure{Category: contract.SourceDead, Usage: invalidUsage, Quota: q}))
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusInternalServerError {
			t.Fatalf("status %d, want 500", rec.Code)
		}
		if cands, _ := f.acct.Candidates("m", start.Add(30*time.Minute-time.Nanosecond), nil, nil); len(cands) != 0 {
			t.Fatal("not cooled")
		}
		cands, _ := f.acct.Candidates("m", start.Add(30*time.Minute), nil, nil)
		if len(cands) != 1 || !reflect.DeepEqual(cands[0].Info.Quota, q.Windows) {
			t.Fatalf("candidates %+v", cands)
		}
	})
}

func TestBadShapeRecordsUsage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s *fakeStream
		f := newFx(t, withMeter("m1"), func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				s = f.stream(endEv())
				return contract.Reply{Result: defaultResult(), Stream: s}, nil
			}
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusInternalServerError {
			t.Fatalf("status %d", rec.Code)
		}
		if !reflect.DeepEqual(f.meters[0].recorded, []contract.Usage{use(3, 5)}) || f.j.count("m1.Settle") != 1 {
			t.Fatalf("recorded %v, journal %v", f.meters[0].recorded, f.j.all())
		}
		if s.closes != 1 {
			t.Fatal("stream not closed")
		}
	})
}

func TestReplayCallerGoneBeforeWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f := newFx(t, withMeter("m1"), withCache(&contract.Result{Raw: []byte("cached"), Usage: use(2, 2)}),
			func(f *fx) { f.cacheKind().onReplay = cancel })
		defer f.stop()
		f.serveReq(f.req(body("m", false)).WithContext(ctx))
		if f.j.count("ingress.WriteResult") != 0 || f.j.count("m1.Reserve") != 0 || f.closes("m1") != 0 {
			t.Fatalf("journal %v", f.j.all())
		}
		recs := f.records()
		if hits := recordsOf(recs, contract.RecordCacheHit); len(hits) != 0 {
			t.Fatalf("cache hit records %+v", hits)
		}
		fails := recordsOf(recs, contract.RecordCallFailure)
		if len(fails) != 1 || fails[0].Outcome != contract.OutcomeCanceled {
			t.Fatalf("call failure records %+v", fails)
		}
	})
}

func TestSubAttemptAfterComplete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var kept contract.SubAttempter
		var got error
		f := newFx(t, withMeter("m1"), withCache(nil), func(f *fx) {
			f.kind.complete = func(_ context.Context, _ *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
				kept = sub
				return ans, nil
			}
		})
		f.cacheKind().onStorable = func() { _, got = kept.SubAttempt(context.Background(), reqIR{Model: "m"}) }
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		var ie *contract.InternalError
		if !errors.As(got, &ie) || f.j.count("up.Send") != 1 || f.j.count("ingress.Encode") != 0 {
			t.Fatalf("sub-attempt during Store: %v; journal %v", got, f.j.all())
		}
	})
}

func TestReplayInvalidUsageAfterStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f := newFx(t, withMeter("m1"), withCache(&contract.Result{Raw: []byte("cached"), Usage: invalidUsage}), func(f *fx) {
			f.in.eventErr = func(contract.Event) error { cancel(); return nil }
		})
		defer f.stop()
		f.serveReq(f.req(body("m", true)).WithContext(ctx))
		if n := f.count(hook.SlotKind, "kind", hook.EventInternal); n != 1 {
			t.Fatalf("kind internal errors counted %d, want 1", n)
		}
		f.wantOutcome(contract.OutcomeCanceled, 499)
	})
}

func TestBadShapeWritesQuota(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := &contract.QuotaSignal{ObservedAt: time.Now(), Windows: []contract.QuotaWindow{{Name: "5h", Used: 42}}}
		f := newFx(t, func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				res := defaultResult()
				res.Quota = q
				return contract.Reply{Result: res, Stream: f.stream(endEv())}, nil
			}
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusInternalServerError {
			t.Fatalf("status %d", rec.Code)
		}
		if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 1 || !reflect.DeepEqual(cands[0].Info.Quota, q.Windows) {
			t.Fatalf("candidates %+v", cands)
		}
	})
}
