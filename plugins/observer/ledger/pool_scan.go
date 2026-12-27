package ledger

import (
	"fmt"
	"math"
	"sync"
	"sync/atomic"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const (
	opSummaries uint8 = iota
	opDetails
	opHits
	opFrag
	opAssoc
	opSpan
)

const (
	poolChunkSize     = 4096
	poolJobsPerWorker = 16
)

type poolOp struct {
	kind          uint8
	n             int
	frag          *poolFrag
	key, spelling string
	from, to      int64
}

type poolEvKey struct {
	frag *poolFrag
	key  string
}

type poolJob struct {
	facts   *blockFacts
	rows    []ledgerapi.Summary
	project bool
	block   int32
	details []int
}

type poolOut struct {
	f     *blockFacts
	block int32
	err   error
	ops   []poolOp
	hits  []poolHit
	touch []*poolFrag
	gid   []int32
	refs  []poolRef
	aggs  []poolAgg
	empty []int32
}

type poolAggKey struct {
	event                 int32
	project, policy, code uint16
	impact                uint8
}

type poolAgg struct {
	poolAggKey
	n int
}

type poolChunk[T any] struct{ buf []T }

func (c *poolChunk[T]) add(from int, x ...T) int {
	if len(c.buf)+len(x) > cap(c.buf) {
		run := c.buf[from:]
		next := make([]T, len(run), max(poolChunkSize, 2*(len(run)+len(x))))
		copy(next, run)
		c.buf, from = next, 0
	}
	c.buf = append(c.buf, x...)
	return from
}

type poolWorker struct {
	s     *poolScan
	m     *poolMeter
	b     poolBlock
	hits  poolChunk[poolHit]
	touch poolChunk[*poolFrag]
}

func (s *poolScan) poolJobs(rows []ledgerapi.Summary, index []int) ([]poolJob, error) {
	jobs := make([]poolJob, 0, len(s.snap.blocks)+2)
	for i, b := range s.snap.blocks {
		if i > math.MaxInt32 {
			return nil, fmt.Errorf("%w: too many blocks", errPoolInternal)
		}
		jobs = append(jobs, poolJob{facts: b.facts, block: int32(i)})
	}
	if len(s.snap.tail) > 0 {
		jobs = append(jobs, poolJob{rows: s.snap.tail, project: true, block: -1})
	}
	if len(rows) > 0 {
		jobs = append(jobs, poolJob{rows: rows, project: true, block: -2, details: index})
	}
	return jobs, nil
}

func poolEach[W any](spare func() (func(), bool), n int, fresh func() W, fn func(W, int) bool) {
	var next atomic.Int64
	var caught atomic.Pointer[any]
	run := func() {
		defer func() {
			if p := recover(); p != nil {
				next.Store(int64(n))
				caught.CompareAndSwap(nil, &p)
			}
		}()
		w := fresh()
		for {
			i := int(next.Add(1) - 1)
			if i >= n {
				return
			}
			if !fn(w, i) {
				next.Store(int64(n))
				return
			}
		}
	}
	var wg sync.WaitGroup
	for k := 1; k < (n+poolJobsPerWorker-1)/poolJobsPerWorker && spare != nil; k++ {
		leave, ok := spare()
		if !ok {
			break
		}
		wg.Go(func() {
			defer leave()
			run()
		})
	}
	run()
	wg.Wait()
	if p := caught.Load(); p != nil {
		panic(*p)
	}
}

func (s *poolScan) poolScanAll(rows []ledgerapi.Summary, index []int) error {
	jobs, err := s.poolJobs(rows, index)
	if err != nil {
		return err
	}
	s.outs = make([]*poolOut, len(jobs))
	fresh := func() *poolWorker {
		w := &poolWorker{s: s, m: &poolMeter{ctx: s.m.ctx}}
		w.b.s, w.b.m = s, w.m
		return w
	}
	poolEach(s.spare, len(jobs), fresh, func(w *poolWorker, i int) bool {
		s.outs[i] = w.poolScanJob(&jobs[i])
		return s.outs[i].err == nil
	})
	return s.poolReplay()
}

type poolTally struct {
	m    *poolMeter
	idx  map[poolAggKey]int
	evs  []int
	last poolAggKey
	at   int
}

func (s *poolScan) poolTallyOut(t *poolTally, o *poolOut, events []*poolEvent) error {
	clear(t.idx)
	t.at = -1
	o.refs = make([]poolRef, 0, len(o.touch))
	for i := range o.hits {
		hit := &o.hits[i]
		if err := t.m.poolTick(); err != nil {
			return err
		}
		if o.f.strs[hit.policy] == "" {
			o.empty = append(o.empty, int32(i))
			continue
		}
		t.evs = poolEventsOf(hit, t.evs)
		for _, ei := range t.evs {
			impact := hit.class
			if hit.running >= 0 {
				impact = s.poolRunningImpact(hit, events[ei])
			}
			key := poolAggKey{event: int32(ei), project: hit.project, policy: hit.policy, impact: impact} //nolint:gosec
			if impact == impactUnsaved {
				key.code = hit.code
			}
			if t.at < 0 || key != t.last {
				j, ok := t.idx[key]
				if !ok {
					j = len(o.aggs)
					t.idx[key] = j
					o.aggs = append(o.aggs, poolAgg{poolAggKey: key})
				}
				t.last, t.at = key, j
			}
			o.aggs[t.at].n++
			o.refs = append(o.refs, poolRef{hit: hit, event: int32(ei), impact: impact}) //nolint:gosec
		}
	}
	return nil
}

func (s *poolScan) poolReplay() error {
	for _, o := range s.outs {
		if o == nil {
			return fmt.Errorf("%w: unscanned block", errPoolInternal)
		}
		for i := range o.ops {
			op := &o.ops[i]
			var err error
			switch op.kind {
			case opSummaries:
				err = s.m.poolCharge("summaries", &s.m.summaries, op.n, s.m.budget.Summaries)
			case opDetails:
				err = s.m.poolCharge("detail_items", &s.m.details, op.n, s.m.budget.DetailItems)
			case opHits:
				err = s.m.poolCharge("hits", &s.m.hits, op.n, s.m.budget.Hits)
			case opFrag:
				if err = s.m.poolCharge("fragments", &s.m.fragments, 1, s.m.budget.Fragments); err == nil {
					s.frags = append(s.frags, op.frag)
				}
			case opAssoc:
				err = s.poolEvidence(op.frag, op.key, op.spelling)
			case opSpan:
				s.poolAddSpan(op.from, op.to)
			}
			if err != nil {
				return err
			}
		}
		if o.err != nil {
			return o.err
		}
	}
	return nil
}

func (b *poolBlock) poolOp(op poolOp) {
	ops := b.out.ops
	if n := len(ops); op.kind == opHits && n > 0 && ops[n-1].kind == opHits {
		ops[n-1].n += op.n
		return
	}
	b.out.ops = append(ops, op)
}

func (b *poolBlock) poolEvidence(frag *poolFrag, model uint16) {
	if b.blind {
		return
	}
	for _, f := range b.evSeen[model] {
		if f == frag {
			return
		}
	}
	b.evSeen[model] = append(b.evSeen[model], frag)
	key := b.poolModel(model)
	if key == "" {
		return
	}
	spelling := b.f.strs[model]
	k := poolEvKey{frag, key}
	if i, ok := b.evIndex[k]; ok {
		if op := &b.out.ops[i]; spelling < op.spelling {
			op.spelling = spelling
		}
		return
	}
	b.evIndex[k] = len(b.out.ops)
	b.out.ops = append(b.out.ops, poolOp{kind: opAssoc, frag: frag, key: key, spelling: spelling})
}

func (w *poolWorker) poolScanJob(job *poolJob) *poolOut {
	out := &poolOut{block: job.block}
	f := job.facts
	if job.project {
		var err error
		if f, err = project(job.rows); err != nil {
			out.err = fmt.Errorf("%w: %w", errPoolInternal, err)
			return out
		}
	}
	out.f = f
	if f == nil {
		out.err = fmt.Errorf("%w: block without projection", errPoolInternal)
		return out
	}
	if err := w.m.poolAlive(); err != nil {
		out.err = err
		return out
	}
	if err := w.poolScanFacts(out, job.details); err != nil {
		out.err = err
	}
	return out
}
