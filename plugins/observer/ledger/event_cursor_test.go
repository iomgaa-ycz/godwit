package ledger

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var tieAt = rigBase.Add(700 * time.Second)

func drainEvents(seq iter.Seq2[contract.Record, error]) ([]contract.Record, error) {
	var out []contract.Record
	for r, err := range seq {
		if err != nil {
			return out, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (g *rig) fillAccounts(n int, from time.Time) {
	for range n {
		g.seq++
		r := changeAt(from.Add(time.Duration(g.seq)*time.Second), g.seq, 20) //nolint:gosec
		if g.seq%3 == 0 {
			r.AccountID = "other"
		}
		g.add(r)
	}
}

func overlapRig(t *testing.T) *rig {
	t.Helper()
	history, active := newRig(t, 64), newRig(t, 64)
	history.fillAccounts(3*eventBlockSize+7, rigBase)
	history.e.seal()
	active.e.origin, active.seq = originActive, 10
	active.fillAccounts(2*eventBlockSize+30, rigBase)
	active.e.install(history.e)
	overlapped := false
	for i := range active.e.blocks {
		for j := i + 1; j < len(active.e.blocks); j++ {
			overlapped = overlapped || compareKey(nil, active.e.blocks[j].first, active.e.blocks[i].last) < 0
		}
	}
	if !overlapped || len(active.e.tail) != 30 {
		t.Fatalf("fixture has no overlapping blocks or %d tail rows", len(active.e.tail))
	}
	return active
}

func tieRig(t *testing.T) *rig {
	t.Helper()
	history, active := newRig(t, 64), newRig(t, 64)
	active.e.origin = originActive
	later := rigBase.Add(time.Hour)
	account := func(order uint64, start time.Time, mark string) contract.Record {
		r := changeAt(tieAt, order, 0)
		r.ProcessStart, r.AccountChange.Reason = start, mark
		return r
	}
	process := func(phase contract.ProcessPhase, start time.Time, mark string) contract.Record {
		r := processAt(tieAt, start, phase)
		r.Process.Version = mark
		return r
	}
	other := account(1, rigBase, "a3")
	other.AccountID = "other"
	for i, set := range []struct {
		g            *rig
		sealed, late []contract.Record
	}{
		{history, []contract.Record{account(1, rigBase, "h1"), account(2, rigBase, "h2"), process(contract.ProcessStarted, later, "h3")}, []contract.Record{account(1, rigBase, "h4"), process(contract.ProcessStopped, rigBase, "h5")}},
		{active, []contract.Record{account(1, rigBase, "a1"), process(contract.ProcessStarted, rigBase, "a2"), other}, []contract.Record{account(2, rigBase, "a4"), process(contract.ProcessStopped, later, "a5")}},
	} {
		fill := func(n int) {
			for range n {
				set.g.seq++
				set.g.add(changeAt(rigBase.Add(444*time.Second+time.Duration(set.g.seq)*time.Second+time.Duration(i)*time.Millisecond), 100+set.g.seq, 0)) //nolint:gosec
			}
		}
		fill(300)
		for _, r := range set.sealed {
			set.g.add(r)
		}
		fill(eventBlockSize - 300 - len(set.sealed))
		for _, r := range set.late {
			set.g.add(r)
		}
	}
	active.e.install(history.e)
	instants := func(rows []eventRow) (n int) {
		for _, r := range rows {
			if r.Record.At.Equal(tieAt) && (r.Record.Process != nil || r.Record.AccountChange.Order < 100) {
				n++
			}
		}
		return n
	}
	first, err := active.e.blocks[0].rows()
	second, err2 := active.e.blocks[1].rows()
	if len(active.e.blocks) != 2 || len(active.e.tail) != 4 || err != nil || err2 != nil || instants(first) != 3 || instants(second) != 3 || instants(tailRowsOf(t, active.e.tail)) != 4 {
		t.Fatalf("fixture shape: %d blocks, %d tail rows, %v %v", len(active.e.blocks), len(active.e.tail), err, err2)
	}
	return active
}

func eventOracle(t *testing.T, g *rig, v snapshot, w ledgerapi.Window, account string) []contract.Record {
	t.Helper()
	return oracleOf(eventRowsOf(t, g.e), g, v, w, account)
}

func oracleOf(all []eventRow, g *rig, v snapshot, w ledgerapi.Window, account string) []contract.Record {
	var rows []eventRow
	for _, r := range all {
		if v.retained(r.Day, r.Generation, r.Segment, r.Offset) && (!g.e.hasFloor || compareKey(nil, r.key(), g.e.floor) > 0) && inWindow(r.Record.At, w) && (account == "" || r.Record.AccountID == account) {
			rows = append(rows, r)
		}
	}
	slices.SortFunc(rows, func(a, b eventRow) int { return compareKey(nil, a.key(), b.key()) })
	out := make([]contract.Record, len(rows))
	for i := range rows {
		out[i] = rows[i].Record
	}
	return out
}

func TestEventCursorOrderMatchesOracle(t *testing.T) {
	t.Parallel()
	disjoint := func(t *testing.T) *rig {
		g := newRig(t, 64)
		g.fillAccounts(4*eventBlockSize+9, rigBase)
		return g
	}
	late := func(t *testing.T) *rig {
		g := disjoint(t)
		for i := range 40 {
			g.add(changeAt(rigBase.Add(time.Duration(i*97)*time.Second+500*time.Millisecond), uint64(9000+i), 20))
		}
		return g
	}
	rigs := map[string]func(*testing.T) *rig{"disjoint": disjoint, "overlapping": overlapRig, "late tail inserts": late, "same instant": tieRig, "empty": func(t *testing.T) *rig { return newRig(t, 64) }}
	for name, build := range rigs {
		g := build(t)
		v := g.snap()
		all := eventRowsOf(t, g.e)
		windows := map[string]ledgerapi.Window{
			"all":        {},
			"from only":  {From: tieAt},
			"until only": {Until: tieAt},
			"inside":     {From: rigBase.Add(500 * time.Second), Until: rigBase.Add(1300 * time.Second)},
			"empty":      {From: rigBase.Add(time.Hour), Until: rigBase.Add(2 * time.Hour)},
			"equal ends": {From: tieAt, Until: tieAt},
			"one tick":   {From: tieAt, Until: tieAt.Add(time.Nanosecond)},
		}
		if len(g.e.blocks) > 0 {
			windows["from at block end"] = ledgerapi.Window{From: g.e.blocks[0].last.at}
			windows["until at block start"] = ledgerapi.Window{Until: g.e.blocks[0].first.at}
		}
		for wname, w := range windows {
			for _, account := range []string{"", "other", "missing"} {
				t.Run(name+"/"+wname+"/"+account, func(t *testing.T) {
					want := oracleOf(all, g, v, w, account)
					got, err := drainEvents(v.scanEvents(w, account, math.MaxInt, t.Context().Err))
					if err != nil {
						t.Fatal(err)
					}
					if len(got) != len(want) || (len(want) > 0 && digestOf(t, got) != digestOf(t, want)) {
						t.Fatalf("%d records, oracle %d", len(got), len(want))
					}
					if name != "empty" && wname == "all" && account == "" && len(want) == 0 {
						t.Fatal("vacuous fixture")
					}
				})
			}
		}
	}
}

func TestEventCursorHonorsVisibilityAndTrim(t *testing.T) {
	g := overlapRig(t)
	rows := eventRowsOf(t, g.e)
	slices.SortFunc(rows, func(a, b eventRow) int { return compareKey(nil, a.key(), b.key()) })
	g.e.floor, g.e.hasFloor = rows[len(rows)/3].key(), true
	days := map[string]dayState{}
	cut := int64(0)
	for _, r := range rows {
		cut = max(cut, r.Offset)
		days[r.Day] = dayState{generation: 1, first: cut / 2, bases: map[int]int64{0: 0}}
	}
	v := snapshot{days: days}
	events, err := g.e.view(v.retained)
	if err != nil {
		t.Fatal(err)
	}
	v.events = events
	got, err := drainEvents(v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
	want := eventOracle(t, g, v, ledgerapi.Window{}, "")
	if err != nil || len(got) == 0 || len(got) >= len(rows) || digestOf(t, got) != digestOf(t, want) {
		t.Fatalf("%d of %d records, oracle %d, %v", len(got), len(rows), len(want), err)
	}
	if !got[0].At.Equal(v.eventCoverage().HotFrom) {
		t.Fatalf("first record %v, hot from %v", got[0].At, v.eventCoverage().HotFrom)
	}

	byKey := func(g *rig) []eventRow {
		all := eventRowsOf(t, g.e)
		slices.SortFunc(all, func(a, b eventRow) int { return compareKey(nil, a.key(), b.key()) })
		return all
	}
	t.Run("the floor shares its instant with visible records", func(t *testing.T) {
		g := tieRig(t)
		all := byKey(g)
		at := slices.IndexFunc(all, func(r eventRow) bool { return r.Record.At.Equal(tieAt) })
		g.e.floor, g.e.hasFloor = all[at].key(), true
		v := g.snap()
		got, err := drainEvents(v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
		cov := v.eventCoverage()
		if err != nil || len(got) != len(all)-at-1 || digestOf(t, got) != digestOf(t, eventOracle(t, g, v, ledgerapi.Window{}, "")) || !cov.Partial || !cov.HasEvents || !cov.HotFrom.Equal(v.events.floor.at) || !got[0].At.Equal(tieAt) {
			t.Fatalf("%d of %d records after the floor, %+v, %v", len(got), len(all), cov, err)
		}
	})
	t.Run("every record is below the floor while its day stays retained", func(t *testing.T) {
		g := tieRig(t)
		all := byKey(g)
		g.e.floor, g.e.hasFloor = all[len(all)-1].key(), true
		v := g.snap()
		got, err := drainEvents(v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
		if cov := v.eventCoverage(); err != nil || len(got) != 0 || !cov.HotFrom.IsZero() || cov.HasEvents || !cov.Partial {
			t.Fatalf("%d records, %+v, %v", len(got), cov, err)
		}
	})
}

func TestEventCursorReadsBlocksLazily(t *testing.T) {
	t.Parallel()
	g := newRig(t, 64)
	g.fill(40*eventBlockSize+7, rigBase, 20)
	v := g.snap()
	next, stop := iter.Pull2(v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
	defer stop()
	for range 3 {
		if _, err, ok := next(); err != nil || !ok {
			t.Fatalf("ok %v, %v", ok, err)
		}
	}
	if blocks, rows := g.e.meter.decodedBlocks.Load(), g.e.meter.decodedRows.Load(); blocks != 1 || rows != 3 {
		t.Fatalf("%d blocks and %d rows decoded for three records", blocks, rows)
	}
	for range eventBlockSize {
		_, _, _ = next()
	}
	if blocks, rows := g.e.meter.decodedBlocks.Load(), g.e.meter.decodedRows.Load(); blocks != 2 || rows != eventBlockSize+3 {
		t.Fatalf("%d blocks and %d rows decoded after crossing one block boundary", blocks, rows)
	}

	o := overlapRig(t)
	count := 0
	for _, err := range o.snap().scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err) {
		if err != nil {
			t.Fatal(err)
		}
		if count++; count == 100 {
			break
		}
	}
	if blocks := o.e.meter.decodedBlocks.Load(); blocks != 2 {
		t.Fatalf("%d blocks decoded for the first 100 records of overlapping blocks", blocks)
	}
}

func TestEventCursorCancellation(t *testing.T) {
	g := newRig(t, 64)
	g.fill(6*eventBlockSize+3, rigBase, 20)
	v := g.snap()
	cancelled := func() context.Context {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		return ctx
	}
	open := func(ctx context.Context) iter.Seq2[contract.Record, error] {
		return v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, ctx.Err)
	}
	t.Run("before the first record", func(t *testing.T) {
		got, err := drainEvents(open(cancelled()))
		if len(got) != 0 || !errors.Is(err, context.Canceled) || errors.Is(err, errEventBudget) || g.e.meter.decodedBlocks.Load() != 0 {
			t.Fatalf("%d records, %v, %d blocks decoded", len(got), err, g.e.meter.decodedBlocks.Load())
		}
	})
	for name, c := range map[string]struct {
		v snapshot
		w ledgerapi.Window
	}{"empty snapshot": {newRig(t, 64).snap(), ledgerapi.Window{}}, "window without sources": {v, ledgerapi.Window{From: rigBase.Add(48 * time.Hour)}}} {
		t.Run(name, func(t *testing.T) {
			next, stop := iter.Pull2(c.v.scanEvents(c.w, "", math.MaxInt, cancelled().Err))
			defer stop()
			if _, err, ok := next(); !ok || !errors.Is(err, context.Canceled) {
				t.Fatalf("ok %v, %v", ok, err)
			}
			if _, _, ok := next(); ok {
				t.Fatal("a value followed the error")
			}
		})
	}
	t.Run("before a negative budget is judged", func(t *testing.T) {
		got, err := drainEvents(v.scanEvents(ledgerapi.Window{}, "", -1, cancelled().Err))
		if len(got) != 0 || !errors.Is(err, context.Canceled) || errors.Is(err, errEventBudget) {
			t.Fatalf("%d records, %v", len(got), err)
		}
	})
	t.Run("between records", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		next, stop := iter.Pull2(open(ctx))
		defer stop()
		for range 5 {
			if _, err, ok := next(); err != nil || !ok {
				t.Fatalf("ok %v, %v", ok, err)
			}
		}
		decoded := g.e.meter.decodedRows.Load()
		cancel()
		if _, err, ok := next(); !ok || !errors.Is(err, context.Canceled) {
			t.Fatalf("ok %v, %v", ok, err)
		}
		if _, _, ok := next(); ok || g.e.meter.decodedRows.Load() != decoded {
			t.Fatalf("the cursor went on after the cancellation, %d more rows", g.e.meter.decodedRows.Load()-decoded)
		}
	})
	t.Run("while the last block decodes and every row is filtered", func(t *testing.T) {
		one := newRig(t, 64)
		one.fill(eventBlockSize, rigBase, 20)
		alive := func() error {
			if one.e.meter.decodedBlocks.Load() > 0 {
				return context.Canceled
			}
			return nil
		}
		next, stop := iter.Pull2(one.snap().scanEvents(ledgerapi.Window{}, "missing", math.MaxInt, alive))
		defer stop()
		if _, err, ok := next(); !ok || !errors.Is(err, context.Canceled) {
			t.Fatalf("ok %v, %v", ok, err)
		}
		if _, _, ok := next(); ok {
			t.Fatal("a value followed the error")
		}
	})
	t.Run("after the record just delivered", func(t *testing.T) {
		for name, c := range map[string]struct {
			second string
			later  bool
		}{
			"the next record matches and nothing follows":     {"acct", false},
			"the next record is filtered and nothing follows": {"other", false},
			"the next record is filtered and a block follows": {"other", true},
		} {
			t.Run(name, func(t *testing.T) {
				pair := newRig(t, 64)
				pair.add(changeAt(rigBase.Add(time.Second), 1, 0))
				second := changeAt(rigBase.Add(2*time.Second), 2, 0)
				second.AccountID = c.second
				pair.add(second)
				pair.e.seal()
				if c.later {
					pair.add(changeAt(rigBase.Add(time.Hour), 3, 0))
					pair.e.seal()
				}
				alive := func() error {
					if pair.e.meter.decodedRows.Load() >= 2 {
						return context.Canceled
					}
					return nil
				}
				next, stop := iter.Pull2(pair.snap().scanEvents(ledgerapi.Window{}, "acct", math.MaxInt, alive))
				defer stop()
				if _, err, ok := next(); !ok || err != nil {
					t.Fatalf("ok %v, %v", ok, err)
				}
				if _, err, ok := next(); !ok || !errors.Is(err, context.Canceled) {
					t.Fatalf("ok %v, %v", ok, err)
				}
				if _, _, ok := next(); ok || pair.e.meter.decodedBlocks.Load() != 1 || pair.e.meter.decodedRows.Load() != 2 {
					t.Fatalf("%d blocks and %d rows decoded", pair.e.meter.decodedBlocks.Load(), pair.e.meter.decodedRows.Load())
				}
			})
		}
	})
	t.Run("outranks a decode failure", func(t *testing.T) {
		bad := newRig(t, 64)
		bad.fill(2*eventBlockSize, rigBase, 20)
		bv := bad.snap()
		bad.e.blocks[0].data = []byte("not a compressed block")
		alive := func() error {
			if bad.e.meter.decodedBlocks.Load() > 0 {
				return context.Canceled
			}
			return nil
		}
		_, err := drainEvents(bv.scanEvents(ledgerapi.Window{}, "", math.MaxInt, alive))
		if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "decode event block") {
			t.Fatal(err)
		}
	})
	t.Run("outranks the budget", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		next, stop := iter.Pull2(v.scanEvents(ledgerapi.Window{}, "", 1, ctx.Err))
		defer stop()
		if _, err, ok := next(); err != nil || !ok {
			t.Fatalf("ok %v, %v", ok, err)
		}
		cancel()
		if _, err, ok := next(); !ok || !errors.Is(err, context.Canceled) || errors.Is(err, errEventBudget) {
			t.Fatalf("ok %v, %v", ok, err)
		}
		if _, _, ok := next(); ok {
			t.Fatal("a value followed the error")
		}
	})
	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(t.Context(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		defer cancel()
		if _, err := drainEvents(open(ctx)); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
	t.Run("the callback is never called again after it returns false", func(t *testing.T) {
		bad := newRig(t, 64)
		bad.fill(2*eventBlockSize, rigBase, 20)
		bv := bad.snap()
		bad.e.blocks[1].data = []byte("not a compressed block")
		for name, c := range map[string]struct {
			seq   iter.Seq2[contract.Record, error]
			meter *opMeter
		}{
			"record":       {open(t.Context()), g.e.meter},
			"cancellation": {open(cancelled()), g.e.meter},
			"budget":       {v.scanEvents(ledgerapi.Window{}, "", 0, t.Context().Err), g.e.meter},
			"decode":       {bv.scanEvents(ledgerapi.Window{From: rigBase.Add((eventBlockSize + 1) * time.Second)}, "", math.MaxInt, t.Context().Err), bad.e.meter},
		} {
			calls, rows := 0, uint64(0)
			c.seq(func(_ contract.Record, _ error) bool {
				calls++
				rows = c.meter.decodedRows.Load()
				return false
			})
			if calls != 1 || c.meter.decodedRows.Load() != rows {
				t.Fatalf("%s: %d calls, %d rows decoded after the first", name, calls, c.meter.decodedRows.Load()-rows)
			}
		}
	})
}

func TestEventCursorEnumerationChecksAliveInBatches(t *testing.T) {
	consulted := func(blocks int, w ledgerapi.Window) (calls int) {
		g := newRig(t, 64)
		for i := range blocks {
			g.add(changeAt(rigBase.Add(time.Duration(i)*time.Second), uint64(i+1), 0))
			g.e.seal()
		}
		alive := func() error {
			calls++
			return nil
		}
		if _, err := drainEvents(g.snap().scanEvents(w, "", 0, alive)); err != nil && !errors.Is(err, errEventBudget) {
			t.Fatal(err)
		}
		return calls
	}
	const many = 2*eventSourceBatch + 1
	outside := ledgerapi.Window{From: rigBase.Add(48 * time.Hour)}
	if extra := consulted(many, outside) - consulted(3, outside); extra < 2 {
		t.Fatalf("scanning %d blocks consulted the request %d more times than scanning 3", many, extra)
	}
	if extra := consulted(many, ledgerapi.Window{}) - consulted(3, ledgerapi.Window{}); extra < 4 {
		t.Fatalf("ordering %d sources consulted the request %d more times than ordering 3", many, extra)
	}
}

func TestEventCursorBudgetCountsDeliveredRecords(t *testing.T) {
	g := newRig(t, 64)
	total := 3*eventBlockSize + 7
	g.fillAccounts(total, rigBase)
	v := g.snap()
	others := total / 3
	check := func(name string, limit int, account string, want int, wantErr error) (blocks uint64) {
		t.Helper()
		before := g.e.meter.decodedBlocks.Load()
		got, err := drainEvents(v.scanEvents(ledgerapi.Window{}, account, limit, t.Context().Err))
		if len(got) != want || !errors.Is(err, wantErr) || errors.Is(err, context.Canceled) {
			t.Fatalf("%s: %d records, %v", name, len(got), err)
		}
		return g.e.meter.decodedBlocks.Load() - before
	}
	check("exact", total, "", total, nil)
	check("one short", total-1, "", total-1, errEventBudget)
	if blocks := check("ten of many", 10, "", 10, errEventBudget); blocks != 1 {
		t.Fatalf("%d blocks decoded for ten records", blocks)
	}
	check("zero over records", 0, "", 0, errEventBudget)
	check("zero over no match", 0, "missing", 0, nil)
	if blocks := check("negative", -1, "", 0, errEventBudget); blocks != 0 {
		t.Fatalf("a negative budget decoded %d blocks", blocks)
	}
	check("filtered prefix and tail after an exact hit", others, "other", others, nil)
	check("filtered one short", others-1, "other", others-1, errEventBudget)
	if blocks := check("next match in the next block", eventBlockSize, "", eventBlockSize, errEventBudget); blocks != 2 {
		t.Fatalf("%d blocks decoded before the budget error", blocks)
	}
	seq := v.scanEvents(ledgerapi.Window{}, "", total, t.Context().Err)
	for range 2 {
		if got, err := drainEvents(seq); err != nil || len(got) != total {
			t.Fatalf("a repeated traversal delivered %d records, %v", len(got), err)
		}
	}
	next, stop := iter.Pull2(v.scanEvents(ledgerapi.Window{}, "", 1, t.Context().Err))
	defer stop()
	_, _, _ = next()
	_, err, ok := next()
	rows := g.e.meter.decodedRows.Load()
	if _, _, more := next(); !ok || !errors.Is(err, errEventBudget) || more || g.e.meter.decodedRows.Load() != rows {
		t.Fatalf("ok %v, %v, a value followed the budget error: %v", ok, err, more)
	}
}

func TestEventCursorRecordsAreIsolated(t *testing.T) {
	g := overlapRig(t)
	v := g.snap()
	open := func() iter.Seq2[contract.Record, error] {
		return v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err)
	}
	want, err := drainEvents(open())
	if err != nil || len(want) == 0 {
		t.Fatalf("%d records, %v", len(want), err)
	}
	wantDigest := digestOf(t, want)
	a, stopA := iter.Pull2(open())
	b, stopB := iter.Pull2(open())
	defer stopA()
	defer stopB()
	for range 600 {
		ra, _, _ := a()
		ra.AccountID = "overwritten"
		ra.AccountChange.Reason = "overwritten"
		ra.AccountChange.Order = math.MaxUint64
		ra.ProcessStart = time.Time{}
	}
	rb, _, _ := b()
	if digestOf(t, rb) != digestOf(t, want[0]) {
		t.Fatal("a mutated record reached a second cursor")
	}
	again, err := drainEvents(open())
	if err != nil || digestOf(t, again) != wantDigest {
		t.Fatalf("a mutated record reached the index: %v", err)
	}
}

func TestEventCursorTraversalsAreIndependent(t *testing.T) {
	g := tieRig(t)
	v := g.snap()
	seq := v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err)
	first, err := drainEvents(seq)
	if err != nil || len(first) == 0 {
		t.Fatalf("%d records, %v", len(first), err)
	}
	for range 3 {
		for _, err := range seq {
			if err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	rows := g.e.meter.decodedRows.Load()
	second, err := drainEvents(seq)
	if err != nil || digestOf(t, second) != digestOf(t, first) || g.e.meter.decodedRows.Load()-rows != 2*eventBlockSize {
		t.Fatalf("a traversal after early exits delivered %d of %d records, %v, %d rows decoded", len(second), len(first), err, g.e.meter.decodedRows.Load()-rows)
	}
}

func TestEventCursorSnapshotStaysFixed(t *testing.T) {
	s := readyStore(t, func(c *config) { c.RetentionDays = 36500 })
	f := newFabric(t, s)
	noon := time.Date(2026, 3, 10, 12, 0, 0, 0, time.Local)
	f.rows(noon, 2*eventBlockSize+9, time.Second, retained1, 20)
	f.publish()
	held := s.readView()
	next, stop := iter.Pull2(held.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
	defer stop()
	if _, err, ok := next(); err != nil || !ok {
		t.Fatalf("ok %v, %v", ok, err)
	}
	f.rows(noon.Add(time.Hour), 3*eventBlockSize, time.Second, retained1, 20)
	f.x.event.limit = 1 << 10
	f.x.event.trim()
	f.publish()
	rest := 0
	for {
		_, err, ok := next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		rest++
	}
	if rest != 2*eventBlockSize+8 {
		t.Fatalf("a cursor over a held snapshot delivered %d more records", rest)
	}
	if got, err := drainEvents(s.readView().scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err)); err != nil || len(got) >= 2*eventBlockSize+9 {
		t.Fatalf("a fresh cursor delivered %d records, %v", len(got), err)
	}
}

func TestEventCursorDecodeFailureStopsTheCursor(t *testing.T) {
	g := newRig(t, 64)
	g.fill(4*eventBlockSize+3, rigBase, 20)
	v := g.snap()
	g.e.blocks[2].data = []byte("not a compressed block")
	next, stop := iter.Pull2(v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
	defer stop()
	for range 2 * eventBlockSize {
		if _, err, ok := next(); err != nil || !ok {
			t.Fatalf("ok %v, %v", ok, err)
		}
	}
	rows, blocks := g.e.meter.decodedRows.Load(), g.e.meter.decodedBlocks.Load()
	if _, err, ok := next(); !ok || err == nil || errors.Is(err, errEventBudget) || errors.Is(err, context.Canceled) {
		t.Fatalf("ok %v, %v", ok, err)
	}
	if _, _, ok := next(); ok || g.e.meter.decodedRows.Load() != rows || g.e.meter.decodedBlocks.Load() != blocks+1 {
		t.Fatalf("the cursor went on after the damage, %d more blocks", g.e.meter.decodedBlocks.Load()-blocks)
	}
	outside := ledgerapi.Window{Until: rigBase.Add(eventBlockSize * time.Second)}
	if got, err := drainEvents(v.scanEvents(outside, "", math.MaxInt, t.Context().Err)); err != nil || len(got) == 0 {
		t.Fatalf("a window outside the damage delivered %d records, %v", len(got), err)
	}
	if got, err := v.readEvents(ledgerapi.Window{}, ""); err == nil || got != nil {
		t.Fatalf("the wrapper kept %d records of a damaged read, %v", len(got), err)
	}
}

func repacked(t *testing.T, b *eventBlock, edit func([]byte) []byte) []byte {
	t.Helper()
	raw, err := io.ReadAll(flate.NewReader(bytes.NewReader(b.data)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw, err := flate.NewWriter(&out, flate.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write(edit(raw)); err != nil || zw.Close() != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestEventCursorStreamMatchesBlockRows(t *testing.T) {
	g := newRig(t, 64)
	g.fill(eventBlockSize, rigBase, 20)
	v := g.snap()
	good := g.e.blocks[0]
	collect := func(b *eventBlock) ([]eventRow, error) {
		s := v.events.stream(b)
		defer s.close()
		var rows []eventRow
		for {
			row, ok, err := s.next()
			if err != nil || !ok {
				return rows, err
			}
			rows = append(rows, row)
		}
	}
	want, err := good.rows()
	got, serr := collect(good)
	if err != nil || serr != nil || digestOf(t, got) != digestOf(t, want) {
		t.Fatalf("%d rows against %d, %v %v", len(got), len(want), serr, err)
	}
	more, fewer, cut, junk, trailing := *good, *good, *good, *good, *good
	more.count, fewer.count = good.count+1, 3
	cut.data, junk.data = good.data[:len(good.data)/2], []byte("not a compressed block")
	trailing.data = repacked(t, good, func(raw []byte) []byte { return append(raw, " 5"...) })
	for name, b := range map[string]*eventBlock{"more": &more, "fewer": &fewer, "cut": &cut, "junk": &junk, "trailing": &trailing} {
		if _, err := b.rows(); err == nil && name != "trailing" {
			t.Fatalf("%s: the block decoded", name)
		}
		before := g.e.meter.decodedRows.Load()
		if _, err := collect(b); err == nil {
			t.Fatalf("%s: the stream accepted the block", name)
		}
		if name == "fewer" && g.e.meter.decodedRows.Load()-before > 4 {
			t.Fatalf("the stream decoded %d rows of a block declared with 3", g.e.meter.decodedRows.Load()-before)
		}
	}
}

func TestEventCursorTruncatedBlockFails(t *testing.T) {
	for _, n := range []int{1, eventBlockSize} {
		for _, cut := range []int{0, 1, 2, 3, -1} {
			t.Run(strconv.Itoa(n)+"/"+strconv.Itoa(cut), func(t *testing.T) {
				g := newRig(t, 64)
				g.fill(n, rigBase, 20)
				if n < eventBlockSize {
					g.e.seal()
				}
				v := g.snap()
				b := g.e.blocks[0]
				if cut < 0 {
					b.data = b.data[:len(b.data)/2]
				} else {
					b.data = b.data[:len(b.data)-cut]
				}
				legacy, lerr := b.rows()
				got, err := drainEvents(v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
				wrapped, werr := v.readEvents(ledgerapi.Window{}, "")
				if cut == 0 {
					if lerr != nil || err != nil || werr != nil || len(legacy) != n || len(got) != n || len(wrapped) != n {
						t.Fatalf("a whole block: %d, %d and %d records, %v %v %v", len(legacy), len(got), len(wrapped), lerr, err, werr)
					}
					return
				}
				if lerr == nil || err == nil || errors.Is(err, errEventBudget) || errors.Is(err, context.Canceled) || werr == nil || wrapped != nil {
					t.Fatalf("a cut block: legacy %v, stream %v, wrapper %v with %d records", lerr, err, werr, len(wrapped))
				}
				errs := 0
				for _, err := range v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err) {
					if err != nil {
						errs++
					}
				}
				if errs != 1 {
					t.Fatalf("%d errors", errs)
				}
			})
		}
	}
}

func TestEventCursorDecodeCounts(t *testing.T) {
	g := newRig(t, 64)
	g.fill(eventBlockSize, rigBase, 20)
	g.e.floor, g.e.hasFloor = eventRowsOf(t, g.e)[0].key(), true
	v := g.snap()
	got, err := drainEvents(v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
	if err != nil || len(got) != eventBlockSize-1 || g.e.meter.decodedBlocks.Load() != 1 || g.e.meter.decodedRows.Load() != eventBlockSize {
		t.Fatalf("%d records, %d blocks and %d rows decoded, %v", len(got), g.e.meter.decodedBlocks.Load(), g.e.meter.decodedRows.Load(), err)
	}
	tail := newRig(t, 64)
	tail.fill(eventBlockSize-1, rigBase, 20)
	got, err = drainEvents(tail.snap().scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
	if err != nil || len(got) != eventBlockSize-1 || tail.e.meter.decodedBlocks.Load() != 0 || tail.e.meter.decodedRows.Load() != 0 {
		t.Fatalf("%d tail records, %d blocks and %d rows decoded, %v", len(got), tail.e.meter.decodedBlocks.Load(), tail.e.meter.decodedRows.Load(), err)
	}
}

func TestEventCursorCoverage(t *testing.T) {
	s := readyStore(t, func(c *config) { c.RetentionDays = 36500 })
	f := newFabric(t, s)
	noon := func(days int) time.Time { return time.Date(2026, 3, 10+days, 12, 0, 0, 0, time.Local) }
	if v := s.readView(); !v.eventCoverage().HotFrom.IsZero() || v.eventCoverage().HasEvents || v.eventCoverage().Partial {
		t.Fatalf("empty hot layer: %+v", v.eventCoverage())
	}
	old, now := noon(-3), noon(0)
	f.rows(old, 2*eventBlockSize+10, time.Second, retained1, 20)
	f.rows(now, eventBlockSize+5, time.Second, retained1, 20)
	f.publish()
	v := s.readView()
	rows := eventRowsOf(t, f.x.event)
	if c := v.eventCoverage(); !c.HotFrom.Equal(rows[0].Record.At) || !c.HasEvents || c.Partial || v.status.EventsTrimmed {
		t.Fatalf("untrimmed: %+v, trimmed %v", c, v.status.EventsTrimmed)
	}
	f.x.event.floor, f.x.event.hasFloor, f.x.event.trimmed = rows[eventBlockSize].key(), true, true
	f.publish()
	v = s.readView()
	got, err := drainEvents(v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
	if c := v.eventCoverage(); err != nil || !c.HasEvents || !c.Partial || !v.status.EventsTrimmed || !c.HotFrom.Equal(got[0].At) || !c.HotFrom.After(rows[0].Record.At) || !v.status.EventFloor.Equal(rows[eventBlockSize].Record.At) {
		t.Fatalf("trimmed inside a retained day: %+v, %v, status %+v", c, err, v.status)
	}
	if !v.events.hasFloor || compareKey(nil, v.events.floor, rows[eventBlockSize].key()) != 0 || !v.events.floor.at.Equal(v.status.EventFloor) || !v.floor.IsZero() {
		t.Fatalf("the floor facts of one snapshot disagree: %+v, call floor %v", v.events.floor, v.floor)
	}
	f.command(&item{kind: itemDay, day: dayOf(old), drop: true})
	v = s.readView()
	if c := v.eventCoverage(); c.Partial || !v.status.EventsTrimmed || c.HotFrom.IsZero() {
		t.Fatalf("trimmed day deleted by retention: %+v, trimmed %v", c, v.status.EventsTrimmed)
	}
	zero := newRig(t, 64)
	zero.add(changeAt(time.Time{}, 1, 0))
	zv := zero.snap()
	got, err = drainEvents(zv.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
	if c := zv.eventCoverage(); err != nil || len(got) != 1 || !c.HasEvents || !c.HotFrom.IsZero() || c.Partial {
		t.Fatalf("a record at the zero instant: %+v, %d records, %v", c, len(got), err)
	}
}

func TestEventCursorBackstopsReadEvents(t *testing.T) {
	g := overlapRig(t)
	v := g.snap()
	got, err := v.readEvents(ledgerapi.Window{}, "")
	want, werr := drainEvents(v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
	if err != nil || werr != nil || digestOf(t, got) != digestOf(t, want) {
		t.Fatalf("%d records against %d, %v %v", len(got), len(want), err, werr)
	}
	none, err := v.readEvents(ledgerapi.Window{From: rigBase.Add(48 * time.Hour)}, "")
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("an empty window gave %v, %v", none, err)
	}
}

func TestEventCursorsShareOneSnapshotConcurrently(t *testing.T) {
	g := overlapRig(t)
	v := g.snap()
	open := func() ([]contract.Record, error) {
		return drainEvents(v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
	}
	want, err := open()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	got := make([][]contract.Record, 8)
	errs := make([]error, len(got))
	for i := range got {
		wg.Go(func() { got[i], errs[i] = open() })
	}
	wg.Wait()
	for i := range got {
		if errs[i] != nil || digestOf(t, got[i]) != digestOf(t, want) {
			t.Fatalf("cursor %d delivered %d records, %v", i, len(got[i]), errs[i])
		}
	}
}

func assertPersistedKeys(t *testing.T, e *eventIndex) {
	t.Helper()
	ascending := func(rows []eventRow) {
		for i := 1; i < len(rows); i++ {
			if compareKey(nil, rows[i-1].key(), rows[i].key()) >= 0 {
				t.Fatalf("decoded rows %d and %d are out of key order", i-1, i)
			}
		}
	}
	for n, b := range e.blocks {
		rows, err := b.rows()
		if err != nil {
			t.Fatal(err)
		}
		ascending(rows)
		if compareKey(nil, b.first, rows[0].key()) != 0 || compareKey(nil, b.last, rows[len(rows)-1].key()) != 0 {
			t.Fatalf("block %d bounds differ from its decoded keys", n)
		}
	}
	rows := tailRowsOf(t, e.tail)
	ascending(rows)
	for i := range rows {
		if compareKey(nil, e.tail[i].key, rows[i].key()) != 0 {
			t.Fatalf("tail row %d key differs from its decoded key", i)
		}
	}
}

func envelopeRoundTrip(t *testing.T, r contract.Record) contract.Record {
	t.Helper()
	raw, err := json.Marshal(envelope{Version: 1, Record: r})
	var back envelope
	if err != nil || json.Unmarshal(raw, &back) != nil {
		t.Fatalf("envelope round trip: %v", err)
	}
	return back.Record
}

func replaySnapshot(t *testing.T, recs []contract.Record, packed bool, day string) snapshot {
	t.Helper()
	var lines bytes.Buffer
	for _, r := range recs {
		raw, err := json.Marshal(envelope{Version: 1, Record: r})
		if err != nil {
			t.Fatal(err)
		}
		lines.Write(append(raw, '\n'))
	}
	dir, name, data := t.TempDir(), day+".jsonl", lines.Bytes()
	if packed {
		var gz bytes.Buffer
		zw := gzip.NewWriter(&gz)
		if _, err := zw.Write(data); err != nil || zw.Close() != nil {
			t.Fatal(err)
		}
		name, data = name+".gz", gz.Bytes()
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
	s, _, err := acquire(config{Dir: dir, RetentionDays: 36500, IndexMaxCalls: 1000, MaxLineMiB: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { release(s) })
	history, _, err := s.replay(t.Context(), s.initial)
	if err != nil {
		t.Fatal(err)
	}
	v := snapshot{days: history.dates}
	if v.events, err = history.event.view(v.retained); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEventCursorKeysSurvivePersistence(t *testing.T) {
	at := time.Date(2026, 3, 10, 12, 0, 0, 123, time.Local)
	east, west := 5*3600+45*60+7, -(5*3600 + 45*60 + 7)
	t.Run("persisted time", func(t *testing.T) {
		for name, in := range map[string]time.Time{
			"monotonic":      time.Now(),
			"utc":            at.UTC(),
			"whole minutes":  at.In(time.FixedZone("m", 8*3600)),
			"quarter hour":   at.In(time.FixedZone("q", 20700)),
			"seconds east":   at.In(time.FixedZone("e", 30)),
			"seconds west":   at.In(time.FixedZone("w", -30)),
			"hours and secs": at.In(time.FixedZone("x", east)),
			"west and secs":  at.In(time.FixedZone("y", west)),
			"year zero":      time.Date(0, 1, 1, 0, 0, 0, 0, time.FixedZone("z", 30)),
			"year 9999":      time.Date(9999, 12, 31, 23, 59, 59, 0, time.FixedZone("n", -30)),
			"zero":           {},
		} {
			p := persistedTime(in)
			raw, err := json.Marshal(in)
			var decoded, back time.Time
			rawP, errP := json.Marshal(p)
			_, was := in.Zone()
			_, got := p.Zone()
			if err != nil || errP != nil || json.Unmarshal(raw, &decoded) != nil || json.Unmarshal(rawP, &back) != nil {
				t.Fatalf("%s: %v %v", name, err, errP)
			}
			if was%60 == 0 && got != was || !p.Equal(decoded) || !back.Equal(decoded) || p.Equal(in) != (was%60 == 0) || strings.Contains(p.String(), "m=") || !persistedTime(p).Equal(p) {
				t.Fatalf("%s: %v persisted as %v, the envelope decodes %v", name, in, p, decoded)
			}
		}
		g := newRig(t, 64)
		r := changeAt(time.Now(), 1, 0)
		r.ProcessStart = time.Now()
		g.add(r)
		if k := g.e.tail[0].key; strings.Contains(k.at.String(), "m=") || strings.Contains(k.start.String(), "m=") {
			t.Fatalf("the key kept a monotonic reading: %v %v", k.at, k.start)
		}
	})
	t.Run("year edges", func(t *testing.T) {
		first, last := changeAt(time.Date(0, 1, 1, 0, 0, 0, 0, time.FixedZone("a", 30)), 1, 0), changeAt(time.Date(9999, 12, 31, 23, 59, 59, 0, time.FixedZone("b", -30)), 2, 0)
		g := newRig(t, 64)
		g.add(first)
		g.add(last)
		got, err := drainEvents(g.snap().scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
		if err != nil || g.e.defect || len(got) != 2 || !got[0].At.Equal(envelopeRoundTrip(t, first).At) || !got[1].At.Equal(envelopeRoundTrip(t, last).At) {
			t.Fatalf("%d records, defect %v, %v", len(got), g.e.defect, err)
		}
	})
	for _, offset := range []int{30, -30, east, west} {
		zone := time.FixedZone("s", offset)
		shifted := envelopeRoundTrip(t, changeAt(at.In(zone), 1, 0)).At
		if shifted.Equal(at) {
			t.Fatalf("offset %d survives the JSON round trip", offset)
		}
		for _, layout := range []string{"tail", "sealed", "installed"} {
			t.Run(layout+"/"+strconv.Itoa(offset), func(t *testing.T) {
				g := newRig(t, 64)
				g.add(changeAt(at.In(zone), 1, 0))
				switch layout {
				case "tail":
					g.add(changeAt(at.Add(time.Second), 2, 0))
				case "sealed":
					g.add(changeAt(at.Add(time.Second), 2, 0))
					g.e.seal()
				default:
					g.e.seal()
					active := newRig(t, 64)
					active.e.origin = originActive
					active.add(changeAt(at.Add(time.Second), 2, 0))
					active.add(changeAt(at.Add(-10*time.Second), 3, 0))
					active.e.seal()
					active.e.install(g.e)
					g = active
				}
				assertPersistedKeys(t, g.e)
				v := g.snap()
				got, err := drainEvents(v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
				want := eventOracle(t, g, v, ledgerapi.Window{}, "")
				wrapped, werr := v.readEvents(ledgerapi.Window{}, "")
				if err != nil || werr != nil || len(got) < 2 || digestOf(t, got) != digestOf(t, want) || digestOf(t, wrapped) != digestOf(t, want) {
					t.Fatalf("%d records, oracle %d, %v %v", len(got), len(want), err, werr)
				}
				if !got[0].At.Equal(v.eventCoverage().HotFrom) || !slices.ContainsFunc(got, func(r contract.Record) bool { return r.At.Equal(shifted) }) {
					t.Fatalf("first record %v, hot from %v, want an instant %v", got[0].At, v.eventCoverage().HotFrom, shifted)
				}
			})
		}
	}
}

func agreeWithDayFile(t *testing.T, recs []contract.Record, day string, rows []eventRow) {
	t.Helper()
	live := newRig(t, 64)
	live.e.origin = originActive
	for _, r := range recs {
		live.add(r)
	}
	wrapped, err := live.snap().readEvents(ledgerapi.Window{}, "")
	if err != nil || len(wrapped) != len(rows) {
		t.Fatalf("readEvents gave %d records for %d, %v", len(wrapped), len(rows), err)
	}
	for i, want := range rows {
		if got := wrapped[i]; !got.At.Equal(want.Record.At) || !got.ProcessStart.Equal(want.Record.ProcessStart) || got.AccountChange.Order != want.Record.AccountChange.Order {
			t.Fatalf("readEvents record %d is Order %d at %v started %v, the envelope decodes Order %d at %v started %v", i, got.AccountChange.Order, got.At, got.ProcessStart, want.Record.AccountChange.Order, want.Record.At, want.Record.ProcessStart)
		}
	}
	for name, v := range map[string]snapshot{"active": live.snap(), "replayed jsonl": replaySnapshot(t, recs, false, day), "replayed gzip": replaySnapshot(t, recs, true, day)} {
		got, err := drainEvents(v.scanEvents(ledgerapi.Window{}, "", math.MaxInt, t.Context().Err))
		if cov := v.eventCoverage(); err != nil || len(got) != len(rows) || !cov.HasEvents || cov.Partial || !cov.HotFrom.Equal(rows[0].Record.At) {
			t.Fatalf("%s: %d records, %+v, %v", name, len(got), cov, err)
		}
		for i, want := range rows {
			if !got[i].At.Equal(want.Record.At) || !got[i].ProcessStart.Equal(want.Record.ProcessStart) || got[i].AccountChange.Order != want.Record.AccountChange.Order {
				t.Fatalf("%s: record %d is Order %d at %v started %v, the envelope decodes Order %d at %v started %v", name, i, got[i].AccountChange.Order, got[i].At, got[i].ProcessStart, want.Record.AccountChange.Order, want.Record.At, want.Record.ProcessStart)
			}
		}
	}
}

func TestEventCursorAgreesWithDayFileReplay(t *testing.T) {
	at := time.Date(2026, 3, 10, 12, 0, 0, 123, time.Local)
	for _, field := range []string{"At", "ProcessStart"} {
		for offset, reversed := range map[int]bool{30: true, -30: false, 20700: false, 20707: true, -20707: false} {
			t.Run(field+"/"+strconv.Itoa(offset), func(t *testing.T) {
				first, second := changeAt(at, 1, 0), changeAt(at.Add(time.Second), 2, 0)
				if field == "At" {
					first.At, first.ProcessStart, second.ProcessStart = at.In(time.FixedZone("s", offset)), at.Add(-time.Hour), at.Add(-time.Hour)
				} else {
					second.At, first.ProcessStart, second.ProcessStart = at, at.In(time.FixedZone("s", offset)), at.Add(time.Second)
				}
				rows := []eventRow{{Record: envelopeRoundTrip(t, first)}, {Record: envelopeRoundTrip(t, second), Seq: 1}}
				slices.SortFunc(rows, func(a, b eventRow) int { return compareKey(nil, a.key(), b.key()) })
				if (rows[0].Record.AccountChange.Order == 2) != reversed {
					t.Fatalf("the fixture is vacuous: first decoded record has Order %d", rows[0].Record.AccountChange.Order)
				}
				agreeWithDayFile(t, []contract.Record{first, second}, dayOf(first.At), rows)
			})
		}
	}
}

func TestEventCursorYearEdgesAgreeUnderALegalDayFile(t *testing.T) {
	at := time.Date(2026, 3, 10, 12, 0, 0, 0, time.Local)
	for name, edge := range map[string]time.Time{
		"year zero and 30 seconds":  time.Date(0, 1, 1, 0, 0, 0, 0, time.FixedZone("a", 30)),
		"year 9999 less 30 seconds": time.Date(9999, 12, 31, 23, 59, 59, 0, time.FixedZone("b", -30)),
	} {
		for _, field := range []string{"At", "ProcessStart"} {
			t.Run(name+"/"+field, func(t *testing.T) {
				r := changeAt(at, 1, 0)
				if field == "At" {
					r.At = edge
				} else {
					r.ProcessStart = edge
				}
				moved := envelopeRoundTrip(t, r)
				if moved.At.Equal(r.At) && moved.ProcessStart.Equal(r.ProcessStart) {
					t.Fatal("the fixture is vacuous: the envelope keeps the instant")
				}
				agreeWithDayFile(t, []contract.Record{r}, "2026-03-10", []eventRow{{Record: moved}})
			})
		}
	}
}

func TestEventCursorSubMinuteOffsetsQueryByTheDecodedInstant(t *testing.T) {
	at := time.Date(2026, 3, 10, 12, 0, 0, 123, time.Local)
	for _, offset := range []int{30, -30, 20707, -20707, 20700, 0} {
		t.Run(strconv.Itoa(offset), func(t *testing.T) {
			r := changeAt(at.In(time.FixedZone("s", offset)), 1, 0)
			decoded := envelopeRoundTrip(t, r).At
			if decoded.Equal(at) != (offset%60 == 0) {
				t.Fatalf("the fixture is vacuous: offset %d decodes %v for %v", offset, decoded, at)
			}
			g := newRig(t, 64)
			g.add(r)
			v := g.snap()
			v.status.Ready = true
			for _, c := range []struct {
				w ledgerapi.Window
				n int
			}{{ledgerapi.Window{From: decoded, Until: decoded.Add(time.Second)}, 1}, {ledgerapi.Window{From: decoded.Add(-time.Second), Until: decoded}, 0}} {
				if got, err := v.readEvents(c.w, ""); err != nil || len(got) != c.n {
					t.Fatalf("window %v: %d records, want %d, %v", c.w, len(got), c.n, err)
				}
			}
			res, err := new(store).compute(ledgerapi.Request{Kind: "events"}, v)
			if err != nil || res.Total != 1 || len(res.Events) != 1 || !res.Events[0].At.Equal(decoded) || !res.Status.Earliest.Equal(decoded) || !res.Window.From.Equal(decoded) {
				t.Fatalf("an unbounded query: %d records, earliest %v, window from %v, want the decoded %v, %v", res.Total, res.Status.Earliest, res.Window.From, decoded, err)
			}
		})
	}
	t.Run("monotonic readings against the wall order", func(t *testing.T) {
		wall := time.Date(2026, 3, 10, 12, 0, 0, 123, time.UTC)
		align := func(n time.Time) time.Time { return n.Add(wall.Sub(n.Round(0))) }
		var a, b time.Time
		for range 1 << 12 {
			a, b = align(time.Now()).Add(time.Nanosecond), align(time.Now())
			if a.Before(b) {
				break
			}
		}
		g := newRig(t, 64)
		g.add(changeAt(a, 1, 0))
		g.add(changeAt(b, 2, 0))
		v := g.snap()
		v.status.Ready = true
		got, err := v.readEvents(ledgerapi.Window{From: wall, Until: wall.Add(2 * time.Nanosecond)}, "")
		if err != nil || len(got) != 2 || got[0].AccountChange.Order != 2 || got[1].AccountChange.Order != 1 || !got[0].At.Equal(wall) || !got[1].At.Equal(wall.Add(time.Nanosecond)) {
			t.Fatalf("a window over both wall instants read %+v, %v", got, err)
		}
		res, err := new(store).compute(ledgerapi.Request{Kind: "events"}, v)
		if err != nil || res.Total != 2 || !res.Status.Earliest.Equal(wall) || !res.Window.From.Equal(wall) || len(res.Events) != 2 || res.Events[0].AccountChange == nil || res.Events[1].AccountChange == nil ||
			res.Events[0].AccountChange.Order != 2 || !res.Events[0].At.Equal(wall) || res.Events[1].AccountChange.Order != 1 || !res.Events[1].At.Equal(wall.Add(time.Nanosecond)) {
			t.Fatalf("an unbounded query: %d records, earliest %v, window from %v, want 2 from %v, %+v, %v", res.Total, res.Status.Earliest, res.Window.From, wall, res.Events, err)
		}
		t.Logf("the monotonic order opposed the wall order: %v", a.Before(b))
	})
}

func liveHeap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestEventCursorLiveHeapStaysBounded(t *testing.T) {
	const blocks, line = 20, 128 << 10
	longAt := func(n int) func(int) int {
		return func(row int) int {
			if row == n {
				return line
			}
			return 20
		}
	}
	for name, c := range map[string]struct {
		pad       func(row int) int
		pastRows  int
		perStream uint64
		payload   uint64
	}{
		"short rows":                  {func(int) int { return 1024 }, 0, 96 << 10, blocks * eventBlockSize * 1024},
		"filtered long first row":     {longAt(0), 0, 96<<10 + 5*line/2, 0},
		"paused after a long mid row": {longAt(256), 256, 96<<10 + 5*line/2, 0},
	} {
		t.Run(name, func(t *testing.T) {
			g := newRig(t, 1024)
			for j := range blocks {
				for i := range eventBlockSize {
					g.seq++
					g.add(changeAt(rigBase.Add(time.Duration(blocks*i+j)*time.Second), g.seq, c.pad(i)))
				}
			}
			if len(g.e.blocks) != blocks || len(g.e.tail) != 0 {
				t.Fatalf("%d blocks and %d tail rows", len(g.e.blocks), len(g.e.tail))
			}
			v := g.snap()
			w := ledgerapi.Window{From: rigBase.Add(blocks * time.Second)}
			pause := func(cursors int) (held, left uint64) {
				base := liveHeap()
				var stops []func()
				for range cursors {
					next, stop := iter.Pull2(v.scanEvents(w, "", math.MaxInt, t.Context().Err))
					for range max(1, c.pastRows*blocks) {
						if _, err, ok := next(); err != nil || !ok {
							t.Fatalf("ok %v, %v", ok, err)
						}
					}
					stops = append(stops, stop)
				}
				held = liveHeap() - base
				for _, stop := range stops {
					stop()
				}
				return held, max(liveHeap(), base) - base
			}
			blocksBefore, rowsBefore := g.e.meter.decodedBlocks.Load(), g.e.meter.decodedRows.Load()
			one, left := pause(1)
			if c.pastRows == 0 && (g.e.meter.decodedBlocks.Load()-blocksBefore != blocks || g.e.meter.decodedRows.Load()-rowsBefore != 2*blocks) {
				t.Fatalf("the paused cursor opened %d blocks and decoded %d rows", g.e.meter.decodedBlocks.Load()-blocksBefore, g.e.meter.decodedRows.Load()-rowsBefore)
			}
			eight, _ := pause(8)
			t.Logf("one paused cursor %d KiB, eight %d KiB, %d KiB after the stops", one>>10, eight>>10, left>>10)
			if one > blocks*c.perStream || eight > 10*one || left*4 > one || (c.payload > 0 && one*8 > c.payload) {
				t.Fatalf("one paused cursor holds %d bytes, eight hold %d, %d remain after the stops", one, eight, left)
			}
		})
	}
}

func TestEventCursorLiveHeapCountsEveryHeadRow(t *testing.T) {
	const heads, line = 30, 128 << 10
	g := newRig(t, 64)
	for j := range heads {
		for i := range 3 {
			g.seq++
			pad := 20
			if i == 1 {
				pad = line
			}
			g.add(changeAt(rigBase.Add(time.Duration(heads*i+j)*time.Second), g.seq, pad))
		}
		g.e.seal()
	}
	if len(g.e.blocks) != heads || len(g.e.tail) != 0 {
		t.Fatalf("%d blocks and %d tail rows", len(g.e.blocks), len(g.e.tail))
	}
	v := g.snap()
	blocksBefore, rowsBefore := g.e.meter.decodedBlocks.Load(), g.e.meter.decodedRows.Load()
	base := liveHeap()
	next, stop := iter.Pull2(v.scanEvents(ledgerapi.Window{From: rigBase.Add(heads * time.Second)}, "", math.MaxInt, t.Context().Err))
	first, err, ok := next()
	if err != nil || !ok {
		t.Fatalf("ok %v, %v", ok, err)
	}
	held := liveHeap() - base
	if g.e.meter.decodedBlocks.Load()-blocksBefore != heads || g.e.meter.decodedRows.Load()-rowsBefore != 2*heads {
		t.Fatalf("the paused cursor opened %d blocks and decoded %d rows", g.e.meter.decodedBlocks.Load()-blocksBefore, g.e.meter.decodedRows.Load()-rowsBefore)
	}
	for j := range heads {
		if j > 0 {
			if first, err, ok = next(); err != nil || !ok {
				t.Fatalf("head %d: ok %v, %v", j, ok, err)
			}
		}
		if first.AccountChange == nil || first.AccountChange.Order != uint64(2+3*j) || len(first.AccountChange.Reason) != line {
			t.Fatalf("head %d payload mismatch: delivered %v", j, first.AccountChange != nil)
		}
	}
	stop()
	left := max(liveHeap(), base) - base
	runtime.KeepAlive(g)
	runtime.KeepAlive(v)
	t.Logf("%d heads on %d KiB rows hold %d KiB (%d KiB each), %d KiB after the stop", heads, line>>10, held>>10, held/heads>>10, left>>10)
	if held < heads*2*line || held > heads*(96<<10+7*line/2) || left*4 > held {
		t.Fatalf("%d heads on %d byte rows hold %d bytes, %d remain after the stop", heads, line, held, left)
	}
}
