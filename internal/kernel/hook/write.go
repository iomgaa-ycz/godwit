package hook

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type Writer struct {
	recordAccount  string
	failureWritten bool
	mu             sync.Mutex
	progress       *ResponseProgress
	finished       bool
	activity       func(bool)
	writeDone      chan struct{}
	guard          *Guard
	scope          *CallScope
	site           Site
	in             contract.Ingress
	w              http.ResponseWriter
	call           *contract.Call

	done    func()
	flushed bool

	broken bool
	failed Verdict

	begun bool

	stream contract.StreamWriter
	closed bool
}

func (g *Guard) NewWriter(scope *CallScope, in Part[contract.Ingress], w http.ResponseWriter, call *contract.Call, done func(), progress *ResponseProgress) *Writer {
	if progress == nil && w != nil {
		w, progress = TrackResponse(w)
	}
	return &Writer{
		writeDone: make(chan struct{}, 1), progress: progress, guard: g, scope: scope, site: Site{Method: IngressWrite, PluginID: in.PluginID},
		in: in.Impl, w: w, call: call, done: done,
	}
}

func (wr *Writer) WriteResult(res *contract.Result) Verdict {
	return wr.WriteResultHeaders(res, nil)
}

func (wr *Writer) WriteResultHeaders(res *contract.Result, header http.Header, account ...string) Verdict {
	wr.mu.Lock()
	defer wr.notifyWrite()
	defer wr.mu.Unlock()
	return wr.write("WriteResult", true, func(ctx context.Context) error {
		wr.headers(header, account...)
		return wr.in.WriteResult(ctx, wr.w, wr.call, res)
	})
}

func (wr *Writer) OpenStream() Verdict {
	wr.mu.Lock()
	defer wr.notifyWrite()
	defer wr.mu.Unlock()
	return wr.openStream(nil)
}

func (wr *Writer) openStream(header http.Header, account ...string) Verdict {
	if wr.broken {
		return wr.failed
	}
	si, ok := wr.in.(contract.StreamIngress)
	if !ok {
		return wr.guard.internal(wr.site, "OpenStream on an ingress that cannot stream", errNotStreamIngress)
	}
	if wr.stream != nil {
		return wr.guard.internal(wr.site, "OpenStream called twice", errStreamOpened)
	}
	v := wr.write("OpenStream", false, func(ctx context.Context) error {
		wr.headers(header, account...)
		sw, err := si.OpenStream(ctx, wr.w, wr.call)
		if err != nil {
			return err //nolint:wrapcheck
		}
		wr.stream = sw
		return nil
	})
	if v.Kind == VerdictOK && wr.stream == nil {
		v = wr.breakWith(wr.guard.internal(wr.site, "OpenStream returned no writer and no error", errNoStreamWriter))
	}

	if v.Kind != VerdictOK && wr.progress != nil && !wr.progress.Committed() &&
		wr.scope.Request().Err() == nil && !wr.scope.rewritePanicked.Load() {
		wr.broken = false
	}
	return v
}

func (wr *Writer) EnsureStream(header http.Header, account ...string) (opened bool, v Verdict) {
	wr.mu.Lock()
	defer wr.notifyWrite()
	defer wr.mu.Unlock()
	if wr.broken {
		return false, wr.failed
	}
	if wr.closed || wr.finished {
		return false, wr.guard.internal(wr.site, "OpenStream after the response ended", errStreamClosed)
	}
	if wr.stream != nil {
		return false, Verdict{Kind: VerdictOK}
	}
	v = wr.openStream(header, account...)
	return v.Kind == VerdictOK, v
}

func (wr *Writer) Fail(o contract.Outcome, header http.Header, account ...string) {
	wr.mu.Lock()
	defer wr.notifyWrite()
	defer wr.mu.Unlock()
	if wr.broken || wr.closed || wr.finished {
		return
	}
	wr.finished = true
	if wr.stream != nil {
		wr.failureWritten = wr.writeOutcome("Fail", func(ctx context.Context) error { return wr.stream.Fail(ctx, o) })
		return
	}
	if wr.progress != nil && wr.progress.Committed() {
		return
	}
	wr.failureWritten = wr.writeOutcome("WriteOutcome", func(ctx context.Context) error {
		wr.headers(header, account...)
		return wr.in.WriteOutcome(ctx, wr.w, o)
	})
}

func (wr *Writer) headers(header http.Header, account ...string) {
	if wr.progress != nil && !wr.progress.Committed() && len(account) > 0 {
		wr.recordAccount = account[0]
	}
	for k, vs := range header {
		wr.w.Header().Del(k)
		for i, v := range vs {
			if i == 0 {
				wr.w.Header().Set(k, v)
			} else {
				wr.w.Header().Add(k, v)
			}
		}
	}
}

func (wr *Writer) WriteEvent(ev contract.Event) Verdict {
	wr.mu.Lock()
	defer wr.notifyWrite()
	defer wr.mu.Unlock()
	sw, v := wr.liveStream("Event")
	if v.Kind != VerdictOK {
		return v
	}
	return wr.write("Event", ev.Class == contract.EventEnd, func(ctx context.Context) error {
		return sw.Event(ctx, ev)
	})
}

func (wr *Writer) WriteKeepAlive() Verdict {
	wr.mu.Lock()
	defer wr.notifyWrite()
	defer wr.mu.Unlock()
	sw, v := wr.liveStream("KeepAlive")
	if v.Kind != VerdictOK {
		return v
	}
	return wr.write("KeepAlive", false, func(ctx context.Context) error {
		return sw.KeepAlive(ctx)
	})
}

func (wr *Writer) WriteStreamError(o contract.Outcome) {
	wr.mu.Lock()
	defer wr.notifyWrite()
	defer wr.mu.Unlock()
	sw, v := wr.liveStream("Fail")
	if v.Kind != VerdictOK {
		return
	}
	wr.writeOutcome("Fail", func(ctx context.Context) error {
		return sw.Fail(ctx, o)
	})
}

func (wr *Writer) WriteOutcome(o contract.Outcome) {
	wr.mu.Lock()
	defer wr.notifyWrite()
	defer wr.mu.Unlock()
	wr.writeOutcome("WriteOutcome", func(ctx context.Context) error {
		return wr.in.WriteOutcome(ctx, wr.w, o)
	})
}

func (wr *Writer) Close() {
	wr.mu.Lock()
	defer wr.notifyWrite()
	defer wr.mu.Unlock()
	if wr.closed {
		return
	}
	wr.closed = true
	if wr.stream == nil {
		return
	}
	sw := wr.stream
	site := Site{Method: IngressStreamClose, PluginID: wr.site.PluginID}
	wr.guard.Read(site, Stop{}, wr.guard.Invoke(site, func() error { sw.Close(); return nil }))
}

func (wr *Writer) Begun() bool {
	wr.mu.Lock()
	defer wr.notifyWrite()
	defer wr.mu.Unlock()
	return wr.begun
}

func (wr *Writer) Broken() bool {
	wr.mu.Lock()
	defer wr.notifyWrite()
	defer wr.mu.Unlock()
	return wr.broken
}

func (wr *Writer) invoke(f func(context.Context) error) (returned bool, err error) {
	wr.begun = true
	req := wr.scope.Request()
	if wr.activity != nil {
		wr.activity(true)
		defer wr.activity(false)
	}
	err = wr.guard.Invoke(wr.site, func() error {
		e := f(req)
		returned = true
		return e
	})
	return returned, err
}

func (wr *Writer) flush() {
	if wr.done == nil || wr.flushed {
		return
	}
	wr.flushed = true
	wr.done()
}

func (wr *Writer) breakWith(v Verdict) Verdict {
	wr.broken, wr.failed = true, v
	return v
}

func (wr *Writer) rewriteVerdict(method string) Verdict {
	err := &contract.InternalError{Message: "a reply rewrite panicked during " + method}
	wr.guard.log.Error("call ends: a reply rewrite panicked", "method", method, "ingress", wr.site.PluginID)
	return wr.breakWith(Verdict{Kind: VerdictInternal, Err: err})
}

var (
	errNotStreamIngress = errors.New("the ingress does not implement StreamIngress")
	errStreamOpened     = errors.New("the stream is already open")
	errNoStreamWriter   = errors.New("OpenStream returned a nil StreamWriter and a nil error")
	errStreamClosed     = errors.New("the response is closed")
	errNoStream         = errors.New("no stream is open")
)

func (wr *Writer) liveStream(method string) (contract.StreamWriter, Verdict) {
	if wr.broken {
		return nil, wr.failed
	}
	if wr.stream == nil || wr.closed || wr.finished {
		return nil, wr.guard.internal(wr.site, method+" without an open stream", errNoStream)
	}
	return wr.stream, Verdict{Kind: VerdictOK}
}

func (wr *Writer) write(method string, delivers bool, f func(context.Context) error) Verdict {
	if wr.closed || wr.finished {
		return wr.guard.internal(wr.site, method+" after the response ended", errStreamClosed)
	}
	if wr.broken {
		return wr.failed
	}
	if delivers && wr.scope.Request().Err() != nil {
		return wr.breakWith(Verdict{
			Kind: VerdictStopped, Reason: contract.StopCallerGone,
			Err: &contract.Stopped{Reason: contract.StopCallerGone, Err: context.Cause(wr.scope.Request())},
		})
	}
	returned, err := wr.invoke(f)
	if wr.scope.rewritePanicked.Load() {
		return wr.rewriteVerdict(method)
	}
	if err == nil {
		if !delivers {
			return Verdict{Kind: VerdictOK}
		}
		wr.flush()
		if wr.scope.rewritePanicked.Load() {
			return wr.rewriteVerdict(method)
		}
		wr.scope.markHandedOver()
		return Verdict{Kind: VerdictOK}
	}

	wr.guard.Count(wr.site.key(EventWriteFailed))
	wr.guard.log.Warn("ingress write failed", "method", method, "plugin", wr.site.PluginID, "err", err)
	req := wr.scope.Request()
	switch {
	case !returned:

		return wr.breakWith(Verdict{Kind: VerdictInternal, Err: err})
	case req.Err() != nil:

		return wr.breakWith(Verdict{
			Kind: VerdictStopped, Reason: contract.StopCallerGone,
			Err: errors.Join(err, &contract.Stopped{Reason: contract.StopCallerGone, Err: context.Cause(req)}),
		})
	default:
		return wr.breakWith(Verdict{Kind: VerdictInternal, Err: err})
	}
}

func (wr *Writer) writeOutcome(method string, f func(context.Context) error) bool {
	if wr.broken || wr.closed {
		return false
	}
	flushFailures := wr.scope.rewriteFlushFailures.Load()
	_, err := wr.invoke(f)
	if wr.scope.rewritePanicked.Load() {
		wr.rewriteVerdict(method)
		return false
	}
	if err != nil {
		wr.guard.Count(wr.site.key(EventOutcomeWrite))
		wr.guard.log.Warn("writing a failed outcome failed; the outcome stands",
			"method", method, "plugin", wr.site.PluginID, "err", err)
		wr.breakWith(Verdict{Kind: VerdictInternal, Err: err})
		return false
	}
	wr.flush()
	if wr.scope.rewritePanicked.Load() {
		wr.rewriteVerdict(method)
		return false
	}
	return wr.scope.rewriteFlushFailures.Load() == flushFailures
}

func (wr *Writer) SetWriteActivity(f func(bool)) {
	wr.mu.Lock()
	defer wr.notifyWrite()
	defer wr.mu.Unlock()
	wr.activity = f
}

func (wr *Writer) WriteDone() <-chan struct{} { return wr.writeDone }

func (wr *Writer) notifyWrite() {
	select {
	case wr.writeDone <- struct{}{}:
	default:
	}
}

func (wr *Writer) TryKeepAlive(header http.Header, started time.Time, interval time.Duration, account ...string) (opened, sent bool, next time.Duration, v Verdict) {
	if !wr.mu.TryLock() {
		return false, false, 0, Verdict{Kind: VerdictOK}
	}
	defer wr.mu.Unlock()
	if wr.broken {
		return false, false, 0, wr.failed
	}
	if wr.closed || wr.finished {
		return false, false, 0, Verdict{Kind: VerdictInternal}
	}
	last := wr.progress.LastWrite()
	if last.IsZero() {
		last = started
	}
	if next = time.Until(last.Add(interval)); next > 0 {
		return false, false, next, Verdict{Kind: VerdictOK}
	}
	if wr.stream == nil {
		if v = wr.openStream(header, account...); v.Kind != VerdictOK {
			return false, false, 0, v
		}
		opened = true
	}
	sw, v := wr.liveStream("KeepAlive")
	if v.Kind != VerdictOK {
		return opened, false, 0, v
	}
	v = wr.write("KeepAlive", false, func(ctx context.Context) error { return sw.KeepAlive(ctx) })
	return opened, v.Kind == VerdictOK, interval, v
}

func (wr *Writer) RecordHeaders() (map[string]string, string) {
	wr.mu.Lock()
	defer wr.mu.Unlock()
	if wr.progress == nil {
		return nil, ""
	}
	header := wr.progress.headers.Load()
	if header == nil {
		return nil, ""
	}
	var out map[string]string
	for name, values := range *header {
		if strings.HasPrefix(strings.ToLower(name), "x-godwit-") && len(values) > 0 {
			if out == nil {
				out = make(map[string]string)
			}
			out[name] = strings.Join(values, ", ")
		}
	}
	return out, wr.recordAccount
}

func (wr *Writer) FailureWritten() bool { wr.mu.Lock(); defer wr.mu.Unlock(); return wr.failureWritten }
