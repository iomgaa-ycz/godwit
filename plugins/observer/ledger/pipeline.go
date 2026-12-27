package ledger

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const (
	applyChunk      = 256
	minEntryWeight  = 4 << 10
	defaultBudget   = 64 << 20
	defaultCommands = 64
)

var errPipelineClosed = errors.New("ledger: index pipeline is closed")

type itemKind uint8

const (
	itemEntry itemKind = iota
	itemDay
	itemHot
	itemReset
	itemInstall
)

type item struct {
	kind    itemKind
	token   *token
	seq     uint64
	summary *ledgerapi.Summary
	event   *indexedEvent
	day     string
	state   dayState
	drop    bool
	cfg     config
	history *indexState
	dates   map[string]dayState
	reply   chan error
}

type token struct {
	entry  bool
	weight int64
	state  uint8
}

const (
	tokenReserved uint8 = iota
	tokenAppended
	tokenReturned
)

type pipeline struct {
	qmu                sync.Mutex
	queue              []*item
	appended           uint64
	applied            uint64
	freshSeq           uint64
	publishedFresh     uint64
	sealed             bool
	drained            bool
	entryUsed          int64
	entryReserved      int64
	entryItems         int
	entryReservedItems int
	commandUsed        int
	commandReserved    int
	entryHigh          int64
	commandHigh        int
	budgetBytes        int64
	commandSlots       int
	admitWaiters       int
	barrierWaiters     int
	barrierTargets     []uint64
	admit              chan struct{}
	wake               chan struct{}
	barrierWake        chan struct{}
	idx                *indexState
	published          atomic.Pointer[snapshot]
	terminal           *snapshot
	started            bool
	exited             chan struct{}
	gate               func()
}

func newPipeline(c config, dates map[string]dayState) *pipeline {
	p := &pipeline{
		budgetBytes:  defaultBudget,
		commandSlots: defaultCommands,
		admit:        make(chan struct{}),
		wake:         make(chan struct{}),
		barrierWake:  make(chan struct{}),
		exited:       make(chan struct{}),
		idx:          newIndexState(c, dates),
	}
	initial := p.idx.freeze()
	p.published.Store(&initial)
	return p
}

func mergedBarrier(targets []uint64) uint64 {
	var merged uint64
	for _, target := range targets {
		merged = max(merged, target)
	}
	return merged
}

func (p *pipeline) signalAdmit() {
	close(p.admit)
	p.admit = make(chan struct{})
}

func (p *pipeline) signalWake() {
	close(p.wake)
	p.wake = make(chan struct{})
}

func (p *pipeline) signalBarrier() {
	close(p.barrierWake)
	p.barrierWake = make(chan struct{})
}

func (s *store) reserveEntry(ctx context.Context, weight int64) (*token, error) {
	p := s.pipe
	weight = max(weight, minEntryWeight)
	for {
		p.qmu.Lock()
		if p.sealed {
			p.qmu.Unlock()
			return nil, errPipelineClosed
		}
		if p.entryUsed+weight <= p.budgetBytes {
			p.entryUsed += weight
			p.entryReserved += weight
			p.entryItems++
			p.entryReservedItems++
			p.entryHigh = max(p.entryHigh, p.entryUsed)
			p.qmu.Unlock()
			return &token{entry: true, weight: weight, state: tokenReserved}, nil
		}
		ch := p.admit
		p.admitWaiters++
		p.qmu.Unlock()
		if err := s.awaitAdmit(ctx, ch); err != nil {
			return nil, err
		}
	}
}

func (s *store) reserveCommand(ctx context.Context) (*token, error) {
	p := s.pipe
	for {
		p.qmu.Lock()
		if p.sealed {
			p.qmu.Unlock()
			return nil, errPipelineClosed
		}
		if p.commandUsed+1 <= p.commandSlots {
			p.commandUsed++
			p.commandReserved++
			p.commandHigh = max(p.commandHigh, p.commandUsed)
			p.qmu.Unlock()
			return &token{state: tokenReserved}, nil
		}
		ch := p.admit
		p.admitWaiters++
		p.qmu.Unlock()
		if err := s.awaitAdmit(ctx, ch); err != nil {
			return nil, err
		}
	}
}

func (s *store) awaitAdmit(ctx context.Context, ch chan struct{}) error {
	p := s.pipe
	var err error
	select {
	case <-ch:
	case <-ctx.Done():
		err = fmt.Errorf("ledger: admission wait: %w", ctx.Err())
	}
	p.qmu.Lock()
	p.admitWaiters--
	p.qmu.Unlock()
	return err
}

func (s *store) submit(tok *token, it *item) bool {
	p := s.pipe
	p.qmu.Lock()
	if p.sealed {
		p.qmu.Unlock()
		return false
	}
	it.token = tok
	tok.state = tokenAppended
	if tok.entry {
		p.entryReserved -= tok.weight
		p.entryReservedItems--
	} else {
		p.commandReserved--
	}
	p.appended++
	it.seq = p.appended
	p.queue = append(p.queue, it)
	if !p.started {
		p.started = true
		go s.applyLoop()
	}
	p.signalWake()
	p.qmu.Unlock()
	return true
}

func (s *store) releaseToken(tok *token) {
	if tok == nil {
		return
	}
	p := s.pipe
	p.qmu.Lock()
	if tok.state == tokenReserved {
		tok.state = tokenReturned
		if !p.sealed {
			if tok.entry {
				p.entryUsed -= tok.weight
				p.entryReserved -= tok.weight
				p.entryItems--
				p.entryReservedItems--
			} else {
				p.commandUsed--
				p.commandReserved--
			}
			p.signalAdmit()
		}
	}
	p.qmu.Unlock()
}

func (s *store) finalize(it *item, err error) {
	p := s.pipe
	p.qmu.Lock()
	if tok := it.token; tok != nil && tok.state == tokenAppended {
		tok.state = tokenReturned
		if tok.entry {
			p.entryUsed -= tok.weight
			p.entryItems--
		} else {
			p.commandUsed--
		}
		p.signalAdmit()
	}
	p.applied = it.seq
	p.qmu.Unlock()
	if it.reply != nil {
		it.reply <- err
	}
}

func (s *store) applyLoop() {
	p := s.pipe
	defer close(p.exited)
	defer s.publish(true)
	for {
		p.qmu.Lock()
		for len(p.queue) == 0 && !p.sealed && !p.publishNeeded() {
			ch := p.wake
			p.qmu.Unlock()
			<-ch
			p.qmu.Lock()
		}
		if len(p.queue) == 0 && p.sealed {
			p.qmu.Unlock()
			break
		}
		var batch []*item
		if len(p.queue) > 0 {
			n := min(len(p.queue), applyChunk)
			batch = slices.Clone(p.queue[:n])
			p.queue = slices.Delete(p.queue, 0, n)
		}
		need := p.publishNeeded()
		p.qmu.Unlock()
		if len(batch) > 0 {
			if p.gate != nil {
				p.gate()
			}
			s.applyBatch(batch)
		}
		if need {
			s.publish(false)
		}
	}
}

func (s *store) applyBatch(batch []*item) {
	errs := make([]error, len(batch))
	for i, it := range batch {
		errs[i] = s.applyItem(it)
	}
	notes := s.chargeFailures()
	for i, it := range batch {
		s.finalize(it, errs[i])
	}
	for _, note := range notes {
		note.emit()
	}
}

func (s *store) applyItem(it *item) (err error) {
	defer func() {
		if recover() != nil {
			s.pipe.idx.poison()
			err = errors.New("ledger: index item panicked")
		}
	}()
	return s.pipe.idx.apply(it)
}

func (s *store) chargeFailures() []*warnNote {
	x := s.pipe.idx
	if x.failures == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.maintenanceFailures += x.failures - x.warns
	var notes []*warnNote
	for range x.warns {
		if note := s.countFailureLocked(true); note != nil {
			note.detail, x.panicDetail = x.panicDetail, ""
			notes = append(notes, note)
		}
	}
	x.failures, x.warns, x.panicDetail = 0, 0, ""
	return notes
}

func (s *store) publish(terminal bool) {
	p := s.pipe
	p.qmu.Lock()
	applied := p.applied
	p.qmu.Unlock()
	snap := p.idx.freeze()
	snap.applied = applied
	notes := s.chargeFailures()
	s.mu.Lock()
	if snap.version != s.cacheVersion {
		s.cacheVersion = snap.version
		clear(s.cache)
	}
	s.mu.Unlock()
	p.published.Store(&snap)
	p.qmu.Lock()
	if terminal {
		p.terminal = &snap
		p.drained = true
	}
	p.publishedFresh = p.freshSeq
	p.signalBarrier()
	p.qmu.Unlock()
	for _, note := range notes {
		note.emit()
	}
}

func (p *pipeline) publishNeeded() bool {
	if len(p.barrierTargets) == 0 {
		return false
	}
	if p.publishedFresh < p.freshSeq {
		return true
	}
	snap := p.published.Load()
	return snap == nil || snap.applied < mergedBarrier(p.barrierTargets)
}

func (s *store) barrier(ctx context.Context, internal, fresh bool) (snapshot, error) {
	p := s.pipe
	p.qmu.Lock()
	if p.drained && p.terminal != nil {
		terminal := *p.terminal
		p.qmu.Unlock()
		if internal {
			return snapshot{}, errPipelineClosed
		}
		return terminal, nil
	}
	if !p.started {
		p.qmu.Unlock()
		return *p.published.Load(), nil
	}
	target := p.appended
	var seq uint64
	if fresh {
		p.freshSeq++
		seq = p.freshSeq
	}
	p.barrierTargets = append(p.barrierTargets, target)
	p.barrierWaiters++
	p.signalWake()
	p.qmu.Unlock()
	defer func() {
		p.qmu.Lock()
		p.barrierWaiters--
		if i := slices.Index(p.barrierTargets, target); i >= 0 {
			p.barrierTargets = slices.Delete(p.barrierTargets, i, i+1)
		}
		p.qmu.Unlock()
	}()
	for {
		p.qmu.Lock()
		ch := p.barrierWake
		published := p.publishedFresh
		drained, terminal := p.drained, p.terminal
		p.qmu.Unlock()
		if snap := p.published.Load(); snap != nil && snap.applied >= target && published >= seq {
			return *snap, nil
		}
		if drained && terminal != nil {
			if internal {
				return snapshot{}, errPipelineClosed
			}
			return *terminal, nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return snapshot{}, fmt.Errorf("ledger: barrier wait: %w", ctx.Err())
		}
	}
}

func (s *store) seal() {
	p := s.pipe
	p.qmu.Lock()
	p.sealed = true
	p.entryUsed -= p.entryReserved
	p.entryReserved = 0
	p.entryItems -= p.entryReservedItems
	p.entryReservedItems = 0
	p.commandUsed -= p.commandReserved
	p.commandReserved = 0
	p.signalAdmit()
	p.signalWake()
	p.qmu.Unlock()
}

func (s *store) drain() {
	p := s.pipe
	p.qmu.Lock()
	started := p.started
	if !started {
		p.drained = true
		p.terminal = p.published.Load()
	}
	p.qmu.Unlock()
	if !started {
		return
	}
	<-p.exited
}

func (s *store) view(ctx context.Context) (snapshot, error) {
	return s.barrier(ctx, true, false)
}

func (s *store) readView() snapshot {
	snap, _ := s.barrier(context.Background(), false, false)
	return snap
}

func (s *store) flush() {
	_, _ = s.barrier(context.Background(), false, true)
}

func (s *store) sealed() bool {
	p := s.pipe
	p.qmu.Lock()
	defer p.qmu.Unlock()
	return p.sealed
}

func (s *store) currentSnapshot() *snapshot {
	return s.pipe.published.Load()
}

func (s *store) terminalSnapshot() *snapshot {
	p := s.pipe
	p.qmu.Lock()
	defer p.qmu.Unlock()
	return p.terminal
}

func (s *store) pendingItems() (int, int64) {
	p := s.pipe
	p.qmu.Lock()
	defer p.qmu.Unlock()
	return p.entryItems + p.commandUsed, p.entryUsed
}

func (s *store) occupancy() (int64, int, int64, int) {
	p := s.pipe
	p.qmu.Lock()
	defer p.qmu.Unlock()
	return p.entryHigh, p.commandHigh, p.entryUsed, p.commandUsed
}

func (s *store) waiterCounts() (int, int) {
	p := s.pipe
	p.qmu.Lock()
	defer p.qmu.Unlock()
	return p.barrierWaiters, p.admitWaiters
}

func (s *store) sequences() (uint64, uint64) {
	p := s.pipe
	p.qmu.Lock()
	defer p.qmu.Unlock()
	return p.appended, p.applied
}

func (s *store) indexerExited() bool {
	p := s.pipe
	p.qmu.Lock()
	started := p.started
	p.qmu.Unlock()
	if !started {
		return true
	}
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}
