package breaker

import (
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const modelDepth = 5

type world struct {
	now   time.Time
	g     gate
	probe *Ticket
	reset bool
}

type worldKey struct {
	state                                         State
	until, cooldownEnd, openedAt, expires, closed int64
	window, phase                                 int64
	streak, fails, a0, f0, a1, f1                 int
	manual, held, early, reset                    bool
}

func (w *world) key() worldKey {
	rel := func(t time.Time) int64 {
		if t.IsZero() {
			return -1 << 40
		}
		return max(-4000, int64(t.Sub(w.now)/time.Second))
	}
	half := int64(halfWindow / time.Second)
	return worldKey{
		state: w.g.state, until: rel(w.g.until), cooldownEnd: rel(w.g.cooldownEnd), openedAt: rel(w.g.openedAt),
		expires: rel(w.g.probeExpires), closed: rel(w.g.closedSince),
		window: max(w.g.winID-w.now.Unix()/half, -3), phase: w.now.Unix() % half,
		streak: min(w.g.streak, 6), fails: min(w.g.fails, 6), a0: w.g.a0, f0: w.g.f0, a1: w.g.a1, f1: w.g.f1,
		manual: w.g.manual, held: w.probe != nil, early: w.probe != nil && w.probe.early, reset: w.reset,
	}
}

func (w *world) enter(tb *Table) string {
	before := w.g
	tk, _, _ := tb.enter("a", gen1, w.now, "h", false)
	due := before.state == Open && !w.now.Before(before.until) || before.state == HalfOpen && !w.now.Before(before.probeExpires)
	switch {
	case before.state == Closed:
		if tk == nil || tk.Probe || w.g != before {
			return "a closed breaker did not let an ordinary attempt in"
		}
	case tk == nil:
		if due || w.g != before {
			return "a probe that was due is refused, or a refusal changed the breaker"
		}
	case !due || !tk.Probe:
		return "an attempt entered beside the probe or before it was due"
	case !w.reset && w.now.Sub(before.openedAt) < exhaustedCooldown:
		return fmt.Sprintf("a probe %v after the opening", w.now.Sub(before.openedAt))
	case tk.early != w.now.Before(before.cooldownEnd):
		return "the probe has the wrong time of release"
	default:
		w.probe = tk
	}
	return ""
}

func (w *world) opened(tb *Table, streak int) string {
	w.reset = false
	g := tb.gates["a"]
	if g.streak != streak || g.manual || !g.openedAt.Equal(w.now) || !g.until.Equal(g.cooldownEnd) || g.until.Sub(w.now) != g.cooldownEff() {
		return fmt.Sprintf("an opening left %+v, want %d reopenings", *g, streak)
	}
	return ""
}

func (w *world) end(o Outcome) func(*Table) string {
	return func(tb *Table) string {
		if w.probe == nil {
			return ""
		}
		before, tk := w.g, w.probe
		w.probe = nil
		tb.write(tk, w.now, ruleOf(o), DefaultThreshold, false)
		switch o {
		case Failure:
			if tk.early {
				return w.opened(tb, before.streak)
			}
			return w.opened(tb, before.streak+1)
		case Success:
			if w.g.state != Closed || w.g.manual || w.g.a0 != 1 || w.g.a1+w.g.f0+w.g.f1 != 0 {
				return "a good probe kept samples or did not close the breaker"
			}
		default:
			if w.g.state != Open || !w.g.until.Equal(w.now) || w.g.epoch != before.epoch || w.g.streak != before.streak || w.g.manual != before.manual {
				return "a probe without a result did not return to the same opening"
			}
		}
		return ""
	}
}

func (w *world) load(outcomes string) func(*Table) string {
	return func(tb *Table) string {
		for _, c := range outcomes {
			if w.g.state != Closed {
				return ""
			}
			tk, _, _ := tb.enter("a", gen1, w.now, "h", false)
			o := Success
			if c == 'F' {
				o = Failure
			}
			streak := w.g.streak
			tb.write(tk, w.now, ruleOf(o), DefaultThreshold, false)
			if w.g.state == Open {
				return w.opened(tb, max(streak, w.g.streak))
			}
		}
		return ""
	}
}

func (w *world) advance(tb *Table) string {
	want := w.g
	if want.state == Open && w.now.Before(want.until) && want.until.Equal(want.cooldownEnd) {
		want.until = want.openedAt.Add(exhaustedCooldown)
	}
	for range 2 {
		if tb.advance(OpenAccount{ID: "a", Generation: gen1}, w.now); w.g != want {
			return fmt.Sprintf("an advance left %+v, want %+v", w.g, want)
		}
	}
	return ""
}

func (w *world) manual(tb *Table) string {
	want := w.g
	if want.state == Open {
		want.streak, want.manual, w.reset = 0, true, true
		if w.now.Before(want.until) {
			want.until = w.now
		}
	}
	for range 2 {
		if did, _, _ := tb.reset("a", gen1, w.now); did != (want.state == Open) || w.g != want {
			return fmt.Sprintf("a reset gave %t and left %+v, want %+v", did, w.g, want)
		}
	}
	return ""
}

func TestEveryReachableStateKeepsTheProbeRules(t *testing.T) {
	type node struct {
		w    world
		prev *node
		step string
	}
	moves := []struct {
		name string
		do   func(w *world) func(*Table) string
	}{
		{"enter", func(w *world) func(*Table) string { return w.enter }},
		{"probe fails", func(w *world) func(*Table) string { return w.end(Failure) }},
		{"probe succeeds", func(w *world) func(*Table) string { return w.end(Success) }},
		{"probe has no result", func(w *world) func(*Table) string { return w.end(NoResult) }},
		{"one failure", func(w *world) func(*Table) string { return w.load("F") }},
		{"five failures", func(w *world) func(*Table) string { return w.load("FFFFF") }},
		{"seven of ten fail", func(w *world) func(*Table) string { return w.load("FSFFSFFSFF") }},
		{"ten successes", func(w *world) func(*Table) string { return w.load("SSSSSSSSSS") }},
		{"advance", func(w *world) func(*Table) string { return w.advance }},
		{"reset", func(w *world) func(*Table) string { return w.manual }},
	}
	tb, err := New(slog.New(slog.DiscardHandler), func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	start := &node{w: world{now: t0, g: *newGate(gen1)}}
	seen := map[worldKey]bool{start.w.key(): true}
	level := []*node{start}
	for range modelDepth {
		var next []*node
		for _, from := range level {
			for _, wait := range []time.Duration{0, 5, 10, 15, 45, 60, 240} {
				for _, move := range moves {
					w := from.w
					w.now = w.now.Add(wait * time.Second)
					tb.gates["a"] = &w.g
					bad := move.do(&w)(tb)
					if before := from.w.g; before.state == Open && w.g.state == Open && before.epoch == w.g.epoch && w.g.until.After(before.until) {
						bad = "the end of an opening moved later"
					}
					if bad != "" {
						trail := fmt.Sprintf("+%ds %s", wait, move.name)
						for n := from; n.prev != nil; n = n.prev {
							trail = n.step + ", " + trail
						}
						t.Fatalf("%s: %s", trail, bad)
					}
					if k := w.key(); !seen[k] {
						seen[k] = true
						next = append(next, &node{w, from, fmt.Sprintf("+%ds %s", wait, move.name)})
					}
				}
			}
		}
		level = next
	}
	if len(seen) < 100_000 {
		t.Fatalf("only %d states reached", len(seen))
	}
	t.Logf("%d states", len(seen))
}

func TestConcurrentCallsShareOneProbe(t *testing.T) {
	tb, err := New(slog.New(slog.NewTextHandler(io.Discard, nil)), func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{"a", "b", "c", "d", "e"}
	var clock, probes, advances, resets atomic.Int64
	var out [5]atomic.Int64
	var wg sync.WaitGroup
	for worker := range 32 {
		wg.Go(func() {
			for i := range 2000 {
				now := t0.Add(time.Duration(clock.Add(3)) * time.Millisecond)
				n := (worker + i) % len(ids)
				if worker == 0 && i%199 == 0 {
					if did, _ := tb.Reset(ids[n], gen1, now); did {
						resets.Add(1)
					}
				}
				shut, until := tb.Look(ids[n], gen1, now)
				if shut && !until.IsZero() && tb.AdvanceProbes([]OpenAccount{{ID: ids[n], Generation: gen1, Until: until}}, now) {
					advances.Add(1)
				}
				tk, _ := tb.Enter(ids[n], gen1, now, fmt.Sprintf("%d/%d", worker, i))
				if tk == nil {
					continue
				}
				if tk.Probe {
					probes.Add(1)
					if held := out[n].Add(1); held != 1 {
						t.Errorf("%s: %d probes at once", ids[n], held)
					}
					tb.mu.Lock()
					g := *tb.gates[ids[n]]
					tb.mu.Unlock()
					if waited := now.Sub(g.openedAt); waited < exhaustedCooldown && !g.manual {
						t.Errorf("%s: a probe %v after the opening", ids[n], waited)
					}
					out[n].Add(-1)
				}
				tb.Write(tk, now, []Outcome{Failure, Failure, NoResult, Failure, Success}[i%5], DefaultThreshold)
			}
		})
	}
	wg.Wait()
	if probes.Load() == 0 || advances.Load() == 0 || resets.Load() == 0 {
		t.Fatalf("%d probes, %d advances, %d resets: the run missed a path", probes.Load(), advances.Load(), resets.Load())
	}
}
