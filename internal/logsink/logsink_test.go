package logsink

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

type stalled struct {
	open chan struct{}
	mu   sync.Mutex
	buf  bytes.Buffer
}

func newStalled() *stalled { return &stalled{open: make(chan struct{})} }

func (s *stalled) Write(p []byte) (int, error) {
	<-s.open
	s.mu.Lock()
	defer s.mu.Unlock()
	n, _ := s.buf.Write(p)
	return n, nil
}

func (s *stalled) lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Split(strings.TrimSpace(s.buf.String()), "\n")
}

type tally struct {
	mu sync.Mutex
	n  map[string]uint64
}

func (t *tally) add(event string, n uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.n[event] += n
}

func (t *tally) get(event string) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.n[event]
}

func counted(l *Log) *tally {
	t := &tally{n: map[string]uint64{}}
	l.Handler().(*sampler).ReportTo(t.add)
	return t
}

func debugLog(t *testing.T, out *stalled) (*Log, *slog.Logger) {
	l := New(t.Context(), out, &slog.HandlerOptions{Level: slog.LevelDebug})
	return l, slog.New(l.Handler())
}

func TestLoggingDoesNotWaitForAStalledOutput(t *testing.T) {
	out := newStalled()
	l, log := debugLog(t, out)
	seen := counted(l)
	const n = 3 * queueLines
	finished := make(chan struct{})
	go func() {
		for i := range n {
			log.Debug("line", "i", i)
		}
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("logging waited for a stalled output")
	}
	if got := seen.get(EventDropped); got < n-queueLines-1 {
		t.Fatalf("%d lines counted as dropped, want at least %d", got, n-queueLines-1)
	}
	closed := make(chan struct{})
	go func() { l.Close(t.Context(), 50*time.Millisecond); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close waited for a stalled output past its bound")
	}
	close(out.open)
}

func TestLinesArriveInOrderWhenTheOutputKeepsUp(t *testing.T) {
	out := newStalled()
	close(out.open)
	l, log := debugLog(t, out)
	for i := range 2000 {
		log.Debug("line", "i", i)
	}
	l.Close(t.Context(), 5*time.Second)
	lines := out.lines()
	if len(lines) != 2000 {
		t.Fatalf("%d lines written, want 2000", len(lines))
	}
	for i, line := range lines {
		if gjson.Get(line, "i").Int() != int64(i) {
			t.Fatalf("line %d is %s", i, line)
		}
	}
}

func TestDroppedLinesAreCountedAndSaid(t *testing.T) {
	out := newStalled()
	l, log := debugLog(t, out)
	seen := counted(l)
	for i := range queueLines + 500 {
		log.Debug("line", "i", i)
	}
	close(out.open)
	l.Close(t.Context(), 5*time.Second)
	dropped := seen.get(EventDropped)
	if dropped == 0 {
		t.Fatal("no line was counted as dropped")
	}
	var said uint64
	for _, line := range out.lines() {
		if gjson.Get(line, "msg").Str == "log lines were dropped: the log output fell behind the gateway" {
			said = gjson.Get(line, "dropped_so_far").Uint()
		}
	}
	if said != dropped {
		t.Fatalf("the log says %d lines were dropped, the counter says %d", said, dropped)
	}
}

func TestRepeatedMessagesAreSampledAndSummed(t *testing.T) {
	out := newStalled()
	close(out.open)
	l, log := debugLog(t, out)
	seen := counted(l)
	for i := range 25 {
		log.Info("the call does not wait", "i", i)
	}
	for i := range 3 {
		log.Info(fmt.Sprintf("other %d", i))
	}
	for i := range 30 {
		log.Debug("a debug line", "i", i)
	}
	l.Close(t.Context(), 5*time.Second)
	kept, debug, other := 0, 0, 0
	var suppressed int64
	for _, line := range out.lines() {
		switch msg := gjson.Get(line, "msg").Str; {
		case msg == "the call does not wait":
			kept++
		case msg == "a debug line":
			debug++
		case strings.HasPrefix(msg, "other "):
			other++
		case msg == "log lines suppressed: the same message came more often than the log keeps":
			if gjson.Get(line, "message").Str != "the call does not wait" || gjson.Get(line, "level").Str != "INFO" {
				t.Fatalf("summary line %s", line)
			}
			suppressed += gjson.Get(line, "suppressed").Int()
		}
	}
	if kept != sampleFirst || suppressed != 25-sampleFirst || other != 3 || debug != 30 {
		t.Fatalf("kept %d, summed %d suppressed, %d other, %d debug; want %d, %d, 3, 30", kept, suppressed, other, debug, sampleFirst, 25-sampleFirst)
	}
	if got := seen.get(EventSampled); got != 25-sampleFirst {
		t.Fatalf("counter says %d sampled, want %d", got, 25-sampleFirst)
	}
}

func TestANewWindowKeepsLinesAgain(t *testing.T) {
	out := newStalled()
	close(out.open)
	l := New(t.Context(), out, nil)
	h := l.Handler()
	t0 := time.Now()
	for i := range sampleFirst + 2 {
		_ = h.Handle(context.Background(), slog.NewRecord(t0.Add(time.Duration(i)*time.Millisecond), slog.LevelWarn, "breaker opened", 0))
	}
	_ = h.Handle(context.Background(), slog.NewRecord(t0.Add(sampleWindow+time.Second), slog.LevelWarn, "breaker opened", 0))
	l.Close(t.Context(), 5*time.Second)
	var msgs []string
	for _, line := range out.lines() {
		msgs = append(msgs, gjson.Get(line, "msg").Str+"/"+gjson.Get(line, "suppressed").String())
	}
	want := append(append(repeat(sampleFirst, "breaker opened/"), "log lines suppressed: the same message came more often than the log keeps/2"), "breaker opened/")
	if strings.Join(msgs, "|") != strings.Join(want, "|") {
		t.Fatalf("lines\n%s\nwant\n%s", strings.Join(msgs, "\n"), strings.Join(want, "\n"))
	}
}

func repeat(n int, s string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = s
	}
	return out
}

func TestWritesAfterCloseGoStraightOut(t *testing.T) {
	out := newStalled()
	close(out.open)
	l, log := debugLog(t, out)
	l.Close(t.Context(), time.Second)
	log.Warn("after close")
	if lines := out.lines(); len(lines) != 1 || gjson.Get(lines[0], "msg").Str != "after close" {
		t.Fatalf("lines after close: %q", lines)
	}
}
