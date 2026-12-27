package hook_test

import (
	"context"
	"fmt"
	"io"
	"maps"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type baseKind struct{}

func (baseKind) Capabilities() contract.Capabilities { return contract.Capabilities{} }

func (baseKind) Measures() []contract.Measure { return measures }

func (baseKind) Defaults() contract.GovernanceDefaults { return contract.GovernanceDefaults{} }

func (baseKind) Estimate(context.Context, *contract.Call) (contract.Usage, error) { return nil, nil }

func (baseKind) Complete(_ context.Context, _ *contract.Call, a contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
	return a, nil
}

type cacheKind struct {
	baseKind
	fail      string
	panics    bool
	notStore  bool
	stream    func() contract.EventStream
	summaries int

	replayUsage contract.Usage
}

func (k *cacheKind) failing(method string) error {
	if k.fail != method {
		return nil
	}
	if k.panics {
		panic(method)
	}
	return errPlain
}

func (k *cacheKind) CacheKey(context.Context, *contract.Call) (string, error) {
	return "key", k.failing("CacheKey")
}

func (k *cacheKind) Storable(context.Context, *contract.Call, contract.Answer) (bool, error) {
	return !k.notStore, k.failing("Storable")
}

func (k *cacheKind) Summarize(context.Context, *contract.Call, []contract.Event) (*contract.Result, error) {
	k.summaries++
	return &contract.Result{}, k.failing("Summarize")
}

func (k *cacheKind) Replay(_ context.Context, call *contract.Call, cached *contract.Result) (contract.Reply, error) {
	if err := k.failing("Replay"); err != nil {
		return contract.Reply{}, err
	}
	if call.Stream {
		return contract.Reply{Stream: k.stream()}, nil
	}
	if k.replayUsage != nil {
		shown := *cached
		shown.Usage = k.replayUsage
		return contract.Reply{Result: &shown}, nil
	}
	return contract.Reply{Result: cached}, nil
}

type fakeCache struct {
	fail    string
	panics  bool
	miss    bool
	lookups int
	stores  int

	result *contract.Result
}

func (c *fakeCache) failing(method string) error {
	if c.fail != method {
		return nil
	}
	if c.panics {
		panic(method)
	}
	return errPlain
}

func (c *fakeCache) Lookup(context.Context, *contract.Call, string) (*contract.Result, error) {
	c.lookups++
	if err := c.failing("Lookup"); err != nil || c.miss {
		return nil, err
	}
	if c.result != nil {
		return c.result, nil
	}
	return &contract.Result{Usage: tokens(4)}, nil
}

func (c *fakeCache) Store(context.Context, *contract.Call, string, *contract.Result) error {
	c.stores++
	return c.failing("Store")
}

func cacheSession(t *testing.T, g *hook.Guard, k contract.Kind, c *fakeCache, call *contract.Call) *hook.CacheSession {
	t.Helper()
	return g.NewCacheSession(newScope(t), hook.Part[contract.Kind]{PluginID: "k", Impl: k},
		&hook.Part[contract.Cache]{PluginID: "c", Impl: c}, call, ownOf(call))
}

func ownOf(call *contract.Call) hook.CacheCall {
	return hook.CacheCall{Stream: call.Stream, Bypass: call.Controls.CacheBypass}
}

var okAnswer = contract.Answer{Result: &contract.Result{}}

func TestCacheDegrades(t *testing.T) {
	cases := []struct {
		name    string
		kind    *cacheKind
		cache   *fakeCache
		stream  bool
		hit     bool
		stores  int
		slot    string
		plugin  string
		lookups int
	}{
		{"hit, no failure", &cacheKind{}, &fakeCache{}, false, true, 1, "", "", 1},
		{"Lookup error", &cacheKind{}, &fakeCache{fail: "Lookup"}, false, false, 1, hook.SlotCache, "c", 1},
		{"Lookup panic", &cacheKind{}, &fakeCache{fail: "Lookup", panics: true}, false, false, 1, hook.SlotCache, "c", 1},
		{"Store error", &cacheKind{}, &fakeCache{fail: "Store"}, false, true, 1, hook.SlotCache, "c", 1},
		{"Store panic", &cacheKind{}, &fakeCache{fail: "Store", panics: true}, false, true, 1, hook.SlotCache, "c", 1},
		{"CacheKey error: no lookup, no store", &cacheKind{fail: "CacheKey"}, &fakeCache{}, false, false, 0, hook.SlotKind, "k", 0},
		{"CacheKey panic", &cacheKind{fail: "CacheKey", panics: true}, &fakeCache{}, false, false, 0, hook.SlotKind, "k", 0},
		{"Storable error", &cacheKind{fail: "Storable"}, &fakeCache{}, false, true, 0, hook.SlotKind, "k", 1},
		{"Storable panic", &cacheKind{fail: "Storable", panics: true}, &fakeCache{}, false, true, 0, hook.SlotKind, "k", 1},
		{"Storable false", &cacheKind{notStore: true}, &fakeCache{}, false, true, 0, "", "", 1},
		{"Summarize error", &cacheKind{fail: "Summarize", stream: emptyStream}, &fakeCache{}, true, true, 0, hook.SlotKind, "k", 1},
		{"Summarize panic", &cacheKind{fail: "Summarize", panics: true, stream: emptyStream}, &fakeCache{}, true, true, 0, hook.SlotKind, "k", 1},
		{"Replay error", &cacheKind{fail: "Replay"}, &fakeCache{}, false, false, 1, hook.SlotKind, "k", 1},
		{"Replay panic", &cacheKind{fail: "Replay", panics: true}, &fakeCache{}, false, false, 1, hook.SlotKind, "k", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, _ := newGuard()
			cs := cacheSession(t, g, c.kind, c.cache, &contract.Call{Stream: c.stream})
			if _, _, hit := cs.Lookup(); hit != c.hit {
				t.Errorf("hit %v, want %v", hit, c.hit)
			}
			ans := okAnswer
			if c.stream {
				ans = contract.Answer{Events: []contract.Event{{Class: contract.EventEnd}}}
			}
			cs.Store(ans)
			if c.cache.lookups != c.lookups || c.cache.stores != c.stores {
				t.Errorf("lookups %d, stores %d; want %d, %d", c.cache.lookups, c.cache.stores, c.lookups, c.stores)
			}
			var degraded uint64
			for k, n := range g.Counts() {
				if k.Event == hook.EventInternal {
					t.Errorf("internal error counted: %+v", k)
				}
				if k.Event == hook.EventDegraded {
					degraded += n
					if k.Slot != c.slot || k.PluginID != c.plugin {
						t.Errorf("degraded under %s/%s, want %s/%s", k.Slot, k.PluginID, c.slot, c.plugin)
					}
				}
			}
			if want := map[bool]uint64{true: 1, false: 0}[c.slot != ""]; degraded != want {
				t.Errorf("degraded %d, want %d", degraded, want)
			}
		})
	}
}

func TestLookupReturnsTheCachedResult(t *testing.T) {
	cached := &contract.Result{Raw: []byte("body"), Usage: tokens(4)}
	shown := tokens(9)
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%v", stream), func(t *testing.T) {
			g, _ := newGuard()
			kind := &cacheKind{replayUsage: shown, stream: emptyStream}
			fc := &fakeCache{result: cached}
			cs := cacheSession(t, g, kind, fc, &contract.Call{Stream: stream})
			reply, got, hit := cs.Lookup()
			if !hit {
				t.Fatal("no hit")
			}
			if got != cached {
				t.Errorf("Lookup gave %+v, want the result the cache held", got)
			}
			if !maps.Equal(got.Usage, tokens(4)) {
				t.Errorf("usage %v, want the cached 4", got.Usage)
			}
			if !stream {
				if !maps.Equal(reply.Result.Usage, shown) {
					t.Errorf("replay shows usage %v, the test needs it to differ: want %v", reply.Result.Usage, shown)
				}
				if cached.Usage["input"].Value != 4 {
					t.Errorf("the cached result was changed: %v", cached.Usage)
				}
			}
		})
	}

	g, _ := newGuard()
	for name, c := range map[string]struct {
		kind  *cacheKind
		cache *fakeCache
	}{
		"miss":          {&cacheKind{}, &fakeCache{miss: true}},
		"Replay failed": {&cacheKind{fail: "Replay"}, &fakeCache{}},
		"Lookup failed": {&cacheKind{}, &fakeCache{fail: "Lookup"}},
		"CacheKey":      {&cacheKind{fail: "CacheKey"}, &fakeCache{}},
	} {
		t.Run(name, func(t *testing.T) {
			cs := cacheSession(t, g, c.kind, c.cache, &contract.Call{})
			if reply, got, hit := cs.Lookup(); hit || got != nil || reply.Result != nil || reply.Stream != nil {
				t.Errorf("hit %v, result %v, reply %+v; want a plain miss", hit, got, reply)
			}
		})
	}
}

func TestCacheNotCalled(t *testing.T) {
	for name, c := range map[string]struct {
		kind contract.Kind
		call *contract.Call
	}{
		"bypass":        {&cacheKind{}, &contract.Call{Controls: contract.Controls{CacheBypass: true}}},
		"not cacheable": {baseKind{}, &contract.Call{}},
	} {
		t.Run(name, func(t *testing.T) {
			g, _ := newGuard()
			fc := &fakeCache{}
			cs := cacheSession(t, g, c.kind, fc, c.call)
			if _, _, hit := cs.Lookup(); hit {
				t.Error("hit")
			}
			cs.Store(okAnswer)
			if fc.lookups+fc.stores != 0 {
				t.Errorf("cache called: %d lookups, %d stores", fc.lookups, fc.stores)
			}
		})
	}
}

type eventsStream struct {
	events []contract.Event
	err    error
}

func (s *eventsStream) Next() (contract.Event, error) {
	if len(s.events) == 0 {
		return contract.Event{}, s.err
	}
	ev := s.events[0]
	s.events = s.events[1:]
	return ev, nil
}

func (*eventsStream) Quota() *contract.QuotaSignal { return nil }
func (*eventsStream) Close() error                 { return nil }

func emptyStream() contract.EventStream {
	return &eventsStream{events: []contract.Event{{Class: contract.EventEnd}}, err: io.EOF}
}

type engineRun struct {
	upstream int
	outcome  contract.OutcomeKind
	written  int
}

func serveCached(cs *hook.CacheSession, ms *hook.MeterSession) engineRun {
	var run engineRun
	if reply, _, hit := cs.Lookup(); hit {
		landed := false
		for miss := false; !miss; {
			ev, v := cs.NextReplayed(reply.Stream, landed)
			switch {
			case v.Kind == hook.VerdictDegraded:
				miss = true
			case v.Kind != hook.VerdictOK:
				cs.CloseReplayed(reply.Stream)
				ms.End(contract.OutcomeInternal)
				run.outcome = contract.OutcomeInternal
				return run
			case ev.Class == contract.EventEnd:
				cs.CloseReplayed(reply.Stream)
				ms.End(contract.OutcomeSuccess)
				run.outcome = contract.OutcomeSuccess
				return run
			case ev.Class == contract.EventContent:
				run.written++
				if !landed {
					landed = true
					ms.CacheHit(tokens(4))
				}
			}
		}
		cs.CloseReplayed(reply.Stream)
	}
	if v := ms.Reserve(); v.Kind != hook.VerdictOK {
		run.outcome = contract.OutcomeRefused
		return run
	}
	run.upstream++
	ms.Record(&contract.Attempt{Seq: 1}, tokens(9))
	ms.End(contract.OutcomeSuccess)
	run.outcome = contract.OutcomeSuccess
	return run
}

func TestCacheReplayFails(t *testing.T) {
	content := contract.Event{Class: contract.EventContent}
	transient := contract.Event{Class: contract.EventError, Err: failure(contract.Transient)}
	cases := []struct {
		name     string
		kind     *cacheKind
		upstream int
		outcome  contract.OutcomeKind
		hit      bool
		internal uint64
	}{
		{"Replay fails", &cacheKind{fail: "Replay", stream: emptyStream}, 1, contract.OutcomeSuccess, false, 0},
		{"error event before content", &cacheKind{stream: func() contract.EventStream {
			return &eventsStream{events: []contract.Event{transient}, err: io.EOF}
		}}, 1, contract.OutcomeSuccess, false, 0},
		{"Next fails before content", &cacheKind{stream: func() contract.EventStream {
			return &eventsStream{err: errPlain}
		}}, 1, contract.OutcomeSuccess, false, 0},
		{"Next fails after content", &cacheKind{stream: func() contract.EventStream {
			return &eventsStream{events: []contract.Event{content}, err: errPlain}
		}}, 0, contract.OutcomeInternal, true, 1},
		{"whole replay", &cacheKind{stream: func() contract.EventStream {
			return &eventsStream{events: []contract.Event{content, {Class: contract.EventEnd}}, err: io.EOF}
		}}, 0, contract.OutcomeSuccess, true, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, _ := newGuard()
			scope := newScope(t)
			call := &contract.Call{ID: "1", Stream: true}
			cs := g.NewCacheSession(scope, hook.Part[contract.Kind]{PluginID: "k", Impl: c.kind},
				&hook.Part[contract.Cache]{PluginID: "c", Impl: &fakeCache{}}, call, ownOf(call))
			var log []string
			meters := []*fakeMeter{{id: "a", log: &log}, {id: "b", log: &log}}
			parts := []hook.Part[contract.Meter]{{PluginID: "a", Impl: meters[0]}, {PluginID: "b", Impl: meters[1]}}
			run := serveCached(cs, g.NewMeterSession(scope, parts, call))
			if run.upstream != c.upstream || run.outcome != c.outcome {
				t.Errorf("upstream %d, outcome %s; want %d, %s", run.upstream, run.outcome, c.upstream, c.outcome)
			}
			reserves := 0
			for _, l := range log {
				if l == "a:reserve" {
					reserves++
				}
			}
			if reserves != c.upstream {
				t.Errorf("reserved %d times, want %d (%v)", reserves, c.upstream, log)
			}
			for _, m := range meters {
				hits := 0
				for _, s := range m.settled {
					if s.CacheHit {
						hits++
					}
				}
				if want := map[bool]int{true: 1, false: 0}[c.hit]; hits != want || len(m.settled) != 1 {
					t.Errorf("%s: %d settlements, %d of a cache hit; want 1, %d", m.id, len(m.settled), hits, want)
				}
			}
			if c.hit && (log[0] != "b:settle" || log[1] != "a:settle") {
				t.Errorf("settle order %v, want b then a", log)
			}
			if n := cnt(g, hook.SlotKind, "k", hook.EventInternal); n != c.internal {
				t.Errorf("internal %d, want %d", n, c.internal)
			}
		})
	}
}

func TestNextReplayedTypedNil(t *testing.T) {
	g, _ := newGuard()
	cs := cacheSession(t, g, &cacheKind{}, &fakeCache{}, &contract.Call{Stream: true})
	s := &eventsStream{events: []contract.Event{{Class: contract.EventError, Err: (*derefErr)(nil)}}, err: io.EOF}
	var v hook.Verdict
	noPanic(t, func() { _, v = cs.NextReplayed(s, false) })
	if v.Kind != hook.VerdictDegraded {
		t.Errorf("verdict %v, want degraded", v.Kind)
	}
}
