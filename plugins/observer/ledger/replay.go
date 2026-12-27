package ledger

import (
	"context"
	"fmt"
	"sync"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const (
	replayBatchLines = 256
	replayBatchBytes = 1 << 20
)

type replayBatch struct {
	day      string
	segment  int
	state    dayState
	data     []byte
	ends     []int
	offsets  []int64
	items    []*item
	panicked any
	done     chan struct{}
}

type replayEnd struct {
	packed   bool
	unpacked int64
	marker   packedSource
	err      error
	panicked any
}

type replayStep struct {
	batch *replayBatch
	end   *replayEnd
}

type replayPanic struct{ value any }

func (p replayPanic) Error() string { return fmt.Sprintf("ledger: replay panicked: %v", p.value) }

type replayPool struct {
	jobs     chan func()
	workers  sync.WaitGroup
	err      chan error
	panicked chan any
}

func newReplayPool(workers int) *replayPool {
	p := &replayPool{jobs: make(chan func()), err: make(chan error, 1), panicked: make(chan any, 1)}
	for range max(1, workers) {
		p.workers.Go(func() {
			for job := range p.jobs {
				job()
			}
		})
	}
	return p
}

func (p *replayPool) pack(rows []ledgerapi.Summary) *block {
	b := shellBlock(rows)
	p.jobs <- func() {
		defer func() {
			if r := recover(); r != nil {
				select {
				case p.panicked <- r:
				default:
				}
			}
		}()
		if err := b.fill(rows); err != nil {
			select {
			case p.err <- err:
			default:
			}
		}
	}
	return b
}

func (p *replayPool) close() error {
	close(p.jobs)
	p.workers.Wait()
	select {
	case r := <-p.panicked:
		return replayPanic{r}
	default:
	}
	select {
	case err := <-p.err:
		return err
	default:
		return nil
	}
}

func (b *replayBatch) decode() {
	defer close(b.done)
	defer func() {
		if r := recover(); r != nil {
			b.panicked = r
		}
	}()
	b.items = make([]*item, len(b.offsets))
	start := 0
	for i, end := range b.ends {
		b.items[i] = scanLine(b.data[start:end], b.day, b.offsets[i], b.segment, b.state)
		start = end
	}
}

type replayRun struct {
	s      *store
	ctx    context.Context
	cancel context.CancelFunc
	days   []dayFile
	limit  int64
	pool   *replayPool
	feeds  []chan replayStep
	depth  int
}

func (s *store) newReplayRun(ctx context.Context, days []dayFile, limit int64) *replayRun {
	ctx, cancel := context.WithCancel(ctx)
	workers := cap(s.gate)
	return &replayRun{s: s, ctx: ctx, cancel: cancel, days: days, limit: limit, pool: newReplayPool(workers), depth: 2 * workers}
}

func (r *replayRun) advance(i int, dates map[string]dayState) {
	for len(r.feeds) <= min(i+1, len(r.days)-1) {
		d := r.days[len(r.feeds)]
		ch := make(chan replayStep, r.depth)
		r.feeds = append(r.feeds, ch)
		go r.feed(d, dates[d.day], ch)
	}
}

func (r *replayRun) finish() error {
	r.cancel()
	for _, ch := range r.feeds {
		for range ch {
		}
	}
	return r.pool.close()
}

type replayEmitter struct {
	r       *replayRun
	out     chan<- replayStep
	day     string
	state   dayState
	segment int
	cur     *replayBatch
}

func (e *replayEmitter) visit(segment int) func([]byte, int64) {
	e.segment = segment
	return func(b []byte, off int64) {
		if e.cur == nil {
			e.cur = &replayBatch{day: e.day, segment: e.segment, state: e.state, done: make(chan struct{})}
		}
		e.cur.data = append(e.cur.data, b...)
		e.cur.ends = append(e.cur.ends, len(e.cur.data))
		e.cur.offsets = append(e.cur.offsets, off)
		if len(e.cur.offsets) == replayBatchLines || len(e.cur.data) >= replayBatchBytes {
			e.flush()
		}
	}
}

func (e *replayEmitter) flush() bool {
	b := e.cur
	if b == nil {
		return true
	}
	e.cur = nil
	e.r.pool.jobs <- b.decode
	return e.send(replayStep{batch: b})
}

func (e *replayEmitter) send(step replayStep) bool {
	select {
	case e.out <- step:
		return true
	case <-e.r.ctx.Done():
		return false
	}
}

func (e *replayEmitter) end(x *replayEnd) bool {
	return e.flush() && e.send(replayStep{end: x})
}

func (r *replayRun) feed(d dayFile, state dayState, out chan replayStep) {
	e := &replayEmitter{r: r, out: out, day: d.day, state: state}
	defer close(out)
	defer func() {
		if p := recover(); p != nil {
			e.cur = nil
			e.send(replayStep{end: &replayEnd{panicked: p}})
		}
	}()
	unpacked, marker, err := r.s.scanPacked(r.ctx, d, r.limit, e.visit(-1))
	if !e.end(&replayEnd{packed: true, unpacked: unpacked, marker: marker, err: err}) || err != nil {
		return
	}
	scanned := d
	scanned.sourcePacked = d.source != "" && marker.Source == d.source
	if pending := scanned.pendingSize(); pending > 0 {
		err := r.s.scanSource(r.ctx, d.source, pending, unpacked, r.limit, e.visit(-1))
		if !e.end(&replayEnd{err: err}) || err != nil {
			return
		}
	}
	if d.rawSize > 0 {
		e.end(&replayEnd{err: r.s.scanSource(r.ctx, d.day+".jsonl", d.rawSize, 0, r.limit, e.visit(d.generation))})
	}
}
