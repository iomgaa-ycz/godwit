package ledger

import (
	"bytes"
	"compress/flate"
	"container/heap"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

const eventSourceBatch = 1024

var errEventBudget = errors.New("ledger: event read exceeds the record budget")

type eventCoverage struct {
	HotFrom   time.Time
	HasEvents bool
	Partial   bool
}

func (v snapshot) eventCoverage() eventCoverage {
	return eventCoverage{HotFrom: v.events.earliest(), HasEvents: v.events.hasFirst, Partial: v.eventTrimAffectsDerivation()}
}

type eventStream struct {
	next  func() (eventRow, bool, error)
	close func()
}

type eventSource struct {
	first eventKey
	open  func() eventStream
}

type eventHead struct {
	key    eventKey
	row    eventRow
	stream eventStream
}

type keyHeap[T any] struct {
	items []T
	key   func(T) eventKey
}

func (h *keyHeap[T]) Len() int { return len(h.items) }

func (h *keyHeap[T]) Less(i, j int) bool {
	return compareKey(nil, h.key(h.items[i]), h.key(h.items[j])) < 0
}

func (h *keyHeap[T]) Swap(i, j int) { h.items[i], h.items[j] = h.items[j], h.items[i] }

func (h *keyHeap[T]) Push(x any) { h.items = append(h.items, x.(T)) }

func (h *keyHeap[T]) Pop() any {
	n := len(h.items) - 1
	var none T
	last := h.items[n]
	h.items[n], h.items = none, h.items[:n]
	return last
}

func (v eventView) stream(b *eventBlock) eventStream {
	v.meter.decodedBlocks.Add(1)
	zr := flate.NewReader(bytes.NewReader(b.data))
	dec := json.NewDecoder(zr)
	opened, n := false, 0
	read := func() (eventRow, bool, error) {
		if !opened {
			opened = true
			if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
				return eventRow{}, false, errors.Join(err, fmt.Errorf("opening token %v", tok))
			}
		}
		if dec.More() {
			var row eventRow
			if err := dec.Decode(&row); err != nil {
				return eventRow{}, false, fmt.Errorf("record %d: %w", n, err)
			}
			v.meter.decodedRows.Add(1)
			if b.meter != nil {
				b.meter.sealedRecOps.Add(1)
			}
			if n++; n > b.count {
				return eventRow{}, false, fmt.Errorf("more than %d records", b.count)
			}
			return row, true, nil
		}
		tok, err := dec.Token()
		if err != nil {
			return eventRow{}, false, fmt.Errorf("array end: %w", err)
		}
		if tok != json.Delim(']') || n != b.count {
			return eventRow{}, false, fmt.Errorf("token %v after %d of %d records", tok, n, b.count)
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return eventRow{}, false, errors.Join(err, errors.New("data after the record array"))
		}
		return eventRow{}, false, nil
	}
	return eventStream{
		next: func() (eventRow, bool, error) {
			row, ok, err := read()
			if ok {
				return row, true, nil
			}
			if err = errorsJoinClose(err, zr); err != nil {
				err = fmt.Errorf("ledger: decode event block: %w", err)
			}
			return eventRow{}, false, err
		},
		close: func() { _ = zr.Close() },
	}
}

func (v snapshot) eventSources(w ledgerapi.Window, alive func() error) (*keyHeap[eventSource], error) {
	steps := 0
	tick := func() (err error) {
		if steps%eventSourceBatch == 0 {
			err = alive()
		}
		steps++
		return err
	}
	var found []eventSource
	for _, b := range v.events.blocks {
		if err := tick(); err != nil {
			return nil, err
		}
		if v.eventBlockRelevant(b, w) {
			found = append(found, eventSource{first: b.first, open: func() eventStream { return v.events.stream(b) }})
		}
	}
	var tail []*tailRow
	for i := range v.events.tail {
		if t := &v.events.tail[i]; v.retained(t.day, t.generation, t.segment, t.offset) && v.events.above(t.key) && inWindow(t.key.at, w) {
			tail = append(tail, t)
		}
	}
	if len(tail) > 0 {
		found = append(found, eventSource{first: tail[0].key, open: func() eventStream {
			return eventStream{
				next: func() (eventRow, bool, error) {
					if len(tail) == 0 {
						return eventRow{}, false, nil
					}
					row, err := tail[0].decode()
					tail = tail[1:]
					return row, err == nil, err
				},
				close: func() {},
			}
		}})
	}
	pending := &keyHeap[eventSource]{key: func(s eventSource) eventKey { return s.first }}
	for _, s := range found {
		if err := tick(); err != nil {
			return nil, err
		}
		heap.Push(pending, s)
	}
	return pending, nil
}

func (v snapshot) scanEvents(w ledgerapi.Window, account string, limit int, alive func() error) iter.Seq2[contract.Record, error] {
	return func(yield func(contract.Record, error) bool) {
		end := func(err error) {
			if aerr := alive(); aerr != nil {
				err = fmt.Errorf("ledger: read events: %w", aerr)
			}
			yield(contract.Record{}, err)
		}
		if limit < 0 {
			end(errEventBudget)
			return
		}
		pending, err := v.eventSources(w, alive)
		if err != nil {
			end(err)
			return
		}
		live := &keyHeap[*eventHead]{key: func(h *eventHead) eventKey { return h.key }}
		defer func() {
			for _, h := range live.items {
				h.stream.close()
			}
		}()
		advance := func(h *eventHead) (bool, error) {
			for {
				row, ok, err := h.stream.next()
				if err != nil || !ok {
					return false, err
				}
				if v.eventVisible(row) && inWindow(row.Record.At, w) && (account == "" || row.Record.AccountID == account) {
					h.row, h.key = row, row.key()
					return true, nil
				}
			}
		}
		var spent *eventHead
		for sent := 0; ; {
			if err := alive(); err != nil {
				end(err)
				return
			}
			if spent != nil {
				ok, err := advance(spent)
				if err != nil {
					end(err)
					return
				}
				if ok {
					heap.Fix(live, 0)
				} else {
					heap.Pop(live)
				}
				spent = nil
				continue
			}
			switch {
			case pending.Len() > 0 && (live.Len() == 0 || compareKey(nil, pending.items[0].first, live.items[0].key) < 0):
				head := &eventHead{stream: heap.Pop(pending).(eventSource).open()}
				ok, err := advance(head)
				if err != nil {
					end(err)
					return
				}
				if ok {
					heap.Push(live, head)
				}
			case live.Len() == 0:
				return
			case sent == limit:
				end(errEventBudget)
				return
			default:
				sent++
				spent = live.items[0]
				if !yield(spent.row.Record, nil) {
					return
				}
			}
		}
	}
}
