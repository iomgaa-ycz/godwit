package engine

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestCallMessageFollowsEarlierSubAttemptError(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		for _, laterFails := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				f := newFx(t, func(f *fx) {
					f.accounts[0].Credential = contract.NewCredential([]byte("fake-sub-attempt-material"))
					f.ups[0].send = func(_ context.Context, _ *contract.Call, at *contract.Attempt) (contract.Reply, error) {
						if at.Seq == 2 {
							return contract.Reply{}, &contract.Failure{Category: contract.ResultInvalid, Message: "first sub failed fake-sub-attempt-material"}
						}
						if at.Seq == 3 && laterFails {
							return contract.Reply{}, &contract.Failure{Category: contract.ResultInvalid, Message: "later sub failed"}
						}
						return contract.Reply{Result: defaultResult()}, nil
					}
					f.kind.complete = func(ctx context.Context, _ *contract.Call, _ contract.Answer, sub contract.SubAttempter) (contract.Answer, error) {
						_, first := sub.SubAttempt(ctx, reqIR{Model: "m"})
						_, second := sub.SubAttempt(ctx, reqIR{Model: "m"})
						if first == nil || (second != nil) != laterFails {
							t.Fatal("sub-attempt fixture did not reach expected outcomes")
						}
						if wrapped {
							return contract.Answer{}, fmt.Errorf("earlier child: %w", first)
						}
						return contract.Answer{}, first //nolint:wrapcheck
					}
				})
				f.serve(false)
				rec := endRecord(t, f)
				if len(rec.Call.Attempts) != 3 || rec.Call.Attempts[1].End != contract.AttemptFailure || rec.Call.Message != "first sub failed [key redacted]" {
					t.Fatalf("wrapped %v later fails %v: call %+v", wrapped, laterFails, rec.Call)
				}
				if got := f.outcomeWritten().Message; got != "first sub failed fake-sub-attempt-material" {
					t.Fatalf("caller message %q", got)
				}
			})
		}
	}
}
