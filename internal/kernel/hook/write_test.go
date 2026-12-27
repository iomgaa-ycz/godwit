package hook_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

var zeroTime time.Time

type fakeIngress struct {
	calls  []string
	err    error
	before func()
	panics bool
	only   string

	opened int
	closes int

	headErr error

	closePanics     bool
	noWriter        bool
	writerWithError bool
}

func (f *fakeIngress) write(name string) error {
	f.calls = append(f.calls, name)
	if f.only != "" && f.only != name {
		return nil
	}
	if f.before != nil {
		f.before()
	}
	if f.panics {
		panic("write")
	}
	return f.err
}

func (f *fakeIngress) Protocol() string { return "proto" }

func (f *fakeIngress) Receive(context.Context, *http.Request) (contract.Envelope, error) {
	return contract.Envelope{}, nil
}

func (f *fakeIngress) Decode(context.Context, *contract.Envelope, []byte) (contract.Decoded, error) {
	return contract.Decoded{}, nil
}

func (f *fakeIngress) Encode(context.Context, *contract.Call, any) ([]byte, error) { return nil, nil }

func (f *fakeIngress) WriteResult(context.Context, http.ResponseWriter, *contract.Call, *contract.Result) error {
	return f.write("WriteResult")
}

func (f *fakeIngress) WriteOutcome(context.Context, http.ResponseWriter, contract.Outcome) error {
	return f.write("WriteOutcome")
}

func (f *fakeIngress) OpenStream(context.Context, http.ResponseWriter, *contract.Call) (contract.StreamWriter, error) {
	err := f.write("OpenStream")
	if err != nil && !f.writerWithError {
		return nil, err
	}
	if f.noWriter {
		return nil, nil
	}
	f.opened++
	return &fakeStream{in: f}, err
}

type fakeStream struct{ in *fakeIngress }

func (s *fakeStream) Event(_ context.Context, ev contract.Event) error {
	return s.in.write("Event:" + string(ev.Class))
}

func (s *fakeStream) KeepAlive(context.Context) error { return s.in.write("KeepAlive") }

func (s *fakeStream) Fail(context.Context, contract.Outcome) error { return s.in.write("Fail") }

func (s *fakeStream) Close() {
	s.in.closes++
	if s.in.closePanics {
		panic("close")
	}
}

type nonStreaming struct{ contract.Ingress }

var errWrite = &writeError{}

type writeError struct{}

func (*writeError) Error() string { return "connection write failed" }

type writeFixture struct {
	g      *hook.Guard
	lb     *logBuf
	in     *fakeIngress
	scope  *hook.CallScope
	w      *hook.Writer
	cancel context.CancelFunc
	last   hook.Verdict
}

func newWriteFixture(t *testing.T) *writeFixture {
	t.Helper()
	g, lb := newGuard()
	req, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	scope := hook.NewCallScope(req, zeroTime)
	t.Cleanup(scope.End)
	in := &fakeIngress{}
	w := g.NewWriter(scope, hook.Part[contract.Ingress]{PluginID: "in", Impl: in}, nil, &contract.Call{}, nil, nil)
	return &writeFixture{g: g, lb: lb, in: in, scope: scope, w: w, cancel: cancel}
}

func (f *writeFixture) open(t *testing.T) {
	t.Helper()
	if v := f.w.OpenStream(); v.Kind != hook.VerdictOK {
		t.Fatalf("OpenStream: %v (%v)", v.Kind, v.Err)
	}
	f.in.calls = nil
}

func (f *writeFixture) count(event string) uint64 {
	return f.g.Counts()[hook.Key{Slot: hook.SlotIngress, PluginID: "in", Event: event}]
}

var (
	content = contract.Event{Class: contract.EventContent}
	end     = contract.Event{Class: contract.EventEnd}
)

func TestWriterSuccess(t *testing.T) {
	f := newWriteFixture(t)
	if v := f.w.OpenStream(); v.Kind != hook.VerdictOK {
		t.Fatalf("start: %v", v.Kind)
	}
	if v := f.w.WriteEvent(content); v.Kind != hook.VerdictOK || f.scope.HandedOver() {
		t.Fatalf("content: %v, handed %v", v.Kind, f.scope.HandedOver())
	}
	if v := f.w.WriteEvent(end); v.Kind != hook.VerdictOK || !f.scope.HandedOver() {
		t.Fatalf("end: %v, handed %v", v.Kind, f.scope.HandedOver())
	}

	if want := []string{"OpenStream", "Event:content", "Event:end"}; !slices.Equal(f.in.calls, want) {
		t.Errorf("ingress calls %v, want %v", f.in.calls, want)
	}

	r := newWriteFixture(t)
	if v := r.w.WriteResult(&contract.Result{}); v.Kind != hook.VerdictOK || !r.scope.HandedOver() {
		t.Fatalf("result: %v, handed %v", v.Kind, r.scope.HandedOver())
	}
}

func TestWriterErrorCallerGone(t *testing.T) {
	for _, write := range []func(*hook.Writer) hook.Verdict{
		func(w *hook.Writer) hook.Verdict { return w.WriteResult(&contract.Result{}) },
		func(w *hook.Writer) hook.Verdict { return w.WriteEvent(content) },
		func(w *hook.Writer) hook.Verdict { return w.WriteKeepAlive() },
	} {
		f := newWriteFixture(t)
		f.open(t)
		f.in.err = errWrite
		f.in.before = f.cancel
		v := write(f.w)
		o, ok := v.Outcome()
		if v.Kind != hook.VerdictStopped || v.Reason != contract.StopCallerGone || !ok || o.StatusCode() != 499 {
			t.Errorf("%v: verdict %v %q, status %d; want caller gone, 499", f.in.calls, v.Kind, v.Reason, o.StatusCode())
		}
		if n := f.count(hook.EventWriteFailed); n != 1 {
			t.Errorf("%v: write_failed %d, want 1", f.in.calls, n)
		}
		if f.scope.HandedOver() {
			t.Errorf("%v: handed over after a failed write", f.in.calls)
		}
	}
}

func TestWriterErrorInternal(t *testing.T) {
	f := newWriteFixture(t)
	f.open(t)
	f.in.err = errWrite
	v := f.w.WriteEvent(end)
	o, _ := v.Outcome()
	if v.Kind != hook.VerdictInternal || o.StatusCode() != http.StatusInternalServerError {
		t.Fatalf("verdict %v, status %d; want internal, 500", v.Kind, o.StatusCode())
	}
	if n := f.count(hook.EventWriteFailed); n != 1 {
		t.Errorf("write_failed %d, want 1", n)
	}
	if f.scope.HandedOver() {
		t.Error("handed over after a failed write")
	}
}

func TestWriterGoneBeforeDelivery(t *testing.T) {
	for _, deliver := range []func(*hook.Writer) hook.Verdict{
		func(w *hook.Writer) hook.Verdict { return w.WriteEvent(end) },
		func(w *hook.Writer) hook.Verdict { return w.WriteResult(&contract.Result{}) },
	} {
		f := newWriteFixture(t)
		f.open(t)
		f.cancel()
		v := deliver(f.w)
		if v.Kind != hook.VerdictStopped || v.Reason != contract.StopCallerGone {
			t.Errorf("verdict %v %q, want caller gone", v.Kind, v.Reason)
		}
		if len(f.in.calls) != 0 {
			t.Errorf("plugin called: %v", f.in.calls)
		}
		if f.scope.HandedOver() {
			t.Error("handed over")
		}
	}
}

func TestWriterBrokenAfterFailure(t *testing.T) {
	f := newWriteFixture(t)
	f.open(t)
	f.in.err = errWrite
	first := f.w.WriteEvent(content)
	f.in.err = nil
	if v := f.w.WriteEvent(end); v.Kind != first.Kind {
		t.Errorf("later write: %v, want the first failure's %v", v.Kind, first.Kind)
	}
	f.w.WriteKeepAlive()
	f.w.WriteStreamError(contract.Outcome{Kind: contract.OutcomeInternal})
	f.w.WriteOutcome(contract.Outcome{Kind: contract.OutcomeInternal})
	if len(f.in.calls) != 1 || !f.w.Broken() {
		t.Errorf("plugin calls %v, want only the first", f.in.calls)
	}
	if f.scope.HandedOver() {
		t.Error("handed over after a failed write")
	}
}

func TestWriterPanicIsInternal(t *testing.T) {
	f := newWriteFixture(t)
	f.open(t)
	f.in.panics = true
	f.in.before = f.cancel
	if v := f.w.WriteKeepAlive(); v.Kind != hook.VerdictInternal {
		t.Errorf("verdict %v, want internal", v.Kind)
	}
	if f.count(hook.EventPanic) != 1 || f.count(hook.EventWriteFailed) != 1 {
		t.Errorf("counts %v", f.g.Counts())
	}
}

func TestWriterOutcomeWriteFails(t *testing.T) {
	f := newWriteFixture(t)
	f.open(t)
	f.in.err = errWrite
	f.w.WriteOutcome(contract.Outcome{Kind: contract.OutcomeRefused})
	if n := f.count(hook.EventOutcomeWrite); n != 1 {
		t.Errorf("outcome_write %d, want 1", n)
	}
	if n := f.count(hook.EventWriteFailed); n != 0 {
		t.Errorf("write_failed %d, want 0", n)
	}
	f.w.WriteStreamError(contract.Outcome{Kind: contract.OutcomeInternal})
	if len(f.in.calls) != 1 {
		t.Errorf("plugin calls %v, want one", f.in.calls)
	}
}

func TestWriterFlushesBeforeHandOver(t *testing.T) {
	g, _ := newGuard()
	scope := hook.NewCallScope(t.Context(), zeroTime)
	defer scope.End()
	var flushes int
	var handedAtFlush bool
	done := func() { flushes++; handedAtFlush = scope.HandedOver() }
	w := g.NewWriter(scope, hook.Part[contract.Ingress]{PluginID: "in", Impl: &fakeIngress{}}, nil, &contract.Call{}, done, nil)
	if v := w.OpenStream(); v.Kind != hook.VerdictOK {
		t.Fatalf("OpenStream: %v", v.Kind)
	}
	w.WriteEvent(content)
	if flushes != 0 {
		t.Fatalf("flushed after a content event")
	}
	w.WriteEvent(end)
	if flushes != 1 || handedAtFlush || !scope.HandedOver() {
		t.Errorf("flushes %d, handed at flush %v, handed %v", flushes, handedAtFlush, scope.HandedOver())
	}
}

func TestWriterEveryMethodPanics(t *testing.T) {
	newW := func(t *testing.T, in contract.Ingress) (*hook.Guard, *hook.Writer) {
		g, _ := newGuard()
		w := g.NewWriter(newScope(t), hook.Part[contract.Ingress]{PluginID: "p", Impl: in}, nil, &contract.Call{}, nil, nil)
		if _, ok := in.(boomStreamIngress); ok {
			if v := w.OpenStream(); v.Kind != hook.VerdictOK {
				t.Fatalf("OpenStream: %v", v.Kind)
			}
		}
		return g, w
	}
	for name, c := range map[string]struct {
		in    contract.Ingress
		write func(*hook.Writer) hook.Verdict
	}{
		"WriteResult": {boom{}, func(w *hook.Writer) hook.Verdict { return w.WriteResult(&contract.Result{}) }},
		"OpenStream":  {boom{}, func(w *hook.Writer) hook.Verdict { return w.OpenStream() }},
		"Event":       {boomStreamIngress{}, func(w *hook.Writer) hook.Verdict { return w.WriteEvent(content) }},
		"Event end":   {boomStreamIngress{}, func(w *hook.Writer) hook.Verdict { return w.WriteEvent(end) }},
		"KeepAlive":   {boomStreamIngress{}, func(w *hook.Writer) hook.Verdict { return w.WriteKeepAlive() }},
	} {
		t.Run(name, func(t *testing.T) {
			g, w := newW(t, c.in)
			if v := c.write(w); v.Kind != hook.VerdictInternal {
				t.Errorf("verdict %v, want internal", v.Kind)
			}
			if cnt(g, hook.SlotIngress, "p", hook.EventPanic) != 1 || cnt(g, hook.SlotIngress, "p", hook.EventWriteFailed) != 1 || !w.Broken() {
				t.Errorf("counts %v, broken %v", g.Counts(), w.Broken())
			}
		})
	}
	for name, c := range map[string]struct {
		in    contract.Ingress
		write func(*hook.Writer)
	}{
		"Fail":         {boomStreamIngress{}, func(w *hook.Writer) { w.WriteStreamError(contract.Outcome{Kind: contract.OutcomeInternal}) }},
		"WriteOutcome": {boom{}, func(w *hook.Writer) { w.WriteOutcome(contract.Outcome{Kind: contract.OutcomeInternal}) }},
	} {
		t.Run(name, func(t *testing.T) {
			g, w := newW(t, c.in)
			c.write(w)
			if cnt(g, hook.SlotIngress, "p", hook.EventPanic) != 1 || cnt(g, hook.SlotIngress, "p", hook.EventOutcomeWrite) != 1 || !w.Broken() {
				t.Errorf("counts %v, broken %v", g.Counts(), w.Broken())
			}
		})
	}
}

func TestWriterStreamCloseExactlyOnce(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *writeFixture)
		run   func(f *writeFixture)
		want  hook.VerdictKind
	}{
		{"normal end", nil, func(f *writeFixture) {
			f.w.WriteEvent(content)
			f.last = f.w.WriteEvent(end)
		}, hook.VerdictOK},
		{"no event at all", nil, func(*writeFixture) {}, hook.VerdictOK},
		{"the ingress fails to write an event", func(f *writeFixture) {
			f.in.only, f.in.err = "Event:content", errWrite
		}, func(f *writeFixture) { f.last = f.w.WriteEvent(content) }, hook.VerdictInternal},
		{"the ingress fails to write the end", func(f *writeFixture) {
			f.in.only, f.in.err = "Event:end", errWrite
		}, func(f *writeFixture) { f.last = f.w.WriteEvent(end) }, hook.VerdictInternal},
		{"the caller is gone before the end", nil, func(f *writeFixture) {
			f.cancel()
			f.last = f.w.WriteEvent(end)
		}, hook.VerdictStopped},
		{"the caller is gone as an event is written", func(f *writeFixture) {
			f.in.only, f.in.err, f.in.before = "Event:content", errWrite, f.cancel
		}, func(f *writeFixture) { f.last = f.w.WriteEvent(content) }, hook.VerdictStopped},
		{"the ingress's Event panics", func(f *writeFixture) {
			f.in.only, f.in.panics = "Event:content", true
		}, func(f *writeFixture) { f.last = f.w.WriteEvent(content) }, hook.VerdictInternal},
		{"a keepalive fails", func(f *writeFixture) {
			f.in.only, f.in.err = "KeepAlive", errWrite
		}, func(f *writeFixture) { f.last = f.w.WriteKeepAlive() }, hook.VerdictInternal},
		{"an error is written into the stream", nil, func(f *writeFixture) {
			f.w.WriteEvent(content)
			f.w.WriteStreamError(contract.Outcome{Kind: contract.OutcomeInternal})
		}, hook.VerdictOK},
		{"the error written into the stream fails", func(f *writeFixture) {
			f.in.only, f.in.err = "Fail", errWrite
		}, func(f *writeFixture) {
			f.w.WriteStreamError(contract.Outcome{Kind: contract.OutcomeInternal})
		}, hook.VerdictOK},
		{"the ingress's Fail panics", func(f *writeFixture) {
			f.in.only, f.in.panics = "Fail", true
		}, func(f *writeFixture) {
			f.w.WriteStreamError(contract.Outcome{Kind: contract.OutcomeInternal})
		}, hook.VerdictOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newWriteFixture(t)
			f.open(t)
			if c.setup != nil {
				c.setup(f)
			}
			c.run(f)
			if f.last.Kind != c.want {
				t.Fatalf("last write: verdict %v, want %v (%v)", f.last.Kind, c.want, f.last.Err)
			}
			if f.in.closes != 0 {
				t.Fatalf("Close called %d times before the call ended, want 0", f.in.closes)
			}
			f.w.Close()
			f.w.Close()
			if f.in.opened != 1 || f.in.closes != 1 {
				t.Errorf("opened %d writers, Close called %d times, want 1 and 1", f.in.opened, f.in.closes)
			}
		})
	}
}

func TestWriterOpenStreamFailsHasNoClose(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *writeFixture)
		want  hook.VerdictKind
		event string
	}{
		{"an error", func(f *writeFixture) { f.in.err = errWrite }, hook.VerdictInternal, hook.EventWriteFailed},
		{"an error with the caller gone", func(f *writeFixture) {
			f.in.err, f.in.before = errWrite, f.cancel
		}, hook.VerdictStopped, hook.EventWriteFailed},
		{"a panic", func(f *writeFixture) { f.in.panics = true }, hook.VerdictInternal, hook.EventWriteFailed},

		{"an error beside a writer", func(f *writeFixture) {
			f.in.err, f.in.writerWithError = errWrite, true
		}, hook.VerdictInternal, hook.EventWriteFailed},

		{"a nil writer and a nil error", func(f *writeFixture) { f.in.noWriter = true }, hook.VerdictInternal, hook.EventInternal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newWriteFixture(t)
			c.setup(f)
			v := f.w.OpenStream()
			if v.Kind != c.want {
				t.Fatalf("verdict %v, want %v (%v)", v.Kind, c.want, v.Err)
			}
			if n := f.count(c.event); n != 1 {
				t.Errorf("%s counted %d times, want 1 (counts %v)", c.event, n, f.g.Counts())
			}
			if !f.w.Broken() {
				t.Error("the Writer is not broken after a failed OpenStream")
			}

			n := len(f.in.calls)
			if later := f.w.WriteEvent(content); later.Kind != c.want {
				t.Errorf("a write after the failed OpenStream: %v, want %v", later.Kind, c.want)
			}
			f.w.Close()
			f.w.Close()
			if f.in.closes != 0 || len(f.in.calls) != n {
				t.Errorf("Close called %d times, ingress calls %v; want 0 Close and no call after OpenStream", f.in.closes, f.in.calls)
			}
		})
	}
}

func TestWriterCloseThatPanics(t *testing.T) {
	f := newWriteFixture(t)
	f.open(t)
	f.in.closePanics = true
	if v := f.w.WriteEvent(end); v.Kind != hook.VerdictOK || !f.scope.HandedOver() {
		t.Fatalf("end: %v, handed %v", v.Kind, f.scope.HandedOver())
	}
	noPanic(t, f.w.Close)
	noPanic(t, f.w.Close)

	if f.in.closes != 1 {
		t.Errorf("Close called %d times, want 1", f.in.closes)
	}
	if n := f.count(hook.EventPanic); n != 1 {
		t.Errorf("panic counted %d times, want 1", n)
	}
	if n := f.count(hook.EventDegraded); n != 1 {
		t.Errorf("degraded counted %d times, want 1", n)
	}
	if n := f.count(hook.EventWriteFailed) + f.count(hook.EventInternal); n != 0 {
		t.Errorf("a panic in Close was counted as a failed write or an internal error: %v", f.g.Counts())
	}
	if !f.scope.HandedOver() || f.w.Broken() {
		t.Errorf("the outcome changed: handed over %v, broken %v", f.scope.HandedOver(), f.w.Broken())
	}

	if got := strings.Count(f.lb.String(), `"msg":"plugin panicked"`); got != 1 {
		t.Errorf("%d panic log lines, want 1: %s", got, f.lb.String())
	}
	if !strings.Contains(f.lb.String(), `"plugin":"in"`) || !strings.Contains(f.lb.String(), "runtime/debug.Stack") {
		t.Errorf("the log does not name the plugin and carry the stack: %s", f.lb.String())
	}
}

func TestWriterBegun(t *testing.T) {
	result := func(w *hook.Writer) hook.Verdict { return w.WriteResult(&contract.Result{}) }
	cases := []struct {
		name  string
		setup func(f *writeFixture)
		write func(f *writeFixture)
		begun bool
	}{
		{"no write yet", nil, func(*writeFixture) {}, false},
		{"WriteResult", nil, func(f *writeFixture) { result(f.w) }, true},
		{"WriteOutcome", nil, func(f *writeFixture) { f.w.WriteOutcome(contract.Outcome{}) }, true},
		{"OpenStream", nil, func(f *writeFixture) { f.w.OpenStream() }, true},

		{"the caller leaves during the write", func(f *writeFixture) { f.in.before = f.cancel }, func(f *writeFixture) {
			if v := result(f.w); v.Kind != hook.VerdictOK {
				t.Errorf("the write: %v, want it handed over", v.Kind)
			}
		}, true},
		{"the write fails", func(f *writeFixture) { f.in.err = errWrite }, func(f *writeFixture) { result(f.w) }, true},
		{"the write panics", func(f *writeFixture) { f.in.panics = true }, func(f *writeFixture) { result(f.w) }, true},

		{"the caller left before the write", func(f *writeFixture) { f.cancel() }, func(f *writeFixture) {
			if v := result(f.w); v.Kind != hook.VerdictStopped {
				t.Errorf("the write: %v, want a caller gone", v.Kind)
			}
		}, false},
		{"a stream write with no stream open", nil, func(f *writeFixture) { f.w.WriteEvent(content) }, false},
		{"a write after OpenStream fails", nil, func(f *writeFixture) {
			f.w.OpenStream()
			f.in.err = errWrite
			f.w.WriteKeepAlive()
		}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newWriteFixture(t)
			if c.setup != nil {
				c.setup(f)
			}
			if f.w.Begun() {
				t.Fatal("Begun before any write")
			}
			c.write(f)
			if got := f.w.Begun(); got != c.begun {
				t.Errorf("Begun = %v, want %v (ingress calls %v)", got, c.begun, f.in.calls)
			}
			if !c.begun && len(f.in.calls) != 0 {
				t.Errorf("the ingress was called: %v", f.in.calls)
			}
		})
	}

	f := newWriteFixture(t)
	f.cancel()
	f.w.WriteEvent(end)
	if f.w.Begun() {
		t.Error("Begun after a write refused before the plugin")
	}
}

func TestWriterStreamMisuse(t *testing.T) {
	t.Run("an ingress that cannot stream", func(t *testing.T) {
		g, lb := newGuard()
		in := &fakeIngress{}
		w := g.NewWriter(newScope(t), hook.Part[contract.Ingress]{PluginID: "in", Impl: nonStreaming{in}}, nil, &contract.Call{}, nil, nil)
		v := w.OpenStream()
		if v.Kind != hook.VerdictInternal {
			t.Fatalf("verdict %v, want internal", v.Kind)
		}
		if o, _ := v.Outcome(); o.StatusCode() != http.StatusInternalServerError {
			t.Errorf("status %d, want 500", o.StatusCode())
		}
		if n := cnt(g, hook.SlotIngress, "in", hook.EventInternal); n != 1 {
			t.Errorf("internal counted %d times, want 1", n)
		}
		if !strings.Contains(lb.String(), "cannot stream") || !strings.Contains(lb.String(), `"plugin":"in"`) {
			t.Errorf("not logged with the plugin: %s", lb.String())
		}
		if w.Broken() || w.Begun() || len(in.calls) != 0 {
			t.Errorf("broken %v, begun %v, calls %v; want none", w.Broken(), w.Begun(), in.calls)
		}

		w.WriteOutcome(contract.Outcome{Kind: contract.OutcomeInternal})
		if len(in.calls) != 1 || in.calls[0] != "WriteOutcome" {
			t.Errorf("calls %v, want only WriteOutcome", in.calls)
		}
		w.Close()
	})

	t.Run("stream writes before the stream is open", func(t *testing.T) {
		f := newWriteFixture(t)
		for name, v := range map[string]hook.Verdict{"Event": f.w.WriteEvent(content), "KeepAlive": f.w.WriteKeepAlive()} {
			if v.Kind != hook.VerdictInternal {
				t.Errorf("%s: verdict %v, want internal", name, v.Kind)
			}
		}
		f.w.WriteStreamError(contract.Outcome{Kind: contract.OutcomeInternal})
		if n := f.count(hook.EventInternal); n != 3 {
			t.Errorf("internal counted %d times, want 3", n)
		}
		if f.w.Broken() || len(f.in.calls) != 0 {
			t.Errorf("broken %v, calls %v; want neither", f.w.Broken(), f.in.calls)
		}
		f.w.Close()
		if f.in.closes != 0 {
			t.Errorf("Close called %d times, there was no writer", f.in.closes)
		}
	})

	t.Run("stream writes after Close", func(t *testing.T) {
		f := newWriteFixture(t)
		f.open(t)
		f.w.Close()
		if v := f.w.WriteEvent(content); v.Kind != hook.VerdictInternal {
			t.Errorf("Event after Close: %v, want internal", v.Kind)
		}
		f.w.WriteStreamError(contract.Outcome{Kind: contract.OutcomeInternal})
		if len(f.in.calls) != 0 || f.in.closes != 1 {
			t.Errorf("ingress calls %v, Close %d times; want no call and one Close", f.in.calls, f.in.closes)
		}
	})

	t.Run("a second OpenStream", func(t *testing.T) {
		f := newWriteFixture(t)
		f.open(t)
		if v := f.w.OpenStream(); v.Kind != hook.VerdictInternal {
			t.Errorf("second OpenStream: %v, want internal", v.Kind)
		}
		f.w.Close()
		if f.in.opened != 1 || f.in.closes != 1 {
			t.Errorf("opened %d writers and closed %d, want 1 and 1: a writer must not be left unclosed", f.in.opened, f.in.closes)
		}
	})
}
