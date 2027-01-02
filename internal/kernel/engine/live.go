package engine

import (
	"sync"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type LiveRoute struct {
	Project string
	KeyID   string
	Model   string
	Account string
}

type LiveCall struct {
	LiveRoute
	ID       string
	Phase    ledgerapi.Phase
	Released bool
	Failed   int
	Switches int
}

type LiveEnds struct {
	Ended        int
	Recovered    int
	NotRecovered int
}

type LiveSnapshot struct {
	Calls []LiveCall
	Ends  map[LiveRoute]LiveEnds
}

type LiveWatch interface {
	Snapshot() LiveSnapshot
	Close()
}

type liveWatch struct {
	e    *Engine
	mu   sync.Mutex
	ends map[LiveRoute]LiveEnds
}

func (e *Engine) WatchLive() LiveWatch {
	w := &liveWatch{e: e, ends: map[LiveRoute]LiveEnds{}}
	e.watch.Store(w)
	return w
}

func (w *liveWatch) Close() { w.e.watch.CompareAndSwap(w, nil) }

func (w *liveWatch) Snapshot() LiveSnapshot {
	shot := LiveSnapshot{Ends: w.takeEnds()}
	runs := w.e.flight.list()
	shot.Calls = make([]LiveCall, len(runs))
	for i, c := range runs {
		shot.Calls[i] = c.liveCall()
	}
	return shot
}

func (w *liveWatch) takeEnds() map[LiveRoute]LiveEnds {
	w.mu.Lock()
	defer w.mu.Unlock()
	taken := w.ends
	w.ends = make(map[LiveRoute]LiveEnds, len(taken))
	return taken
}

func (w *liveWatch) add(route LiveRoute, segment string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := w.ends[route]
	n.Ended++
	switch segment {
	case ledgerapi.SegmentRecovered:
		n.Recovered++
	case ledgerapi.SegmentNotRecovered:
		n.NotRecovered++
	}
	w.ends[route] = n
}

func (c *run) liveCall() LiveCall {
	c.itemMu.Lock()
	defer c.itemMu.Unlock()
	return LiveCall{
		LiveRoute: c.live.route(c.live.currentAccount()),
		ID:        c.id,
		Phase:     ledgerapi.PhaseOf(c.live.stage),
		Released:  c.live.released,
		Failed:    c.counters.failed,
		Switches:  c.counters.switches,
	}
}

func (c *run) noteEnd(kind contract.OutcomeKind) {
	if c.e == nil || kind == contract.OutcomeRefused {
		return
	}
	w := c.e.watch.Load()
	if w == nil {
		return
	}
	c.itemMu.Lock()
	route, failed := c.live.route(c.live.attemptAccount), c.counters.failed
	c.itemMu.Unlock()
	w.add(route, ledgerapi.SegmentFor(kind, true, true, failed, failed, 0))
}
