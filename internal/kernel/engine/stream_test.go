package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type timedStream struct {
	ctx           context.Context
	events        []contract.Event
	delays        []time.Duration
	i             int
	closed        chan struct{}
	once          sync.Once
	ignoreContext bool
}

func timed(ctx context.Context, events []contract.Event, delays ...time.Duration) *timedStream {
	return &timedStream{ctx: ctx, events: events, delays: delays, closed: make(chan struct{})}
}

func (s *timedStream) Next() (contract.Event, error) {
	ctxDone := s.ctx.Done()
	if s.ignoreContext {
		ctxDone = nil
	}
	delay := time.Duration(0)
	if s.i < len(s.delays) {
		delay = s.delays[s.i]
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctxDone:
		return contract.Event{}, fmt.Errorf("timed stream canceled: %w", s.ctx.Err())
	case <-s.closed:
		return contract.Event{}, io.EOF
	case <-timer.C:
	}
	if s.i >= len(s.events) {
		select {
		case <-ctxDone:
			return contract.Event{}, fmt.Errorf("timed stream canceled: %w", s.ctx.Err())
		case <-s.closed:
			return contract.Event{}, io.EOF
		}
	}
	ev := s.events[s.i]
	s.i++
	return ev, nil
}

func (s *timedStream) Close() error               { s.once.Do(func() { close(s.closed) }); return nil }
func (*timedStream) Quota() *contract.QuotaSignal { return nil }

func streamDefaults(f *fx) {
	f.kind.firstTimeout = 4 * time.Minute
	f.kind.gapTimeout = 15 * time.Second
}

func metadata(raw string) contract.Event {
	return contract.Event{Class: contract.EventMetadata, Raw: []byte(raw), Protocol: protoIn}
}

func thought(raw string) contract.Event {
	return contract.Event{Class: contract.EventThinking, Raw: []byte(raw), Protocol: protoIn}
}
func withoutAlive(s string) string { return strings.ReplaceAll(s, "alive\n", "") }

func TestHeldStreamFailoverAndEarlyThinking(t *testing.T) {
	for _, tc := range []struct {
		name  string
		allow bool
		delay time.Duration
	}{
		{"held", false, 0}, {"thinking released", true, 0}, {"kept alive", false, 10 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var attempts attemptLog
				f := newFx(t, accountsFor("a1", "a2"), streamDefaults, func(f *fx) {
					f.ups[0].thinking = func() (bool, error) { return tc.allow, nil }
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						attempts.add(at.Target.AccountID)
						if at.Target.AccountID == "a1" {
							return contract.Reply{Stream: timed(ctx, []contract.Event{metadata("old head"), thought("old thought"), thought("more"), errEv(fail())}, 0, 0, 10*time.Second, tc.delay)}, nil
						}
						return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
					}
				})
				defer f.stop()
				rec := f.serve(true)
				if tc.allow {
					attempts.want(t, "a1")
					if !strings.Contains(rec.Body.String(), "old thought") || len(f.in.streamErrs) != 1 {
						t.Fatalf("body=%q errors=%v", rec.Body.String(), f.in.streamErrs)
					}
				} else {
					attempts.want(t, "a1", "a2")
					if got := withoutAlive(rec.Body.String()); got != "head\nhel\nlo\nusage\nend\n" {
						t.Fatalf("body=%q", got)
					}
				}
				if rec.Code != 200 || f.j.count("ingress.OpenStream") != 1 {
					t.Fatalf("status=%d opens=%d", rec.Code, f.j.count("ingress.OpenStream"))
				}
				if tc.delay > 0 && (f.count(SlotEngine, "", EventKeepalive) != 1 || f.count(SlotEngine, "", EventWatchdog) != 0) {
					t.Fatalf("upstream failure after one keepalive: counts=%v", f.g.Counts())
				}
				if n := f.j.count("up.ReleaseThinking"); n != len(attempts.sent()) {
					t.Fatalf("capability asked %d times", n)
				}
			})
		})
	}
}

func TestHeldFailureBeforeAndAfterKeepalive(t *testing.T) {
	for _, delay := range []time.Duration{5 * time.Second, 20 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, streamDefaults, func(f *fx) {
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						return contract.Reply{Stream: timed(ctx, []contract.Event{metadata("hidden"), errEv(&contract.Failure{Category: contract.RequestRejected, Status: 400})}, 0, delay)}, nil
					}
				})
				defer f.stop()
				rec := f.serve(true)
				if delay < 15*time.Second {
					if rec.Code != 400 || len(f.in.outcomes) != 1 || len(f.in.streamErrs) != 0 {
						t.Fatalf("status=%d whole=%v stream=%v", rec.Code, f.in.outcomes, f.in.streamErrs)
					}
				} else if rec.Code != 200 || f.j.count("ingress.KeepAlive") != 1 || len(f.in.streamErrs) != 1 || len(f.in.events) != 0 {
					t.Fatalf("status=%d journal=%v", rec.Code, f.j.all())
				}
				f.wantOutcome(contract.OutcomeRequestRejected, 400)
			})
		})
	}
}

func TestHeldThinkingLimits(t *testing.T) {
	for _, bySize := range []bool{false, true} {
		t.Run(map[bool]string{false: "duration strictly exceeded", true: "bytes strictly exceeded"}[bySize], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				startOfLimits := time.Now()
				var wantThoughts []string
				f := newFx(t, accountsFor("a1", "a2"), streamDefaults, func(f *fx) {
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						evs := []contract.Event{}
						delays := []time.Duration{}
						if bySize {
							wantThoughts = []string{strings.Repeat("x", 1<<20), "y"}
							evs = append(evs, thought(wantThoughts[0]), thought(wantThoughts[1]))
							delays = append(delays, 0, time.Second)
						} else {
							for i := 0; i <= 25; i++ {
								raw := fmt.Sprintf("thought-%02d", i)
								wantThoughts = append(wantThoughts, raw)
								evs = append(evs, thought(raw))
								if i == 0 {
									delays = append(delays, 0)
								} else {
									delays = append(delays, 10*time.Second)
								}
							}
						}
						evs = append(evs, errEv(fail()))
						delays = append(delays, time.Second)
						return contract.Reply{Stream: timed(ctx, evs, delays...)}, nil
					}
					f.in.eventErr = func(contract.Event) error {
						want := time.Second
						if !bySize {
							want = 250 * time.Second
						}
						if elapsed := time.Since(startOfLimits); elapsed != want {
							t.Errorf("release at %v, want %v", elapsed, want)
						}
						return nil
					}
				})
				defer f.stop()

				f.serve(true)
				if f.j.count("up.Send") != 1 || f.count(SlotEngine, "", EventHoldLimit) != 1 || len(f.in.streamErrs) != 1 {
					t.Fatalf("journal=%v counts=%v", f.j.all(), f.g.Counts())
				}
				if len(f.in.events) != len(wantThoughts) {
					t.Fatalf("forwarded %d events, want %d thoughts", len(f.in.events), len(wantThoughts))
				}
				for i, ev := range f.in.events {
					if ev.Class != contract.EventThinking || string(ev.Raw) != wantThoughts[i] {
						t.Fatalf("thought %d was changed or out of order", i)
					}
				}
			})
		})
	}
}

func TestStreamWatchdogFirstAndMetadataOnly(t *testing.T) {
	for _, metadataOnly := range []bool{false, true} {
		t.Run(map[bool]string{false: "Close unblocks Next", true: "metadata does not refresh"}[metadataOnly], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				var first *timedStream
				f := newFx(t, accountsFor("a1", "a2"), streamDefaults, func(f *fx) {
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						l.add(at.Target.AccountID)
						if at.Target.AccountID == "a2" {
							return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
						}
						time.Sleep(time.Second)
						var evs []contract.Event
						var delays []time.Duration
						if metadataOnly {
							for range 30 {
								evs = append(evs, metadata("hidden"))
								delays = append(delays, 10*time.Second)
							}
							delays[0] = time.Second
						}
						first = timed(ctx, evs, delays...)
						first.ignoreContext = true
						return contract.Reply{Stream: first}, nil
					}
				})
				defer f.stop()
				start := time.Now()
				rec := f.serve(true)
				l.want(t, "a1", "a2")
				if time.Since(start) != 241*time.Second || f.count(SlotEngine, "", EventWatchdog) != 1 {
					t.Fatalf("elapsed=%v counts=%v", time.Since(start), f.g.Counts())
				}
				select {
				case <-first.closed:
				default:
					t.Fatal("watchdog did not close stream")
				}
				if strings.Contains(rec.Body.String(), "hidden") {
					t.Fatal("metadata leaked")
				}
				st, _ := f.brk("a1")
				if st.Consecutive != 1 || st.Failures != 1 {
					t.Fatalf("breaker=%+v", st)
				}
				if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 2 {
					t.Fatalf("cooled account: %v", cands)
				}
			})
		})
	}
}

func TestStreamWatchdogGap(t *testing.T) {
	for _, tc := range []struct {
		name   string
		middle contract.Event
		delay  time.Duration
		fails  bool
	}{
		{"expires", contract.Event{}, 16 * time.Second, true},
		{"fourteen succeeds", contract.Event{}, 14 * time.Second, false},
		{"metadata", metadata("meta"), 16 * time.Second, true},
		{"usage", usageEv(use(2, 2)), 16 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, streamDefaults, func(f *fx) {
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						evs := []contract.Event{content("first")}
						delays := []time.Duration{time.Second}
						if tc.middle.Class != "" {
							evs = append(evs, tc.middle)
							delays = append(delays, 7*time.Second)
							tc.delay -= 7 * time.Second
						}
						evs = append(evs, content("second"), endEv())
						delays = append(delays, tc.delay, 0)
						return contract.Reply{Stream: timed(ctx, evs, delays...)}, nil
					}
				})
				defer f.stop()
				start := time.Now()
				f.serve(true)
				if tc.fails {
					if time.Since(start) != 16*time.Second || len(f.in.streamErrs) != 1 || f.count(SlotEngine, "", EventWatchdog) != 1 {
						t.Fatalf("elapsed=%v journal=%v", time.Since(start), f.j.all())
					}
					st, _ := f.brk("a1")
					if st.Consecutive != 1 {
						t.Fatalf("breaker=%+v", st)
					}
				} else {
					f.wantOutcome(contract.OutcomeSuccess, 200)
				}
			})
		})
	}
}

func TestStreamWatchdogExcludesSlowWrites(t *testing.T) {
	for _, aliveWrite := range []bool{false, true} {
		t.Run(map[bool]string{false: "event backpressure", true: "keepalive holds writer"}[aliveWrite], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, accountsFor("a1", "a2"), streamDefaults, func(f *fx) {
					f.in.eventErr = func(contract.Event) error {
						if !aliveWrite {
							time.Sleep(20 * time.Second)
						}
						return nil
					}
					if aliveWrite {
						f.in.keepalive = func() error { time.Sleep(20 * time.Second); return nil }
					}
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						if aliveWrite {
							return contract.Reply{Stream: timed(ctx, []contract.Event{thought("hidden"), content("body"), endEv()}, 5*time.Second, 31*time.Second, time.Second)}, nil
						}
						return contract.Reply{Stream: timed(ctx, []contract.Event{content("one"), content("two"), endEv()}, time.Second, time.Second, time.Second)}, nil
					}
				})
				defer f.stop()
				f.serve(true)
				if f.count(SlotEngine, "", EventWatchdog) != 0 {
					t.Fatalf("watchdog killed slow downstream: %s", f.logs.String())
				}
				f.wantOutcome(contract.OutcomeSuccess, 200)
			})
		})
	}
}

func TestHeldCompletionIsAttemptFailureAndRunsOnce(t *testing.T) {
	for _, reject := range []bool{false, true} {
		t.Run(map[bool]string{false: "passes", true: "retries"}[reject], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, accountsFor("a1", "a2"), streamDefaults, withCache(nil), func(f *fx) {
					if reject {
						rejectOnce(f)
					}
					f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
						return contract.Reply{Stream: f.stream(metadata("head"), endEv())}, nil
					}
				})
				defer f.stop()
				rec := f.serve(true)
				want := 1
				if reject {
					want = 2
				}

				if f.j.count("kind.Complete") != want || f.j.count("up.Send") != want || rec.Body.String() != "head\nend\n" {
					t.Fatalf("body=%q journal=%v", rec.Body.String(), f.j.all())
				}
				if reject {
					st, _ := f.brk("a1")
					if st.Consecutive != 1 || st.Failures != 1 {
						t.Fatalf("breaker=%+v", st)
					}
					if f.count(SlotEngine, "", EventRetry) != 1 {
						t.Fatal("failure not charged")
					}
				}
				if f.j.count("cache.Store") != 1 {
					t.Fatal("winning answer not cached exactly once")
				}
				f.wantOutcome(contract.OutcomeSuccess, 200)
			})
		})
	}
}

func TestQueuedStreamsKeepaliveFromRequestStart(t *testing.T) {
	for _, hold := range []time.Duration{10 * time.Second, 40 * time.Second} {
		t.Run(hold.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, limitedAccounts(admission.Limits{MaxConcurrency: 1}), streamDefaults, func(f *fx) {
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						if l.add("a1") == 1 {
							evs := []contract.Event{}
							delays := []time.Duration{}
							for elapsed := time.Duration(0); elapsed < hold; elapsed += 5 * time.Second {
								evs = append(evs, content("holder"))
								delays = append(delays, 5*time.Second)
							}
							evs = append(evs, endEv())
							delays = append(delays, 0)
							return contract.Reply{Stream: timed(ctx, evs, delays...)}, nil
						}
						return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
					}
				})
				defer f.stop()
				done := make(chan struct{})
				go func() { defer close(done); f.serve(true) }()
				synctest.Wait()
				rec := f.serve(true)
				<-done
				want := 0
				if hold == 40*time.Second {
					want = 2
				}
				if strings.Count(rec.Body.String(), "alive\n") != want || withoutAlive(rec.Body.String()) != "head\nhel\nlo\nusage\nend\n" {
					t.Fatalf("body=%q", rec.Body.String())
				}
			})
		})
	}
}

func TestRoundWaitStreamKeepalive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, streamDefaults, withPolicy("experiment", executionExperiment()), scripted(&l, func(n int, _ string) error {
			if n == 1 {
				return &contract.Failure{Category: contract.Transient, Pushback: true, SkipAdapter: true, RetryAfter: 20 * time.Second}
			}
			return nil
		}))
		defer f.stop()
		r := f.req(body("m", true))
		r.Header.Set(contract.HeaderPolicy, "experiment")
		rec := f.serveReq(r)
		if !strings.HasPrefix(rec.Body.String(), "alive\nhead\n") || f.count(SlotEngine, "", EventKeepalive) != 1 {
			t.Fatalf("body=%q counts=%v", rec.Body.String(), f.g.Counts())
		}
		f.wantOutcome(contract.OutcomeSuccess, 200)
	})
}

func TestStreamKeepaliveCallerGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f := newFx(t, streamDefaults, func(f *fx) {
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{Stream: timed(ctx, nil)}, nil
			}
		})
		defer f.stop()
		done := make(chan struct{})
		req := f.req(body("m", true)).WithContext(ctx)
		go func() { defer close(done); f.serveReq(req) }()
		time.Sleep(16 * time.Second)
		synctest.Wait()
		cancel()
		<-done
		if f.count(SlotEngine, "", EventKeepalive) != 1 {
			t.Fatal("no keepalive before cancel")
		}
		st, _ := f.brk("a1")
		if st.Consecutive != 0 {
			t.Fatalf("breaker=%+v", st)
		}
		f.wantOutcome(contract.OutcomeCanceled, 499)
	})
}

func TestStreamKeepaliveWriteFailureAndOpeningFailure(t *testing.T) {
	for _, openFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "keepalive write fails", true: "opening fails before head"}[openFailure], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, streamDefaults, func(f *fx) {
					if openFailure {
						f.in.openErr = errors.New("opening failed")
					} else {
						f.in.keepalive = func() error { return errors.New("keepalive write failed") }
					}
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						return contract.Reply{Stream: timed(ctx, []contract.Event{errEv(&contract.Failure{Category: contract.RequestRejected, Status: 400})}, 40*time.Second)}, nil
					}
				})
				defer f.stop()
				f.serve(true)
				if f.j.count("ingress.OpenStream") != 1 {
					t.Fatalf("opening retried: %v", f.j.all())
				}
				if openFailure {
					if len(f.in.outcomes) != 1 {
						t.Fatal("whole outcome missing")
					}
				} else if f.j.count("ingress.KeepAlive") != 1 {
					t.Fatal("failed keepalive retried")
				}
			})
		})
	}
}

func TestStreamKeepaliveStopsBeforeTerminalWrites(t *testing.T) {
	for _, ending := range []string{"end", "failure", "panic"} {
		t.Run(ending, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, streamDefaults, func(f *fx) {
					if ending == "panic" {
						f.logWrap = func(h slog.Handler) slog.Handler { return panicHandler{Handler: h, msg: "ingress write failed"} }
						f.in.eventErr = func(contract.Event) error { return errors.New("event failed") }
					}
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						evs := []contract.Event{content("body"), endEv()}
						if ending == "failure" {
							evs = []contract.Event{errEv(&contract.Failure{Category: contract.RequestRejected, Status: 400})}
						}
						return contract.Reply{Stream: timed(ctx, evs, 20*time.Second)}, nil
					}
				})
				defer f.stop()
				var p any
				func() { defer func() { p = recover() }(); f.serve(true) }()
				if (p != nil) != (ending == "panic") {
					t.Fatalf("panic=%v", p)
				}
				j := f.j.all()
				lastAlive := slices.Index(j, "ingress.KeepAlive")
				closed := slices.Index(j, "ingress.Close")
				if lastAlive < 0 || closed < lastWrite(j) || f.in.closeCount() != 1 {
					t.Fatalf("journal=%v", j)
				}
				for _, terminal := range []string{"write:end", "ingress.Fail"} {
					if i := slices.Index(j, terminal); i >= 0 && i < lastAlive {
						t.Fatalf("keepalive after terminal: %v", j)
					}
				}
			})
		})
	}
}

func TestDirectStreamWatchdogAndKeepalive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, withDirect, streamDefaults, noRetries, func(f *fx) {
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{Stream: timed(ctx, nil)}, nil
			}
		})
		defer f.stop()
		f.serveReq(f.directReq("m", true))
		if f.count(SlotEngine, "", EventWatchdog) != 1 || f.count(SlotEngine, "", EventKeepalive) == 0 {
			t.Fatalf("counts=%v", f.g.Counts())
		}
		if len(f.eng.breakers.Snapshot(time.Now())) != 0 {
			t.Fatal("template entered breaker")
		}
	})
}

func TestWholeCallHasNoStreamingTimers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, streamDefaults, func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				time.Sleep(5 * time.Minute)
				return contract.Reply{Result: defaultResult()}, nil
			}
		})
		defer f.stop()
		f.serve(false)
		if f.count(SlotEngine, "", EventWatchdog) != 0 || f.count(SlotEngine, "", EventKeepalive) != 0 {
			t.Fatal("non-streamed call started timers")
		}
		f.wantOutcome(contract.OutcomeSuccess, 200)
	})
}

func TestThinkingCapabilityPanicHoldsAndDegrades(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a1", "a2"), streamDefaults, byAccount(&l, func(f *fx, _ *contract.Call, acct string) (contract.Reply, error) {
			if acct == "a1" {
				return contract.Reply{Stream: f.stream(thought("hidden"), errEv(fail()))}, nil
			}
			return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
		}), func(f *fx) { f.ups[0].thinking = func() (bool, error) { panic("capability failed") } })
		defer f.stop()
		rec := f.serve(true)
		l.want(t, "a1", "a2")
		if strings.Contains(rec.Body.String(), "hidden") || f.count(hook.SlotUpstream, "up-up", hook.EventPanic) != 2 || f.count(hook.SlotUpstream, "up-up", hook.EventDegraded) != 2 {
			t.Fatalf("body=%q counts=%v", rec.Body.String(), f.g.Counts())
		}
	})
}

func TestKeepalivePanicWorkerIsGuarded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, streamDefaults, func(f *fx) {
			f.logWrap = func(h slog.Handler) slog.Handler { return panicHandler{Handler: h, msg: "stream opened for keepalive"} }
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{Stream: timed(ctx, []contract.Event{content("body"), endEv()}, 20*time.Second)}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		if f.count(SlotEngine, "", EventKeepalivePanic) != 1 {
			t.Fatal("worker panic not counted")
		}
		f.wantOutcome(contract.OutcomeSuccess, 200)
	})
}

func TestKeepaliveFailoverRecordsWinningSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a1", "a2"), streamDefaults, withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}), func(f *fx) {
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				l.add(at.Target.AccountID)
				if at.Target.AccountID == "a1" {
					return contract.Reply{Stream: timed(ctx, []contract.Event{metadata("hidden"), errEv(fail())}, 0, 20*time.Second)}, nil
				}
				return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
			}
		})
		defer f.stop()
		f.serveReq(f.req(sessionBody("m", "session-fixture", 1, false, true)))
		l.want(t, "a1", "a2")
		records := f.sessions()
		if len(records) != 1 || records[0].AccountID != "a2" || f.count(SlotEngine, "", EventAffinityDropped) != 0 {
			t.Fatalf("session records=%+v counts=%v", records, f.g.Counts())
		}
		if f.count(SlotEngine, "", EventKeepalive) != 1 {
			t.Fatal("test did not cross keepalive")
		}
	})
}

func TestHeldCompletionChargesOrdinaryRetryBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, streamDefaults, func(f *fx) {
			f.kind.complete = func(_ context.Context, _ *contract.Call, a contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
				return a, &contract.Failure{Category: contract.Transient}
			}
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{Stream: f.stream(endEv())}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		if f.j.count("up.Send") != 3 || f.j.count("kind.Complete") != 3 || f.j.count("ingress.OpenStream") != 0 {
			t.Fatalf("journal=%v", f.j.all())
		}
		st, _ := f.brk("a1")
		if st.Failures != 3 || st.Consecutive != 3 {
			t.Fatalf("breaker=%+v", st)
		}
		if cands, _ := f.acct.Candidates("m", time.Now(), nil, nil); len(cands) != 1 {
			t.Fatal("completion cooled transient account")
		}
		if o := f.outcomeWritten(); o.Reason != contract.ReasonRetryExhausted {
			t.Fatalf("outcome=%+v", o)
		}
	})
}

func TestWatchdogStopsBeforeHeldCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, streamDefaults, func(f *fx) {
			f.ups[0].send = func(context.Context, *contract.Call, *contract.Attempt) (contract.Reply, error) {
				return contract.Reply{Stream: f.stream(endEv())}, nil
			}
			f.kind.complete = func(_ context.Context, _ *contract.Call, a contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
				time.Sleep(5 * time.Minute)
				return a, nil
			}
		})
		defer f.stop()
		f.serve(true)
		if f.count(SlotEngine, "", EventWatchdog) != 0 || f.j.count("kind.Complete") != 1 {
			t.Fatalf("counts=%v", f.g.Counts())
		}
		f.wantOutcome(contract.OutcomeSuccess, 200)
	})
}

func TestKeepaliveUsesHeldHeaderSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFx(t, accountsFor("a1", "a2"), streamDefaults, func(f *fx) {
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				if at.Target.AccountID == "a1" {
					return contract.Reply{Header: http.Header{"Request-Id": {"first"}}, Stream: timed(ctx, []contract.Event{metadata("hidden"), errEv(fail())}, 0, 20*time.Second)}, nil
				}
				return contract.Reply{Header: http.Header{"Request-Id": {"winner"}}, Stream: f.stream(defaultEvents()...)}, nil
			}
		})
		defer f.stop()
		r := f.serve(true)
		if r.Header().Get("Request-Id") != "first" {
			t.Fatalf("header=%v", r.Header())
		}
		if strings.Contains(r.Body.String(), "hidden") {
			t.Fatal("held event leaked")
		}
	})
}

func TestWatchdogResumesAfterSlowKeepalive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		startOfSlowAlive := time.Now()
		f := newFx(t, accountsFor("a1", "a2"), streamDefaults, func(f *fx) {
			f.in.keepalive = func() error {
				if time.Since(startOfSlowAlive) == 225*time.Second {
					time.Sleep(20 * time.Second)
				}
				return nil
			}
			f.ups[0].send = func(ctx context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
				l.add(at.Target.AccountID)
				if at.Target.AccountID == "a1" {
					time.Sleep(time.Second)
					return contract.Reply{Stream: timed(ctx, nil)}, nil
				}
				return contract.Reply{Stream: f.stream(defaultEvents()...)}, nil
			}
		})
		defer f.stop()
		f.serve(true)
		l.want(t, "a1", "a2")
		if time.Since(startOfSlowAlive) != 261*time.Second || f.count(SlotEngine, "", EventWatchdog) != 1 {
			t.Fatalf("elapsed=%v counts=%v", time.Since(startOfSlowAlive), f.g.Counts())
		}
	})
}

func TestWatchdogPauseAtExhaustionKeepsZeroRemaining(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wd := &streamWatchdog{remaining: 15 * time.Second, since: time.Now(), gap: 15 * time.Second, wake: make(chan struct{}, 1)}
		c := &run{watchdog: wd}
		time.Sleep(15 * time.Second)
		c.writeActivity(true)
		if wd.remaining != 0 {
			t.Fatalf("remaining after 15-second wait=%v, want 0", wd.remaining)
		}
		time.Sleep(20 * time.Second)
		c.writeActivity(false)
		if wd.active != 0 || wd.remaining != 0 || !wd.since.Equal(time.Now()) {
			t.Fatalf("resumed watchdog=%+v", wd)
		}
	})
}

func TestStreamWatchdogDisabledLayersStayDisabled(t *testing.T) {
	for _, tc := range []struct {
		name       string
		first, gap time.Duration
		events     []contract.Event
		delays     []time.Duration
		watchdogs  uint64
	}{
		{"first disabled then gap enabled", 0, 15 * time.Second, []contract.Event{content("one"), content("two"), endEv()}, []time.Duration{5 * time.Minute, 16 * time.Second, 0}, 1},
		{"gap disabled after first", 4 * time.Minute, 0, []contract.Event{content("one"), content("two"), endEv()}, []time.Duration{time.Second, 5 * time.Minute, 0}, 0},
		{"both disabled", 0, 0, []contract.Event{content("one"), endEv()}, []time.Duration{5 * time.Minute, 5 * time.Minute}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, func(f *fx) {
					f.kind.firstTimeout, f.kind.gapTimeout = tc.first, tc.gap
					f.ups[0].send = func(ctx context.Context, _ *contract.Call, _ *contract.Attempt) (contract.Reply, error) {
						return contract.Reply{Stream: timed(ctx, tc.events, tc.delays...)}, nil
					}
				})
				defer f.stop()
				f.serve(true)
				if got := f.count(SlotEngine, "", EventWatchdog); got != tc.watchdogs {
					t.Fatalf("watchdogs=%d, want %d", got, tc.watchdogs)
				}
				if tc.watchdogs == 0 {
					f.wantOutcome(contract.OutcomeSuccess, 200)
				}
			})
		})
	}
}
