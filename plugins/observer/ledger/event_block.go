package ledger

import (
	"bytes"
	"compress/flate"
	"encoding/json"
	"fmt"
)

var flateFree = newFlateFree()

func newFlateFree() chan *flate.Writer {
	free := make(chan *flate.Writer, 2)
	w, _ := flate.NewWriter(nil, flate.BestSpeed)
	free <- w
	return free
}

func borrowFlate() (*flate.Writer, error) {
	select {
	case w := <-flateFree:
		return w, nil
	default:
	}
	w, err := flate.NewWriter(nil, flate.BestSpeed)
	if err != nil {
		return nil, fmt.Errorf("ledger: create event compressor: %w", err)
	}
	return w, nil
}

func returnFlate(w *flate.Writer) {
	select {
	case flateFree <- w:
	default:
	}
}

type eventBlock struct {
	data        []byte
	count       int
	first, last eventKey
	spans       map[dayVersion]sourceSpan
	meter       *opMeter
	memo        *eventMemo
}

func (b *eventBlock) meta() int64 {
	return eventMetaBase + eventMetaPerSpan*int64(len(b.spans))
}

func (b *eventBlock) self() int64 {
	return int64(len(b.data)) + b.meta()
}

func packEvents(e *eventIndex, rows []tailRow) (*eventBlock, error) {
	zw, err := borrowFlate()
	if err != nil {
		return nil, err
	}
	defer returnFlate(zw)
	var out bytes.Buffer
	zw.Reset(&out)
	_, err = zw.Write([]byte{'['})
	spans := map[dayVersion]sourceSpan{}
	for i := 0; err == nil && i < len(rows); i++ {
		r := &rows[i]
		e.meter.recOps.Add(1)
		if i > 0 {
			_, err = zw.Write([]byte{','})
		}
		if err == nil {
			_, err = zw.Write(r.raw)
		}
		version := dayVersion{r.day, r.generation, r.segment}
		span, ok := spans[version]
		if !ok {
			span = sourceSpan{first: r.key.at, firstOffset: r.offset, lastOffset: r.offset}
		} else {
			span.firstOffset = min(span.firstOffset, r.offset)
			span.lastOffset = max(span.lastOffset, r.offset)
		}
		spans[version] = span
	}
	if err == nil {
		_, err = zw.Write([]byte{']'})
	}
	if err = errorsJoinClose(err, zw); err != nil {
		return nil, err
	}
	b := &eventBlock{data: bytes.Clone(out.Bytes()), count: len(rows), first: rows[0].key, last: rows[len(rows)-1].key, spans: spans, meter: e.meter, memo: &eventMemo{}}
	return b, nil
}

func (b *eventBlock) rows() ([]eventRow, error) {
	r := flate.NewReader(bytes.NewReader(b.data))
	var rows []eventRow
	err := json.NewDecoder(r).Decode(&rows)
	if b.meter != nil {
		b.meter.sealedRecOps.Add(uint64(len(rows)))
	}
	if err = errorsJoinClose(err, r); err != nil {
		return nil, fmt.Errorf("ledger: decode event block: %w", err)
	}
	if len(rows) != b.count {
		return nil, fmt.Errorf("ledger: event block holds %d records, expected %d", len(rows), b.count)
	}
	return rows, nil
}
