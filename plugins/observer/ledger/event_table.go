package ledger

import (
	"cmp"
	"sync/atomic"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	tableOther uint8 = iota
	tableStarted
	tableStopped
	tableChange
)

type eventMemo struct{ p atomic.Pointer[eventTable] }

func (m *eventMemo) load() *eventTable {
	if m == nil {
		return nil
	}
	return m.p.Load()
}

func (m *eventMemo) store(t *eventTable) {
	if m != nil {
		m.p.CompareAndSwap(nil, t)
	}
}

type eventTable struct {
	versions []dayVersion
	strs     []string
	rows     []eventEntry
	orders   []uint64
}

type eventEntry struct {
	atSec, startSec                                   int64
	order, n                                          uint64
	offset, until, ns, at                             int64
	seq                                               int
	atNsec, startNsec                                 int32
	account, callID, transition, reason, cause, extra int32
	version                                           uint16
	rank, origin, class                               uint8
}

func newEventTable(rows []eventRow) *eventTable {
	t := &eventTable{rows: make([]eventEntry, len(rows))}
	versions := map[dayVersion]uint16{}
	strs := map[string]int32{}
	intern := func(s string) int32 {
		id, ok := strs[s]
		if !ok {
			id = int32(len(t.strs)) //nolint:gosec
			strs[s] = id
			t.strs = append(t.strs, s)
		}
		return id
	}
	for i := range rows {
		r := &rows[i]
		k := r.key()
		dv := dayVersion{r.Day, r.Generation, r.Segment}
		ver, ok := versions[dv]
		if !ok {
			ver = uint16(len(t.versions)) //nolint:gosec
			versions[dv] = ver
			t.versions = append(t.versions, dv)
		}
		e := eventEntry{
			atSec: k.at.Unix(), atNsec: int32(k.at.Nanosecond()), startSec: k.start.Unix(), startNsec: int32(k.start.Nanosecond()), //nolint:gosec
			rank: k.rank, order: k.order, origin: k.seq.origin, n: k.seq.n, offset: r.Offset, version: ver,
			ns: callNS(r.Record.ProcessStart), at: factsNS(r.Record.At), seq: r.Record.Seq,
			account: intern(r.Record.AccountID), callID: intern(r.Record.CallID),
		}
		switch rec := &r.Record; {
		case rec.Process != nil && rec.Process.Phase == contract.ProcessStarted:
			e.class = tableStarted
		case rec.Process != nil && rec.Process.Phase == contract.ProcessStopped:
			e.class = tableStopped
		case rec.AccountChange != nil:
			c := rec.AccountChange
			e.class, e.until = tableChange, factsNS(c.Until)
			e.transition, e.reason, e.cause = intern(string(c.Transition)), intern(c.Reason), intern(string(c.Cause))
			if c.Order != k.order {
				t.orders = append(t.orders, c.Order)
				e.extra = int32(len(t.orders)) //nolint:gosec
			}
		}
		t.rows[i] = e
	}
	return t
}

func (e *eventEntry) compare(o *eventEntry) int {
	return cmp.Or(
		cmp.Compare(e.atSec, o.atSec), cmp.Compare(e.atNsec, o.atNsec),
		cmp.Compare(e.startSec, o.startSec), cmp.Compare(e.startNsec, o.startNsec),
		cmp.Compare(e.rank, o.rank), cmp.Compare(e.order, o.order),
		cmp.Compare(e.origin, o.origin), cmp.Compare(e.n, o.n),
	)
}

func (v eventView) tableFloor() *eventEntry {
	if !v.hasFloor {
		return nil
	}
	f := v.floor
	return &eventEntry{
		atSec: f.at.Unix(), atNsec: int32(f.at.Nanosecond()), startSec: f.start.Unix(), startNsec: int32(f.start.Nanosecond()), //nolint:gosec
		rank: f.rank, order: f.order, origin: f.seq.origin, n: f.seq.n,
	}
}

func (v eventView) table(b *eventBlock) (*eventTable, error) {
	if t := b.memo.load(); t != nil {
		return t, nil
	}
	s := v.stream(b)
	defer s.close()
	rows := make([]eventRow, 0, b.count)
	for {
		row, ok, err := s.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		rows = append(rows, row)
	}
	t := newEventTable(rows)
	b.memo.store(t)
	return t, nil
}
