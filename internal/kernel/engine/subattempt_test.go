package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestSubAttemptsRunOneAtATime(t *testing.T) {
	const asks = 4
	var (
		mu                 sync.Mutex
		inside, most, seen int
	)
	f := newFx(t, func(f *fx) {
		f.ups[0].send = func(_ context.Context, _ *contract.Call, try *contract.Attempt) (contract.Reply, error) {
			if !try.Sub {
				return contract.Reply{Result: defaultResult()}, nil
			}
			mu.Lock()
			inside++
			seen++
			most = max(most, inside)
			mu.Unlock()
			time.Sleep(10 * time.Millisecond)
			mu.Lock()
			inside--
			mu.Unlock()
			return contract.Reply{Result: &contract.Result{Raw: []byte("sub"), Usage: use(1, 1)}}, nil
		}
		f.kind.complete = func(ctx context.Context, _ *contract.Call, ans contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
			var wg sync.WaitGroup
			errs := make([]error, asks)
			for i := range asks {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, errs[i] = sub.SubAttempt(ctx, reqIR{Model: "m", Text: fmt.Sprint(i)})
				}()
			}
			wg.Wait()
			for _, err := range errs {
				if err != nil {
					return contract.Answer{}, fmt.Errorf("sub-attempt: %w", err)
				}
			}
			return ans, nil
		}
	})
	defer f.stop()
	if rec := f.serve(false); rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	mu.Lock()
	defer mu.Unlock()
	if seen != asks || most != 1 {
		t.Fatalf("%d sub-attempts sent, at most %d at once; want %d and 1", seen, most, asks)
	}
	_, snaps, _ := f.ups[0].sent()
	seqs := map[int]bool{}
	for _, s := range snaps {
		seqs[s.Seq] = true
	}
	if len(snaps) != asks+1 || len(seqs) != asks+1 {
		t.Fatalf("sequence numbers of the %d attempts: %v", len(snaps), seqs)
	}
}

func TestSubAttemptWithADoneContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		done func(ctx context.Context) context.Context
	}{
		{"canceled", func(ctx context.Context) context.Context {
			c, cancel := context.WithCancel(ctx)
			cancel()
			return c
		}},
		{"past its own deadline", func(ctx context.Context) context.Context {
			c, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			time.Sleep(2 * time.Second)
			return c
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var got error
				f := newFx(t, func(f *fx) {
					f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
						_, got = sub.SubAttempt(tc.done(ctx), reqIR{Model: "m"})
						return contract.Answer{}, fmt.Errorf("re-ask: %w", got)
					}
				})
				defer f.stop()
				if rec := f.serve(false); rec.Code != 500 {
					t.Fatalf("status %d, want 500", rec.Code)
				}
				var ie *contract.InternalError
				if !errors.As(got, &ie) {
					t.Fatalf("the kind got %v, want an internal error", got)
				}
				if f.j.count("ingress.Encode") != 0 || f.j.count("up.SubSend") != 0 {
					t.Fatalf("a sub-attempt on a done context went on: %v", f.j.all())
				}
			})
		})
	}
}
