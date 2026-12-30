package pricing

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type refusing struct{ contract.Meter }

func (refusing) Reserve(context.Context, *contract.Call) error { return errors.New("no") }

func (w *world) held() int {
	p := w.leader()
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.bound)
}

func TestACallKeepsOneTableWhileTablesAreReplaced(t *testing.T) {
	w, src := newWorld(t), newSource(t)
	w.start(memory, src.catalogOnly())
	var costs sync.Map
	drive := func(kind int) error {
		set, release := w.rt.Acquire()
		defer release()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		scope, meters := hook.NewCallScope(ctx, time.Time{}), set.Meter()
		defer scope.End()
		if kind == 4 {
			meters = append(meters[:1:1], hook.Part[contract.Meter]{PluginID: "refusing", Impl: refusing{}})
		}
		call := &contract.Call{ID: w.ids.Next(epoch)}
		s := w.guard.NewMeterSession(scope, meters, call)
		outcome := contract.OutcomeSuccess
		func() {
			defer func() {
				if recover() != nil {
					outcome = contract.OutcomeInternal
				}
			}()
			if kind == 3 {
				s.CacheHit(tokens(5, 5, 0, 0, 0))
				return
			}
			if v := s.Reserve(); v.Kind != hook.VerdictOK || kind == 2 {
				return
			}
			for seq := 1; seq <= 4; seq++ {
				u := million(fmt.Sprint("account-", seq), "gpt-listed")
				s.Record(&contract.Attempt{CallID: call.ID, Seq: seq, Target: contract.Target{AccountID: u.account, Model: u.model}}, u.usage)
				runtime.Gosched()
				if kind == 1 && seq == 2 {
					cancel()
					outcome = contract.OutcomeCanceled
				}
				if kind == 5 && seq == 4 {
					panic("engine")
				}
			}
		}()
		s.End(outcome)
		got, recorded := w.relay.Lookup(call.ID)
		if metered := kind != 2 && kind != 3 && kind != 4; recorded != metered || metered && len(got.Attempts) != 4 {
			return fmt.Errorf("kind %d has the costs %+v", kind, got)
		}
		for _, a := range got.Attempts {
			if first, _ := costs.LoadOrStore(got.PriceVersion, *a.CostMicros); first != *a.CostMicros {
				return fmt.Errorf("kind %d: version %s costs %d and %v", kind, got.PriceVersion, *a.CostMicros, first)
			}
		}
		return nil
	}
	var stop atomic.Bool
	var calls, swaps sync.WaitGroup
	swaps.Go(func() {
		for i := 0; !stop.Load(); i++ {
			c, _ := ParseCatalog([]byte(listing(fmt.Sprint(1 + i%50))))
			w.leader().catalogFeed.publish(&fetched[Catalog]{data: c, at: w.clock.Now().Add(time.Duration(i))})
			runtime.Gosched()
		}
	})
	for worker := range 48 {
		calls.Go(func() {
			for i := range 100 {
				if err := drive((worker + i) % 6); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	calls.Wait()
	stop.Store(true)
	swaps.Wait()
	versions := 0
	costs.Range(func(any, any) bool { versions++; return true })
	if left := w.held(); left != 0 || versions < 3 {
		t.Errorf("%d calls stay bound; %d versions were seen", left, versions)
	}
}

func TestCallsInFlightKeepTheirTableAcrossARefreshAndAReload(t *testing.T) {
	w, src := newWorld(t), newSource(t)
	w.start(memory, src.catalogOnly())
	call := w.begin(nil)
	call.record(million("a", "gpt-listed"))
	src.set(func() { src.bodies["/catalog"] = listing("8") })
	w.pass(25)
	call.record(million("a", "gpt-listed"))
	refreshed := w.call(nil, million("a", "gpt-listed"))
	w.start(memory, offline, `"models": {"gpt-listed": {`+four+`}}`)
	call.record(million("a", "gpt-listed"))
	reloaded := w.call(nil, million("a", "gpt-listed"))
	old := call.end()
	if shown(old) != "4000000/4000000/catalog 4000000/4000000/catalog 4000000/4000000/catalog" || shown(refreshed) != "8000000/8000000/catalog" || shown(reloaded) != "1000000/1000000/model_default" {
		t.Errorf("old %s, refreshed %s, reloaded %s", shown(old), shown(refreshed), shown(reloaded))
	}
	if old.PriceVersion == refreshed.PriceVersion || refreshed.PriceVersion == reloaded.PriceVersion {
		t.Error("different tables have the same version")
	}
}

func TestUsageWithoutABindingGetsNoCost(t *testing.T) {
	w := newWorld(t)
	w.start(memory, offline)
	p, call, u := w.leader(), &contract.Call{ID: "never-reserved"}, million("a", "gpt-listed")
	err := errors.Join(p.Record(t.Context(), call, &contract.Attempt{Seq: 1, Target: contract.Target{Model: u.model}}, u.usage), p.Settle(t.Context(), call, contract.Settlement{}))
	if _, recorded := w.relay.Lookup(call.ID); err != nil || recorded {
		t.Errorf("recorded = %v, %v", recorded, err)
	}
	if total, _ := p.unbound.read(); total != 1 {
		t.Errorf("counted %d times", total)
	}
}
