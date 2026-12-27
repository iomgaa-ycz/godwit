package ledger

import (
	"math"
	"slices"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

type eventView struct {
	blocks   []*eventBlock
	tail     []tailRow
	floor    eventKey
	hasFloor bool
	first    eventKey
	hasFirst bool
	decode   func(*eventBlock) ([]eventRow, error)
	meter    *opMeter
}

func (v eventView) above(k eventKey) bool {
	return !v.hasFloor || compareKey(nil, k, v.floor) > 0
}

func (v eventView) earliest() time.Time {
	return v.first.at
}

func (v eventView) rowsOf(b *eventBlock, blocks, rows *atomic.Uint64) ([]eventRow, error) {
	got, err := v.decode(b)
	blocks.Add(1)
	rows.Add(uint64(len(got)))
	return got, err
}

func (e *eventIndex) view(retained retainedFunc) (eventView, error) {
	m := e.meter
	v := eventView{blocks: slices.Clone(e.blocks), tail: slices.Clone(e.tail), floor: e.floor, hasFloor: e.hasFloor, decode: e.decode, meter: m}
	m.frzBlockPtrCopies.Add(uint64(len(v.blocks)))
	m.frzTailRecCopies.Add(uint64(len(v.tail)))
	note := func(k eventKey) {
		if !v.hasFirst || compareKey(nil, k, v.first) < 0 {
			v.first, v.hasFirst = k, true
		}
	}
	for _, b := range v.blocks {
		if !v.above(b.last) {
			continue
		}
		alive, whole := false, true
		for version, span := range b.spans {
			alive = alive || retained(version.day, version.generation, version.segment, span.lastOffset)
			whole = whole && retained(version.day, version.generation, version.segment, span.firstOffset)
		}
		switch {
		case !alive:
		case whole && v.above(b.first):
			note(b.first)
		default:
			rows, err := v.rowsOf(b, &m.frzDecodedBlocks, &m.frzDecodedRows)
			if err != nil {
				return eventView{}, err
			}
			for i := range rows {
				if k := rows[i].key(); retained(rows[i].Day, rows[i].Generation, rows[i].Segment, rows[i].Offset) && v.above(k) {
					note(k)
				}
			}
		}
	}
	for i := range v.tail {
		if t := &v.tail[i]; retained(t.day, t.generation, t.segment, t.offset) && v.above(t.key) {
			note(t.key)
		}
	}
	return v, nil
}

func (v snapshot) eventVisible(r eventRow) bool {
	return v.retained(r.Day, r.Generation, r.Segment, r.Offset) && v.events.above(r.key())
}

func (v snapshot) eventTrimAffectsDerivation() bool {
	if !v.events.hasFloor {
		return false
	}
	_, ok := v.days[v.events.floor.at.Local().Format(dayLayout)]
	return ok
}

func (v snapshot) eventBlockRelevant(b *eventBlock, w ledgerapi.Window) bool {
	if !v.events.above(b.last) || !inWindow(b.last.at, ledgerapi.Window{From: w.From}) || !inWindow(b.first.at, ledgerapi.Window{Until: w.Until}) {
		return false
	}
	for version, span := range b.spans {
		if v.retained(version.day, version.generation, version.segment, span.lastOffset) {
			return true
		}
	}
	return false
}

func (v snapshot) readEvents(w ledgerapi.Window, account string) ([]contract.Record, error) {
	out := []contract.Record{}
	for r, err := range v.scanEvents(w, account, math.MaxInt, func() error { return nil }) {
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}
