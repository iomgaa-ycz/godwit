package admin

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/admin/store"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var myLiveKeys = strings.Fields(`
	snapshot_at in_flight queued waiting attempting streaming retrying pulse recent flows omitted
	pulse.started pulse.released pulse.switched pulse.ended pulse.recovered pulse.not_recovered
	recent.window_s recent.ended recent.recovered recent.not_recovered
	omitted.flows omitted.calls
	flows.project flows.key_id flows.model flows.queued flows.waiting flows.attempting flows.streaming flows.retrying flows.pulse
	flows.pulse.started flows.pulse.released flows.pulse.switched flows.pulse.ended flows.pulse.recovered flows.pulse.not_recovered
`)

func collectKeys(value any, path string, keys map[string]bool) {
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			collectKeys(item, path, keys)
		}
	case map[string]any:
		for key, item := range value {
			keys[path+key] = true
			collectKeys(item, path+key+".", keys)
		}
	}
}

func TestMyLiveFrameHasExactlyTheListedKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		route := w.route("laptop", "shared", "m", "std-1")
		tail := w.watch("alice", myLiveRoute)
		tail.after(time.Second)
		w.script.put("1", route, retried(2, 1))
		w.script.put("2", route, released)
		w.script.put("3", route, inPhase(ledgerapi.PhaseQueued))
		w.script.put("4", route, inPhase(ledgerapi.PhaseWaiting))
		w.script.put("5", route)
		w.script.end("5", engine.LiveEnds{Ended: 2, Recovered: 1, NotRecovered: 1})
		found := map[string]bool{}
		collectKeys(tail.frame(liveBeat), "", found)
		for _, key := range myLiveKeys {
			if !found[key] {
				t.Errorf("no %s in the frame", key)
			}
			delete(found, key)
		}
		if len(found) != 0 {
			t.Errorf("a member frame has keys beyond the list: %v", found)
		}
	})
}

func (w *liveWorld) aliceWorks() {
	route := w.route("laptop", "shared", "m", "std-1")
	w.script.put("a1", route)
	time.Sleep(700 * time.Millisecond)
	w.script.put("a1", route, released)
	w.script.put("a2", w.route("ci", "", "n", "own-1"), inPhase(ledgerapi.PhaseQueued))
	time.Sleep(1100 * time.Millisecond)
	w.script.end("a1", engine.LiveEnds{Ended: 1})
	time.Sleep(4 * time.Second)
	w.script.end("a2", engine.LiveEnds{Ended: 1, NotRecovered: 1})
	time.Sleep(25 * time.Second)
}

func (w *liveWorld) othersWork(stop <-chan struct{}) {
	routes := []engine.LiveRoute{
		w.route("bob-key", "hidden", "vip-model", "vip-1"), w.route("carol-key", "departed", "m", "std-1"),
		{Project: "shared", KeyID: "static", Model: "m", Account: "std-1"},
		{Model: "m"},
	}
	for i := 0; ; i++ {
		select {
		case <-stop:
			return
		case <-time.After(170 * time.Millisecond):
		}
		for n, route := range routes {
			w.script.put(fmt.Sprint("other-", n, "-", i), route, retried(i%2, 0))
			if i >= 3 {
				w.script.end(fmt.Sprint("other-", n, "-", i-3), engine.LiveEnds{Ended: 1, Recovered: 1})
			}
		}
	}
}

func TestMyLiveStreamIsTheSameWhateverOthersDo(t *testing.T) {
	record := func(crowded bool) (got []liveMessage) {
		synctest.Test(t, func(t *testing.T) {
			w := newLiveWorld(t)
			stop := make(chan struct{})
			w.script.put("a0", w.route("laptop", "shared", "m", "std-1"))
			if crowded {
				w.watch("admin", liveRoute)
				w.watch("admin", myLiveRoute)
				w.watch("bob", myLiveRoute)
				go w.othersWork(stop)
			}
			time.Sleep(12300 * time.Millisecond)
			w.script.end("a0", engine.LiveEnds{Ended: 1, Recovered: 1})
			time.Sleep(200 * time.Millisecond)
			tail := w.watch("alice", myLiveRoute)
			w.aliceWorks()
			got = tail.after(0)
			close(stop)
		})
		return got
	}
	alone, crowded := record(false), record(true)
	if len(alone) < 10 || !slices.Equal(alone, crowded) {
		t.Fatalf("alone   %+v\ncrowded %+v", alone, crowded)
	}
}

func TestABeatReachesOnlyStreamsThatWereThereBefore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _, _ := adminFixture(t, false)
		for _, all := range []bool{true, false} {
			w, err := h.joinStreams(fmt.Sprint(all), all, func() {})
			if err != nil {
				t.Fatal(err)
			}
			h.publishBeat(h.live.round, w.since, 1, nil)
			h.publishBeat(make(chan struct{}), w.since.Add(liveBeat), 1, nil)
			if late := len(w.box); late != 0 || !all && h.live.mine["false"].counting {
				t.Fatalf("all=%v: a stream got the beat of the instant it came, or one of an ended sampling", all)
			}
		}
	})
}

func TestMyLiveStreamCountsFromTheFirstStreamOfTheUser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		route := w.route("laptop", "shared", "m", "std-1")
		w.watch("admin", liveRoute)
		time.Sleep(20*time.Second + liveBeat/5)
		work := func(id string) {
			w.script.put(id, route)
			time.Sleep(liveBeat)
			w.script.end(id, engine.LiveEnds{Ended: 1, Recovered: 1})
		}
		work("before")
		first := w.watch("alice", myLiveRoute)
		got := first.after(liveBeat)
		frame := got[len(got)-1].decode(t)
		wantNumbers(t, frame["recent"], "window_s=0 ended=0 recovered=0 not_recovered=0")
		wantNumbers(t, frame["pulse"], "started=0 released=0 switched=0 ended=0 recovered=0 not_recovered=0")
		if len(frame["flows"].([]any)) != 0 {
			t.Fatalf("a call that ended before the stream shows: %v", frame)
		}
		work("during")
		wantNumbers(t, first.frame(3 * time.Second)["recent"], "window_s=3 ended=1 recovered=1")
		second := w.watch("alice", myLiveRoute)
		wantNumbers(t, second.frame(liveBeat)["recent"], "window_s=4 ended=1")
		first.hangUp()
		wantNumbers(t, second.frame(time.Second)["recent"], "window_s=5 ended=1")
		second.hangUp()
		synctest.Wait()
		wantNumbers(t, w.watch("alice", myLiveRoute).frame(liveBeat)["recent"], "window_s=0 ended=0")
	})
}

func TestMyLiveStreamHoldsOnlyKeysOfTheUser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newLiveWorld(t)
		for i, key := range []string{"laptop", "ci", "old", "bob-key", "carol-key"} {
			w.script.put(fmt.Sprint(i), w.route(key, key, "m", "std-1"))
		}
		w.script.put("static", engine.LiveRoute{Project: "static", KeyID: "static", Model: "m", Account: "std-1"})
		w.script.put("keyless", engine.LiveRoute{Project: "keyless", Model: "m", Account: "std-1"})
		for name, want := range map[string][]string{"alice": {"ci", "laptop", "old"}, "bob": {"bob-key"}, "admin": nil} {
			frame := w.watch(name, myLiveRoute).frame(600 * time.Millisecond)
			var got []string
			for _, flow := range frame["flows"].([]any) {
				got = append(got, flow.(map[string]any)["project"].(string))
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatalf("%s sees %v, want %v", name, got, want)
			}
			wantNumbers(t, frame, fmt.Sprintf("in_flight=%d attempting=%d", len(want), len(want)))
		}
		wantNumbers(t, w.watch("admin", liveRoute).frame(600*time.Millisecond), "in_flight=7")
		wantCode(t, signedIn(t, w.h, "alice").send("GET", liveRoute, ""), 403, "forbidden")
		if _, _, err := w.h.store.CreateKey(userNamed(t, w.h, "admin").ID, "own", store.KeyAccess{}, store.KeyCatalog{}, store.AuditActor{}, w.h.now()); err != nil {
			t.Fatal(err)
		}
		w.script.put("own", w.route("own", "own", "m", "std-1"))
		wantNumbers(t, w.watch("admin", myLiveRoute).frame(600*time.Millisecond), "in_flight=1")
	})
}
