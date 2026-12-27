package logsink

import (
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

func TestDropsBeforeTheCountersAreWiredAreReportedLater(t *testing.T) {
	out := newStalled()
	l, log := debugLog(t, out)
	for i := range queueLines + 20 {
		log.Debug("line", "i", i)
	}
	for range sampleFirst + 5 {
		log.Info("said before the counters are wired")
	}
	seen := counted(l)
	close(out.open)
	l.Close(t.Context(), 5*time.Second)
	if d, s := seen.get(EventDropped), seen.get(EventSampled); d < 19 || s != 5 {
		t.Fatalf("after wiring: %d dropped, %d sampled; want at least 19 and 5", d, s)
	}
}

func TestTheSameMessageAtAnotherLevelIsLimitedApart(t *testing.T) {
	out := newStalled()
	close(out.open)
	l, log := debugLog(t, out)
	seen := counted(l)
	for range sampleFirst {
		log.Info("the same words")
		log.Warn("the same words")
	}
	l.Close(t.Context(), 5*time.Second)
	if n := len(out.lines()); n != 2*sampleFirst || seen.get(EventSampled) != 0 {
		t.Fatalf("%d lines kept, %d sampled; want %d and 0", n, seen.get(EventSampled), 2*sampleFirst)
	}
}

func TestLinesRacingCloseAreWrittenOrCounted(t *testing.T) {
	for range 50 {
		out := newStalled()
		close(out.open)
		l, log := debugLog(t, out)
		seen := counted(l)
		var logged atomic.Uint64
		stop := make(chan struct{})
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
					}
					log.Debug("line")
					logged.Add(1)
				}
			})
		}
		time.Sleep(time.Millisecond)
		l.Close(t.Context(), 5*time.Second)
		close(stop)
		wg.Wait()
		var written uint64
		for _, line := range out.lines() {
			if gjson.Get(line, "msg").Str == "line" {
				written++
			}
		}
		if written+seen.get(EventDropped) != logged.Load() {
			t.Fatalf("logged %d, written %d, dropped %d", logged.Load(), written, seen.get(EventDropped))
		}
	}
}

func TestTheDropNoticeKeepsToTheLogLevel(t *testing.T) {
	out := newStalled()
	l := New(t.Context(), out, &slog.HandlerOptions{Level: slog.LevelError})
	log := slog.New(l.Handler())
	for i := range queueLines + 50 {
		log.Error(fmt.Sprintf("distinct %d", i))
	}
	close(out.open)
	l.Close(t.Context(), 5*time.Second)
	for _, line := range out.lines() {
		if gjson.Get(line, "level").Str != "ERROR" {
			t.Fatalf("-log-level error wrote %s", line)
		}
	}
}
