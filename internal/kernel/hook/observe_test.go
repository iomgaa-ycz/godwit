package hook_test

import (
	"bytes"
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type seen struct {
	ctx  context.Context
	call *contract.Call
	try  *contract.Attempt
	ev   contract.Event
	rec  contract.Record
}

type fakeObserver struct {
	in    chan seen
	gate  chan struct{}
	calls atomic.Int32
}

func (o *fakeObserver) handle(s seen) {
	o.calls.Add(1)
	if o.in != nil {
		o.in <- s
	}
	if string(s.ev.Raw) == "panic" {
		panic("observer panic")
	}
	if o.gate != nil {
		<-o.gate
	}
}

func (o *fakeObserver) ObserveRecord(ctx context.Context, rec contract.Record) {
	o.handle(seen{ctx: ctx, rec: rec})
}

func (o *fakeObserver) ObserveEvent(ctx context.Context, call *contract.Call, try *contract.Attempt, ev contract.Event) {
	o.handle(seen{ctx: ctx, call: call, try: try, ev: ev})
}

func ev(s string) contract.Event { return contract.Event{Class: contract.EventContent, Raw: []byte(s)} }

type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p) //nolint:wrapcheck
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newQueue(o contract.Observer) (*hook.ObserveQueue, *hook.Guard, *logBuf) {
	var lb logBuf
	log := slog.New(slog.NewJSONHandler(&lb, nil))
	g := hook.NewGuard(log)
	return hook.NewObserveQueue(g, log, "obs", o), g, &lb
}

func count(g *hook.Guard, event string) uint64 {
	return g.Counts()[hook.Key{Slot: hook.SlotObserver, PluginID: "obs", Event: event}]
}

func TestObserveQueueKeepsOrder(t *testing.T) {
	o := &fakeObserver{in: make(chan seen, 200)}
	q, _, _ := newQueue(o)
	q.Start()
	defer q.Stop()
	for i := range 200 {
		q.Event(nil, nil, ev(strconv.Itoa(i)))
	}
	for i := range 200 {
		if got := string((<-o.in).ev.Raw); got != strconv.Itoa(i) {
			t.Fatalf("event %d is %q, want %q", i, got, strconv.Itoa(i))
		}
	}
}

func TestObserveQueueCopiesAtEnqueue(t *testing.T) {
	o := &fakeObserver{in: make(chan seen, 2)}
	q, _, _ := newQueue(o)
	defer q.Stop()

	call := &contract.Call{ID: "c1", Model: "m1"}
	try := &contract.Attempt{CallID: "c1", Seq: 1}
	rec := contract.Record{CallID: "c1", Usage: contract.Usage{"in": {Value: 3}}}
	usage := contract.Usage{"out": {Value: 5}}
	q.Event(call, try, contract.Event{Raw: []byte("frame"), Usage: usage})
	q.Record(rec)

	call.Model = "changed"
	try.Seq = 9
	rec.Usage["in"] = contract.Quantity{Value: 99}
	rec.Usage["new"] = contract.Quantity{Value: 1}
	usage["out"] = contract.Quantity{Value: 99}

	q.Start()
	e, r := <-o.in, <-o.in
	if e.call.Model != "m1" || e.call == call {
		t.Errorf("call = %+v (same pointer: %v), want a copy with Model m1", e.call, e.call == call)
	}
	if e.try.Seq != 1 || e.try == try {
		t.Errorf("attempt Seq = %d, want 1 in a copy", e.try.Seq)
	}
	if len(e.ev.Usage) != 1 || e.ev.Usage["out"].Value != 5 {
		t.Errorf("event usage = %v, want only out=5", e.ev.Usage)
	}
	if len(r.rec.Usage) != 1 || r.rec.Usage["in"].Value != 3 {
		t.Errorf("record usage = %v, want only in=3", r.rec.Usage)
	}
}

func TestObserveQueueDoesNotCopyRaw(t *testing.T) {
	o := &fakeObserver{in: make(chan seen, 1)}
	q, _, _ := newQueue(o)
	q.Start()
	defer q.Stop()

	raw := []byte("data: {\"x\":1}\n\n")
	want := string(raw)
	q.Event(nil, nil, contract.Event{Class: contract.EventContent, Raw: raw})
	got := (<-o.in).ev.Raw
	if string(got) != want {
		t.Errorf("Raw = %q, want %q", got, want)
	}
	if len(got) == 0 || &got[0] != &raw[0] {
		t.Error("the observer got a copy of Raw, not the adapter's block")
	}
	if string(raw) != want {
		t.Errorf("the adapter's block was changed to %q", raw)
	}

	q.Event(nil, nil, contract.Event{Class: contract.EventEnd})
	if r := (<-o.in).ev.Raw; r != nil {
		t.Errorf("Raw = %q for an event with none, want nil", r)
	}
}

func TestObserveQueueDropsWhenFull(t *testing.T) {
	o := &fakeObserver{in: make(chan seen, 1), gate: make(chan struct{})}
	q, g, _ := newQueue(o)
	q.Start()
	defer q.Stop()
	defer close(o.gate)

	q.Event(nil, nil, ev("first"))
	<-o.in
	o.in = nil
	for range 1024 {
		q.Event(nil, nil, ev("x"))
	}
	if n := count(g, hook.EventDropped); n != 0 {
		t.Fatalf("dropped %d of the first 1024, want 0", n)
	}
	for range 5 {
		q.Record(contract.Record{})
	}
	if n := count(g, hook.EventDropped); n != 5 {
		t.Errorf("dropped = %d, want 5", n)
	}
}

func TestObserveQueueGivesUpOnStuckCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := &fakeObserver{in: make(chan seen, 4), gate: make(chan struct{})}
		q, g, lb := newQueue(o)
		q.Start()

		q.Event(nil, nil, ev("a"))
		<-o.in
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if n := count(g, hook.EventStuck); n != 1 {
			t.Fatalf("stuck = %d, want 1", n)
		}
		if q.Abandoned() != 1 {
			t.Errorf("Abandoned = %d, want 1", q.Abandoned())
		}
		if !strings.Contains(lb.String(), `"level":"WARN"`) {
			t.Errorf("no Warn logged: %s", lb.String())
		}
		q.Event(nil, nil, ev("b"))
		if got := string((<-o.in).ev.Raw); got != "b" {
			t.Errorf("next call got %q, want b", got)
		}
		if n := o.calls.Load(); n != 2 {
			t.Errorf("calls inside the plugin = %d, want 2", n)
		}
		if n := count(g, hook.EventDropped); n != 0 {
			t.Errorf("dropped = %d, want 0", n)
		}
		close(o.gate)
		q.Stop()
	})
}

func TestObserveQueueGoesOnAfterPanic(t *testing.T) {
	o := &fakeObserver{in: make(chan seen, 2)}
	q, g, _ := newQueue(o)
	q.Start()
	defer q.Stop()
	q.Event(nil, nil, ev("panic"))
	q.Event(nil, nil, ev("after"))
	<-o.in
	if got := string((<-o.in).ev.Raw); got != "after" {
		t.Errorf("got %q, want after", got)
	}
	q.Stop()
	if n := count(g, hook.EventPanic); n != 1 {
		t.Errorf("panic count = %d, want 1", n)
	}
}

func TestObserveQueueContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := &fakeObserver{in: make(chan seen, 1), gate: make(chan struct{})}
		q, _, _ := newQueue(o)
		q.Start()
		start := time.Now()
		q.Record(contract.Record{})
		s := <-o.in
		dl, ok := s.ctx.Deadline()
		if !ok || !dl.Equal(start.Add(5*time.Second)) {
			t.Errorf("deadline = %v (%v), want %v", dl, ok, start.Add(5*time.Second))
		}
		if s.ctx.Err() != nil {
			t.Errorf("context already done: %v", s.ctx.Err())
		}
		close(o.gate)
		q.Stop()
	})
}

func TestObserveQueueDropsWhileTwoHang(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gates := []chan struct{}{make(chan struct{}), make(chan struct{})}
		var mu sync.Mutex
		var got []string
		in := make(chan struct{}, 8)
		o := observerFunc(func(e contract.Event) {
			mu.Lock()
			got = append(got, string(e.Raw))
			mu.Unlock()
			in <- struct{}{}
			switch string(e.Raw) {
			case "a":
				<-gates[0]
			case "b":
				<-gates[1]
			}
		})
		q, g, _ := newQueue(o)
		q.Start()
		q.Event(nil, nil, ev("a"))
		<-in
		time.Sleep(5 * time.Second)
		synctest.Wait()
		q.Event(nil, nil, ev("b"))
		<-in
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if n := count(g, hook.EventStuck); n != 2 {
			t.Fatalf("stuck = %d, want 2", n)
		}
		for range 3 {
			q.Event(nil, nil, ev("dropped"))
		}
		synctest.Wait()
		if n := count(g, hook.EventDropped); n != 3 {
			t.Errorf("dropped = %d, want 3", n)
		}
		close(gates[0])
		synctest.Wait()
		q.Event(nil, nil, ev("c"))
		<-in
		mu.Lock()
		if want := "a,b,c"; strings.Join(got, ",") != want {
			t.Errorf("plugin got %v, want %s", got, want)
		}
		mu.Unlock()
		close(gates[1])
		q.Stop()
	})
}

type observerFunc func(contract.Event)

func (f observerFunc) ObserveRecord(context.Context, contract.Record) {}

func (f observerFunc) ObserveEvent(_ context.Context, _ *contract.Call, _ *contract.Attempt, e contract.Event) {
	f(e)
}

func TestObserveQueueStopHandlesQueued(t *testing.T) {
	o := &fakeObserver{in: make(chan seen, 4096), gate: make(chan struct{})}
	q, g, _ := newQueue(o)
	q.Start()
	q.Event(nil, nil, ev("0"))
	<-o.in
	for i := 1; i < 5; i++ {
		q.Event(nil, nil, ev(strconv.Itoa(i)))
	}
	stopped := make(chan struct{})
	go func() { q.Stop(); close(stopped) }()

	for count(g, hook.EventStopDropped) == 0 {
		q.Event(nil, nil, ev("late"))
	}
	close(o.gate)
	<-stopped
	for i := 1; i < 5; i++ {
		if got := string((<-o.in).ev.Raw); got != strconv.Itoa(i) {
			t.Errorf("handled %q, want %d", got, i)
		}
	}
	before := count(g, hook.EventStopDropped)
	q.Record(contract.Record{})
	if n := count(g, hook.EventStopDropped); n != before+1 {
		t.Errorf("stop_dropped after Stop = %d, want %d", n, before+1)
	}
}

func TestObserveQueueStopRacesEnqueue(_ *testing.T) {
	for range 50 {
		q, _, _ := newQueue(&fakeObserver{})
		q.Start()
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for range 200 {
					q.Event(nil, nil, ev("x"))
				}
			})
		}
		q.Stop()
		wg.Wait()
	}
}

func TestObserveQueueStopGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := &fakeObserver{in: make(chan seen, 8), gate: make(chan struct{})}
		q, g, lb := newQueue(o)
		q.Start()
		q.Event(nil, nil, ev("a"))
		<-o.in
		for _, s := range []string{"b", "c", "d"} {
			q.Event(nil, nil, ev(s))
		}
		time.Sleep(time.Second)
		start := time.Now()
		q.Stop()
		if d := time.Since(start); d != 10*time.Second {
			t.Errorf("Stop took %v, want 10s", d)
		}
		if n := count(g, hook.EventStopDropped); n != 2 {
			t.Errorf("stop_dropped = %d, want 2", n)
		}
		if n := o.calls.Load(); n != 2 {
			t.Errorf("calls = %d, want 2 (a and b)", n)
		}
		if !strings.Contains(lb.String(), "stopped before handling everything") {
			t.Errorf("no Warn for the stop: %s", lb.String())
		}
		close(o.gate)
	})
}
