package hook_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

func newGuard() (*hook.Guard, *logBuf) {
	var lb logBuf
	return hook.NewGuard(slog.New(redact.WrapHandler(slog.NewJSONHandler(&lb, nil)))), &lb
}

var errPlain = errors.New("plugin broke")

func failure(c contract.Category) *contract.Failure { return &contract.Failure{Category: c} }

type readCase struct {
	name     string
	method   hook.Method
	stop     hook.Stop
	err      error
	panics   bool
	want     hook.VerdictKind
	reason   contract.StopReason
	category contract.Category
	outcome  contract.OutcomeKind
	event    string
}

func runRead(t *testing.T, c readCase) (hook.Verdict, *hook.Guard) {
	t.Helper()
	g, _ := newGuard()
	site := hook.Site{Method: c.method, PluginID: "p"}
	err := c.err
	if c.panics {
		err = g.Invoke(site, func() error { panic("boom") })
	}
	return g.Read(site, c.stop, err), g
}

func checkRead(t *testing.T, c readCase, v hook.Verdict, g *hook.Guard) {
	t.Helper()
	if v.Kind != c.want {
		t.Fatalf("verdict %v, want %v (err %v)", v.Kind, c.want, v.Err)
	}
	if v.Reason != c.reason {
		t.Errorf("reason %q, want %q", v.Reason, c.reason)
	}
	if c.category != "" {
		if v.Failure == nil || v.Failure.Category != c.category {
			t.Errorf("failure %+v, want category %q", v.Failure, c.category)
		}
	}
	o, ok := v.Outcome()
	if c.outcome != "" {
		if !ok || o.Kind != c.outcome {
			t.Errorf("outcome %v (%v), want %q", o.Kind, ok, c.outcome)
		}
	} else if ok {
		t.Errorf("outcome %v, want none", o.Kind)
	}
	want := map[hook.Key]uint64{}
	slot := c.method.Slot()
	if c.event != "" {
		want[hook.Key{Slot: slot, PluginID: "p", Event: c.event}] = 1
	}
	if c.panics {
		want[hook.Key{Slot: slot, PluginID: "p", Event: hook.EventPanic}] = 1
	}
	if got := g.Counts(); !maps.Equal(got, want) {
		t.Errorf("counts %v, want %v", got, want)
	}
}

func TestReadOrder(t *testing.T) {
	deadline := hook.Stop{Call: contract.StopDeadline}
	gone := hook.Stop{Call: contract.StopCallerGone}
	wrapped := fmt.Errorf("send: %w", failure(contract.Transient))
	cases := []readCase{
		{
			name: "deadline, plugin wraps a valid Transient", method: hook.UpstreamSend, stop: deadline,
			err: wrapped, want: hook.VerdictStopped, reason: contract.StopDeadline, outcome: contract.OutcomeDeadline,
		},
		{
			name: "no stop, plugin returns Stopped caller gone", method: hook.KindCall,
			err:  &contract.Stopped{Reason: contract.StopCallerGone},
			want: hook.VerdictInternal, outcome: contract.OutcomeInternal, event: hook.EventInternal,
		},
		{
			name: "deadline, plugin returns Stopped caller gone: the kernel's reason", method: hook.KindCall, stop: deadline,
			err:  &contract.Stopped{Reason: contract.StopCallerGone, Err: context.Canceled},
			want: hook.VerdictStopped, reason: contract.StopDeadline, outcome: contract.OutcomeDeadline,
		},
		{
			name: "caller gone, error event with a Transient and no Stopped", method: hook.StreamErrorEvent, stop: gone,
			err: failure(contract.Transient), want: hook.VerdictStopped, reason: contract.StopCallerGone,
			outcome: contract.OutcomeCanceled,
		},
		{
			name: "retry budget", method: hook.UpstreamSend, stop: hook.Stop{Call: contract.StopRetryBudget},
			err: errPlain, want: hook.VerdictStopped, reason: contract.StopRetryBudget, outcome: contract.OutcomeExhausted,
		},
		{
			name: "stalled", method: hook.UpstreamSend, stop: hook.Stop{Call: contract.StopStalled},
			err: errPlain, want: hook.VerdictStopped, reason: contract.StopStalled, outcome: contract.OutcomeStalled,
		},
		{
			name: "call stop before attempt stop", method: hook.StreamNext,
			stop: hook.Stop{Call: contract.StopDeadline, Attempt: contract.StopWatchdog},
			err:  context.Canceled, want: hook.VerdictStopped, reason: contract.StopDeadline, outcome: contract.OutcomeDeadline,
		},
		{
			name: "watchdog: the attempt ends Transient", method: hook.StreamNext, stop: hook.Stop{Attempt: contract.StopWatchdog},
			err: fmt.Errorf("read: %w", context.Canceled), want: hook.VerdictAttemptStopped,
			reason: contract.StopWatchdog, category: contract.Transient,
		},
		{
			name: "InternalError wrapping a valid failure", method: hook.UpstreamSend,
			err:  &contract.InternalError{Message: "checker", Err: failure(contract.Transient)},
			want: hook.VerdictInternal, outcome: contract.OutcomeInternal, event: hook.EventInternal,
		},
		{
			name: "invalid failure: pushback on SourceDead", method: hook.UpstreamSend,
			err:  &contract.Failure{Category: contract.SourceDead, Pushback: true},
			want: hook.VerdictInternal, outcome: contract.OutcomeInternal, event: hook.EventInternal,
		},
		{
			name: "upstream panic is internal, not Transient", method: hook.UpstreamSend, panics: true,
			want: hook.VerdictInternal, outcome: contract.OutcomeInternal, event: hook.EventInternal,
		},
		{
			name: "kernel stopped, request rewrite fails", method: hook.RewriteRequest, stop: deadline,
			err: errPlain, want: hook.VerdictStopped, reason: contract.StopDeadline, outcome: contract.OutcomeDeadline,
		},
		{
			name: "Next: plain error", method: hook.StreamNext, err: errPlain,
			want: hook.VerdictInternal, outcome: contract.OutcomeInternal, event: hook.EventInternal,
		},
		{
			name: "Next: the adapter's own deadline, kernel not stopped", method: hook.StreamNext,
			err:  fmt.Errorf("read: %w", context.DeadlineExceeded),
			want: hook.VerdictInternal, outcome: contract.OutcomeInternal, event: hook.EventInternal,
		},
		{
			name: "Next: context error, kernel stopped", method: hook.StreamNext, stop: deadline,
			err: fmt.Errorf("read: %w", context.DeadlineExceeded), want: hook.VerdictStopped,
			reason: contract.StopDeadline, outcome: contract.OutcomeDeadline,
		},
		{
			name: "EventFilter: plain error", method: hook.KindFilter, err: errPlain,
			want: hook.VerdictInternal, outcome: contract.OutcomeInternal, event: hook.EventInternal,
		},
	}
	for _, cat := range []contract.Category{contract.Transient, contract.SourceDead, contract.RequestRejected, contract.ResultInvalid} {
		cases = append(cases, readCase{
			name: "valid " + string(cat), method: hook.UpstreamSend, err: fmt.Errorf("x: %w", failure(cat)),
			want: hook.VerdictFailure, category: cat,
		})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, g := runRead(t, c)
			checkRead(t, c, v, g)
		})
	}
}

func TestReadPlainErrorBySlot(t *testing.T) {
	internal := func(m hook.Method) readCase {
		return readCase{method: m, want: hook.VerdictInternal, outcome: contract.OutcomeInternal, event: hook.EventInternal}
	}
	open := func(m hook.Method) readCase {
		return readCase{method: m, want: hook.VerdictFailOpen, event: hook.EventFailOpen}
	}
	degraded := func(m hook.Method) readCase {
		return readCase{method: m, want: hook.VerdictDegraded, event: hook.EventDegraded}
	}
	cases := []readCase{
		internal(hook.IngressReceive),
		internal(hook.IngressDecode),
		internal(hook.IngressEncode),
		internal(hook.AuthAuthenticate),
		open(hook.RewriteRequest),
		open(hook.RewriteTry),
		open(hook.RewriteReplyWrap),
		degraded(hook.CacheLookup),
		degraded(hook.CacheStore),
		degraded(hook.KindCacheKey),
		degraded(hook.KindStorable),
		degraded(hook.KindSummarize),
		degraded(hook.KindReplay),
		internal(hook.MeterReserve),
		degraded(hook.MeterRecord),
		degraded(hook.MeterSettle),
		degraded(hook.MeterRefund),
		open(hook.StrategyOrder),
		internal(hook.PolicyTable),
		{method: hook.UpstreamSend, want: hook.VerdictFailure, category: contract.Transient},
		{method: hook.StreamErrorEvent, want: hook.VerdictFailure, category: contract.Transient},
		degraded(hook.StreamClose),
		degraded(hook.IngressStreamClose),
		{method: hook.TranslateRequest, want: hook.VerdictFailure, category: contract.SourceDead},
		internal(hook.TranslateResponse),
		internal(hook.KindCall),
		internal(hook.KindComplete),
		internal(hook.KindFilter),
		degraded(hook.SinkWrite),
		internal(hook.StoreLoad),
		degraded(hook.StoreSave),
	}
	for _, c := range cases {
		c.err = errPlain
		t.Run(c.method.String(), func(t *testing.T) {
			v, g := runRead(t, c)
			checkRead(t, c, v, g)
			if c.method == hook.TranslateRequest && !v.CoolModelOnly {
				t.Error("a failed request translation cools only the model")
			}
		})
	}
}

func TestReadFailOpenSlotsSwallowNothingButEndNothing(t *testing.T) {
	methods := map[hook.Method]hook.VerdictKind{
		hook.RewriteRequest:   hook.VerdictFailOpen,
		hook.RewriteTry:       hook.VerdictFailOpen,
		hook.RewriteReplyWrap: hook.VerdictFailOpen,
		hook.StrategyOrder:    hook.VerdictFailOpen,
		hook.CacheLookup:      hook.VerdictDegraded,
		hook.CacheStore:       hook.VerdictDegraded,
		hook.KindReplay:       hook.VerdictDegraded,
		hook.MeterSettle:      hook.VerdictDegraded,
		hook.SinkWrite:        hook.VerdictDegraded,
		hook.StoreSave:        hook.VerdictDegraded,
	}
	for m, want := range methods {
		event := hook.EventDegraded
		if want == hook.VerdictFailOpen {
			event = hook.EventFailOpen
		}
		for name, c := range map[string]readCase{
			"internal error": {err: &contract.InternalError{Message: "x"}},
			"valid failure":  {err: failure(contract.Transient)},
			"panic":          {panics: true},
		} {
			c.method, c.want, c.event = m, want, event
			t.Run(m.String()+"/"+name, func(t *testing.T) {
				v, g := runRead(t, c)
				checkRead(t, c, v, g)
			})
		}
	}
}

func TestReadStreamClose(t *testing.T) {
	for _, handed := range []bool{false, true} {
		for _, panics := range []bool{false, true} {
			t.Run(fmt.Sprintf("handed=%v/panic=%v", handed, panics), func(t *testing.T) {
				req, cancel := context.WithCancel(t.Context())
				defer cancel()
				scope := hook.NewCallScope(req, zeroTime)
				defer scope.End()
				if handed {
					g, _ := newGuard()
					w := g.NewWriter(scope, hook.Part[contract.Ingress]{PluginID: "in", Impl: &fakeIngress{}}, nil, &contract.Call{}, nil, nil)
					if v := w.OpenStream(); v.Kind != hook.VerdictOK {
						t.Fatalf("OpenStream: %v", v.Kind)
					}
					if v := w.WriteEvent(contract.Event{Class: contract.EventEnd}); v.Kind != hook.VerdictOK {
						t.Fatalf("hand-over write: %v", v.Kind)
					}
					cancel()
				}
				c := readCase{
					method: hook.StreamClose, stop: scope.Stop(), err: errPlain, panics: panics,
					want: hook.VerdictDegraded, event: hook.EventDegraded,
				}
				v, g := runRead(t, c)
				checkRead(t, c, v, g)
			})
		}
	}
}

func TestRefusals(t *testing.T) {
	refusing := []hook.Method{hook.IngressReceive, hook.IngressDecode, hook.RewriteRequest, hook.MeterReserve}
	for _, m := range refusing {
		t.Run("valid/"+m.String(), func(t *testing.T) {
			g, lb := newGuard()
			v := g.Read(hook.Site{Method: m, PluginID: "p"}, hook.Stop{}, fmt.Errorf("no: %w", &contract.Reject{Status: http.StatusPaymentRequired}))
			o, ok := v.Outcome()
			if v.Kind != hook.VerdictRefused || !ok || o.StatusCode() != http.StatusPaymentRequired {
				t.Fatalf("verdict %v, status %d", v.Kind, o.StatusCode())
			}
			if len(g.Counts()) != 0 || lb.String() != "" {
				t.Errorf("counts %v, log %q: want none", g.Counts(), lb.String())
			}
		})
	}
	for _, c := range []struct {
		status  int
		counted bool
	}{{0, false}, {http.StatusOK, true}, {600, true}} {
		t.Run(fmt.Sprintf("status %d", c.status), func(t *testing.T) {
			g, lb := newGuard()
			v := g.Read(hook.Site{Method: hook.MeterReserve, PluginID: "p"}, hook.Stop{}, &contract.Reject{Status: c.status})
			o, _ := v.Outcome()
			if v.Kind != hook.VerdictRefused || o.StatusCode() != http.StatusForbidden {
				t.Fatalf("verdict %v, status %d; want refused, 403", v.Kind, o.StatusCode())
			}
			n := g.Counts()[hook.Key{Slot: hook.SlotMeter, PluginID: "p", Event: hook.EventRefusalStatus}]
			if c.counted && (n != 1 || lb.String() == "") {
				t.Errorf("fallback count %d, log %q: want 1 and a line", n, lb.String())
			}
			if !c.counted && (len(g.Counts()) != 0 || lb.String() != "") {
				t.Errorf("counts %v, log %q: want none", g.Counts(), lb.String())
			}
		})
	}
	t.Run("auth verdict's refusal", func(t *testing.T) {
		g, _ := newGuard()
		v := g.Refuse(hook.Site{Method: hook.AuthAuthenticate, PluginID: "p"}, &contract.Reject{Status: http.StatusOK})
		o, _ := v.Outcome()
		if o.StatusCode() != http.StatusForbidden || g.Counts()[hook.Key{Slot: hook.SlotAuth, PluginID: "p", Event: hook.EventRefusalStatus}] != 1 {
			t.Errorf("status %d, counts %v", o.StatusCode(), g.Counts())
		}
	})
	wrappedReject := &contract.InternalError{Message: "x", Err: &contract.Reject{Status: http.StatusPaymentRequired}}
	for _, c := range []readCase{
		{
			name: "Reserve: InternalError wrapping a Reject", method: hook.MeterReserve, err: wrappedReject,
			want: hook.VerdictInternal, outcome: contract.OutcomeInternal, event: hook.EventInternal,
		},
		{
			name: "RewriteRequest: InternalError wrapping a Reject", method: hook.RewriteRequest, err: wrappedReject,
			want: hook.VerdictFailOpen, event: hook.EventFailOpen,
		},
		{
			name: "RewriteTry: a Reject is an ordinary error", method: hook.RewriteTry,
			err: &contract.Reject{Status: http.StatusForbidden}, want: hook.VerdictFailOpen, event: hook.EventFailOpen,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			v, g := runRead(t, c)
			checkRead(t, c, v, g)
		})
	}
}

type waitHint struct {
	wait   time.Duration
	panics bool
	asked  *int
}

func (waitHint) Error() string { return "come back later" }

func (h waitHint) RetryAfter() time.Duration {
	*h.asked++
	if h.panics {
		panic("no hint")
	}
	return h.wait
}

func TestReadRetryAfterOfRefusals(t *testing.T) {
	refusal := func(err error) error { return &contract.Reject{Status: http.StatusTooManyRequests, Err: err} }
	bare := func(err error) error { return err }
	for _, c := range []struct {
		name   string
		method hook.Method
		stop   hook.Stop
		hint   waitHint
		wrap   func(error) error
		want   hook.VerdictKind
		wait   time.Duration
		asked  int
	}{
		{"positive", hook.MeterReserve, hook.Stop{}, waitHint{wait: time.Minute}, refusal, hook.VerdictRefused, time.Minute, 1},
		{"deeper in both chains", hook.MeterReserve, hook.Stop{}, waitHint{wait: time.Minute}, func(err error) error { return fmt.Errorf("a: %w", refusal(fmt.Errorf("b: %w", err))) }, hook.VerdictRefused, time.Minute, 1},
		{"zero", hook.MeterReserve, hook.Stop{}, waitHint{}, refusal, hook.VerdictRefused, 0, 1},
		{"negative", hook.MeterReserve, hook.Stop{}, waitHint{wait: -time.Minute}, refusal, hook.VerdictRefused, 0, 1},
		{"no refusal around it", hook.MeterReserve, hook.Stop{}, waitHint{wait: time.Minute}, bare, hook.VerdictInternal, 0, 0},
		{"above the refusal", hook.MeterReserve, hook.Stop{}, waitHint{wait: time.Minute}, func(err error) error { return errors.Join(err, refusal(nil)) }, hook.VerdictRefused, 0, 0},
		{"internal error", hook.MeterReserve, hook.Stop{}, waitHint{wait: time.Minute}, func(err error) error { return &contract.InternalError{Message: "x", Err: refusal(err)} }, hook.VerdictInternal, 0, 0},
		{"kernel stopped", hook.MeterReserve, hook.Stop{Call: contract.StopDeadline}, waitHint{wait: time.Minute}, refusal, hook.VerdictStopped, 0, 0},
		{"a method that cannot refuse", hook.RewriteTry, hook.Stop{}, waitHint{wait: time.Minute}, refusal, hook.VerdictFailOpen, 0, 0},
		{"panics", hook.MeterReserve, hook.Stop{}, waitHint{panics: true}, refusal, hook.VerdictInternal, 0, 1},
		{"panics in a fail-open slot", hook.RewriteRequest, hook.Stop{}, waitHint{panics: true}, refusal, hook.VerdictFailOpen, 0, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, _ := newGuard()
			asked := 0
			c.hint.asked = &asked
			var v hook.Verdict
			noPanic(t, func() { v = g.Read(hook.Site{Method: c.method, PluginID: "p"}, c.stop, c.wrap(c.hint)) })
			o, _ := v.Outcome()
			if v.Kind != c.want || v.RetryAfter != c.wait || o.RetryAfter != c.wait || asked != c.asked {
				t.Fatalf("verdict %v wait %v, outcome wait %v, asked %d times; want %v, %v, %d", v.Kind, v.RetryAfter, o.RetryAfter, asked, c.want, c.wait, c.asked)
			}
			if n := cnt(g, c.method.Slot(), "p", hook.EventPanic); n > 1 || (n == 1) != c.hint.panics {
				t.Fatalf("panic count %d", n)
			}
		})
	}
	t.Run("auth verdict's refusal", func(t *testing.T) {
		g, _ := newGuard()
		asked := 0
		r := &contract.Reject{Status: http.StatusTooManyRequests, Err: waitHint{wait: time.Minute, asked: &asked}}
		v := g.Refuse(hook.Site{Method: hook.AuthAuthenticate, PluginID: "p"}, r)
		if o, _ := v.Outcome(); v.Kind != hook.VerdictRefused || o.RetryAfter != 0 || asked != 0 {
			t.Fatalf("verdict %v, outcome wait %v, asked %d times", v.Kind, o.RetryAfter, asked)
		}
	})
}

func TestReadFailureCategoryDecides(t *testing.T) {
	var cases []readCase
	for _, m := range []hook.Method{hook.UpstreamSend, hook.StreamErrorEvent, hook.KindComplete} {
		cases = append(cases, readCase{method: m, want: hook.VerdictFailure, category: contract.SourceDead})
	}
	for _, m := range []hook.Method{
		hook.IngressReceive, hook.IngressDecode, hook.IngressEncode, hook.KindCall, hook.KindFilter,
		hook.TranslateResponse, hook.AuthAuthenticate, hook.MeterReserve, hook.StoreLoad, hook.StreamNext,
	} {
		cases = append(cases, readCase{
			method: m, want: hook.VerdictInternal, outcome: contract.OutcomeInternal, event: hook.EventInternal,
		})
	}
	for _, c := range cases {
		c.err = fmt.Errorf("x: %w", failure(contract.SourceDead))
		t.Run(c.method.String(), func(t *testing.T) {
			v, g := runRead(t, c)
			checkRead(t, c, v, g)
			if v.CoolModelOnly {
				t.Error("a failure the plugin classified carries its own cooldown advice, not the model-only default")
			}
		})
	}
	for _, cat := range []contract.Category{contract.SourceDead, contract.Transient} {
		c := readCase{
			method: hook.TranslateRequest, err: fmt.Errorf("x: %w", failure(cat)),
			want: hook.VerdictFailure, category: contract.SourceDead,
		}
		t.Run("Request/"+string(cat), func(t *testing.T) {
			v, g := runRead(t, c)
			checkRead(t, c, v, g)
			if !v.CoolModelOnly {
				t.Error("a request translation's error cools only the model")
			}
		})
	}
}

func TestReadUsageOnlyFromSend(t *testing.T) {
	withUsage := &contract.Failure{Category: contract.Transient, Usage: tokens(9)}
	for _, m := range []hook.Method{hook.KindComplete, hook.StreamNext, hook.StreamErrorEvent} {
		t.Run(m.String(), func(t *testing.T) {
			g, _ := newGuard()
			v := g.Read(hook.Site{Method: m, PluginID: "p"}, hook.Stop{}, fmt.Errorf("x: %w", withUsage))
			if v.Usage != nil {
				t.Errorf("usage %v from %v, want none", v.Usage, m)
			}
		})
	}
}

func TestReadUnreadableErrorOnStop(t *testing.T) {
	g, lb := debugGuard()
	v := g.Read(hook.Site{Method: hook.UpstreamSend, PluginID: "p"}, hook.Stop{Call: contract.StopDeadline}, (*derefErr)(nil))
	if v.Kind != hook.VerdictStopped || v.Usage != nil {
		t.Fatalf("verdict %v, usage %v; want stopped, none", v.Kind, v.Usage)
	}
	want := map[hook.Key]uint64{{Slot: hook.SlotUpstream, PluginID: "p", Event: hook.EventPanic}: 1}
	if got := g.Counts(); !maps.Equal(got, want) {
		t.Errorf("counts %v, want %v", got, want)
	}
	if out := lb.String(); strings.Contains(out, `"level":"ERROR"`) || strings.Contains(out, "runtime/debug.Stack") {
		t.Errorf("logged as an error with a stack: %s", out)
	}
}

type derefErr struct{ inner error }

func (e *derefErr) Error() string { return "deref" }
func (e *derefErr) Unwrap() error { return e.inner }

type nilAs struct{}

func (nilAs) Error() string { return "nil as" }

func (nilAs) As(target any) bool {
	switch p := target.(type) {
	case **contract.Failure:
		*p = nil
		return true
	case **contract.Reject:
		*p = nil
		return true
	}
	return false
}

func noPanic(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panicked: %v", r)
		}
	}()
	f()
}

func TestReadTypedNilErrors(t *testing.T) {
	deadline := hook.Stop{Call: contract.StopDeadline}
	cases := []struct {
		name   string
		method hook.Method
		stop   hook.Stop
		err    error
		want   hook.VerdictKind
	}{
		{"nil Failure", hook.UpstreamSend, hook.Stop{}, (*contract.Failure)(nil), hook.VerdictInternal},
		{"nil Reject where refusing", hook.MeterReserve, hook.Stop{}, (*contract.Reject)(nil), hook.VerdictInternal},
		{"nil InternalError", hook.UpstreamSend, hook.Stop{}, (*contract.InternalError)(nil), hook.VerdictInternal},
		{"nil own error with Unwrap", hook.UpstreamSend, hook.Stop{}, (*derefErr)(nil), hook.VerdictInternal},
		{"wrapped nil Reject", hook.IngressDecode, hook.Stop{}, fmt.Errorf("x: %w", (*contract.Reject)(nil)), hook.VerdictInternal},
		{"As gives a nil Failure", hook.UpstreamSend, hook.Stop{}, nilAs{}, hook.VerdictInternal},
		{"As gives a nil Reject", hook.MeterReserve, hook.Stop{}, nilAs{}, hook.VerdictInternal},
		{"fail-open slot", hook.RewriteRequest, hook.Stop{}, (*derefErr)(nil), hook.VerdictFailOpen},
		{"kernel stopped", hook.UpstreamSend, deadline, (*derefErr)(nil), hook.VerdictStopped},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, _ := newGuard()
			var v hook.Verdict
			noPanic(t, func() { v = g.Read(hook.Site{Method: c.method, PluginID: "p"}, c.stop, c.err) })
			if v.Kind != c.want {
				t.Fatalf("verdict %v, want %v", v.Kind, c.want)
			}
			if c.want == hook.VerdictInternal && cnt(g, c.method.Slot(), "p", hook.EventInternal) != 1 {
				t.Errorf("counts %v, want one internal_error under p", g.Counts())
			}
		})
	}
	t.Run("Refuse of a nil Reject", func(t *testing.T) {
		g, _ := newGuard()
		var v hook.Verdict
		noPanic(t, func() { v = g.Refuse(hook.Site{Method: hook.AuthAuthenticate, PluginID: "p"}, nil) })
		if v.Kind != hook.VerdictInternal {
			t.Errorf("verdict %v, want internal", v.Kind)
		}
	})
}

func TestReadQuotaDegrades(t *testing.T) {
	for _, stop := range []hook.Stop{{}, {Call: contract.StopCallerGone}} {
		c := readCase{method: hook.StreamQuota, stop: stop, panics: true, want: hook.VerdictDegraded, event: hook.EventDegraded}
		t.Run(string(stop.Call), func(t *testing.T) {
			v, g := runRead(t, c)
			checkRead(t, c, v, g)
		})
	}
}

func TestReadKeepsReportedUsage(t *testing.T) {
	u := tokens(9)
	cases := []struct {
		name string
		stop hook.Stop
		err  error
		want hook.VerdictKind
	}{
		{"deadline", hook.Stop{Call: contract.StopDeadline}, &contract.Failure{Category: contract.Transient, Usage: u}, hook.VerdictStopped},
		{"watchdog", hook.Stop{Attempt: contract.StopWatchdog}, fmt.Errorf("x: %w", &contract.Failure{Category: contract.Transient, Usage: u}), hook.VerdictAttemptStopped},
		{"invalid failure", hook.Stop{}, &contract.Failure{Category: contract.SourceDead, Pushback: true, Usage: u}, hook.VerdictInternal},
		{"valid failure", hook.Stop{}, &contract.Failure{Category: contract.Transient, Usage: u}, hook.VerdictFailure},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, _ := newGuard()
			v := g.Read(hook.Site{Method: hook.UpstreamSend, PluginID: "up"}, c.stop, c.err)
			if v.Kind != c.want {
				t.Fatalf("verdict %v, want %v", v.Kind, c.want)
			}
			tally := g.NewTally("up", measures)
			if tv := tally.Reported(v); tv.Kind != hook.VerdictOK {
				t.Fatalf("tally: %v", tv.Kind)
			}
			if !maps.Equal(tally.Usage(), u) {
				t.Errorf("tally %v, want %v", tally.Usage(), u)
			}
		})
	}
}

func TestReadKeepsReportedQuota(t *testing.T) {
	q := &contract.QuotaSignal{ObservedAt: time.Unix(1, 0), Windows: []contract.QuotaWindow{{Name: "5h", Used: 10}}}
	valid := func() error { return &contract.Failure{Category: contract.Transient, Quota: q} }
	cases := []struct {
		name   string
		method hook.Method
		stop   hook.Stop
		err    error
		want   *contract.QuotaSignal
	}{
		{"deadline", hook.UpstreamSend, hook.Stop{Call: contract.StopDeadline}, valid(), q},
		{"watchdog", hook.UpstreamSend, hook.Stop{Attempt: contract.StopWatchdog}, fmt.Errorf("x: %w", valid()), q},
		{"valid failure", hook.UpstreamSend, hook.Stop{}, valid(), q},
		{"invalid failure", hook.UpstreamSend, hook.Stop{}, &contract.Failure{Category: contract.SourceDead, Pushback: true, Quota: q}, nil},
		{"invalid failure under a stop", hook.UpstreamSend, hook.Stop{Call: contract.StopDeadline}, &contract.Failure{Category: contract.SourceDead, Pushback: true, Quota: q}, nil},
		{"a stream's error event", hook.StreamErrorEvent, hook.Stop{}, valid(), nil},
		{"no quota", hook.UpstreamSend, hook.Stop{Call: contract.StopDeadline}, &contract.Failure{Category: contract.Transient}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, _ := newGuard()
			if v := g.Read(hook.Site{Method: c.method, PluginID: "up"}, c.stop, c.err); v.Quota != c.want {
				t.Errorf("quota %v, want %v", v.Quota, c.want)
			}
		})
	}
}

func debugGuard() (*hook.Guard, *logBuf) {
	var lb logBuf
	return hook.NewGuard(slog.New(slog.NewJSONHandler(&lb, &slog.HandlerOptions{Level: slog.LevelDebug}))), &lb
}

func TestReadLogsErrorOnStop(t *testing.T) {
	stopped := func(t *testing.T) *hook.CallScope {
		s := newScope(t)
		s.StopRetryBudget()
		return s
	}
	for name, run := range map[string]func(*hook.Guard, *testing.T){
		"Read": func(g *hook.Guard, _ *testing.T) {
			g.Read(hook.Site{Method: hook.UpstreamSend, PluginID: "p"}, hook.Stop{Call: contract.StopDeadline}, errPlain)
		},
		"Order": func(g *hook.Guard, t *testing.T) {
			g.Order(stopped(t), hook.Part[contract.Strategy]{PluginID: "s", Impl: fakeStrategy{err: errPlain}}, &contract.Call{}, make([]contract.Candidate, 2))
		},
		"Lookup": func(g *hook.Guard, t *testing.T) {
			cs := g.NewCacheSession(stopped(t), hook.Part[contract.Kind]{PluginID: "k", Impl: &cacheKind{fail: "CacheKey"}},
				&hook.Part[contract.Cache]{PluginID: "c", Impl: &fakeCache{}}, &contract.Call{}, hook.CacheCall{})
			cs.Lookup()
		},
	} {
		t.Run(name, func(t *testing.T) {
			g, lb := debugGuard()
			run(g, t)
			if !strings.Contains(lb.String(), errPlain.Error()) {
				t.Errorf("the plugin's error is not in the log: %q", lb.String())
			}
		})
	}
}
