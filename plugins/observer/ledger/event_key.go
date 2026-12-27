package ledger

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const (
	eventBlockSize   = 512
	defaultEventMiB  = 64
	originHistory    = 0
	originActive     = 1
	eventMetaBase    = 256
	eventMetaPerSpan = 96
)

var (
	errEventDefectCounted = errors.New("ledger: event index defect already charged")
	errEventHistoryDefect = errors.New("ledger: event history is defective")
)

type retainedFunc func(day string, generation uint64, segment int, offset int64) bool

type eventSeq struct {
	origin uint8
	n      uint64
}

type eventKey struct {
	at, start time.Time
	rank      uint8
	order     uint64
	seq       eventSeq
}

type eventRow struct {
	Record     contract.Record
	Day        string
	Generation uint64
	Segment    int
	Offset     int64
	Origin     uint8
	Seq        uint64
}

type tailRow struct {
	key        eventKey
	day        string
	generation uint64
	segment    int
	offset     int64
	raw        []byte
}

func (r *tailRow) size() int64 {
	return int64(len(r.raw)) + 1
}

func (r *tailRow) decode() (eventRow, error) {
	var row eventRow
	if err := json.Unmarshal(r.raw, &row); err != nil {
		return eventRow{}, fmt.Errorf("ledger: decode event tail row: %w", err)
	}
	return row, nil
}

type opMeter struct {
	blockOps, recOps, sealedRecOps, cmpOps atomic.Uint64
	decodedBlocks, decodedRows, callRows   atomic.Uint64
	frzDecodedBlocks, frzDecodedRows       atomic.Uint64
	frzBlockPtrCopies, frzTailRecCopies    atomic.Uint64
}

func compareKey(m *opMeter, a, b eventKey) int {
	if m != nil {
		m.cmpOps.Add(1)
	}
	if c := a.at.Compare(b.at); c != 0 {
		return c
	}
	if c := a.start.Compare(b.start); c != 0 {
		return c
	}
	if c := cmp.Compare(a.rank, b.rank); c != 0 {
		return c
	}
	if c := cmp.Compare(a.order, b.order); c != 0 {
		return c
	}
	if c := cmp.Compare(a.seq.origin, b.seq.origin); c != 0 {
		return c
	}
	return cmp.Compare(a.seq.n, b.seq.n)
}

func (r *eventRow) key() eventKey {
	k := eventKey{at: r.Record.At, start: r.Record.ProcessStart, seq: eventSeq{origin: r.Origin, n: r.Seq}}
	if r.Record.Kind == contract.RecordProcess {
		if r.Record.Process != nil && r.Record.Process.Phase == contract.ProcessStopped {
			k.order = 1
		}
		return k
	}
	k.rank = 1
	if r.Record.AccountChange != nil {
		k.order = r.Record.AccountChange.Order
	}
	return k
}

func eventLimit(mib int64) int64 {
	if mib <= 0 {
		mib = defaultEventMiB
	}
	return mib << 20
}
