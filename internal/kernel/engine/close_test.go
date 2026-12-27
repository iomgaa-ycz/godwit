package engine

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func lastWrite(j []string) int {
	last := -1
	for i, e := range j {
		switch e {
		case "ingress.OpenStream", "ingress.Event", "ingress.Fail", "ingress.KeepAlive", "ingress.WriteResult", "ingress.WriteOutcome":
			last = i
		}
	}
	return last
}

func TestStreamWriterIsClosedOnceWhateverBecameOfTheCall(t *testing.T) {
	breakAt := func(i int) func(*fx) {
		return func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				s := f.stream(content("a"), content("b"), content("c"), endEv())
				s.panicAt = i
				return contract.Reply{Stream: s}, nil
			}
		}
	}
	for _, tc := range []struct {
		name   string
		mod    func(f *fx, cancel context.CancelFunc)
		want   contract.OutcomeKind
		status int
	}{
		{name: "normal end", want: contract.OutcomeSuccess, status: http.StatusOK},
		{
			name: "the upstream's stream fails midway",
			mod: func(f *fx, _ context.CancelFunc) {
				sendStream(nil, content("a"), errEv(&contract.Failure{Category: contract.Transient}))(f)
			},
			want: contract.OutcomeExhausted, status: http.StatusServiceUnavailable,
		},
		{
			name: "an ingress write fails",
			mod: func(f *fx, _ context.CancelFunc) {
				f.in.eventErr = func(ev contract.Event) error {
					if ev.Class == contract.EventContent {
						return errors.New("write failed")
					}
					return nil
				}
			},
			want: contract.OutcomeInternal, status: http.StatusInternalServerError,
		},
		{
			name: "the caller disconnects",
			mod:  func(f *fx, cancel context.CancelFunc) { cancelIn(cancel)(f) },
			want: contract.OutcomeCanceled, status: 499,
		},
		{
			name: "the upstream adapter panics",
			mod:  func(f *fx, _ context.CancelFunc) { breakAt(2)(f) },
			want: contract.OutcomeInternal, status: http.StatusInternalServerError,
		},
		{
			name: "the kind's completion panics",
			mod:  func(f *fx, _ context.CancelFunc) { f.panicAt("kind.Complete") },
			want: contract.OutcomeInternal, status: http.StatusInternalServerError,
		},
		{
			name: "the ingress panics in an event write",
			mod:  func(f *fx, _ context.CancelFunc) { f.panicAt("ingress.Event") },
			want: contract.OutcomeInternal, status: http.StatusInternalServerError,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				f := newFx(t, withMeter("m1"), func(f *fx) {
					if tc.mod != nil {
						tc.mod(f, cancel)
					}
				})
				defer f.stop()
				f.serveReq(f.req(body("m", true)).WithContext(ctx))
				if f.j.count("ingress.OpenStream") != 1 {
					t.Fatalf("the stream was not opened, so the case proves nothing: %v", f.j.all())
				}
				if n := f.in.closeCount(); n != 1 {
					t.Fatalf("the stream writer was closed %d times, want 1: %v", n, f.j.all())
				}
				j := f.j.all()
				if c, w := slices.Index(j, "ingress.Close"), lastWrite(j); c < w {
					t.Fatalf("Close (%d) came before the last write (%d): %v", c, w, j)
				}
				if n := f.closes("m1"); n != 1 {
					t.Fatalf("the meter session was closed %d times: %v", n, j)
				}

				if c, m := slices.Index(j, "ingress.Close"), max(slices.Index(j, "m1.Settle"), slices.Index(j, "m1.Refund")); m < 0 || c < m {
					t.Fatalf("Close (%d) came before the meter's Settle or Refund (%d): %v", c, m, j)
				}
				f.wantOutcome(tc.want, tc.status)
			})
		})
	}
}

func TestNoStreamWriterNoClose(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream bool
		mod    func(*fx)
		opened int
	}{
		{"OpenStream returns an error", true, func(f *fx) { f.in.openErr = errors.New("cannot open") }, 1},
		{"OpenStream panics", true, func(f *fx) { f.panicAt("ingress.OpenStream") }, 1},
		{"the upstream fails before any event", true, sendErr(&contract.Failure{Category: contract.Transient}), 0},
		{"a call that does not stream", false, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withMeter("m1"), func(f *fx) {
					if tc.mod != nil {
						tc.mod(f)
					}
				})
				defer f.stop()
				f.serve(tc.stream)
				if n := f.j.count("ingress.OpenStream"); n != tc.opened {
					t.Fatalf("OpenStream called %d times, want %d: %v", n, tc.opened, f.j.all())
				}
				if n := f.in.closeCount(); n != 0 {
					t.Fatalf("a stream writer that was never given was closed %d times: %v", n, f.j.all())
				}
			})
		})
	}
}

func TestStreamWriterClosePanicChangesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withMeter("m1"), func(f *fx) { f.in.closePanics = true })
		defer f.stop()
		rec := f.serve(true)
		if rec.Code != http.StatusOK || rec.Body.String() != "head\nhel\nlo\nusage\nend\n" {
			t.Fatalf("%d %q", rec.Code, rec.Body.String())
		}
		if n := f.in.closeCount(); n != 1 {
			t.Fatalf("Close was called %d times, want 1", n)
		}
		if p, d := f.count(hook.SlotIngress, "ingress", hook.EventPanic), f.count(hook.SlotIngress, "ingress", hook.EventDegraded); p != 1 || d != 1 {
			t.Fatalf("counted %d panics and %d degraded, want 1 and 1: %v", p, d, f.g.Counts())
		}
		if f.closes("m1") != 1 {
			t.Fatalf("the meter session: %v", f.j.all())
		}
		f.wantOutcome(contract.OutcomeSuccess, http.StatusOK)
	})
}

type panicHandler struct {
	slog.Handler
	msg string
}

func (h panicHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == h.msg {
		panic("the log handler panics on " + h.msg)
	}
	return h.Handler.Handle(ctx, r) //nolint:wrapcheck
}

func (h panicHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return panicHandler{Handler: h.Handler.WithAttrs(a), msg: h.msg}
}

func (h panicHandler) WithGroup(name string) slog.Handler {
	return panicHandler{Handler: h.Handler.WithGroup(name), msg: h.msg}
}

func TestStreamWriterIsClosedWhenTheEnginePanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withMeter("m1"), func(f *fx) {
			f.logWrap = func(h slog.Handler) slog.Handler { return panicHandler{Handler: h, msg: "ingress write failed"} }
			f.in.eventErr = func(ev contract.Event) error {
				if ev.Class == contract.EventContent {
					return errors.New("write failed")
				}
				return nil
			}
		})
		defer f.stop()
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			f.serve(true)
		}()
		if recovered == nil {
			t.Fatal("the engine's panic did not go on to net/http")
		}
		if n := f.count(SlotEngine, "", EventEnginePanic); n != 1 {
			t.Fatalf("engine panics counted %d, want 1", n)
		}
		if n := f.in.closeCount(); n != 1 {
			t.Fatalf("the stream writer was closed %d times, want 1: %v", n, f.j.all())
		}
		if n := f.closes("m1"); n != 1 {
			t.Fatalf("the meter session was closed %d times: %v", n, f.j.all())
		}
		f.wantOutcome(contract.OutcomeInternal, http.StatusInternalServerError)
	})
}
