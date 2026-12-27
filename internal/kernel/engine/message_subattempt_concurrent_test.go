package engine

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestConcurrentSubAttemptErrorKeepsMessageSnapshot(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			f := newFx(t, func(f *fx) {
				f.accounts[0].Credential = contract.NewCredential([]byte("fake-concurrent-sub-material"))
				f.ups[0].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
					if at.Seq == 2 {
						return contract.Reply{}, &contract.Failure{Category: contract.ResultInvalid, Message: "first concurrent failure fake-concurrent-sub-material"}
					}
					return contract.Reply{Result: defaultResult()}, nil
				}
				f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
					var wg sync.WaitGroup
					errs := make([]error, 8)
					for i := range errs {
						wg.Go(func() { _, errs[i] = sub.SubAttempt(ctx, reqIR{Model: "m"}) })
					}
					wg.Wait()
					for _, err := range errs {
						if err != nil {
							if wrapped {
								return contract.Answer{}, fmt.Errorf("concurrent child: %w", err)
							}
							return contract.Answer{}, err
						}
					}
					t.Error("expected one failed child")
					return contract.Answer{}, nil
				}
			})
			f.serve(false)
			rec := endRecord(t, f)
			if len(rec.Call.Attempts) != 9 || rec.Call.Attempts[1].End != contract.AttemptFailure || rec.Call.Message != "first concurrent failure [key redacted]" {
				t.Fatalf("wrapped %v: call %+v", wrapped, rec.Call)
			}
			if got := f.outcomeWritten().Message; got != "first concurrent failure fake-concurrent-sub-material" {
				t.Fatalf("caller message %q", got)
			}
		})
	}
}
