package ledger

import (
	"encoding/json"
	"math"
	"slices"
	"time"
)

type eventIndex struct {
	blocks       []*eventBlock
	tail         []tailRow
	tailBytes    int64
	dataBytes    int64
	metaBytes    int64
	blockCount   int
	floor        eventKey
	hasFloor     bool
	trimmed      bool
	trimmedCount uint64
	limit        int64
	origin       uint8
	next         uint64
	defect       bool
	fail         func(bool)
	encode       func(*eventIndex, []tailRow) (*eventBlock, error)
	decode       func(*eventBlock) ([]eventRow, error)
	meter        *opMeter
}

func newEventIndex(c config, fail func(bool)) *eventIndex {
	e := &eventIndex{limit: eventLimit(c.IndexMaxEventsMiB), fail: fail, encode: c.eventEncode, decode: c.eventDecode, meter: &opMeter{}}
	if e.encode == nil {
		e.encode = packEvents
	}
	if e.decode == nil {
		e.decode = (*eventBlock).rows
	}
	return e
}

func (e *eventIndex) bytes() int64 {
	return e.dataBytes + e.metaBytes + e.tailBytes
}

func (e *eventIndex) count() int {
	return e.blockCount + len(e.tail)
}

func (e *eventIndex) lowWater() int64 {
	return e.limit/4*3 + (e.limit%4)*3/4
}

func (e *eventIndex) reset() {
	*e = eventIndex{limit: e.limit, origin: e.origin, fail: e.fail, encode: e.encode, decode: e.decode, meter: e.meter}
}

func (e *eventIndex) clear() {
	e.blocks, e.tail = nil, nil
	e.tailBytes, e.dataBytes, e.metaBytes, e.blockCount = 0, 0, 0, 0
}

func (e *eventIndex) add(ev *indexedEvent) {
	if e.defect {
		return
	}
	if e.next == math.MaxUint64 {
		e.defect = true
		return
	}
	row := eventRow{Record: ev.Record, Day: ev.day, Generation: ev.generation, Segment: ev.segment, Offset: ev.offset, Origin: e.origin, Seq: e.next}
	row.Record.At, row.Record.ProcessStart = persistedTime(row.Record.At), persistedTime(row.Record.ProcessStart)
	e.next++
	key := row.key()
	if e.hasFloor {
		e.meter.blockOps.Add(1)
		if compareKey(e.meter, key, e.floor) <= 0 {
			e.trimmedCount++
			return
		}
	}
	raw, err := json.Marshal(&row)
	if err != nil {
		e.defect = true
		return
	}
	tr := tailRow{key: key, day: ev.day, generation: ev.generation, segment: ev.segment, offset: ev.offset, raw: raw}
	if tr.size() > e.limit {
		if !e.pack([]tailRow{tr}) {
			return
		}
	} else {
		e.insertRow(tr)
		if len(e.tail) >= eventBlockSize || e.tailBytes > e.limit {
			if !e.seal() {
				return
			}
		}
	}
	e.trim()
}

func persistedTime(t time.Time) time.Time {
	_, offset := t.Zone()
	if rest := offset % 60; rest != 0 {
		return t.Add(time.Duration(rest) * time.Second).In(time.FixedZone("", offset-rest))
	}
	return t.Round(0)
}

func (e *eventIndex) insertRow(row tailRow) {
	m := e.meter
	n := len(e.tail)
	pos := n
	if n > 0 && compareKey(m, row.key, e.tail[n-1].key) < 0 {
		pos, _ = slices.BinarySearchFunc(e.tail[:n-1], row.key, func(r tailRow, k eventKey) int { return compareKey(m, r.key, k) })
	}
	e.tail = slices.Insert(e.tail, pos, row)
	m.recOps.Add(uint64(n - pos + 1)) //nolint:gosec
	e.tailBytes += row.size()
}

func (e *eventIndex) build(rows []tailRow) *eventBlock {
	b, err := e.encode(e, rows)
	if err != nil || b == nil {
		e.defect = true
		return nil
	}
	return b
}

func (e *eventIndex) pack(rows []tailRow) bool {
	b := e.build(rows)
	if b == nil {
		return false
	}
	e.insertBlock(b)
	return true
}

func (e *eventIndex) seal() bool {
	if !e.pack(e.tail) {
		return false
	}
	e.tail, e.tailBytes = nil, 0
	return true
}

func (e *eventIndex) sealOversized() bool {
	if e.tailBytes <= e.limit {
		return true
	}
	var big, rest []tailRow
	for _, r := range e.tail {
		e.meter.recOps.Add(1)
		if r.size() > e.limit {
			big = append(big, r)
			e.tailBytes -= r.size()
		} else {
			rest = append(rest, r)
		}
	}
	if len(big) == 0 {
		return true
	}
	e.tail = rest
	return e.sealAlone(big)
}

func (e *eventIndex) buildAlone(big []tailRow) ([]*eventBlock, bool) {
	blocks := make([]*eventBlock, 0, len(big))
	for i := range big {
		b := e.build(big[i : i+1])
		if b == nil {
			return nil, false
		}
		e.meter.blockOps.Add(1)
		blocks = append(blocks, b)
	}
	return blocks, true
}

func (e *eventIndex) sealAlone(big []tailRow) bool {
	blocks, ok := e.buildAlone(big)
	if ok {
		e.insertBlocks(blocks)
	}
	return ok
}

func (e *eventIndex) mergeBlocks(a, b []*eventBlock) []*eventBlock {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	m := e.meter
	out := make([]*eventBlock, 0, len(a)+len(b))
	for len(a) > 0 && len(b) > 0 {
		m.blockOps.Add(2)
		if compareKey(m, a[0].last, b[0].last) <= 0 {
			out, a = append(out, a[0]), a[1:]
		} else {
			out, b = append(out, b[0]), b[1:]
		}
	}
	m.blockOps.Add(uint64(len(a) + len(b)))
	return append(append(out, a...), b...)
}

func (e *eventIndex) weave(h, a, fresh []*eventBlock) []*eventBlock {
	m := e.meter
	at := make([]int, len(fresh))
	for n, b := range fresh {
		at[n] = e.blockPos(h, b.last) + e.blockPos(a, b.last)
	}
	out := make([]*eventBlock, 0, len(h)+len(a)+len(fresh))
	emit := func(b *eventBlock) {
		m.blockOps.Add(1)
		out = append(out, b)
	}
	adopt := func(b *eventBlock) *eventBlock {
		b.meter = m
		return b
	}
	i, j, n := 0, 0, 0
	for i < len(h) || j < len(a) {
		for n < len(fresh) && at[n] == i+j {
			emit(fresh[n])
			n++
		}
		switch {
		case j == len(a):
			emit(adopt(h[i]))
			i++
		case i == len(h):
			emit(a[j])
			j++
		default:
			m.blockOps.Add(1)
			if compareKey(m, h[i].last, a[j].last) <= 0 {
				emit(adopt(h[i]))
				i++
			} else {
				emit(a[j])
				j++
			}
		}
	}
	for ; n < len(fresh); n++ {
		emit(fresh[n])
	}
	return out
}

func (e *eventIndex) blockPos(blocks []*eventBlock, last eventKey) int {
	lo, hi := 0, len(blocks)
	for lo < hi {
		mid := (lo + hi) / 2
		e.meter.blockOps.Add(1)
		if compareKey(e.meter, blocks[mid].last, last) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func (e *eventIndex) insertBlock(b *eventBlock) {
	pos := e.blockPos(e.blocks, b.last)
	e.blocks = slices.Insert(e.blocks, pos, b)
	e.meter.blockOps.Add(uint64(len(e.blocks) - pos)) //nolint:gosec
	e.account(b)
}

func (e *eventIndex) insertBlocks(bs []*eventBlock) {
	switch len(bs) {
	case 0:
		return
	case 1:
		e.insertBlock(bs[0])
		return
	}
	m := e.meter
	merged := make([]*eventBlock, 0, len(e.blocks)+len(bs))
	from := 0
	for _, b := range bs {
		pos := e.blockPos(e.blocks[from:], b.last)
		merged = append(merged, e.blocks[from:from+pos]...)
		merged = append(merged, b)
		m.blockOps.Add(uint64(pos + 1)) //nolint:gosec
		from += pos
		e.account(b)
	}
	merged = append(merged, e.blocks[from:]...)
	m.blockOps.Add(uint64(len(e.blocks) - from))
	e.blocks = merged
}

func (e *eventIndex) account(b *eventBlock) {
	e.dataBytes += int64(len(b.data))
	e.metaBytes += b.meta()
	e.blockCount += b.count
}

func (e *eventIndex) release(b *eventBlock) {
	e.dataBytes -= int64(len(b.data))
	e.metaBytes -= b.meta()
	e.blockCount -= b.count
}

func (e *eventIndex) trim() {
	if e.defect || e.bytes() <= e.limit {
		return
	}
	low := e.lowWater()
	for {
		total := e.bytes()
		switch n := len(e.blocks); {
		case n == 0:
			if total <= e.limit || len(e.tail) == 0 || !e.seal() {
				return
			}
			continue
		case n == 1 && total <= e.limit, n > 1 && total <= low:
			return
		}
		e.dropOldest()
	}
}

func (e *eventIndex) dropOldest() {
	m := e.meter
	b := e.blocks[0]
	m.blockOps.Add(1)
	if b.self() > e.limit {
		e.fail(true)
	}
	if !e.hasFloor || compareKey(m, b.last, e.floor) > 0 {
		e.floor, e.hasFloor = b.last, true
	}
	e.trimmed = true
	e.trimmedCount += uint64(b.count) //nolint:gosec
	e.release(b)
	e.blocks[0] = nil
	e.blocks = e.blocks[1:]
}

func (e *eventIndex) hot(mib int64) {
	e.limit = eventLimit(mib)
	if e.defect {
		return
	}
	if !e.sealOversized() {
		return
	}
	if e.tailBytes > e.limit && !e.seal() {
		return
	}
	e.trim()
}

func (e *eventIndex) prune(retained retainedFunc) {
	m := e.meter
	removed := false
	e.blocks = slices.DeleteFunc(e.blocks, func(b *eventBlock) bool {
		m.blockOps.Add(1)
		for version, span := range b.spans {
			m.blockOps.Add(1)
			if retained(version.day, version.generation, version.segment, span.lastOffset) {
				if removed {
					m.blockOps.Add(1)
				}
				return false
			}
		}
		removed = true
		e.release(b)
		return true
	})
	removed = false
	e.tailBytes = 0
	e.tail = slices.DeleteFunc(e.tail, func(r tailRow) bool {
		m.recOps.Add(1)
		if !retained(r.day, r.generation, r.segment, r.offset) {
			removed = true
			return true
		}
		if removed {
			m.recOps.Add(1)
		}
		e.tailBytes += r.size()
		return false
	})
}

func (e *eventIndex) install(h *eventIndex) {
	m := e.meter
	rows := make([]tailRow, 0, len(h.tail)+len(e.tail))
	var big []tailRow
	var held, prefix int64
	tailBytes := e.tailBytes + h.tailBytes
	put := func(r tailRow) {
		m.recOps.Add(1)
		size := r.size()
		if size > e.limit {
			big = append(big, r)
			tailBytes -= size
			return
		}
		rows = append(rows, r)
		held += size
		if len(rows)%eventBlockSize == 0 {
			prefix = held
		}
	}
	i, j := 0, 0
	for i < len(h.tail) && j < len(e.tail) {
		if compareKey(m, h.tail[i].key, e.tail[j].key) <= 0 {
			put(h.tail[i])
			i++
		} else {
			put(e.tail[j])
			j++
		}
	}
	for ; i < len(h.tail); i++ {
		put(h.tail[i])
	}
	for ; j < len(e.tail); j++ {
		put(e.tail[j])
	}
	alone, ok := e.buildAlone(big)
	if !ok {
		return
	}
	var chunks []*eventBlock
	off := 0
	for ; len(rows)-off >= eventBlockSize; off += eventBlockSize {
		b := e.build(rows[off : off+eventBlockSize])
		if b == nil {
			return
		}
		m.blockOps.Add(1)
		chunks = append(chunks, b)
	}
	sealed := prefix
	rest := rows[off:]
	if len(rest) > 0 && tailBytes-sealed > e.limit {
		b := e.build(rest)
		if b == nil {
			return
		}
		m.blockOps.Add(1)
		chunks = append(chunks, b)
		sealed, rest = tailBytes, nil
	}
	switch {
	case len(rest) == 0:
		rows = nil
	case off > 0:
		m.recOps.Add(uint64(len(rest)))
		rows = slices.Clone(rest)
	}
	fresh := e.mergeBlocks(alone, chunks)
	e.blocks, e.tail, e.tailBytes = e.weave(h.blocks, e.blocks, fresh), rows, tailBytes-sealed
	e.dataBytes += h.dataBytes
	e.metaBytes += h.metaBytes
	e.blockCount += h.blockCount
	e.trimmedCount += h.trimmedCount
	e.trimmed = e.trimmed || h.trimmed
	if h.hasFloor && (!e.hasFloor || compareKey(m, h.floor, e.floor) > 0) {
		e.floor, e.hasFloor = h.floor, true
	}
	for _, b := range fresh {
		e.account(b)
	}
	e.trim()
}
