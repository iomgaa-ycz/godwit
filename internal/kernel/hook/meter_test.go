package hook_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type fakeMeter struct {
	id            string
	log           *[]string
	reserveErr    error
	reservePanics bool
	panics        bool
	closeErr      error
	wait          bool
	settled       []contract.Settlement
	recorded      []contract.Usage
	settleCtx     context.Context //nolint:containedctx
	settleLive    bool
	scribble      bool
}

func (m *fakeMeter) note(a string) { *m.log = append(*m.log, m.id+":"+a) }

func (m *fakeMeter) closing() error {
	if m.panics {
		panic("meter")
	}
	return m.closeErr
}

func (m *fakeMeter) Reserve(context.Context, *contract.Call) error {
	m.note("reserve")
	if m.reservePanics {
		panic("reserve")
	}
	return m.reserveErr
}

func (m *fakeMeter) Record(_ context.Context, _ *contract.Call, _ *contract.Attempt, u contract.Usage) error {
	m.note("record")
	m.recorded = append(m.recorded, u)
	return m.closing()
}

func (m *fakeMeter) Settle(ctx context.Context, _ *contract.Call, s contract.Settlement) error {
	m.note("settle")
	m.settled = append(m.settled, s)
	m.settleCtx, m.settleLive = ctx, ctx.Err() == nil
	if m.scribble {
		for k := range s.CachedUsage {
			s.CachedUsage[k] = contract.Quantity{Value: 999, Source: contract.SourceMeasured}
		}
		s.CachedUsage["added"] = contract.Quantity{Value: 1}
	}
	if m.wait {
		<-ctx.Done()
		return fmt.Errorf("settle: %w", ctx.Err())
	}
	return m.closing()
}

func (m *fakeMeter) Refund(context.Context, *contract.Call) error {
	m.note("refund")
	return m.closing()
}

type meterFixture struct {
	g      *hook.Guard
	scope  *hook.CallScope
	ms     []*fakeMeter
	s      *hook.MeterSession
	log    []string
	cancel context.CancelFunc
}

func newMeters(t *testing.T, n int, set func(ms []*fakeMeter)) *meterFixture {
	t.Helper()
	f := &meterFixture{}
	f.g, _ = newGuard()
	req, cancel := context.WithCancel(t.Context())
	f.cancel = cancel
	t.Cleanup(cancel)
	f.scope = hook.NewCallScope(req, zeroTime)
	t.Cleanup(f.scope.End)
	parts := make([]hook.Part[contract.Meter], n)
	for i := range n {
		m := &fakeMeter{id: string(rune('a' + i)), log: &f.log}
		f.ms = append(f.ms, m)
		parts[i] = hook.Part[contract.Meter]{PluginID: m.id, Impl: m}
	}
	if set != nil {
		set(f.ms)
	}
	f.s = f.g.NewMeterSession(f.scope, parts, &contract.Call{ID: "1"})
	return f
}

func (f *meterFixture) want(t *testing.T, log ...string) {
	t.Helper()
	if !slices.Equal(f.log, log) {
		t.Errorf("calls %v, want %v", f.log, log)
	}
}

func (f *meterFixture) session(event string) uint64 {
	return f.g.Counts()[hook.Key{Slot: hook.SlotMeter, Event: event}]
}

func tokens(in float64) contract.Usage {
	return contract.Usage{"input": {Value: in, Source: contract.SourceMeasured}}
}

func TestMeterReserveChain(t *testing.T) {
	refuse := &contract.Reject{Status: 402}
	cases := []struct {
		name    string
		failing int
		err     error
		want    hook.VerdictKind
		status  int
		log     []string
	}{
		{"second refuses", 1, refuse, hook.VerdictRefused, 402, []string{"a:reserve", "b:reserve", "a:refund"}},
		{"second fails", 1, errPlain, hook.VerdictInternal, 500, []string{"a:reserve", "b:reserve", "a:refund"}},
		{"second refuses inside an internal error", 1, &contract.InternalError{Err: refuse}, hook.VerdictInternal, 500, []string{"a:reserve", "b:reserve", "a:refund"}},
		{"third refuses", 2, refuse, hook.VerdictRefused, 402, []string{"a:reserve", "b:reserve", "c:reserve", "b:refund", "a:refund"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newMeters(t, 3, func(ms []*fakeMeter) { ms[c.failing].reserveErr = c.err })
			v := f.s.Reserve()
			if v.Kind != c.want {
				t.Fatalf("verdict %v, want %v", v.Kind, c.want)
			}
			if o, _ := v.Outcome(); o.StatusCode() != c.status {
				t.Errorf("status %d, want %d", o.StatusCode(), c.status)
			}

			f.s.End(contract.OutcomeRefused)
			f.want(t, c.log...)
			if n := f.session(hook.EventEndTwice); n != 0 {
				t.Errorf("end_twice %d after a failed Reserve, want 0", n)
			}
		})
	}
}

func TestMeterClose(t *testing.T) {
	t.Run("counted usage only, settle in reverse", func(t *testing.T) {
		f := newMeters(t, 3, nil)
		if v := f.s.Reserve(); v.Kind != hook.VerdictOK {
			t.Fatalf("reserve: %v", v.Kind)
		}
		f.s.Record(&contract.Attempt{Seq: 1}, contract.Usage{"input": {Value: 0, Source: contract.SourceUnavailable}})
		f.s.Record(&contract.Attempt{Seq: 2}, tokens(5))
		f.s.End(contract.OutcomeSuccess)
		f.want(t, "a:reserve", "b:reserve", "c:reserve", "a:record", "b:record", "c:record", "c:settle", "b:settle", "a:settle")
		if !maps.Equal(f.ms[0].recorded[0], tokens(5)) {
			t.Errorf("recorded %v", f.ms[0].recorded)
		}
		if s := f.ms[0].settled[0]; s.Outcome != contract.OutcomeSuccess || s.CacheHit {
			t.Errorf("settlement %+v", s)
		}
		f.s.End(contract.OutcomeSuccess)
		f.want(t, "a:reserve", "b:reserve", "c:reserve", "a:record", "b:record", "c:record", "c:settle", "b:settle", "a:settle")
		if n := f.session(hook.EventEndTwice); n != 1 {
			t.Errorf("end_twice %d, want 1", n)
		}
	})
	t.Run("no usage, refund in reverse", func(t *testing.T) {
		f := newMeters(t, 3, nil)
		f.s.Reserve()
		f.s.End(contract.OutcomeExhausted)
		f.want(t, "a:reserve", "b:reserve", "c:reserve", "c:refund", "b:refund", "a:refund")
		if n := f.session(hook.EventNoUsage); n != 0 {
			t.Errorf("success_no_usage %d for a failed call, want 0", n)
		}
	})
	t.Run("success with no usage", func(t *testing.T) {
		f := newMeters(t, 2, nil)
		f.s.Reserve()
		f.s.End(contract.OutcomeSuccess)
		f.want(t, "a:reserve", "b:reserve", "b:settle", "a:settle")
		if n := f.session(hook.EventNoUsage); n != 1 {
			t.Errorf("success_no_usage %d, want 1", n)
		}
		for _, m := range f.ms {
			if len(m.settled) != 1 || m.settled[0].Outcome != contract.OutcomeSuccess || m.settled[0].CacheHit || m.settled[0].CachedUsage != nil {
				t.Errorf("%s settled %+v, want non-cache-hit success with nil cached usage", m.id, m.settled)
			}
		}
	})
	t.Run("cache hit", func(t *testing.T) {
		f := newMeters(t, 3, nil)
		f.s.CacheHit(tokens(7))
		f.s.End(contract.OutcomeSuccess)
		f.want(t, "c:settle", "b:settle", "a:settle")
		for _, m := range f.ms {
			if len(m.settled) != 1 || !m.settled[0].CacheHit || !maps.Equal(m.settled[0].CachedUsage, tokens(7)) {
				t.Errorf("%s settled %+v", m.id, m.settled)
			}
		}
	})
}

func TestMeterCacheHitUsageIsCloned(t *testing.T) {
	f := newMeters(t, 3, func(ms []*fakeMeter) { ms[2].scribble = true })
	cached := &contract.Result{Usage: tokens(7)}
	f.s.CacheHit(cached.Usage)
	f.s.End(contract.OutcomeSuccess)
	f.want(t, "c:settle", "b:settle", "a:settle")

	if !maps.Equal(cached.Usage, tokens(7)) {
		t.Errorf("the cached result's usage was changed by a meter: %v, want %v", cached.Usage, tokens(7))
	}
	for _, m := range f.ms[:2] {
		if len(m.settled) != 1 || !maps.Equal(m.settled[0].CachedUsage, tokens(7)) {
			t.Errorf("%s saw CachedUsage %v after another meter changed its own, want %v", m.id, m.settled[0].CachedUsage, tokens(7))
		}
	}

	f.ms[0].settled[0].CachedUsage["x"] = contract.Quantity{Value: 1}
	if _, shared := f.ms[1].settled[0].CachedUsage["x"]; shared {
		t.Error("two meters were given the same map")
	}

	g := newMeters(t, 2, nil)
	src := tokens(7)
	g.s.CacheHit(src)
	src["input"] = contract.Quantity{Value: 5}
	g.s.End(contract.OutcomeSuccess)
	for _, m := range g.ms {
		if !maps.Equal(m.settled[0].CachedUsage, tokens(7)) {
			t.Errorf("%s saw CachedUsage %v, want the usage CacheHit was given, %v", m.id, m.settled[0].CachedUsage, tokens(7))
		}
	}
}

func TestMeterClosingDegrades(t *testing.T) {
	for _, panics := range []bool{false, true} {
		t.Run(fmt.Sprintf("panics=%v", panics), func(t *testing.T) {
			f := newMeters(t, 1, func(ms []*fakeMeter) { ms[0].closeErr, ms[0].panics = errPlain, panics })
			f.s.Reserve()
			f.s.Record(&contract.Attempt{Seq: 1}, tokens(3))
			f.s.End(contract.OutcomeSuccess)
			r := newMeters(t, 1, func(ms []*fakeMeter) { ms[0].closeErr, ms[0].panics = errPlain, panics })
			r.s.Reserve()
			r.s.End(contract.OutcomeCanceled)
			for _, c := range []struct {
				g    *hook.Guard
				what string
				n    uint64
			}{{f.g, "record+settle", 2}, {r.g, "refund", 1}} {
				if n := cnt(c.g, hook.SlotMeter, "a", hook.EventDegraded); n != c.n {
					t.Errorf("%s: degraded %d, want %d", c.what, n, c.n)
				}
				if n := cnt(c.g, hook.SlotMeter, "a", hook.EventInternal); n != 0 {
					t.Errorf("%s: internal %d, want 0", c.what, n)
				}
			}
			f.want(t, "a:reserve", "a:record", "a:settle")
		})
	}
}

func TestMeterClosingContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newMeters(t, 1, func(ms []*fakeMeter) { ms[0].wait = true })
		f.s.Reserve()
		f.s.Record(&contract.Attempt{Seq: 1}, tokens(1))
		f.cancel()
		synctest.Wait()
		start := time.Now()
		f.s.End(contract.OutcomeCanceled)
		if waited := time.Since(start); waited != 5*time.Second {
			t.Errorf("Settle let go after %v, want 5s", waited)
		}
		if !f.ms[0].settleLive {
			t.Error("Settle's context was done after the request ended")
		}
		ctx := f.ms[0].settleCtx
		if _, has := ctx.Deadline(); !has {
			t.Error("Settle's context has no deadline")
		}
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Errorf("Settle's context ended with %v, want the deadline", ctx.Err())
		}
		if n := cnt(f.g, hook.SlotMeter, "a", hook.EventDegraded); n != 1 {
			t.Errorf("degraded %d, want 1", n)
		}
	})
	g, _ := newGuard()
	req, cancel := context.WithCancel(t.Context())
	cancel()
	scope := hook.NewCallScope(req, zeroTime)
	defer scope.End()
	var log []string
	m := &fakeMeter{id: "a", log: &log}
	s := g.NewMeterSession(scope, []hook.Part[contract.Meter]{{PluginID: "a", Impl: m}}, &contract.Call{})
	s.CacheHit(nil)
	s.End(contract.OutcomeSuccess)
	if m.settleCtx == nil || !m.settleLive {
		t.Fatalf("Settle's context was done after the request ended: %v", m.settleCtx)
	}
	if _, has := m.settleCtx.Deadline(); !has {
		t.Error("Settle's context has no deadline")
	}
}

type panicStream struct{ events []contract.Event }

func (s *panicStream) Next() (contract.Event, error) {
	if len(s.events) == 0 {
		panic("adapter")
	}
	ev := s.events[0]
	s.events = s.events[1:]
	return ev, nil
}

func (*panicStream) Quota() *contract.QuotaSignal { return nil }
func (*panicStream) Close() error                 { return nil }

var measures = []contract.Measure{{Name: "input", Unit: contract.UnitToken}, {Name: "output", Unit: contract.UnitToken}}

func TestTally(t *testing.T) {
	f := newMeters(t, 1, nil)
	stream := &panicStream{events: []contract.Event{
		{Class: contract.EventMetadata, Usage: tokens(10)},
		{Class: contract.EventContent},
		{Class: contract.EventUsage, Usage: contract.Usage{
			"input":  {Value: 12, Source: contract.SourceMeasured},
			"output": {Value: 7, Source: contract.SourceMeasured},
		}},
	}}
	tally := f.g.NewTally("up", measures)
	site := hook.Site{Method: hook.StreamNext, PluginID: "up"}
	var v hook.Verdict
	for {
		var ev contract.Event
		err := f.g.Invoke(site, func() (e error) { ev, e = stream.Next(); return e })
		if err != nil {
			v = f.g.Read(site, f.scope.Stop(), err)
			break
		}
		if tv := tally.Event(ev); tv.Kind != hook.VerdictOK {
			t.Fatalf("tally: %v", tv.Kind)
		}
	}
	if v.Kind != hook.VerdictInternal {
		t.Fatalf("panic read as %v, want internal", v.Kind)
	}

	want := contract.Usage{
		"input":  {Value: 12, Source: contract.SourceMeasured},
		"output": {Value: 7, Source: contract.SourceMeasured},
	}
	if !maps.Equal(tally.Usage(), want) {
		t.Fatalf("usage %v, want %v", tally.Usage(), want)
	}
	f.s.Reserve()
	f.s.Record(&contract.Attempt{Seq: 1}, tally.Usage())
	f.s.End(contract.OutcomeInternal)
	f.want(t, "a:reserve", "a:record", "a:settle")

	before := f.g.NewTally("up", measures)
	if tv := before.Reported(f.g.Read(hook.Site{Method: hook.UpstreamSend, PluginID: "up"}, hook.Stop{},
		&contract.Failure{Category: contract.Transient, Usage: tokens(10)})); tv.Kind != hook.VerdictOK {
		t.Fatalf("failure usage: %v", tv.Kind)
	}
	if !maps.Equal(before.Usage(), tokens(10)) {
		t.Errorf("usage %v, want input 10", before.Usage())
	}
	if tv := before.Event(contract.Event{Class: contract.EventUsage, Usage: contract.Usage{"cost": {Value: 1, Source: contract.SourceMeasured}}}); tv.Kind != hook.VerdictInternal {
		t.Errorf("undeclared measure: %v, want internal", tv.Kind)
	}
	if !maps.Equal(before.Usage(), tokens(10)) {
		t.Errorf("an invalid usage was merged: %v", before.Usage())
	}
}

func TestMeterReservePanics(t *testing.T) {
	f := newMeters(t, 3, func(ms []*fakeMeter) { ms[1].reservePanics = true })
	v := f.s.Reserve()
	if o, ok := v.Outcome(); v.Kind != hook.VerdictInternal || !ok || o.StatusCode() != 500 {
		t.Fatalf("verdict %v, status %d; want internal, 500", v.Kind, o.StatusCode())
	}
	f.s.End(contract.OutcomeInternal)
	f.want(t, "a:reserve", "b:reserve", "a:refund")
	if cnt(f.g, hook.SlotMeter, "b", hook.EventPanic) != 1 || cnt(f.g, hook.SlotMeter, "b", hook.EventInternal) != 1 {
		t.Errorf("counts %v, want one panic and one internal_error under b", f.g.Counts())
	}
}

func TestMeterReserveMisuse(t *testing.T) {
	t.Run("twice", func(t *testing.T) {
		f := newMeters(t, 2, nil)
		f.s.Reserve()
		if v := f.s.Reserve(); v.Kind != hook.VerdictOK {
			t.Errorf("second Reserve: %v, want the first's ok", v.Kind)
		}
		f.s.Record(&contract.Attempt{Seq: 1}, tokens(1))
		f.s.End(contract.OutcomeSuccess)
		f.want(t, "a:reserve", "b:reserve", "a:record", "b:record", "b:settle", "a:settle")
		if n := f.session(hook.EventSessionMisuse); n != 1 {
			t.Errorf("session_misuse %d, want 1", n)
		}
	})
	t.Run("after a cache hit", func(t *testing.T) {
		f := newMeters(t, 2, nil)
		f.s.CacheHit(tokens(4))
		f.s.Reserve()
		f.s.End(contract.OutcomeSuccess)
		f.want(t, "b:settle", "a:settle")
		if n := f.session(hook.EventSessionMisuse); n != 1 {
			t.Errorf("session_misuse %d, want 1", n)
		}
	})
}

func TestMeterRecordBeforeReserve(t *testing.T) {
	f := newMeters(t, 2, nil)
	f.s.Record(&contract.Attempt{Seq: 1}, tokens(3))
	f.s.Reserve()
	f.s.End(contract.OutcomeExhausted)
	f.want(t, "a:reserve", "b:reserve", "b:refund", "a:refund")
	if n := f.session(hook.EventSessionMisuse); n != 1 {
		t.Errorf("session_misuse %d, want 1", n)
	}
}
