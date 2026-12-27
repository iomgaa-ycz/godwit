package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func classes(evs []contract.Event) []contract.EventClass {
	var out []contract.EventClass
	for _, ev := range evs {
		out = append(out, ev.Class)
	}
	return out
}

func TestStreamCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		defer f.stop()
		if rec := f.serve(true); rec.Code != http.StatusOK || rec.Body.String() != "head\nhel\nlo\nusage\nend\n" {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
		_, _, evs, _, _ := f.in.written()
		want := []contract.EventClass{contract.EventMetadata, contract.EventContent, contract.EventContent, contract.EventUsage, contract.EventEnd}
		if !reflect.DeepEqual(classes(evs), want) {
			t.Fatalf("written %v, want %v", classes(evs), want)
		}
		if c, e := f.j.index("kind.Complete"), f.j.index("write:end"); c < 0 || c > e {
			t.Fatalf("end written before completion: %v", f.j.all())
		}
		if ans := f.kind.answers[0]; !reflect.DeepEqual(classes(ans.Events), want) || ans.Result != nil {
			t.Fatalf("Complete was given %+v", ans)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, func(f *fx) {
			f.kind.complete = func(context.Context, *contract.Call, contract.Answer, contract.SubAttempter) (contract.Answer, error) {
				return contract.Answer{}, &contract.Failure{Category: contract.ResultInvalid, Message: "cut off"}
			}
		})
		defer f.stop()
		f.serve(true)
		_, streamErrs, evs, _, _ := f.in.written()
		if f.j.count("write:end") != 0 || len(evs) != 4 {
			t.Fatalf("written %v", classes(evs))
		}
		want := contract.Outcome{Kind: contract.OutcomeResultInvalid, Message: "cut off"}
		if len(streamErrs) != 1 || !reflect.DeepEqual(streamErrs[0], want) {
			t.Fatalf("stream errors %+v", streamErrs)
		}
		f.wantOutcome(contract.OutcomeResultInvalid, http.StatusUnprocessableEntity)
	})
}

func TestStreamFailsBeforeAnyEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, sendStream(nil, errEv(&contract.Failure{Category: contract.RequestRejected, Status: 400, Message: "bad"})))
		defer f.stop()
		if rec := f.serve(true); rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d", rec.Code)
		}
		outcomes, streamErrs, _, _, started := f.in.written()
		if started != 0 || len(streamErrs) != 0 || len(outcomes) != 1 || outcomes[0].Kind != contract.OutcomeRequestRejected {
			t.Fatalf("started %d, outcomes %+v, stream errors %+v", started, outcomes, streamErrs)
		}
	})
}

func TestStreamFailsAfterEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, sendStream(nil, content("a"), errEv(&contract.Failure{Category: contract.Transient})))
		defer f.stop()
		f.serve(true)
		outcomes, streamErrs, evs, _, started := f.in.written()
		if started != 1 || len(evs) != 1 || len(outcomes) != 0 || len(streamErrs) != 1 || streamErrs[0].Kind != contract.OutcomeExhausted {
			t.Fatalf("started %d, events %d, outcomes %+v, stream errors %+v", started, len(evs), outcomes, streamErrs)
		}
	})
}

func TestStreamStopsAtEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s *fakeStream
		f := newFx(t, sendStream(&s, defaultEvents()...))
		defer f.stop()
		if rec := f.serve(true); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		if s.nexts != len(defaultEvents()) || s.closes != 1 {
			t.Fatalf("Next %d times, Close %d times", s.nexts, s.closes)
		}
		f.wantOutcome(contract.OutcomeSuccess, http.StatusOK)
	})
}

func TestWholeCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t)
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK || rec.Body.String() != "hello" {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
		if c, w := f.j.index("kind.Complete"), f.j.index("ingress.WriteResult"); c < 0 || c > w {
			t.Fatalf("result written before completion: %v", f.j.all())
		}
	})
}

func reask(f *fx) {
	f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
		res, err := sub.SubAttempt(ctx, reqIR{Model: "m", Text: "again"})
		if err != nil {
			return contract.Answer{}, fmt.Errorf("re-ask: %w", err)
		}
		return contract.Answer{Result: res}, nil
	}
}

func TestSubAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withMeter("m1"), reask, func(f *fx) {
			f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
				if try.Sub {
					return contract.Reply{Result: &contract.Result{Raw: []byte("second"), Usage: use(4, 6)}}, nil
				}
				return contract.Reply{Result: defaultResult()}, nil
			}
		})
		defer f.stop()
		if rec := f.serve(false); rec.Code != http.StatusOK || rec.Body.String() != "second" {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
		_, snaps, _ := f.ups[0].sent()
		encoded, err := json.Marshal(reqIR{Model: "m", Text: "again"})
		if err != nil {
			t.Fatal(err)
		}
		if len(snaps) != 2 || snaps[0].Seq != 1 || snaps[0].Sub || snaps[1].Seq != 2 || !snaps[1].Sub ||
			string(snaps[1].Request.Body) != string(encoded) || !reflect.DeepEqual(snaps[1].Request.IR, reqIR{Model: "m", Text: "again"}) {
			t.Fatalf("attempts %+v", snaps)
		}
		if f.j.count("ingress.Encode") != 1 {
			t.Fatal("not encoded")
		}
		m := f.meters[0]
		if !reflect.DeepEqual(m.recorded, []contract.Usage{use(3, 5), use(4, 6)}) || f.j.count("m1.Settle") != 1 || f.closes("m1") != 1 {
			t.Fatalf("meter recorded %v, journal %v", m.recorded, f.j.all())
		}
		recs := recordsOf(f.records(), contract.RecordAttempt)
		if len(recs) != 2 || recs[0].Seq != 1 || recs[1].Seq != 2 {
			t.Fatalf("attempt records %+v", recs)
		}
	})

	t.Run("failure", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var got error
			f := newFx(t, func(f *fx) {
				f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
					_, got = sub.SubAttempt(ctx, reqIR{Model: "m"})
					return contract.Answer{}, fmt.Errorf("re-ask: %w", got)
				}
				f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					if try.Sub {
						return contract.Reply{}, &contract.Failure{Category: contract.ResultInvalid, Message: "still bad"}
					}
					return contract.Reply{Result: defaultResult()}, nil
				}
			})
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status %d, want 422", rec.Code)
			}
			var fail *contract.Failure
			if !errors.As(got, &fail) || fail.Message != "still bad" {
				t.Fatalf("the kind got %v", got)
			}
		})
	})

	t.Run("stopped", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var got error
			f := newFx(t, func(f *fx) {
				f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
					time.Sleep(2 * time.Second)
					_, got = sub.SubAttempt(ctx, reqIR{Model: "m"})
					return contract.Answer{}, fmt.Errorf("re-ask: %w", got)
				}
			})
			defer f.stop()
			r := f.req(body("m", false))
			r.Header.Set(contract.HeaderDeadline, "1")
			if rec := f.serveReq(r); rec.Code != http.StatusGatewayTimeout {
				t.Fatalf("status %d, want 504", rec.Code)
			}
			var stop *contract.Stopped
			if !errors.As(got, &stop) || stop.Reason != contract.StopDeadline {
				t.Fatalf("the kind got %v", got)
			}
			if f.j.count("up.Send") != 1 {
				t.Fatal("the stopped sub-attempt was sent")
			}
		})
	})
}

func TestCacheHit(t *testing.T) {
	cached := &contract.Result{Raw: []byte("cached"), Usage: use(2, 2)}
	for _, stream := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withMeter("m1"), withCache(cached))
			defer f.stop()
			rec := f.serve(stream)
			if want := map[bool]string{true: "cached\n\n\n", false: "cached"}[stream]; rec.Code != http.StatusOK || rec.Body.String() != want {
				t.Fatalf("%d %q, want %q", rec.Code, rec.Body.String(), want)
			}
			if f.j.count("up.Send") != 0 || f.j.count("m1.Reserve") != 0 || f.j.count("m1.Settle") != 1 || f.closes("m1") != 1 {
				t.Fatalf("journal %v", f.j.all())
			}
			want := contract.Settlement{Outcome: contract.OutcomeSuccess, CacheHit: true, CachedUsage: use(2, 2)}
			if s := f.meters[0].settled; !reflect.DeepEqual(s, []contract.Settlement{want}) {
				t.Fatalf("settled %+v", s)
			}
			if stream {
				if s := f.cacheKind().replays[0]; s.nexts != 3 || s.closes != 1 {
					t.Fatalf("replay: Next %d times, Close %d times", s.nexts, s.closes)
				}
			}
			hits := recordsOf(f.records(), contract.RecordCacheHit)
			if len(hits) != 1 || hits[0].Outcome != contract.OutcomeSuccess || hits[0].Status != 200 || !reflect.DeepEqual(hits[0].Usage, use(2, 2)) {
				t.Fatalf("cache hit records %+v", hits)
			}
		})
	}

	t.Run("replay fails before landing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withMeter("m1"), withCache(cached), func(f *fx) { f.cacheKind().replayBreak = 0 })
			defer f.stop()
			if rec := f.serve(true); rec.Code != http.StatusOK || rec.Body.String() != "head\nhel\nlo\nusage\nend\n" {
				t.Fatalf("%d %q", rec.Code, rec.Body.String())
			}
			if f.j.count("m1.Reserve") != 1 || f.j.count("up.Send") != 1 {
				t.Fatalf("journal %v", f.j.all())
			}
			if s := f.meters[0].settled; len(s) != 1 || s[0].CacheHit {
				t.Fatalf("settled %+v", s)
			}
			if hits := recordsOf(f.records(), contract.RecordCacheHit); len(hits) != 0 {
				t.Fatalf("cache hit records %+v", hits)
			}
		})
	})

	t.Run("replay fails after landing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withMeter("m1"), withCache(cached), func(f *fx) { f.cacheKind().replayBreak = 1 })
			defer f.stop()
			f.serve(true)
			if f.j.count("m1.Reserve") != 0 || f.j.count("up.Send") != 0 || f.j.count("m1.Settle") != 1 {
				t.Fatalf("journal %v", f.j.all())
			}
			if _, streamErrs, _, _, _ := f.in.written(); len(streamErrs) != 1 || streamErrs[0].Kind != contract.OutcomeInternal {
				t.Fatalf("stream errors %+v", streamErrs)
			}
			f.wantOutcome(contract.OutcomeInternal, http.StatusInternalServerError)
		})
	})
}

func TestCacheStore(t *testing.T) {
	for _, stream := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withCache(nil))
			defer f.stop()
			if rec := f.serve(stream); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			if w, s := f.j.index(map[bool]string{true: "write:end", false: "ingress.WriteResult"}[stream]), f.j.index("cache.Store"); s < 0 || s < w {
				t.Fatalf("stored before the hand-over, or not at all: %v", f.j.all())
			}
			want := []*contract.Result{defaultResult()}
			if stream {
				want = []*contract.Result{{Raw: []byte("hello"), Usage: use(3, 5)}}
			}
			if !reflect.DeepEqual(f.cache.stored, want) {
				t.Fatalf("stored %+v, want %+v", f.cache.stored, want)
			}

			r := f.req(body("m", stream))
			r.Header.Set(contract.HeaderCacheBypass, "true")
			if rec := f.serveReq(r); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			if f.j.count("cache.Lookup") != 1 || f.j.count("cache.Store") != 1 {
				t.Fatalf("a bypassing call used the cache: %v", f.j.all())
			}
		})
	}
}
