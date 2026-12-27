package engine

import (
	"context"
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

func splitEnd(out func(end contract.Event) []contract.Event) func(*fx) {
	return func(f *fx) {
		f.translator.outs = func(ev contract.Event) []contract.Event {
			if ev.Class != contract.EventEnd {
				return []contract.Event{ev}
			}
			return out(ev)
		}
	}
}

func meta(raw string) contract.Event {
	return contract.Event{Class: contract.EventMetadata, Raw: []byte(raw), Protocol: protoIn}
}

var translatedHead = []contract.EventClass{
	contract.EventMetadata, contract.EventContent, contract.EventContent, contract.EventUsage,
}

func TestTranslatorSplittingTheEndIntoTwoEndsIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f := newFx(t, withMeter("m1"), withTranslated, splitEnd(func(end contract.Event) []contract.Event {
			return []contract.Event{end, end}
		}), func(f *fx) {
			f.in.eventErr = func(ev contract.Event) error {
				if ev.Class == contract.EventEnd {
					cancel()
				}
				return nil
			}
		})
		defer f.stop()
		f.serveReq(f.req(body("m", true)).WithContext(ctx))

		f.wantOutcome(contract.OutcomeInternal, http.StatusInternalServerError)
		if n := f.j.count("write:end"); n != 0 {
			t.Fatalf("%d end events were written: %v", n, f.j.all())
		}
		if n := f.count(hook.SlotTranslate, "tr", hook.EventInternal); n != 1 {
			t.Fatalf("translator internal errors counted %d, want 1", n)
		}
		if f.j.count("kind.Complete") != 0 {
			t.Fatalf("completion ran on a stream the translator broke: %v", f.j.all())
		}
	})
}

func TestTranslatorMetadataThenEnd(t *testing.T) {
	twoMetaThenEnd := splitEnd(func(end contract.Event) []contract.Event {
		return []contract.Event{meta("m1"), meta("m2"), end}
	})
	wantAll := append(append([]contract.EventClass{}, translatedHead...), contract.EventMetadata, contract.EventMetadata, contract.EventEnd)

	t.Run("answered", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withMeter("m1"), withTranslated, twoMetaThenEnd)
			defer f.stop()
			if rec := f.serve(true); rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			_, _, evs, _, _ := f.in.written()
			if !reflect.DeepEqual(classes(evs), wantAll) {
				t.Fatalf("written %v, want %v", classes(evs), wantAll)
			}

			j := f.j.all()
			c := slices.Index(j, "kind.Complete")
			if c < 0 {
				t.Fatalf("Complete never ran: %v", j)
			}
			if after := j[c+1:]; !hasWritesInOrder(after, "write:metadata", "write:metadata", "write:end") {
				t.Fatalf("after Complete the journal is %v, want the two metadata events and then the end", after)
			}
			f.wantOutcome(contract.OutcomeSuccess, http.StatusOK)
		})
	})

	t.Run("caller leaves while the metadata events are written", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			metas := 0
			f := newFx(t, withMeter("m1"), withTranslated, twoMetaThenEnd, func(f *fx) {
				f.in.eventErr = func(ev contract.Event) error {
					if ev.Class == contract.EventMetadata && string(ev.Raw) == "m1" {
						metas++
						cancel()
					}
					return nil
				}
			})
			defer f.stop()
			f.serveReq(f.req(body("m", true)).WithContext(ctx))
			_, _, evs, _, _ := f.in.written()
			want := append(append([]contract.EventClass{}, translatedHead...), contract.EventMetadata, contract.EventMetadata)
			if metas != 1 || !reflect.DeepEqual(classes(evs), want) {
				t.Fatalf("written %v (cancel fired %d times), want %v: the second metadata event was not written, or the end was", classes(evs), metas, want)
			}

			f.wantOutcome(contract.OutcomeCanceled, 499)
		})
	})

	t.Run("caller leaves when the end marker is written", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := newFx(t, withMeter("m1"), withTranslated, twoMetaThenEnd, func(f *fx) {
				f.in.eventErr = func(ev contract.Event) error {
					if ev.Class == contract.EventEnd {
						cancel()
					}
					return nil
				}
			})
			defer f.stop()
			f.serveReq(f.req(body("m", true)).WithContext(ctx))
			if f.j.count("write:end") != 1 {
				t.Fatalf("journal %v", f.j.all())
			}
			f.wantOutcome(contract.OutcomeSuccess, http.StatusOK)
		})
	})
}

func hasWritesInOrder(l []string, want ...string) bool {
	var got []string
	for _, e := range l {
		if strings.HasPrefix(e, "write:") {
			got = append(got, e)
		}
	}
	return reflect.DeepEqual(got, want)
}

func TestTranslatorBadEndOutputs(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  func(end contract.Event) []contract.Event
	}{
		{"end then metadata", func(end contract.Event) []contract.Event { return []contract.Event{end, meta("m1")} }},
		{"metadata, content, end", func(end contract.Event) []contract.Event {
			return []contract.Event{meta("m1"), content("c"), end}
		}},
		{"metadata only", func(contract.Event) []contract.Event { return []contract.Event{meta("m1")} }},
		{"nothing", func(contract.Event) []contract.Event { return nil }},
		{"end twice with metadata between", func(end contract.Event) []contract.Event {
			return []contract.Event{end, meta("m1"), end}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withMeter("m1"), withTranslated, splitEnd(tc.out))
				defer f.stop()
				f.serve(true)
				if f.j.count("write:end") != 0 || f.j.count("kind.Complete") != 0 {
					t.Fatalf("a broken end went on: %v", f.j.all())
				}
				if n := f.count(hook.SlotTranslate, "tr", hook.EventInternal); n != 1 {
					t.Fatalf("translator internal errors counted %d, want 1", n)
				}
				_, streamErrs, evs, _, _ := f.in.written()
				if !reflect.DeepEqual(classes(evs), translatedHead) {
					t.Fatalf("written %v, want only %v", classes(evs), translatedHead)
				}
				if len(streamErrs) != 1 || streamErrs[0].Kind != contract.OutcomeInternal {
					t.Fatalf("stream errors %+v", streamErrs)
				}
				f.wantOutcome(contract.OutcomeInternal, http.StatusInternalServerError)
			})
		})
	}
}

func TestTranslatorOtherEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTranslated, func(f *fx) {
			f.translator.outs = func(ev contract.Event) []contract.Event {
				switch ev.Class {
				case contract.EventContent:
					return []contract.Event{ev, ev}
				case contract.EventUsage:
					return nil
				}
				return []contract.Event{ev}
			}
		})
		defer f.stop()
		if rec := f.serve(true); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		_, _, evs, _, _ := f.in.written()
		want := []contract.EventClass{
			contract.EventMetadata, contract.EventContent, contract.EventContent, contract.EventContent, contract.EventContent, contract.EventEnd,
		}
		if !reflect.DeepEqual(classes(evs), want) {
			t.Fatalf("written %v, want %v", classes(evs), want)
		}
		f.wantOutcome(contract.OutcomeSuccess, http.StatusOK)
	})
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withTranslated, func(f *fx) {
			f.translator.outs = func(ev contract.Event) []contract.Event {
				if ev.Class == contract.EventContent {
					return []contract.Event{ev, meta("extra")}
				}
				return []contract.Event{ev}
			}
		})
		defer f.stop()
		f.serve(true)
		if n := f.count(hook.SlotTranslate, "tr", hook.EventInternal); n != 1 {
			t.Fatalf("translator internal errors counted %d, want 1", n)
		}
		f.wantOutcome(contract.OutcomeInternal, http.StatusInternalServerError)
	})
}

func TestPassThroughFrameSplitIntoSeveralEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		evs := []contract.Event{
			{Class: contract.EventMetadata, Raw: []byte("frame-1"), Protocol: protoIn},
			{Class: contract.EventContent, Protocol: protoIn},
			{Class: contract.EventUsage, Raw: []byte("frame-2"), Protocol: protoIn, Usage: use(3, 5)},
			{Class: contract.EventEnd, Protocol: protoIn, FinishReason: "stop"},
		}
		f := newFx(t, sendStream(nil, evs...))
		defer f.stop()
		if rec := f.serve(true); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		_, _, written, _, _ := f.in.written()
		want := []contract.EventClass{contract.EventMetadata, contract.EventContent, contract.EventUsage, contract.EventEnd}
		if !reflect.DeepEqual(classes(written), want) || written[3].Raw != nil {
			t.Fatalf("written %v (end Raw %q), want %v and an end event with no bytes", classes(written), written[3].Raw, want)
		}
		f.wantOutcome(contract.OutcomeSuccess, http.StatusOK)
	})
}

func TestRequestTranslatorGivingNothingIsAnInternalError(t *testing.T) {
	t.Run("the call's attempt", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withMeter("m1"), withTranslated, func(f *fx) { f.translator.reqNil = true })
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusInternalServerError {
				t.Fatalf("status %d, want 500; journal %v", rec.Code, f.j.all())
			}
			if f.j.count("up2.Send") != 0 {
				t.Fatalf("an attempt with no request body was sent: %v", f.j.all())
			}
			if n := f.count(hook.SlotTranslate, "tr", hook.EventInternal); n != 1 {
				t.Fatalf("translator internal errors counted %d, want 1", n)
			}
			if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 1 {
				t.Fatalf("a broken translator cooled the model on the account: %+v", cands)
			}
			f.wantOutcome(contract.OutcomeInternal, http.StatusInternalServerError)
		})
	})

	t.Run("a call kind's re-ask", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, withMeter("m1"), withTranslated, reask, func(f *fx) { f.translator.subReqNil = true })
			defer f.stop()
			if rec := f.serve(false); rec.Code != http.StatusInternalServerError {
				t.Fatalf("status %d, want 500; journal %v", rec.Code, f.j.all())
			}
			if f.j.count("up2.SubSend") != 0 {
				t.Fatalf("a re-ask with no request body was sent: %v", f.j.all())
			}
			if n := f.count(hook.SlotTranslate, "tr", hook.EventInternal); n != 1 {
				t.Fatalf("translator internal errors counted %d, want 1", n)
			}
			f.wantOutcome(contract.OutcomeInternal, http.StatusInternalServerError)
		})
	})
}
