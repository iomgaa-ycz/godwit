package engine

import (
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestEventRawIsNotCopiedOrChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		evs := defaultEvents()
		want := make([]string, len(evs))
		for i, ev := range evs {
			want[i] = string(ev.Raw)
		}
		f := newFx(t, sendStream(nil, evs...))
		f.serve(true)
		f.stop()

		sameBlock := func(who string, got, handed []byte, i int) {
			t.Helper()
			if len(got) != len(handed) || &got[0] != &handed[0] {
				t.Errorf("%s was not given the adapter's own bytes of event %d", who, i)
			}
		}
		f.obs.mu.Lock()
		seen := append([]contract.Event(nil), f.obs.evs...)
		f.obs.mu.Unlock()
		_, _, written, _, _ := f.in.written()
		completed := f.kind.answers[0].Events
		if len(seen) != len(evs) || len(written) != len(evs) || len(completed) != len(evs) {
			t.Fatalf("the observer saw %d events, the ingress %d, Complete %d; the adapter gave %d", len(seen), len(written), len(completed), len(evs))
		}
		for i := range evs {
			sameBlock("the observer", seen[i].Raw, evs[i].Raw, i)
			sameBlock("the ingress", written[i].Raw, evs[i].Raw, i)
			sameBlock("Complete", completed[i].Raw, evs[i].Raw, i)
			if got := string(evs[i].Raw); got != want[i] {
				t.Errorf("event %d's bytes were changed from %q to %q", i, want[i], got)
			}
		}
	})
}
