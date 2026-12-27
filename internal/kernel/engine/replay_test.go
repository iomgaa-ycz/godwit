package engine

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

type gapCtx struct {
	context.Context
	mu    sync.Mutex
	armed bool
	left  int
}

func (c *gapCtx) arm(looks int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.armed, c.left = true, looks
}

func (c *gapCtx) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.armed {
		return nil
	}
	if c.left > 0 {
		c.left--
		return nil
	}
	return context.Canceled
}

func (f *fx) cacheHit() (settled []contract.Settlement, hits []contract.Record) {
	f.t.Helper()
	recs := f.records()
	return f.meters[0].settled, recordsOf(recs, contract.RecordCacheHit)
}

func TestReplayWrittenIffSettledAsCacheHit(t *testing.T) {
	cached := &contract.Result{Raw: []byte("cached"), Usage: use(2, 2)}
	for _, tc := range []struct {
		name    string
		looks   int
		written bool
	}{
		{"the caller is gone when the writer looks", 0, false},
		{"the caller is there when the writer looks", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				gap := &gapCtx{Context: context.Background()}
				f := newFx(t, withMeter("m1"), withCache(cached), func(f *fx) { f.cacheKind().onReplay = func() { gap.arm(tc.looks) } })
				defer f.stop()
				f.serveReq(f.req(body("m", false)).WithContext(gap))
				settled, hits := f.cacheHit()
				wrote := f.j.count("ingress.WriteResult") == 1
				landed := len(settled) == 1 && settled[0].CacheHit

				if landed != wrote || (len(hits) == 1) != wrote {
					t.Fatalf("the reply was written: %t, but a cache hit was settled: %+v, and recorded: %+v", wrote, settled, hits)
				}
				if wrote != tc.written {
					t.Fatalf("the reply was written: %t, want %t; journal %v", wrote, tc.written, f.j.all())
				}
				if f.j.count("m1.Reserve") != 0 || f.j.count("up.Send") != 0 {
					t.Fatalf("a cache hit went on to the reservation or the upstream: %v", f.j.all())
				}
				if tc.written {
					f.wantOutcome(contract.OutcomeSuccess, http.StatusOK)
				} else {
					f.wantOutcome(contract.OutcomeCanceled, 499)
				}
			})
		})
	}
}

func TestReplayAfterTheWriteMethodWasCalled(t *testing.T) {
	cached := &contract.Result{Raw: []byte("cached"), Usage: use(2, 2)}
	for _, tc := range []struct {
		name   string
		mod    func(f *fx, cancel context.CancelFunc)
		want   contract.OutcomeKind
		status int
	}{
		{
			name: "the caller leaves as the write returns nil",
			mod:  func(f *fx, cancel context.CancelFunc) { f.in.onResult = cancel },
			want: contract.OutcomeSuccess, status: http.StatusOK,
		},
		{
			name: "the caller leaves and the write fails",
			mod: func(f *fx, cancel context.CancelFunc) {
				f.in.onResult = cancel
				f.in.resultErr = errors.New("connection reset")
			},
			want: contract.OutcomeCanceled, status: 499,
		},
		{
			name: "the write fails with the caller there",
			mod:  func(f *fx, _ context.CancelFunc) { f.in.resultErr = errors.New("encode failed") },
			want: contract.OutcomeInternal, status: http.StatusInternalServerError,
		},
		{
			name: "the write panics",
			mod:  func(f *fx, _ context.CancelFunc) { f.panicAt("ingress.WriteResult") },
			want: contract.OutcomeInternal, status: http.StatusInternalServerError,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				f := newFx(t, withMeter("m1"), withCache(cached), func(f *fx) { tc.mod(f, cancel) })
				defer f.stop()
				f.serveReq(f.req(body("m", false)).WithContext(ctx))
				settled, hits := f.cacheHit()
				want := []contract.Settlement{{Outcome: tc.want, CacheHit: true, CachedUsage: use(2, 2)}}
				if !reflect.DeepEqual(settled, want) || len(hits) != 1 || hits[0].Outcome != tc.want {
					t.Fatalf("settled %+v, cache hit records %+v; want %+v and one record", settled, hits, want)
				}
				f.wantOutcome(tc.want, tc.status)
			})
		})
	}
}

func TestCacheHitUsageIsTheCachedResults(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "whole", true: "stream"}[stream], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, withMeter("m1"), withCache(&contract.Result{Raw: []byte("cached"), Usage: use(2, 2)}),
					func(f *fx) { f.cacheKind().replayUsage = use(9, 9) })
				defer f.stop()
				if rec := f.serve(stream); rec.Code != http.StatusOK {
					t.Fatalf("status %d", rec.Code)
				}
				settled, hits := f.cacheHit()
				want := []contract.Settlement{{Outcome: contract.OutcomeSuccess, CacheHit: true, CachedUsage: use(2, 2)}}
				if !reflect.DeepEqual(settled, want) {
					t.Fatalf("settled %+v, want %+v (the replay showed 9 and 9)", settled, want)
				}
				if len(hits) != 1 || !reflect.DeepEqual(hits[0].Usage, use(2, 2)) {
					t.Fatalf("cache hit records %+v, want usage %v", hits, use(2, 2))
				}
			})
		})
	}
}

func TestCacheHitUsageIsCheckedAsTheCachedResults(t *testing.T) {
	negative := contract.Usage{"in": {Value: -1, Source: contract.SourceMeasured}, "out": {Value: 2, Source: contract.SourceMeasured}}
	for _, tc := range []struct {
		name     string
		cached   contract.Usage
		shown    contract.Usage
		want     contract.Usage
		internal uint64
	}{
		{"the cached usage is negative", negative, use(9, 9), nil, 1},
		{"the cached usage names an unknown measure", invalidUsage, use(9, 9), nil, 1},
		{"only the shown usage is invalid", use(2, 2), negative, use(2, 2), 0},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: " whole", true: " stream"}[stream], func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newFx(t, withMeter("m1"), withCache(&contract.Result{Raw: []byte("cached"), Usage: tc.cached}),
						func(f *fx) { f.cacheKind().replayUsage = tc.shown })
					defer f.stop()
					if rec := f.serve(stream); rec.Code != http.StatusOK {
						t.Fatalf("status %d", rec.Code)
					}
					settled, _ := f.cacheHit()
					want := []contract.Settlement{{Outcome: contract.OutcomeSuccess, CacheHit: true, CachedUsage: tc.want}}
					if !reflect.DeepEqual(settled, want) {
						t.Fatalf("settled %+v, want %+v", settled, want)
					}
					if n := f.count(hook.SlotKind, "kind", hook.EventInternal); n != tc.internal {
						t.Fatalf("kind internal errors counted %d, want %d", n, tc.internal)
					}
				})
			})
		}
	}
}

func TestCacheHitsDoNotShareTheCachedUsageMap(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "whole", true: "stream"}[stream], func(t *testing.T) {
			const callers, calls = 8, 60
			cached := &contract.Result{Raw: []byte("cached"), Usage: use(100, 100)}
			f := newFx(t, withMeter("m1", "m2"), withCache(cached), func(f *fx) {
				f.meters[0].scaleCached = 0.5
				f.meters[1].scaleCached = 0.5
			})
			defer f.stop()
			var wg sync.WaitGroup
			for range callers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for range calls {
						if rec := f.serve(stream); rec.Code != http.StatusOK {
							t.Errorf("status %d", rec.Code)
							return
						}
					}
				}()
			}
			wg.Wait()
			f.stop()
			if !reflect.DeepEqual(cached.Usage, use(100, 100)) {
				t.Fatalf("the cache's own result now holds %v, want %v", cached.Usage, use(100, 100))
			}

			for _, m := range f.meters {
				m.mu.Lock()
				n := len(m.settled)
				for _, s := range m.settled {
					if !s.CacheHit || !reflect.DeepEqual(s.CachedUsage, use(50, 50)) {
						t.Errorf("%s was settled with %+v, want a cache hit scaled once to 50 and 50", m.id, s)
						break
					}
				}
				m.mu.Unlock()
				if n != callers*calls {
					t.Errorf("%s settled %d calls, want %d", m.id, n, callers*calls)
				}
			}
		})
	}
}
