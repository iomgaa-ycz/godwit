package hook

import (
	"context"
	"log/slog"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	observeQueueLen = 1024

	observeCallTimeout = 5 * time.Second

	observeStopTimeout = 10 * time.Second

	recordStallWindow = time.Second

	maxAbandoned = 1
)

type ObserveQueue struct {
	guard    *Guard
	log      *slog.Logger
	pluginID string
	obs      contract.RecordObserver
	events   contract.Observer

	q           chan observeItem
	pending     atomic.Int64
	done        chan struct{}
	abort       chan struct{}
	exited      chan struct{}
	freed       chan struct{}
	stopping    atomic.Bool
	stoppedDone chan struct{}

	mu              sync.Mutex
	started         bool
	stopped         bool
	nextRecord      uint64
	reportedThrough uint64
	reportedPending uint64

	abandoned   atomic.Int32
	droppedSaid atomic.Uint64

	stalled atomic.Bool
	waiters sync.WaitGroup
}

type observeItem struct {
	record    bool
	recordSeq uint64
	call      func(context.Context)
}

func NewObserveQueue(g *Guard, log *slog.Logger, pluginID string, o contract.Observer) *ObserveQueue {
	q := NewRecordObserveQueue(g, log, pluginID, o)
	q.events = o
	return q
}

func NewRecordObserveQueue(g *Guard, log *slog.Logger, pluginID string, o contract.RecordObserver) *ObserveQueue {
	return &ObserveQueue{
		guard:       g,
		log:         log,
		pluginID:    pluginID,
		obs:         o,
		q:           make(chan observeItem, observeQueueLen),
		done:        make(chan struct{}),
		abort:       make(chan struct{}),
		exited:      make(chan struct{}),
		freed:       make(chan struct{}, 1),
		stoppedDone: make(chan struct{}),
	}
}

func (q *ObserveQueue) PluginID() string { return q.pluginID }

func (q *ObserveQueue) Abandoned() int { return max(0, int(q.abandoned.Load())) }

func (q *ObserveQueue) Record(rec contract.Record) {
	rec.Usage = maps.Clone(rec.Usage)
	q.push(observeItem{record: true, call: func(ctx context.Context) { q.obs.ObserveRecord(ctx, rec) }})
}

func (q *ObserveQueue) Event(call *contract.Call, try *contract.Attempt, ev contract.Event) {
	if q.events == nil {
		return
	}
	if call != nil {
		c := *call
		call = &c
	}
	if try != nil {
		t := *try
		try = &t
	}
	ev.Usage = maps.Clone(ev.Usage)
	q.push(observeItem{call: func(ctx context.Context) { q.events.ObserveEvent(ctx, call, try, ev) }})
}

func (q *ObserveQueue) push(f observeItem) {
	why, wait := q.enqueue(&f)
	if wait {
		why = q.await(f)
	}
	if why != "" {
		q.dropped(why, f.record)
	}
}

func (q *ObserveQueue) enqueue(f *observeItem) (string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopping.Load() {
		q.guard.Count(q.key(EventStopDropped))
		if f.record {
			q.guard.Count(q.key(EventRecordStopDropped))
		}
		return "", false
	}

	if q.abandoned.Load() > maxAbandoned {
		return "calls hang in the observer", false
	}
	if f.record {
		q.nextRecord++
		f.recordSeq = q.nextRecord
		q.pending.Add(1)
	}
	select {
	case q.q <- *f:
		return "", false
	default:
	}
	if f.record && !q.stalled.Load() {
		q.waiters.Add(1)
		return "", true
	}
	if f.record {
		q.pending.Add(-1)
	}
	return "queue full", false
}

func (q *ObserveQueue) await(f observeItem) string {
	defer q.waiters.Done()
	t := time.NewTimer(recordStallWindow)
	defer t.Stop()
	select {
	case q.q <- f:
		return ""
	case <-q.done:
		q.mu.Lock()
		defer q.mu.Unlock()
		q.stopDropLocked(f)
		return ""
	case <-t.C:
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.stalled.Store(true)
	q.pending.Add(-1)
	if f.recordSeq <= q.reportedThrough {
		q.reportedPending--
		return ""
	}
	return "queue full for a second"
}

func (q *ObserveQueue) dropped(why string, record bool) {
	if record {
		q.guard.Count(q.key(EventRecordDropped))
	}
	q.guard.Count(q.key(EventDropped))
	if n := q.droppedSaid.Add(1); n%1000 == 1 {
		q.log.Warn("observer is behind; event dropped",
			"plugin", q.pluginID, "why", why, "dropped_so_far", n)
	}
}

func (q *ObserveQueue) key(event string) Key {
	return Key{Slot: SlotObserver, PluginID: q.pluginID, Event: event}
}

//nolint:contextcheck,nolintlint
func (q *ObserveQueue) Start() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started || q.stopped {
		return
	}
	q.started = true
	go q.run()
}

func (q *ObserveQueue) Stop() {
	q.mu.Lock()
	if q.stopped {
		q.mu.Unlock()
		<-q.stoppedDone
		return
	}
	q.stopped = true
	defer close(q.stoppedDone)
	started := q.started
	q.stopping.Store(true)
	q.mu.Unlock()
	close(q.done)
	timedOut := false
	if started {
		t := time.NewTimer(observeStopTimeout)
		defer t.Stop()
		select {
		case <-q.exited:
		case <-t.C:
			timedOut = true
			close(q.abort)
			<-q.exited
		}
	}
	q.waiters.Wait()
	if n := q.discard(); n > 0 || timedOut {
		q.log.Warn("observer queue stopped before handling everything",
			"plugin", q.pluginID, "dropped", n, "waited", observeStopTimeout.String())
	}
}

func (q *ObserveQueue) discard() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for {
		select {
		case f := <-q.q:
			q.stopDropLocked(f)
			n++
		default:
			return n
		}
	}
}

func (q *ObserveQueue) stopDropLocked(f observeItem) {
	if f.record {
		q.pending.Add(-1)
		if f.recordSeq <= q.reportedThrough {
			q.reportedPending--
		} else {
			q.guard.Count(q.key(EventRecordStopDropped))
		}
	}
	q.guard.Count(q.key(EventStopDropped))
}

func (q *ObserveQueue) run() {
	defer close(q.exited)
	stopping := false
	for {
		if q.abandoned.Load() > maxAbandoned {
			select {
			case <-q.freed:
				continue
			case <-q.abort:
				return
			}
		}
		if stopping {

			select {
			case <-q.abort:
				return
			default:
			}
			select {
			case <-q.abort:
				return
			case f := <-q.q:
				q.handle(f)
			default:
				return
			}
			continue
		}
		select {
		case f := <-q.q:
			q.handle(f)
		case <-q.done:
			stopping = true
		case <-q.freed:
		}
	}
}

func (q *ObserveQueue) handle(item observeItem) {
	if q.stalled.Load() {
		q.stalled.Store(false)
	}
	if item.record {
		q.mu.Lock()
		q.pending.Add(-1)
		if item.recordSeq <= q.reportedThrough {
			q.reportedPending--
		}
		q.mu.Unlock()
	}
	q.call(item.call)
}

func (q *ObserveQueue) PendingRecords() uint64 { return uint64(max(0, q.pending.Load())) }

func (q *ObserveQueue) ReportSkippedStop() {
	q.mu.Lock()
	n := q.PendingRecords()
	fresh := n - q.reportedPending
	q.reportedPending, q.reportedThrough = n, q.nextRecord
	q.mu.Unlock()
	q.guard.Add(q.key(EventRecordStopDropped), fresh)
	q.log.Warn("observer queue will not be drained before exit", "plugin", q.pluginID, "pending_records", n)
}

const (
	callRunning int32 = iota
	callReturned
	callAbandoned
)

func (q *ObserveQueue) call(f func(context.Context)) {
	ctx, cancel := context.WithTimeout(context.Background(), observeCallTimeout)
	var state atomic.Int32
	returned := make(chan struct{})
	go func() {
		defer cancel()

		if err := q.guard.Call(q.key(EventPanic), func() error { f(ctx); return nil }); err != nil {
			q.log.Debug("observer call ended by a panic", "plugin", q.pluginID, "err", err)
		}
		if state.CompareAndSwap(callRunning, callReturned) {
			close(returned)
			return
		}

		q.abandoned.Add(-1)
		select {
		case q.freed <- struct{}{}:
		default:
		}
	}()
	aborted := false
	select {
	case <-returned:
		return
	case <-ctx.Done():
	case <-q.abort:
		aborted = true
	}

	if !state.CompareAndSwap(callRunning, callAbandoned) {
		return
	}
	q.abandoned.Add(1)
	if aborted {
		return
	}
	q.guard.Count(q.key(EventStuck))
	q.log.Warn("observer call did not return in time; given up on",
		"plugin", q.pluginID, "timeout", observeCallTimeout.String(), "hanging", q.abandoned.Load())
}
