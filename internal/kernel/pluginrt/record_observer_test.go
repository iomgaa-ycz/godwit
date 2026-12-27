package pluginrt

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func TestRecordObserverRegistration(t *testing.T) {
	for _, mode := range []string{"record", "nil", "observer then record", "record then observer", "twice", "undo"} {
		t.Run(mode, func(t *testing.T) {
			rt := newRT(t, contract.Manifest{ID: "o", Slots: []string{"observer"}, Apply: func(c contract.Ctx) error {
				registry := c.Registry()
				var err error
				switch mode {
				case "nil":
					_, err = registry.RecordObserver("o", nil)
				case "observer then record":
					if _, err = registry.Observer("o", nopObserver{}); err == nil {
						_, err = registry.RecordObserver("o", nopObserver{})
					}
				case "record then observer":
					if _, err = registry.RecordObserver("o", nopObserver{}); err == nil {
						_, err = registry.Observer("o", nopObserver{})
					}
				case "twice":
					if _, err = registry.RecordObserver("o", nopObserver{}); err == nil {
						_, err = registry.RecordObserver("o", nopObserver{})
					}
				case "undo":
					var undo contract.Undo
					undo, err = registry.RecordObserver("o", nopObserver{})
					if err == nil {
						undo()
						_, err = registry.Observer("o", nopObserver{})
					}
				default:
					_, err = registry.RecordObserver("o", nopObserver{})
				}
				return wrap(err)
			}})
			reconcile(t, rt, ent("o", `{}`))
			defer func() {
				if err := rt.Stop(context.Background()); err != nil {
					t.Error(err)
				}
			}()
			set, release := rt.Acquire()
			defer release()
			good := mode == "record" || mode == "undo"
			if (len(set.Observers()) == 1) != good {
				t.Fatalf("mode=%s observers=%d status=%+v", mode, len(set.Observers()), rt.Statuses())
			}
		})
	}
}

func TestNoObserverNotRepeatedByRepublish(t *testing.T) {
	var republish contract.Republisher
	rt, log := newRTLog(t, contract.Manifest{ID: "o", Slots: []string{}, Apply: func(c contract.Ctx) error { var err error; republish, err = c.Republisher(); return wrap(err) }})
	reconcile(t, rt, ent("o", `{}`))
	key := hook.Key{Slot: hook.SlotRuntime, Event: hook.EventNoObserver}
	if rt.guard.Counts()[key] != 1 {
		t.Fatalf("initial warning: %v", rt.guard.Counts())
	}
	if err := republish.Republish(func(contract.Registry) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if rt.guard.Counts()[key] != 1 {
		t.Fatal("unchanged publication warned")
	}
	if err := rt.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rt.guard.Counts()[key] != 1 {
		t.Fatal("stop publication warned")
	}
	if log.String() == "" {
		t.Fatal("missing publication logs")
	}
}

type blockedRecords struct {
	entered chan struct{}
	gate    chan struct{}
}

func (o blockedRecords) ObserveRecord(context.Context, contract.Record) {
	o.entered <- struct{}{}
	<-o.gate
}

func TestSkippedStopIncludesDrainingReplacedObserver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		observer := blockedRecords{entered: make(chan struct{}, 8), gate: make(chan struct{})}
		rt, log := newRTLog(t, contract.Manifest{ID: "o", Slots: []string{"observer"}, Apply: func(c contract.Ctx) error { _, err := c.Registry().RecordObserver(c.ID(), observer); return wrap(err) }})
		defer func() {
			select {
			case <-observer.gate:
			default:
				close(observer.gate)
			}
			if err := rt.Stop(context.Background()); err != nil {
				t.Error(err)
			}
		}()
		reconcile(t, rt, ent("o", `{"revision":1}`))
		set, release := rt.Acquire()
		queue := set.Observers()[0].Impl
		queue.Record(contract.Record{})
		<-observer.entered
		queue.Record(contract.Record{})
		queue.Record(contract.Record{})
		reconcile(t, rt, ent("o", `{"revision":2}`))
		release()
		synctest.Wait()
		rt.stMu.Lock()
		cleaning := len(rt.disposing) > 0
		rt.stMu.Unlock()
		if !cleaning {
			t.Fatal("old instance did not enter cleanup")
		}
		rt.ReportSkippedObserverStop()
		key := hook.Key{Slot: hook.SlotObserver, PluginID: "o", Event: hook.EventRecordStopDropped}
		if rt.guard.Counts()[key] != 2 || !strings.Contains(log.String(), `"pending_records":2`) {
			t.Fatalf("draining queue omitted: counts=%v logs=%s", rt.guard.Counts(), log.String())
		}
		rt.ReportSkippedObserverStop()
		if rt.guard.Counts()[key] != 2 {
			t.Fatal("repeat report counted twice")
		}
		time.Sleep(11 * time.Second)
		close(observer.gate)
		synctest.Wait()
		if err := rt.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
		if rt.guard.Counts()[key] != 2 {
			t.Fatalf("normal stop counted report twice: %v", rt.guard.Counts())
		}
	})
}
