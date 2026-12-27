package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func (f *fx) serveIn(session string, turn int, within, stream bool) *httptest.ResponseRecorder {
	return f.serveReq(f.req(sessionBody("m", session, turn, within, stream)))
}

func (f *fx) seed(id string, read, wrote int64, age time.Duration) {
	f.t.Helper()
	now := time.Now()
	f.acct.PutAffinity(contract.AffinityRecord{
		Session: sessionKey("m", "S"), AccountID: id, Model: "m", Turn: 1, CacheRead: read, CacheWrite: wrote, At: now.Add(-age),
	}, now)
}

func (f *fx) useQuota(id string, used float64) {
	f.t.Helper()
	now := time.Now()
	sig := contract.QuotaSignal{
		Windows:    []contract.QuotaWindow{{Name: "5h", Used: used, Resets: now.Add(time.Hour), Span: 5 * time.Hour}},
		ObservedAt: now, Complete: true,
	}
	if err := f.acct.Quota(id, 1, sig); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fx) stickReasons() []string {
	var out []string
	for _, m := range f.logged("DEBUG") {
		msg, _ := m["msg"].(string)
		if why, ok := m["reason"].(string); ok && strings.HasPrefix(msg, "the session is") {
			out = append(out, why)
		}
	}
	return out
}

func (f *fx) sessions() []contract.AffinityRecord { return f.eng.AccountState(time.Now()).Affinities }

func sameRecord(a, b contract.AffinityRecord) bool {
	at, bt := a.At, b.At
	a.At, b.At = time.Time{}, time.Time{}
	return a == b && at.Equal(bt)
}

func byAccount(l *attemptLog, fn func(f *fx, call *contract.Call, acct string) (contract.Reply, error)) func(*fx) {
	return func(f *fx) {
		f.ups[0].send = func(_ context.Context, call *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			l.add(try.Target.AccountID)
			return fn(f, call, try.Target.AccountID)
		}
	}
}

func answeringWith(l *attemptLog, u contract.Usage) func(*fx) {
	return func(f *fx) {
		f.kind.measures = cacheMeasures
		byAccount(l, func(f *fx, call *contract.Call, _ string) (contract.Reply, error) {
			if call.Stream {
				return contract.Reply{Stream: f.stream(content("hel"), usageEv(u), endEv())}, nil
			}
			return contract.Reply{Result: &contract.Result{Raw: []byte("hello"), Protocol: protoIn, Payload: "hello", Usage: u}}, nil
		})(f)
	}
}

func TestSessionGoesBackToTheAccountThatAnsweredIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var second atomic.Bool
		f := newFx(t, accountsFor("a", "b"), scripted(&l, func(int, string) error { return nil }),
			withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1", Affinity: AffinitySession}}),
			func(f *fx) {
				f.strategyOf("s1").order = func(c []contract.Candidate) ([]int, error) {
					if second.Load() {
						return []int{0, 1}, nil
					}
					return reversed(c)
				}
			})
		defer f.stop()
		const named = "conv-7f3a9c"
		f.serveIn(named, 1, false, false)
		second.Store(true)
		f.serveIn(named, 2, false, false)
		f.serveIn("T", 1, false, false)
		l.want(t, "b", "b", "a")
		if strings.Contains(f.logs.String(), "7f3a9c") {
			t.Errorf("the session identifier is in the log:\n%s", f.logs.String())
		}
		if got, want := f.stickReasons(), []string{"no_record", "session", "no_record"}; !slices.Equal(got, want) {
			t.Errorf("reasons %v, want %v", got, want)
		}
		if n := f.count(SlotEngine, "", EventAffinityKept); n != 1 {
			t.Errorf("%s counted %d times, want 1", EventAffinityKept, n)
		}
		if n := f.count(SlotEngine, "", EventAffinityRecorded); n != 3 {
			t.Errorf("%s counted %d times, want 3, one for each success", EventAffinityRecorded, n)
		}
	})
}

type stickCase struct {
	name        string
	pol         ModelPolicy
	none        bool
	within      bool
	read, wrote int64
	age         time.Duration
	bFirst      bool
	world       func(f *fx)
	want        string
	why         string
}

func cooledB(f *fx) { f.coolModelOn("b", "m", time.Hour) }
func shutB(f *fx)   { f.openBreaker("b") }
func usedB(u float64) func(*fx) {
	return func(f *fx) { f.useQuota("b", u) }
}

func removedB(f *fx) {
	f.t.Helper()
	if err := f.eng.Reload(context.Background(), RemoveAccount("b")); err != nil {
		f.t.Fatal(err)
	}
}

func TestSessionStickJudgement(t *testing.T) {
	auto := ModelPolicy{Strategy: "s1"}
	session := ModelPolicy{Strategy: "s1", Affinity: AffinitySession}
	for _, tc := range []stickCase{
		{name: "off", pol: ModelPolicy{Strategy: "s1", Affinity: AffinityOff}, within: true, read: 2000, want: "a", why: "off"},

		{name: "no record", pol: session, none: true, want: "a", why: "no_record"},
		{name: "a record over 24 hours old is none", pol: session, read: 2000, age: 25 * time.Hour, want: "a", why: "no_record"},

		{name: "the account is cooling", pol: session, read: 2000, world: cooledB, want: "a", why: "unavailable"},
		{name: "its breaker is open", pol: session, read: 2000, world: shutB, want: "a", why: "unavailable"},
		{name: "the account was removed", pol: session, read: 2000, world: removedB, want: "a", why: "unavailable"},

		{name: "used 99 under a strategy", pol: session, read: 2000, world: usedB(99), want: "a", why: "spent"},
		{name: "used 98 is spent", pol: session, read: 2000, world: usedB(98), want: "a", why: "spent"},
		{name: "used 97.5 is not", pol: session, read: 2000, world: usedB(97.5), want: "b", why: "session"},
		{name: "used 99 under ordered is kept", pol: ModelPolicy{Strategy: "ordered", Affinity: AffinitySession}, read: 2000, world: usedB(99), want: "b", why: "session"},
		{name: "used 100 under ordered is spent", pol: ModelPolicy{Strategy: "ordered", Affinity: AffinitySession}, read: 2000, world: usedB(100), want: "a", why: "spent"},
		{name: "used 99 under no strategy is kept", pol: ModelPolicy{Affinity: AffinitySession}, read: 2000, world: usedB(99), want: "b", why: "session"},
		{name: "used 100 under no strategy is spent", pol: ModelPolicy{Affinity: AffinitySession}, read: 2000, world: usedB(100), want: "a", why: "spent"},
		{name: "used 99 but first", pol: session, read: 2000, bFirst: true, world: usedB(99), want: "b", why: "session"},

		{name: "session mode across turns, with no cache and long ago", pol: session, age: 23 * time.Hour, want: "b", why: "session"},

		{name: "auto within a turn, with no cache", pol: auto, within: true, want: "b", why: "turn"},
		{name: "turn mode within a turn", pol: ModelPolicy{Strategy: "s1", Affinity: AffinityTurn}, within: true, want: "b", why: "turn"},

		{name: "turn mode in a new turn", pol: ModelPolicy{Strategy: "s1", Affinity: AffinityTurn}, read: 2000, want: "a", why: "new_turn"},

		{name: "1000 tokens of cache", pol: auto, read: 600, wrote: 400, want: "a", why: "no_cache"},
		{name: "1024 tokens of cache", pol: auto, read: 1000, wrote: 24, want: "b", why: "cache"},

		{name: "six minutes ago", pol: auto, read: 2000, age: 6 * time.Minute, want: "a", why: "cold"},
		{name: "five minutes ago", pol: auto, read: 2000, age: 5 * time.Minute, want: "b", why: "cache"},

		{name: "four minutes ago with 2000 of cache", pol: auto, read: 2000, age: 4 * time.Minute, want: "b", why: "cache"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				ids := []string{"a", "b"}
				if tc.bFirst {
					ids = []string{"b", "a"}
				}
				f := newFx(t, accountsFor(ids...), scripted(&l, func(int, string) error { return nil }),
					withStrategies("s1", "ordered"), withModels(map[string]ModelPolicy{"m": tc.pol}))
				defer f.stop()
				if !tc.none {
					f.seed("b", tc.read, tc.wrote, tc.age)
				}
				if tc.world != nil {
					tc.world(f)
				}
				if rec := f.serveIn("S", 2, tc.within, false); rec.Code != http.StatusOK {
					t.Fatalf("status %d, want 200", rec.Code)
				}
				l.want(t, tc.want)
				if got := f.stickReasons(); !slices.Equal(got, []string{tc.why}) {
					t.Errorf("reasons %v, want [%s]", got, tc.why)
				}
				wantKept := uint64(0)
				if slices.Contains([]string{"session", "turn", "cache"}, tc.why) {
					wantKept = 1
				}
				if n := f.count(SlotEngine, "", EventAffinityKept); n != wantKept {
					t.Errorf("%s counted %d times, want %d", EventAffinityKept, n, wantKept)
				}
				if n := f.count(SlotEngine, "", EventAffinitySkipped); n != 1-wantKept {
					t.Errorf("%s counted %d times, want %d", EventAffinitySkipped, n, 1-wantKept)
				}
			})
		})
	}
}

func TestSessionGoesOverThePriorityBuckets(t *testing.T) {
	for _, tc := range []struct {
		name      string
		used      float64
		want, why string
	}{
		{name: "b is kept in front of a", used: 50, want: "b", why: "session"},
		{name: "b is nearly used up and falls behind a", used: 99, want: "a", why: "spent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, accountsAt([]string{"a", "b"}, []int{2, 1}), scripted(&l, func(int, string) error { return nil }),
					withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1", Affinity: AffinitySession}}))
				defer f.stop()
				f.seed("b", 2000, 0, time.Minute)
				f.useQuota("b", tc.used)
				f.serveIn("S", 2, false, false)
				l.want(t, tc.want)
				if got := f.stickReasons(); !slices.Equal(got, []string{tc.why}) {
					t.Errorf("reasons %v, want [%s]", got, tc.why)
				}
			})
		})
	}
}

func TestSessionAccountFailedTwiceIsDemoted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a", "b"), func(f *fx) { f.kind.retries = 5 },
			scripted(&l, func(n int, _ string) error {
				if n <= 3 {
					return fail()
				}
				return nil
			}), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}))
		defer f.stop()
		f.seed("b", 2000, 0, time.Minute)
		f.coolModelOn("a", "m", time.Second)
		if rec := f.serveIn("S", 2, false, false); rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", rec.Code)
		}
		l.want(t, "b", "b", "a", "a")
	})
}

func failing(*fx, *contract.Call, string) (contract.Reply, error) {
	return contract.Reply{}, fail()
}

func breaksOff(f *fx) (contract.Reply, error) {
	return contract.Reply{Stream: f.stream(content("a"), errEv(&contract.Failure{Category: contract.Transient, Status: http.StatusBadGateway}))}, nil
}

func TestSessionForgottenWhenTheReplyBreaksOff(t *testing.T) {
	type outcome struct {
		asked  []string
		record string
		at     time.Time
		drops  uint64
	}
	run := func(t *testing.T, stream bool, mods func(l *attemptLog) func(*fx), second bool) outcome {
		var out outcome
		synctest.Test(t, func(t *testing.T) {
			var l attemptLog
			f := newFx(t, accountsFor("a", "b"), mods(&l), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}))
			defer f.stop()
			f.seed("b", 2000, 0, time.Minute)
			out.at = time.Now().Add(-time.Minute)
			f.serveIn("S", 2, false, stream)
			if second {
				f.serveIn("S", 3, false, false)
			}
			out.asked = l.sent()
			if rs := f.sessions(); len(rs) == 1 {
				out.record = rs[0].AccountID
				out.at = rs[0].At
			}
			out.drops = f.count(SlotEngine, "", EventAffinityDropped)
		})
		return out
	}
	t.Run("it breaks off after content", func(t *testing.T) {
		got := run(t, true, func(l *attemptLog) func(*fx) {
			return byAccount(l, func(f *fx, _ *contract.Call, acct string) (contract.Reply, error) {
				if acct == "b" {
					return breaksOff(f)
				}
				return contract.Reply{Result: defaultResult()}, nil
			})
		}, true)

		if !slices.Equal(got.asked, []string{"b", "a"}) || got.drops != 1 || got.record != "a" {
			t.Errorf("asked %v, dropped %d, record of %q; want b then a, 1, a", got.asked, got.drops, got.record)
		}
	})
	t.Run("the record is gone and nothing writes another", func(t *testing.T) {
		got := run(t, true, func(l *attemptLog) func(*fx) {
			return byAccount(l, func(f *fx, _ *contract.Call, _ string) (contract.Reply, error) { return breaksOff(f) })
		}, false)
		if !slices.Equal(got.asked, []string{"b"}) || got.drops != 1 || got.record != "" {
			t.Errorf("asked %v, dropped %d, record of %q; want b alone, 1, none", got.asked, got.drops, got.record)
		}
	})
	t.Run("it fails before anything went out and another account answers", func(t *testing.T) {
		got := run(t, false, func(l *attemptLog) func(*fx) {
			return byAccount(l, func(f *fx, c *contract.Call, acct string) (contract.Reply, error) {
				if acct == "b" {
					return failing(f, c, acct)
				}
				return contract.Reply{Result: defaultResult()}, nil
			})
		}, false)
		if !slices.Equal(got.asked, []string{"b", "a"}) || got.drops != 0 || got.record != "a" {
			t.Errorf("asked %v, dropped %d, record of %q; want b then a, 0, a", got.asked, got.drops, got.record)
		}
	})
	t.Run("it fails before anything went out throughout", func(t *testing.T) {
		got := run(t, false, func(l *attemptLog) func(*fx) { return byAccount(l, failing) }, false)
		if got.drops != 0 || got.record != "b" || !got.at.Equal(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).Add(-time.Minute)) {
			t.Errorf("dropped %d, record of %q at %v; want 0, b, unchanged", got.drops, got.record, got.at)
		}
	})
	t.Run("the record names another account by then", func(t *testing.T) {
		got := run(t, true, func(l *attemptLog) func(*fx) {
			return func(f *fx) {
				byAccount(l, func(f *fx, _ *contract.Call, _ string) (contract.Reply, error) {
					now := time.Now()
					f.acct.PutAffinity(contract.AffinityRecord{Session: sessionKey("m", "S"), AccountID: "a", Model: "m", At: now}, now)
					return breaksOff(f)
				})(f)
			}
		}, false)
		if got.drops != 0 || got.record != "a" {
			t.Errorf("dropped %d, record of %q; want 0, a: the record of another account stays", got.drops, got.record)
		}
	})
}

func TestSessionRecordsTheCacheNumbers(t *testing.T) {
	m := contract.SourceMeasured
	for _, tc := range []struct {
		name             string
		usage            contract.Usage
		extra            []contract.Measure
		read, wrote      int64
		keptOnNextTurn   bool
		wantReasonOfNext string
	}{
		{name: "neither: the input is written", usage: useCache(3000, 0, 0), read: 0, wrote: 3000, keptOnNextTurn: true, wantReasonOfNext: "cache"},
		{name: "read and written", usage: useCache(3000, 500, 700), read: 500, wrote: 700, keptOnNextTurn: true, wantReasonOfNext: "cache"},
		{name: "read alone", usage: useCache(3000, 400, 0), read: 400, wrote: 0, wantReasonOfNext: "no_cache"},
		{name: "written alone", usage: useCache(3000, 0, 700), read: 0, wrote: 700, wantReasonOfNext: "no_cache"},
		{
			name: "two measures of one role", extra: []contract.Measure{{Name: "cr2", Unit: contract.UnitToken, Role: contract.RoleCacheRead}},
			usage: contract.Usage{"in": {Value: 10, Source: m}, "out": {Value: 1, Source: m}, "cr": {Value: 300, Source: m}, "cr2": {Value: 200, Source: m}},
			read:  500, wrote: 0, wantReasonOfNext: "no_cache",
		},
		{
			name:  "a measure with no role",
			usage: contract.Usage{"out": {Value: 9000, Source: m}},
			read:  0, wrote: 0, wantReasonOfNext: "no_cache",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				var second atomic.Bool
				f := newFx(t, accountsFor("a", "b"), answeringWith(&l, tc.usage), withStrategies("s1"),
					withModels(map[string]ModelPolicy{"m": {Strategy: "s1"}}),
					func(f *fx) {
						f.kind.measures = append(slices.Clone(cacheMeasures), tc.extra...)
						f.strategyOf("s1").order = func(c []contract.Candidate) ([]int, error) {
							if second.Load() {
								return []int{0, 1}, nil
							}
							return reversed(c)
						}
					})
				defer f.stop()
				answeredAt := time.Now()
				f.serveIn("S", 3, false, false)
				want := contract.AffinityRecord{Session: sessionKey("m", "S"), AccountID: "b", Model: "m", Turn: 3, CacheRead: tc.read, CacheWrite: tc.wrote, At: answeredAt}
				if got := f.sessions(); len(got) != 1 || !sameRecord(got[0], want) {
					t.Fatalf("records %+v, want [%+v]", got, want)
				}
				second.Store(true)
				f.serveIn("S", 4, false, false)
				wantNext := "a"
				if tc.keptOnNextTurn {
					wantNext = "b"
				}
				if got := l.sent(); !slices.Equal(got, []string{"b", wantNext}) {
					t.Errorf("asked %v, want [b %s]", got, wantNext)
				}
				if got := f.stickReasons(); !slices.Equal(got, []string{"no_record", tc.wantReasonOfNext}) {
					t.Errorf("reasons %v, want [no_record %s]", got, tc.wantReasonOfNext)
				}
			})
		})
	}
}

func TestSessionSurvivesARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st1 := &fakeStore{}
		var l1 attemptLog
		f1 := newFx(t, accountsFor("a", "b"), withStores("s", map[string]*fakeStore{"s": st1}),
			scripted(&l1, func(int, string) error { return nil }),
			withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1", Affinity: AffinitySession}}),
			func(f *fx) { f.strategyOf("s1").order = reversed })
		f1.startSaver()
		f1.serveIn("S", 1, false, false)
		l1.want(t, "b")
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if st1.saveCount() == 0 {
			t.Fatal("the answered session was not saved")
		}
		st1.mu.Lock()
		saved := st1.saves[len(st1.saves)-1]
		st1.mu.Unlock()
		if len(saved.Affinities) != 1 || saved.Affinities[0].Session != sessionKey("m", "S") || saved.Affinities[0].AccountID != "b" {
			t.Fatalf("saved records %+v, want the one of m|S on b", saved.Affinities)
		}
		saved.Affinities = append(saved.Affinities, contract.AffinityRecord{
			Session: sessionKey("m", "old"), AccountID: "a", Model: "m", At: time.Now().Add(-25 * time.Hour),
		})

		var l2 attemptLog
		st2 := &fakeStore{state: saved}
		f2 := newFx(t, accountsFor("a", "b"), withStores("s", map[string]*fakeStore{"s": st2}),
			scripted(&l2, func(int, string) error { return nil }),
			withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}))
		defer f2.stop()
		if got := f2.sessions(); len(got) != 1 || got[0].Session != sessionKey("m", "S") {
			t.Fatalf("records read back %+v, want the one of m|S alone", got)
		}
		f2.serveIn("S", 2, false, false)
		f2.serveIn("old", 2, false, false)
		l2.want(t, "b", "a")
	})
}

func TestSessionIdentifierTooLong(t *testing.T) {
	for _, tc := range []struct {
		name  string
		bytes int
		want  string
	}{
		{"300 bytes", 300, "a"},
		{"257 bytes", 257, "a"},
		{"256 bytes", 256, "b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, accountsFor("a", "b"), scripted(&l, func(int, string) error { return nil }),
					withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}))
				defer f.stop()
				session := strings.Repeat("x", tc.bytes)
				now := time.Now()
				f.acct.PutAffinity(contract.AffinityRecord{Session: sessionKey("m", session), AccountID: "b", Model: "m", CacheRead: 2000, At: now}, now)
				f.serveIn(session, 2, false, false)
				l.want(t, tc.want)
				long := tc.bytes > 256
				if n := f.count(SlotEngine, "", EventSessionTooLong); long != (n == 1) {
					t.Errorf("%s counted %d times; the identifier is too long: %v", EventSessionTooLong, n, long)
				}
				if long {
					var warned bool
					for _, m := range f.logged("WARN") {
						warned = warned || m["bytes"] == float64(tc.bytes)
					}
					if !warned {
						t.Errorf("no warning with the length:\n%s", f.logs.String())
					}
					if strings.Contains(f.logs.String(), session[:20]) {
						t.Error("the session identifier itself is in the log")
					}
					if n := f.count(SlotEngine, "", EventAffinityRecorded); n != 0 {
						t.Errorf("%d records written, want none: no session is kept", n)
					}
				}
			})
		})
	}
}

func TestSessionDecidedByTheEnginesOwnCopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a", "b"), scripted(&l, func(int, string) error { return nil }),
			func(f *fx) {
				f.kind.onEstimate = func(call *contract.Call) {
					call.Session, call.WithinTurn, call.Turn, call.Model = "written", false, 9, "written"
				}
			})
		defer f.stop()
		f.seed("b", 0, 0, time.Hour)
		f.serveIn("S", 2, true, false)
		l.want(t, "b")
		if got := f.stickReasons(); !slices.Equal(got, []string{"turn"}) {
			t.Errorf("reasons %v, want [turn]", got)
		}
		if got := f.sessions(); len(got) != 1 || got[0].Session != sessionKey("m", "S") || got[0].Turn != 2 || got[0].Model != "m" {
			t.Errorf("records %+v, want the one of m|S, turn 2, model m", got)
		}
	})
}

func TestDirectKeyCallKeepsNoSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, withDirect, byAccount(&l, func(f *fx, call *contract.Call, _ string) (contract.Reply, error) {
			if call.Stream {
				return breaksOff(f)
			}
			return contract.Reply{Result: defaultResult()}, nil
		}), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}))
		defer f.stop()
		direct := func(stream bool) {
			r := f.req(sessionBody("m", "S", 2, true, stream))
			r.Header.Set(headerUpstreamKey, upKey)
			f.serveReq(r)
		}
		f.seed("a1", 2000, 0, time.Minute)
		before := f.sessions()
		direct(false)
		l.want(t, "t1")
		if got := f.sessions(); len(got) != 1 || !sameRecord(got[0], before[0]) {
			t.Errorf("records %+v after a success, want %+v unchanged", got, before)
		}
		f.seed("t1", 2000, 0, time.Minute)
		direct(true)
		if got := f.sessions(); len(got) != 1 || got[0].AccountID != "t1" {
			t.Errorf("records %+v after a stream that broke off, want the record of t1 kept", got)
		}
		for _, ev := range []string{EventAffinityKept, EventAffinitySkipped, EventAffinityRecorded, EventAffinityDropped} {
			if n := f.count(SlotEngine, "", ev); n != 0 {
				t.Errorf("%s counted %d times, want none for a call with its own key", ev, n)
			}
		}
	})
}

func TestStrategyCannotChangeTheQuotaOfTheSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a", "b"), scripted(&l, func(int, string) error { return nil }),
			withStrategies("s1"), withModels(map[string]ModelPolicy{"m": {Strategy: "s1", Affinity: AffinitySession}}),
			func(f *fx) {
				f.strategyOf("s1").order = func(cands []contract.Candidate) ([]int, error) {
					for _, c := range cands {
						for i := range c.Quota {
							c.Quota[i].Used = 0
						}
					}
					return []int{0, 1}, nil
				}
			})
		defer f.stop()
		f.seed("b", 2000, 0, time.Minute)
		f.useQuota("b", 99)
		f.serveIn("S", 2, false, false)
		l.want(t, "a")
		if got := f.stickReasons(); !slices.Equal(got, []string{"spent"}) {
			t.Errorf("reasons %v, want [spent]", got)
		}
	})
}

func rejectOnce(f *fx) {
	n := 0
	f.kind.complete = func(_ context.Context, _ *contract.Call, ans contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
		n++
		if n == 1 {
			return ans, &contract.Failure{Category: contract.Transient, Message: "empty_completion"}
		}
		return ans, nil
	}
}

func TestSessionRetryAfterARejectedAnswerGoesBySelection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		var second atomic.Bool
		f := newFx(t, accountsFor("a", "b"), answeringWith(&l, useCache(3000, 0, 0)), withStrategies("s1"),
			withModels(map[string]ModelPolicy{"m": {Strategy: "s1"}}), rejectOnce,
			func(f *fx) {
				f.strategyOf("s1").order = func(c []contract.Candidate) ([]int, error) {
					if second.Load() {
						return []int{0, 1}, nil
					}
					return reversed(c)
				}
			})
		defer f.stop()
		first := f.serveIn("S", 1, false, false)
		if got := f.sessions(); len(got) != 0 {
			t.Errorf("records %+v after an answer the kind rejected, want none", got)
		}
		second.Store(true)
		time.Sleep(3 * time.Second)
		retry := f.serveIn("S", 1, false, false)
		if first.Code != http.StatusServiceUnavailable || retry.Code != http.StatusOK {
			t.Errorf("statuses %d and %d, want 503 and 200", first.Code, retry.Code)
		}
		l.want(t, "b", "a")
		if got := f.stickReasons(); !slices.Equal(got, []string{"no_record", "no_record"}) {
			t.Errorf("reasons %v, want [no_record no_record]", got)
		}
	})
}

func TestSessionRejectedAnswerKeepsOrForgets(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream bool
		seeded bool
		want   string
		drops  uint64
	}{
		{name: "a whole answer", want: ""},
		{name: "a whole answer, the session kept on b before", seeded: true, want: "b"},
		{name: "a stream, part of it written", stream: true, want: ""},
		{name: "a stream, part of it written, the session kept on b before", stream: true, seeded: true, want: "", drops: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, accountsFor("a", "b"), answeringWith(&l, useCache(3000, 0, 0)), rejectOnce,
					withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}))
				defer f.stop()
				if tc.seeded {
					f.seed("b", 2000, 0, time.Minute)
				}
				f.serveIn("S", 2, false, tc.stream)
				want := "a"
				if tc.seeded {
					want = "b"
				}
				l.want(t, want)
				var got string
				if rs := f.sessions(); len(rs) == 1 {
					got = rs[0].AccountID
				} else if len(rs) > 1 {
					t.Fatalf("records %+v", rs)
				}
				if got != tc.want {
					t.Errorf("the record names %q, want %q", got, tc.want)
				}
				if n := f.count(SlotEngine, "", EventAffinityDropped); n != tc.drops {
					t.Errorf("%s counted %d times, want %d", EventAffinityDropped, n, tc.drops)
				}
			})
		})
	}
}

type blockingStream struct {
	ctx   context.Context
	first contract.Event
	given bool
}

func (s *blockingStream) Next() (contract.Event, error) {
	if !s.given {
		s.given = true
		return s.first, nil
	}
	<-s.ctx.Done()
	return contract.Event{}, fmt.Errorf("blocking stream: %w", s.ctx.Err())
}

func (*blockingStream) Quota() *contract.QuotaSignal { return nil }
func (*blockingStream) Close() error                 { return nil }

func TestSessionForgottenWhenTheStreamIsCutOff(t *testing.T) {
	const named = "conv-7f3a9c"
	for _, tc := range []struct {
		name  string
		drops uint64
	}{
		{"the upstream breaks off", 1},
		{"the deadline runs out", 1},
		{"the caller leaves", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var l attemptLog
				f := newFx(t, accountsFor("a", "b"), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}),
					byAccount(&l, func(f *fx, _ *contract.Call, _ string) (contract.Reply, error) {
						return breaksOff(f)
					}))
				defer f.stop()
				if tc.name != "the upstream breaks off" {
					f.ups[0].send = func(sctx context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
						l.add(try.Target.AccountID)
						return contract.Reply{Stream: &blockingStream{ctx: sctx, first: content("x")}}, nil
					}
				}
				if tc.name == "the caller leaves" {
					f.in.eventErr = func(contract.Event) error { cancel(); return nil }
				}
				now := time.Now()
				f.acct.PutAffinity(contract.AffinityRecord{Session: sessionKey("m", named), AccountID: "b", Model: "m", CacheRead: 2000, At: now}, now)
				r := f.req(sessionBody("m", named, 2, false, true)).WithContext(ctx)
				if tc.name == "the deadline runs out" {
					r.Header.Set(contract.HeaderDeadline, "1")
				}
				f.serveReq(r)
				l.want(t, "b")
				if n := f.count(SlotEngine, "", EventAffinityDropped); n != tc.drops {
					t.Errorf("%s counted %d times, want %d", EventAffinityDropped, n, tc.drops)
				}
				if rs := f.sessions(); (len(rs) == 0) != (tc.drops == 1) {
					t.Errorf("records %+v, want the record gone exactly when it was dropped", rs)
				}
				if strings.Contains(f.logs.String(), "7f3a9c") {
					t.Errorf("the session identifier is in the log:\n%s", f.logs.String())
				}
			})
		})
	}
}

func TestSessionOffKeepsNoRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a"), scripted(&l, func(int, string) error { return nil }),
			withModels(map[string]ModelPolicy{"m": {Affinity: AffinityOff}}))
		defer f.stop()
		for _, s := range []string{"s1", "s2", "s3"} {
			f.serveIn(s, 1, false, false)
		}
		l.want(t, "a", "a", "a")
		if rs := f.sessions(); len(rs) != 0 || f.count(SlotEngine, "", EventAffinityRecorded) != 0 {
			t.Errorf("records %+v, recorded %d times; want none", rs, f.count(SlotEngine, "", EventAffinityRecorded))
		}
	})
}

func TestSessionKeptOnTheSubAttemptThatAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a", "b"), withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}),
			func(f *fx) {
				f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
					l.add(try.Target.AccountID)
					if try.Sub && try.Target.AccountID == "a" {
						return contract.Reply{}, fail()
					}
					return contract.Reply{Result: defaultResult()}, nil
				}
				f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
					res, err := sub.SubAttempt(ctx, reqIR{Model: "m"})
					if err != nil {
						return contract.Answer{}, err //nolint:wrapcheck
					}
					return contract.Answer{Result: res}, nil
				}
			})
		defer f.stop()
		if rec := f.serveIn("S", 2, false, false); rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", rec.Code)
		}
		l.want(t, "a", "a", "b")
		if rs := f.sessions(); len(rs) != 1 || rs[0].AccountID != "b" {
			t.Errorf("records %+v, want the one on b", rs)
		}
		if n := f.count(SlotEngine, "", EventAffinityRecorded); n != 1 {
			t.Errorf("%s counted %d times, want 1", EventAffinityRecorded, n)
		}
	})
}

func TestSessionAccountGoesFirstAndTheOthersKeepTheirOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("w", "x", "c", "y"), scripted(&l, func(int, string) error { return fail() }),
			func(f *fx) { f.kind.retries = 3 }, withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}))
		defer f.stop()
		f.seed("c", 2000, 0, time.Minute)
		f.serveIn("S", 2, false, false)
		l.want(t, "c", "w", "x", "y")
	})
}

func TestSessionRecordedOnAStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a", "b"), answeringWith(&l, useCache(3000, 500, 700)), withStrategies("s1"),
			withModels(map[string]ModelPolicy{"m": {Strategy: "s1"}}),
			func(f *fx) { f.strategyOf("s1").order = reversed })
		defer f.stop()
		answeredAt := time.Now()
		f.serveIn("S", 3, false, true)
		want := contract.AffinityRecord{Session: sessionKey("m", "S"), AccountID: "b", Model: "m", Turn: 3, CacheRead: 500, CacheWrite: 700, At: answeredAt}
		if got := f.sessions(); len(got) != 1 || !sameRecord(got[0], want) {
			t.Errorf("records %+v, want [%+v]", got, want)
		}
	})
}

func TestSessionKeptWhenTheCallerLeavesWhileTheKindJudges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var l attemptLog
		f := newFx(t, accountsFor("a", "b"), answeringWith(&l, useCache(3000, 0, 0)),
			withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}),
			func(f *fx) {
				f.kind.complete = func(_ context.Context, _ *contract.Call, ans contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
					cancel()
					time.Sleep(time.Millisecond)
					return ans, errors.New("complete: gave up, the caller left")
				}
			})
		defer f.stop()
		f.seed("b", 2000, 0, time.Minute)
		before := f.sessions()
		f.serveReq(f.req(sessionBody("m", "S", 2, false, true)).WithContext(ctx))
		l.want(t, "b")
		if got := f.sessions(); len(got) != 1 || !sameRecord(got[0], before[0]) {
			t.Errorf("records %+v, want %+v unchanged: the caller left, b did nothing wrong", got, before)
		}
		if n := f.count(SlotEngine, "", EventAffinityDropped); n != 0 {
			t.Errorf("%s counted %d times, want 0", EventAffinityDropped, n)
		}
	})
}

func TestSessionKeptWhenARejectedStreamWroteNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l attemptLog
		f := newFx(t, accountsFor("a", "b"), rejectOnce, withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}),
			byAccount(&l, func(f *fx, _ *contract.Call, _ string) (contract.Reply, error) {
				return contract.Reply{Stream: f.stream(endEv())}, nil
			}))
		defer f.stop()
		f.seed("b", 2000, 0, time.Minute)
		f.serveIn("S", 2, false, true)
		l.want(t, "b", "a")
		if got := f.sessions(); len(got) != 1 || got[0].AccountID != "a" {
			t.Errorf("records %+v, want the successful account a", got)
		}
		if n := f.count(SlotEngine, "", EventAffinityDropped); n != 0 {
			t.Errorf("%s counted %d times, want 0", EventAffinityDropped, n)
		}
	})
}

func subAsking(l *attemptLog, keepFirst bool, failOn ...string) func(*fx) {
	return func(f *fx) {
		f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			l.add(try.Target.AccountID)
			if try.Sub && slices.Contains(failOn, try.Target.AccountID) {
				return contract.Reply{}, fail()
			}
			return contract.Reply{Result: defaultResult()}, nil
		}
		f.kind.complete = func(ctx context.Context, _ *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
			res, err := sub.SubAttempt(ctx, reqIR{Model: "m"})
			if keepFirst {
				return ans, nil
			}
			if err != nil {
				return contract.Answer{}, err //nolint:wrapcheck
			}
			return contract.Answer{Result: res}, nil
		}
	}
}

func TestSessionKeptOnTheAccountThatGaveTheReply(t *testing.T) {
	for _, tc := range []struct {
		name      string
		keepFirst bool
		failOn    []string
		want      string
	}{
		{name: "the sub-attempts fail, the first answer stands", keepFirst: true, failOn: []string{"a", "b"}, want: "a"},
		{name: "a sub-attempt answers and its result is given", failOn: []string{"a"}, want: "b"},
		{name: "a sub-attempt answers and the first answer stands", keepFirst: true, failOn: []string{"a"}, want: "b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l attemptLog
				f := newFx(t, accountsFor("a", "b"), subAsking(&l, tc.keepFirst, tc.failOn...),
					withModels(map[string]ModelPolicy{"m": {Affinity: AffinitySession}}))
				defer f.stop()
				if rec := f.serveIn("S", 2, false, false); rec.Code != http.StatusOK {
					t.Fatalf("status %d, want 200", rec.Code)
				}
				if rs := f.sessions(); len(rs) != 1 || rs[0].AccountID != tc.want {
					t.Errorf("records %+v, want one on %s", rs, tc.want)
				}
				if n := f.count(SlotEngine, "", EventAffinityRecorded); n != 1 {
					t.Errorf("%s counted %d times, want 1", EventAffinityRecorded, n)
				}
			})
		})
	}
}
