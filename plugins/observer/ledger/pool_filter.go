package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var errPoolFilter = errors.New("ledger: unsupported event filter")

func poolFilterValid(q ledgerapi.Request) error {
	f := q.Filter
	switch {
	case !slices.Contains([]string{"calls", "stats", "call"}, q.Kind):
	case f.Event != "" && f.Event != "none" && !poolValidID(f.Event):
	case f.EventImpact != "" && !slices.Contains(poolImpactNames[1:], f.EventImpact):
	case f.Event == "none" && f.EventImpact != "":
	case q.Kind == "call" && (f.Event != "" || f.EventImpact != ""):
	default:
		return nil
	}
	return errPoolFilter
}

func (s *store) poolFilter(ctx context.Context, qctx ledgerapi.QueryContext, q ledgerapi.Request) (ledgerapi.Result, error) {
	if err := poolFilterValid(q); err != nil {
		return ledgerapi.Result{}, err
	}
	snap, err := s.barrier(ctx, false, false)
	if err != nil {
		return ledgerapi.Result{}, err
	}
	leave, err := s.enter(ctx)
	if err != nil {
		return ledgerapi.Result{}, err
	}
	defer leave()
	return s.poolFilterOn(ctx, qctx, q, snap)
}

func (s *store) poolFilterOn(ctx context.Context, qctx ledgerapi.QueryContext, q ledgerapi.Request, snap snapshot) (ledgerapi.Result, error) {
	if !snap.status.Ready {
		return ledgerapi.Result{}, ledgerapi.ErrNotReady
	}
	mem, err := s.deriveMembership(ctx, &snap, qctx)
	if err != nil {
		return ledgerapi.Result{}, err
	}
	source := callSource(snap.callRefs)
	switch f := q.Filter; {
	case f.Event == "none":
		members := mem.calls()
		source = func(w ledgerapi.Window) (iter.Seq[callView], error) {
			rows, err := snap.callRefs(w)
			return func(yield func(callView) bool) {
				for r := range rows {
					key := poolCallKey(r.process(), string(r.id()))
					_, member := members[key]
					_, bad := mem.undetermined[key]
					if !member && !bad && !yield(r) {
						return
					}
				}
			}, err
		}
	case f.Event != "" || f.EventImpact != "":
		source = func(w ledgerapi.Window) (iter.Seq[callView], error) {
			rows, err := poolMemberRows(ctx, &snap, mem, f, w)
			return slices.Values(rows), err
		}
	}
	out, err := s.computeFrom(q, snap, source)
	if err != nil {
		return ledgerapi.Result{}, err
	}
	if q.Kind != "stats" {
		keys := make([]callKey, len(out.Calls))
		for i, r := range out.Calls {
			keys[i] = poolCallKey(r.Record.ProcessStart, r.Record.CallID)
		}
		refs := mem.callsFor(keys)
		out.CallEvents = make([]ledgerapi.CallEvents, len(out.Calls))
		for i, key := range keys {
			out.CallEvents[i] = poolRowEvents(mem, refs, key)
		}
	}
	data, err := json.Marshal(out)
	if err != nil {
		return ledgerapi.Result{}, fmt.Errorf("ledger: encode query result: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return ledgerapi.Result{}, fmt.Errorf("ledger: query: %w", err)
	}
	return s.decodeOverlay(data)
}

func poolMemberRows(ctx context.Context, v *snapshot, mem *membership, f ledgerapi.Filter, w ledgerapi.Window) ([]callView, error) {
	picked := map[int32][]uint16{}
	for id, refs := range mem.endedRefs() {
		if f.Event != "" && id != f.Event {
			continue
		}
		for _, r := range refs {
			if f.EventImpact == "" || poolImpactNames[r.impact] == f.EventImpact {
				picked[r.block] = append(picked[r.block], r.row)
			}
		}
	}
	var out []callView
	for _, bi := range slices.Sorted(maps.Keys(picked)) {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("ledger: query: %w", err)
		}
		var facts *callFacts
		var err error
		if bi >= 0 {
			if int(bi) >= len(v.blocks) {
				return nil, fmt.Errorf("%w: member block %d", errPoolInternal, bi)
			}
			b := v.blocks[bi]
			if (!w.From.IsZero() && b.last.Before(w.From)) || (!w.Until.IsZero() && !b.first.Before(w.Until)) {
				continue
			}
			if facts, err = b.callFacts(); err != nil {
				return nil, err
			}
		} else if facts, err = projectCalls(v.tail, false); err != nil {
			return nil, err
		}
		ords := picked[bi]
		slices.Sort(ords)
		for _, o := range slices.Compact(ords) {
			if int(o) >= len(facts.rows) {
				return nil, fmt.Errorf("%w: member row %d of block %d", errPoolInternal, o, bi)
			}
			if r := facts.view(int(o), int(bi)); v.viewVisible(r) && inWindow(r.at(), w) {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

func poolRowEvents(mem *membership, refs map[callKey][]callEventRef, key callKey) ledgerapi.CallEvents {
	item := ledgerapi.CallEvents{Key: ledgerapi.CallKey{ProcessStart: key.processStart, CallID: key.callID}}
	if _, bad := mem.undetermined[key]; bad {
		item.Undetermined = true
		return item
	}
	item.Events = []ledgerapi.CallEvent{}
	for _, ref := range refs[key] {
		item.Events = append(item.Events, ledgerapi.CallEvent{ID: ref.eventID, Impact: poolImpactNames[ref.impact]})
	}
	return item
}
