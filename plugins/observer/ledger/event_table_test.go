package ledger

import (
	"cmp"
	"errors"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func tableOracle(recs []contract.Record) []*poolProcess {
	byStart := map[int64]*poolProcess{}
	for _, r := range recs {
		ns := callNS(r.ProcessStart)
		p := byStart[ns]
		if p == nil {
			p = &poolProcess{ns: ns}
			byStart[ns] = p
		}
		switch c := r.AccountChange; {
		case r.Process != nil && r.Process.Phase == contract.ProcessStarted:
			p.started = true
		case r.Process != nil && r.Process.Phase == contract.ProcessStopped:
			p.stopped, p.stopAt = true, factsNS(r.At)
		case c != nil:
			p.changes = append(p.changes, poolChange{
				at: factsNS(r.At), until: factsNS(c.Until), order: c.Order, seq: r.Seq, account: r.AccountID, callID: r.CallID,
				transition: c.Transition, reason: c.Reason, cause: c.Cause,
			})
		}
	}
	out := make([]*poolProcess, 0, len(byStart))
	for _, p := range byStart {
		slices.SortStableFunc(p.changes, func(a, b poolChange) int { return cmp.Compare(a.order, b.order) })
		if n := len(p.changes); n > 0 {
			p.lastAt = p.changes[n-1].at
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b *poolProcess) int { return cmp.Compare(a.ns, b.ns) })
	return out
}

func TestEventTablesReadWhatTheCursorReads(t *testing.T) {
	nanos := func(t *testing.T) *rig {
		g := newRig(t, 64)
		n := 3*eventBlockSize + 40
		for i := range n {
			r := changeAt(rigBase.Add(time.Duration(i%5)*time.Second+time.Duration(n-i)*time.Nanosecond), uint64(n-i), 0)
			r.ProcessStart = rigBase.Add(-time.Duration(i%3) * time.Hour)
			g.add(r)
		}
		return g
	}
	starts := func(t *testing.T) *rig {
		g := newRig(t, 64)
		n := 3*eventBlockSize + 40
		for i := range n {
			r := changeAt(tieAt.Add(time.Duration(i%2)*time.Second), uint64(i+1), 0)
			r.ProcessStart = rigBase.Add(-time.Hour - time.Duration(i%3)*time.Nanosecond)
			g.add(r)
		}
		return g
	}
	rigs := map[string]func(*testing.T) *rig{"overlapping": overlapRig, "same instant": tieRig, "nanoseconds": nanos, "start nanoseconds": starts}
	for name, build := range rigs {
		for _, cut := range []string{"none", "floor and days", "floor on a tie"} {
			t.Run(name+"/"+cut, func(t *testing.T) {
				g := build(t)
				v := g.snap()
				rows := eventRowsOf(t, g.e)
				slices.SortFunc(rows, func(a, b eventRow) int { return compareKey(nil, a.key(), b.key()) })
				switch cut {
				case "floor and days":
					g.e.floor, g.e.hasFloor = rows[len(rows)/3].key(), true
					top := int64(0)
					for _, r := range rows {
						top = max(top, r.Offset)
					}
					for day, d := range v.days {
						d.first = top / 2
						v.days[day] = d
					}
				case "floor on a tie":
					at := slices.IndexFunc(rows, func(r eventRow) bool { return r.Record.At.Equal(tieAt) })
					g.e.floor, g.e.hasFloor = rows[max(at, 1)].key(), true
				}
				events, err := g.e.view(v.retained)
				if err != nil {
					t.Fatal(err)
				}
				v.events = events
				recs := eventOracle(t, g, v, ledgerapi.Window{}, "")
				want := tableOracle(recs)
				for _, limit := range []int{math.MaxInt, len(recs)} {
					got, err := poolReadProcesses(t.Context(), &v, limit)
					if err != nil || !reflect.DeepEqual(got, want) {
						t.Fatalf("tables read %d processes, the cursor %d, %v", len(got), len(want), err)
					}
				}
				if _, err := poolReadProcesses(t.Context(), &v, len(recs)-1); !errors.Is(err, errPoolBudget) {
					t.Fatalf("%d records under a budget of %d: %v", len(recs), len(recs)-1, err)
				}
				if len(want) == 0 || len(v.events.blocks) < 2 {
					t.Fatalf("vacuous fixture: %d processes, %d blocks", len(want), len(v.events.blocks))
				}
			})
		}
	}
}
